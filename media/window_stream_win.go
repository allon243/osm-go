package media

import (
	"fmt"
	"net"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"osm/winapi"
)

var (
	wsUser32 = syscall.NewLazyDLL("user32.dll")
	wsGdi32  = syscall.NewLazyDLL("gdi32.dll")
	wsWinmm  = syscall.NewLazyDLL("winmm.dll")

	wsPrintWindow        = wsUser32.NewProc("PrintWindow")
	wsGetCursorInfo      = wsUser32.NewProc("GetCursorInfo")
	wsGetIconInfo        = wsUser32.NewProc("GetIconInfo")
	wsDrawIconEx         = wsUser32.NewProc("DrawIconEx")
	wsGetWindowRect      = wsUser32.NewProc("GetWindowRect")
	wsCreateCompatibleDC = wsGdi32.NewProc("CreateCompatibleDC")
	wsDeleteDC           = wsGdi32.NewProc("DeleteDC")
	wsCreateDIBSection   = wsGdi32.NewProc("CreateDIBSection")
	wsSelectObject       = wsGdi32.NewProc("SelectObject")
	wsDeleteObject       = wsGdi32.NewProc("DeleteObject")
	wsTimeBeginPeriod    = wsWinmm.NewProc("timeBeginPeriod")
	wsTimeEndPeriod      = wsWinmm.NewProc("timeEndPeriod")
)

type wsRect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

type wsBitmapInfoHeader struct {
	BiSize          uint32
	BiWidth         int32
	BiHeight        int32
	BiPlanes        uint16
	BiBitCount      uint16
	BiCompression   uint32
	BiSizeImage     uint32
	BiXPelsPerMeter int32
	BiYPelsPerMeter int32
	BiClrUsed       uint32
	BiClrImportant  uint32
}

type wsBitmapInfo struct {
	BmiHeader wsBitmapInfoHeader
	BmiColors [3]uint32
}

type wsPoint struct {
	X int32
	Y int32
}

type wsCursorInfo struct {
	CbSize      uint32
	Flags       uint32
	HCursor     uintptr
	PtScreenPos wsPoint
}

type wsIconInfo struct {
	FIcon    int32
	XHotspot uint32
	YHotspot uint32
	HbmMask  uintptr
	HbmColor uintptr
}

// WindowFrameStreamer динамически захватывает окно по HWND через PrintWindow (PW_RENDERFULLCONTENT)
// в одной горутине и подаёт синхронизированный с реальным временем поток BGRA-кадров в FFmpeg по TCP.
type WindowFrameStreamer struct {
	HWND    uintptr
	Width   int
	Height  int
	FPS     int
	TCPAddr string

	ln      net.Listener
	stopCh  chan struct{}
	doneCh  chan struct{}
	capDone chan struct{}
	once    sync.Once

	connMu    sync.Mutex
	conn      net.Conn
	frameMu   sync.Mutex
	latestBuf []byte
	capCount  int64
}

func StartWindowFrameStreamer(hwnd uintptr, fps int) (*WindowFrameStreamer, error) {
	if hwnd == 0 || !winapi.IsWindowAlive(hwnd) {
		return nil, fmt.Errorf("выбранное окно закрыто")
	}
	if winapi.IsWindowMinimized(hwnd) {
		return nil, fmt.Errorf("выбранное окно свёрнуто")
	}
	if fps <= 0 {
		fps = 30
	}

	_, _, visW, visH, ok := winapi.GetWindowRectByHWND(hwnd)
	if !ok {
		return nil, fmt.Errorf("не удалось получить границы окна")
	}
	outW := visW &^ 1
	outH := visH &^ 1
	if outW < 16 || outH < 16 {
		return nil, fmt.Errorf("окно слишком маленькое для записи")
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("tcp listen: %w", err)
	}

	s := &WindowFrameStreamer{
		HWND:      hwnd,
		Width:     outW,
		Height:    outH,
		FPS:       fps,
		TCPAddr:   "tcp://" + ln.Addr().String(),
		ln:        ln,
		stopCh:    make(chan struct{}),
		doneCh:    make(chan struct{}),
		capDone:   make(chan struct{}),
		latestBuf: make([]byte, outW*outH*4),
	}

	// Запускаем захват сразу и ждём 1-й реальный кадр до старта FFmpeg
	firstReady := make(chan struct{})
	go s.captureLoop(firstReady)
	waitTimer := time.NewTimer(400 * time.Millisecond)
	select {
	case <-firstReady:
		waitTimer.Stop()
	case <-waitTimer.C:
	}

	go s.serve()
	return s, nil
}

func (s *WindowFrameStreamer) Stop() {
	s.once.Do(func() {
		close(s.stopCh)
		_ = s.ln.Close()
		s.connMu.Lock()
		if s.conn != nil {
			_ = s.conn.Close()
		}
		s.connMu.Unlock()
	})
	<-s.doneCh
	<-s.capDone
}

func (s *WindowFrameStreamer) serve() {
	defer close(s.doneCh)

	conn, err := s.ln.Accept()
	if err != nil {
		return
	}
	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.SetWriteBuffer(256 * 1024)
		_ = tc.SetNoDelay(true)
	}
	s.connMu.Lock()
	s.conn = conn
	s.connMu.Unlock()
	defer conn.Close()

	// Повышаем точность системного таймера Windows до 1 мс вместо 15.6 мс
	wsTimeBeginPeriod.Call(1)
	defer wsTimeEndPeriod.Call(1)

	sendBuf := make([]byte, s.Width*s.Height*4)
	frameDur := time.Second / time.Duration(s.FPS)
	startedAt := time.Now()
	pacedStart := startedAt
	var sentFrames int64
	var pacedFrames int64

	logStats := func() {
		dur := time.Since(startedAt).Seconds()
		if dur > 0.2 {
			capN := atomic.LoadInt64(&s.capCount)
			fmt.Printf("OSM WINDOW STREAM: захвачено %d кадр. (%.1f FPS) / отправлено %d (%.1f FPS)\n",
				capN, float64(capN)/dur, sentFrames, float64(sentFrames)/dur)
		}
	}

	for {
		select {
		case <-s.stopCh:
			logStats()
			return
		default:
		}

		s.frameMu.Lock()
		copy(sendBuf, s.latestBuf)
		s.frameMu.Unlock()

		if err := writeAllTCP(conn, sendBuf); err != nil {
			logStats()
			return
		}
		sentFrames++
		pacedFrames++

		targetTime := pacedStart.Add(time.Duration(pacedFrames) * frameDur)
		now := time.Now()

		// В первые 2 с не "догоняем" паузу инициализации NVENC залпом дублей — просто перезапускаем ритм
		if now.Sub(startedAt) < 2*time.Second && now.Sub(targetTime) > frameDur*2 {
			pacedStart = now
			pacedFrames = 1
			targetTime = now.Add(frameDur)
		}

		if sleep := time.Until(targetTime); sleep > 0 {
			timer := time.NewTimer(sleep)
			select {
			case <-s.stopCh:
				timer.Stop()
				logStats()
				return
			case <-timer.C:
			}
		}
	}
}

func (s *WindowFrameStreamer) captureLoop(firstReady chan struct{}) {
	defer close(s.capDone)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	memDC, _, _ := wsCreateCompatibleDC.Call(0)
	if memDC == 0 {
		return
	}
	defer wsDeleteDC.Call(memDC)

	var (
		dibBmp   uintptr
		oldObj   uintptr
		dibBytes []byte
		dibW     int
		dibH     int
	)
	freeDIB := func() {
		if dibBmp != 0 {
			wsSelectObject.Call(memDC, oldObj)
			wsDeleteObject.Call(dibBmp)
			dibBmp = 0
			oldObj = 0
			dibBytes = nil
			dibW, dibH = 0, 0
		}
	}
	defer freeDIB()

	ensureDIB := func(w, h int) bool {
		if w <= 0 || h <= 0 {
			return false
		}
		if dibBmp != 0 && dibW == w && dibH == h {
			return true
		}
		freeDIB()

		var bmi wsBitmapInfo
		bmi.BmiHeader.BiSize = uint32(unsafe.Sizeof(bmi.BmiHeader))
		bmi.BmiHeader.BiWidth = int32(w)
		bmi.BmiHeader.BiHeight = -int32(h) // top-down BGRA
		bmi.BmiHeader.BiPlanes = 1
		bmi.BmiHeader.BiBitCount = 32
		bmi.BmiHeader.BiCompression = 0 // BI_RGB

		var bitsPtr unsafe.Pointer
		bmp, _, _ := wsCreateDIBSection.Call(
			memDC,
			uintptr(unsafe.Pointer(&bmi)),
			0, // DIB_RGB_COLORS
			uintptr(unsafe.Pointer(&bitsPtr)),
			0,
			0,
		)
		if bmp == 0 || bitsPtr == nil {
			return false
		}
		old, _, _ := wsSelectObject.Call(memDC, bmp)
		dibBmp = bmp
		oldObj = old
		dibW = w
		dibH = h
		dibBytes = unsafe.Slice((*byte)(bitsPtr), w*h*4)
		return true
	}

	workBuf := make([]byte, s.Width*s.Height*4)
	frameDur := time.Second / time.Duration(s.FPS)
	signaled := false

	for {
		select {
		case <-s.stopCh:
			return
		default:
		}

		t0 := time.Now()
		captured := false

		if winapi.IsWindowAlive(s.HWND) && !winapi.IsWindowMinimized(s.HWND) {
			var rawRc wsRect
			if okRaw, _, _ := wsGetWindowRect.Call(s.HWND, uintptr(unsafe.Pointer(&rawRc))); okRaw != 0 {
				rawX := int(rawRc.Left)
				rawY := int(rawRc.Top)
				rawW := int(rawRc.Right - rawRc.Left)
				rawH := int(rawRc.Bottom - rawRc.Top)

				if ensureDIB(rawW, rawH) {
					ret, _, _ := wsPrintWindow.Call(s.HWND, memDC, 2) // PW_RENDERFULLCONTENT
					if ret == 0 {
						ret, _, _ = wsPrintWindow.Call(s.HWND, memDC, 0)
					}
					if ret != 0 {
						visX, visY, visW, visH, okVis := winapi.GetWindowRectByHWND(s.HWND)
						if !okVis {
							visX, visY, visW, visH = rawX, rawY, rawW, rawH
						}

						drawCursorOntoWindowDC(memDC, rawX, rawY, visX, visY, visW, visH)

						cropL := visX - rawX
						cropT := visY - rawY
						if cropL < 0 {
							cropL = 0
						}
						if cropT < 0 {
							cropT = 0
						}

						copyW := visW
						if cropL+copyW > rawW {
							copyW = rawW - cropL
						}
						copyH := visH
						if cropT+copyH > rawH {
							copyH = rawH - cropT
						}

						dstX := 0
						dstY := 0
						if copyW > s.Width {
							copyW = s.Width
						} else if copyW < s.Width {
							dstX = (s.Width - copyW) / 2
						}
						if copyH > s.Height {
							copyH = s.Height
						} else if copyH < s.Height {
							dstY = (s.Height - copyH) / 2
						}
						if copyW < s.Width || copyH < s.Height {
							clear(workBuf)
						}

						if copyW > 0 && copyH > 0 {
							srcStride := rawW * 4
							dstStride := s.Width * 4
							rowBytes := copyW * 4
							for y := 0; y < copyH; y++ {
								srcOff := (cropT+y)*srcStride + cropL*4
								dstOff := (dstY+y)*dstStride + dstX*4
								copy(workBuf[dstOff:dstOff+rowBytes], dibBytes[srcOff:srcOff+rowBytes])
							}
							captured = true
						}
					}
				}
			}
		}

		if captured {
			s.frameMu.Lock()
			s.latestBuf, workBuf = workBuf, s.latestBuf
			s.frameMu.Unlock()
			atomic.AddInt64(&s.capCount, 1)
			if !signaled {
				signaled = true
				close(firstReady)
			}
		}

		// Оставляем минимум 8 мс передышки, чтобы не душить DWM и аудиопотоки
		elapsed := time.Since(t0)
		sleep := frameDur - elapsed
		if sleep < 8*time.Millisecond {
			sleep = 8 * time.Millisecond
		}
		timer := time.NewTimer(sleep)
		select {
		case <-s.stopCh:
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func drawCursorOntoWindowDC(memDC uintptr, rawX, rawY, visX, visY, visW, visH int) {
	var ci wsCursorInfo
	ci.CbSize = uint32(unsafe.Sizeof(ci))
	ret, _, _ := wsGetCursorInfo.Call(uintptr(unsafe.Pointer(&ci)))
	if ret == 0 || ci.Flags&1 == 0 || ci.HCursor == 0 {
		return
	}

	cx := int(ci.PtScreenPos.X)
	cy := int(ci.PtScreenPos.Y)
	if cx < visX || cx >= visX+visW || cy < visY || cy >= visY+visH {
		return
	}

	hotX, hotY := 0, 0
	var ii wsIconInfo
	if ok, _, _ := wsGetIconInfo.Call(ci.HCursor, uintptr(unsafe.Pointer(&ii))); ok != 0 {
		hotX = int(ii.XHotspot)
		hotY = int(ii.YHotspot)
		if ii.HbmMask != 0 {
			wsDeleteObject.Call(ii.HbmMask)
		}
		if ii.HbmColor != 0 {
			wsDeleteObject.Call(ii.HbmColor)
		}
	}

	wsDrawIconEx.Call(
		memDC,
		uintptr(cx-rawX-hotX),
		uintptr(cy-rawY-hotY),
		ci.HCursor,
		0, 0, 0, 0,
		0x0003, // DI_NORMAL
	)
}

func writeAllTCP(conn net.Conn, data []byte) error {
	for len(data) > 0 {
		n, err := conn.Write(data)
		if err != nil {
			return err
		}
		data = data[n:]
	}
	return nil
}
