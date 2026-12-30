package media

import (
	"fmt"
	"net"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"github.com/go-ole/go-ole"
	"github.com/moutend/go-wca/pkg/wca"
)

// LoopbackStreamer захватывает системный звук Windows (WASAPI Loopback)
// и транслирует сырой PCM-поток по локальному TCP для FFmpeg.
type LoopbackStreamer struct {
	SampleRate int
	Channels   int
	FFmpegFmt  string // "f32le" или "s16le"
	TCPAddr    string

	ln     net.Listener
	stopCh chan struct{}
	doneCh chan struct{}
	once   sync.Once
}

func StartLoopbackStreamer() (*LoopbackStreamer, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("loopback tcp listen: %w", err)
	}

	type initRes struct {
		rate int
		ch   int
		fmt  string
		err  error
	}
	initCh := make(chan initRes, 1)

	ls := &LoopbackStreamer{
		TCPAddr: fmt.Sprintf("tcp://%s", ln.Addr().String()),
		ln:      ln,
		stopCh:  make(chan struct{}),
		doneCh:  make(chan struct{}),
	}

	go func() {
		defer close(ls.doneCh)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		if err := ole.CoInitializeEx(0, ole.COINIT_MULTITHREADED); err != nil {
			initCh <- initRes{err: fmt.Errorf("CoInitializeEx: %w", err)}
			return
		}
		defer ole.CoUninitialize()

		var mmde *wca.IMMDeviceEnumerator
		if err := wca.CoCreateInstance(wca.CLSID_MMDeviceEnumerator, 0, wca.CLSCTX_ALL, wca.IID_IMMDeviceEnumerator, &mmde); err != nil {
			initCh <- initRes{err: fmt.Errorf("MMDeviceEnumerator: %w", err)}
			return
		}
		defer mmde.Release()

		var mmd *wca.IMMDevice
		if err := mmde.GetDefaultAudioEndpoint(wca.ERender, wca.EConsole, &mmd); err != nil {
			initCh <- initRes{err: fmt.Errorf("GetDefaultAudioEndpoint: %w", err)}
			return
		}
		defer mmd.Release()

		var ac *wca.IAudioClient
		if err := mmd.Activate(wca.IID_IAudioClient, wca.CLSCTX_ALL, nil, &ac); err != nil {
			initCh <- initRes{err: fmt.Errorf("Activate IAudioClient: %w", err)}
			return
		}
		defer ac.Release()

		var wfx *wca.WAVEFORMATEX
		if err := ac.GetMixFormat(&wfx); err != nil {
			initCh <- initRes{err: fmt.Errorf("GetMixFormat: %w", err)}
			return
		}
		defer ole.CoTaskMemFree(uintptr(unsafe.Pointer(wfx)))

		ffFmt := "f32le"
		if wfx.WBitsPerSample == 16 {
			ffFmt = "s16le"
		}

		// Буфер 200 мс
		hnsDuration := wca.REFERENCE_TIME(2000000)
		if err := ac.Initialize(wca.AUDCLNT_SHAREMODE_SHARED, wca.AUDCLNT_STREAMFLAGS_LOOPBACK, hnsDuration, 0, wfx, nil); err != nil {
			initCh <- initRes{err: fmt.Errorf("IAudioClient.Initialize: %w", err)}
			return
		}

		var acc *wca.IAudioCaptureClient
		if err := ac.GetService(wca.IID_IAudioCaptureClient, &acc); err != nil {
			initCh <- initRes{err: fmt.Errorf("GetService IAudioCaptureClient: %w", err)}
			return
		}
		defer acc.Release()

		rate := int(wfx.NSamplesPerSec)
		ch := int(wfx.NChannels)
		blockAlign := int(wfx.NBlockAlign)

		initCh <- initRes{rate: rate, ch: ch, fmt: ffFmt}

		// Ждём подключения FFmpeg и только после этого запускаем захват WASAPI
		connCh := make(chan net.Conn, 1)
		go func() {
			c, err := ln.Accept()
			if err == nil {
				connCh <- c
			}
		}()

		var conn net.Conn
		select {
		case conn = <-connCh:
		case <-ls.stopCh:
			return
		case <-time.After(10 * time.Second):
			return
		}
		defer conn.Close()

		if tc, ok := conn.(*net.TCPConn); ok {
			_ = tc.SetNoDelay(true)
		}

		if err := ac.Start(); err != nil {
			return
		}
		defer ac.Stop()

		streamStart := time.Now()
		var totalFramesSent int64
		maxGapFrames := int64(rate) / 25 // 40 мс допуска до автовыравнивания

		zeroBuf := make([]byte, (rate/20)*blockAlign)
		writeSilence := func(frames int64) error {
			if frames <= 0 {
				return nil
			}
			if frames > int64(rate)*2 {
				frames = int64(rate) * 2
			}
			needBytes := int(frames) * blockAlign
			if len(zeroBuf) < needBytes {
				zeroBuf = make([]byte, needBytes)
			}
			if _, err := conn.Write(zeroBuf[:needBytes]); err != nil {
				return err
			}
			totalFramesSent += frames
			return nil
		}

		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()

		var pending []byte
		for {
			select {
			case <-ls.stopCh:
				return
			case <-ticker.C:
				pending = pending[:0]
				var gotFrames int64

				for {
					var packetLen uint32
					if err := acc.GetNextPacketSize(&packetLen); err != nil || packetLen == 0 {
						break
					}

					var data *byte
					var numFrames uint32
					var flags uint32
					if err := acc.GetBuffer(&data, &numFrames, &flags, nil, nil); err != nil {
						break
					}

					byteCount := int(numFrames) * blockAlign
					if byteCount > 0 {
						prevLen := len(pending)
						if flags&wca.AUDCLNT_BUFFERFLAGS_SILENT != 0 || data == nil {
							if cap(pending) < prevLen+byteCount {
								next := make([]byte, prevLen+byteCount)
								copy(next, pending)
								pending = next
							} else {
								pending = pending[:prevLen+byteCount]
								clear(pending[prevLen:])
							}
						} else {
							raw := unsafe.Slice(data, byteCount)
							pending = append(pending, raw...)
						}
						gotFrames += int64(numFrames)
					}
					_ = acc.ReleaseBuffer(numFrames)
				}

				elapsed := time.Since(streamStart)
				sec := int64(elapsed / time.Second)
				nsec := int64(elapsed % time.Second)
				targetFrames := sec*int64(rate) + (nsec*int64(rate))/int64(time.Second)

				if gotFrames == 0 {
					// В системе тишина — шлём ровно столько сэмплов, сколько прошло по реальным часам
					if deficit := targetFrames - totalFramesSent; deficit > 0 {
						if err := writeSilence(deficit); err != nil {
							return
						}
					}
					continue
				}

				// Если после паузы или разрыва накопилось отставание > 40 мс — добираем тишиной
				if gap := targetFrames - totalFramesSent - gotFrames; gap > maxGapFrames {
					if err := writeSilence(gap); err != nil {
						return
					}
				}

				if _, err := conn.Write(pending); err != nil {
					return
				}
				totalFramesSent += gotFrames
			}
		}
	}()

	res := <-initCh
	if res.err != nil {
		_ = ln.Close()
		return nil, res.err
	}

	ls.SampleRate = res.rate
	ls.Channels = res.ch
	ls.FFmpegFmt = res.fmt
	return ls, nil
}

func (ls *LoopbackStreamer) Stop() {
	if ls == nil {
		return
	}
	ls.once.Do(func() {
		close(ls.stopCh)
		_ = ls.ln.Close()
		<-ls.doneCh
	})
}
