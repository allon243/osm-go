package media

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"osm/storage"
	"osm/winapi"
)

// RecordRegion задаёт область экрана для записи.
// Если W <= 0 или H <= 0, записывается весь рабочий стол.
type RecordRegion struct {
	X int
	Y int
	W int
	H int
}

func (r RecordRegion) IsArea() bool {
	return r.W > 0 && r.H > 0
}

// RecordConfig хранит параметры записи во вкладке ЗАПИСЬ.
type RecordConfig struct {
	FPS          int          // 30, 60 или своё значение
	CRF          int          // 23 по умолчанию
	OutW         int          // 0 = пропорционально по OutH или оригинал
	OutH         int          // 0 = оригинал; >0 при OutW==0 = scale=-2:OutH
	Region       RecordRegion // Пусто = весь экран
	WindowTitle  string       // Если задано — захват конкретного окна
	WindowHWND   uintptr      // Дескриптор окна (для динамического захвата и рамки)
	RecordMic    bool         // Запись микрофона (dshow)
	RecordSys    bool         // Запись системного звука (WASAPI Loopback)
	DelayEnabled bool         // Задержка перед стартом записи
	DelaySec     int          // Количество секунд задержки (по умолчанию 3)
}

func DefaultRecordConfig() RecordConfig {
	return RecordConfig{
		FPS:          30,
		CRF:          23,
		DelayEnabled: true,
		DelaySec:     3,
	}
}

type gpuEncoderSpec struct {
	codec  string
	label  string
	pixFmt string
	argsFn func(crf int) []string
}

var (
	encProbeMu   sync.Mutex
	encProbeDone bool
	encDetected  gpuEncoderSpec
)

var gpuEncoderCandidates = []gpuEncoderSpec{
	{
		codec:  "h264_nvenc",
		label:  "GPU: NVENC",
		pixFmt: "nv12",
		argsFn: func(crf int) []string {
			return []string{"-c:v", "h264_nvenc", "-preset", "p3", "-tune", "ll", "-bf", "0", "-rc-lookahead", "0", "-rc", "vbr", "-cq", strconv.Itoa(crf), "-b:v", "0", "-pix_fmt", "nv12"}
		},
	},
	{
		codec:  "h264_qsv",
		label:  "GPU: Intel QSV",
		pixFmt: "nv12",
		argsFn: func(crf int) []string {
			return []string{"-c:v", "h264_qsv", "-preset", "veryfast", "-bf", "0", "-global_quality", strconv.Itoa(crf), "-look_ahead", "0", "-pix_fmt", "nv12"}
		},
	},
	{
		codec:  "h264_amf",
		label:  "GPU: AMD AMF",
		pixFmt: "nv12",
		argsFn: func(crf int) []string {
			q := strconv.Itoa(crf)
			return []string{"-c:v", "h264_amf", "-quality", "speed", "-rc", "cqp", "-qp_i", q, "-qp_p", q, "-pix_fmt", "nv12"}
		},
	},
}

var cpuFallbackEncoder = gpuEncoderSpec{
	codec:  "libx264",
	label:  "CPU: x264",
	pixFmt: "yuv420p",
	argsFn: func(crf int) []string {
		return []string{"-c:v", "libx264", "-preset", "ultrafast", "-crf", strconv.Itoa(crf), "-pix_fmt", "yuv420p"}
	},
}

func detectBestVideoEncoder(ffmpegPath string) gpuEncoderSpec {
	encProbeMu.Lock()
	defer encProbeMu.Unlock()
	if encProbeDone {
		return encDetected
	}

	for _, cand := range gpuEncoderCandidates {
		args := []string{
			"-y",
			"-hide_banner",
			"-loglevel", "error",
			"-f", "lavfi",
			"-i", "color=c=black:s=256x256:d=0.1",
			"-frames:v", "1",
			"-vf", "format=" + cand.pixFmt,
		}
		args = append(args, cand.argsFn(23)...)
		args = append(args, "-f", "null", "-")

		cmd := exec.Command(ffmpegPath, args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		if err := cmd.Run(); err == nil {
			encDetected = cand
			encProbeDone = true
			fmt.Println("OSM RECORDER: выбран аппаратный кодек ->", cand.label, "("+cand.codec+")")
			return encDetected
		}
	}

	encDetected = cpuFallbackEncoder
	encProbeDone = true
	fmt.Println("OSM RECORDER: аппаратные кодеки недоступны, откат -> CPU (libx264)")
	return encDetected
}

type ScreenRecorder struct {
	mu sync.Mutex

	Config     RecordConfig
	recording  bool
	cmd        *exec.Cmd
	stdin      io.WriteCloser
	loopback   *LoopbackStreamer
	winStream  *WindowFrameStreamer
	doneCh     chan error
	startedAt  time.Time
	outputPath string
	lastOutput string
}

func NewScreenRecorder() *ScreenRecorder {
	return &ScreenRecorder{
		Config: DefaultRecordConfig(),
	}
}

// ProbeEncoderAsync проверяет доступный GPU-кодек в фоне, чтобы не задерживать запуск ОСМ.
func (r *ScreenRecorder) ProbeEncoderAsync() {
	go func() {
		if ffmpegPath, err := findFFmpegPath(); err == nil {
			detectBestVideoEncoder(ffmpegPath)
		}
	}()
}

// EncoderLabel возвращает название выбранного видеокодека (GPU: NVENC / Intel QSV / CPU).
func (r *ScreenRecorder) EncoderLabel() string {
	encProbeMu.Lock()
	defer encProbeMu.Unlock()
	if !encProbeDone {
		return "GPU: проверка..."
	}
	return encDetected.label
}

// findFFmpegPath ищет портативный bin/ffmpeg.exe рядом с приложением или в рабочей папке.
func findFFmpegPath() (string, error) {
	var candidates []string

	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(exeDir, "bin", "ffmpeg.exe"),
			filepath.Join(exeDir, "ffmpeg.exe"),
		)
	}
	candidates = append(candidates,
		filepath.Join("bin", "ffmpeg.exe"),
		"ffmpeg.exe",
	)

	for _, p := range candidates {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p, nil
		}
	}
	if p, err := exec.LookPath("ffmpeg"); err == nil {
		return p, nil
	}
	return "", fmt.Errorf("ffmpeg.exe не найден в папке bin/")
}

// detectDefaultMicDevice находит первое аудиоустройство dshow и возвращает его Alternative name (ASCII).
func detectDefaultMicDevice(ffmpegPath string) string {
	cmd := exec.Command(ffmpegPath, "-list_devices", "true", "-f", "dshow", "-i", "dummy")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, _ := cmd.CombinedOutput()

	lines := strings.Split(string(out), "\n")
	var fallbackName string
	waitingAlt := false

	for _, line := range lines {
		if waitingAlt && strings.Contains(line, "Alternative name") {
			if q1 := strings.Index(line, "\""); q1 >= 0 {
				rest := line[q1+1:]
				if q2 := strings.Index(rest, "\""); q2 >= 0 {
					return rest[:q2]
				}
			}
			waitingAlt = false
		}
		if strings.Contains(line, "(audio)") {
			if q1 := strings.Index(line, "\""); q1 >= 0 {
				rest := line[q1+1:]
				if q2 := strings.Index(rest, "\""); q2 >= 0 {
					fallbackName = rest[:q2]
					waitingAlt = true
				}
			}
		}
	}
	return fallbackName
}

func (r *ScreenRecorder) IsRecording() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.recording
}

func (r *ScreenRecorder) Elapsed() time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.recording {
		return 0
	}
	return time.Since(r.startedAt)
}

func (r *ScreenRecorder) LastOutput() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.lastOutput
}

func (r *ScreenRecorder) Start() error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.recording {
		return fmt.Errorf("запись уже идёт")
	}

	ffmpegPath, err := findFFmpegPath()
	if err != nil {
		return err
	}

	outDir := storage.ResolveOSMDataPath("recordings")
	if err := os.MkdirAll(outDir, 0755); err != nil {
		return fmt.Errorf("не удалось создать папку записей: %w", err)
	}
	outPath := filepath.Join(outDir, fmt.Sprintf("rec_%s.mp4", time.Now().Format("20060102_150405")))

	fps := r.Config.FPS
	if fps <= 0 {
		fps = 30
	}
	crf := r.Config.CRF
	if crf <= 0 {
		crf = 23
	}

	enc := detectBestVideoEncoder(ffmpegPath)

	// Ищем микрофон заранее, до старта стримеров, чтобы не создавать задержку
	var micDev string
	if r.Config.RecordMic {
		micDev = detectDefaultMicDevice(ffmpegPath)
		if micDev == "" {
			return fmt.Errorf("микрофон не найден")
		}
	}

	// Динамический захват окна (PrintWindow PW_RENDERFULLCONTENT)
	// Ограничиваем поток BGRA по TCP до 30 FPS — выше 30 FPS PrintWindow перегружает DWM и звук.
	var winStream *WindowFrameStreamer
	if r.Config.WindowHWND != 0 {
		if live := winapi.GetWindowTitleByHWND(r.Config.WindowHWND); live != "" {
			r.Config.WindowTitle = live
		}
		streamFPS := fps
		if streamFPS > 30 {
			streamFPS = 30
		}
		winStream, err = StartWindowFrameStreamer(r.Config.WindowHWND, streamFPS)
		if err != nil {
			return err
		}
	}

	cleanupStreams := func(lb *LoopbackStreamer) {
		if winStream != nil {
			winStream.Stop()
		}
		if lb != nil {
			lb.Stop()
		}
	}

	// Запускаем WASAPI Loopback, если нужен системный звук
	var lb *LoopbackStreamer
	if r.Config.RecordSys {
		lb, err = StartLoopbackStreamer()
		if err != nil {
			cleanupStreams(nil)
			return fmt.Errorf("системный звук: %w", err)
		}
	}

	sw, sh := winapi.GetPrimaryScreenSize()
	args := []string{"-y"}
	srcH := sh
	useDDA := winStream == nil

	nextIdx := 0
	micIdx := -1
	sysIdx := -1

	// 1. Сначала открываем микрофон (dshow) с безопасным буфером 150 мс
	if micDev != "" {
		micIdx = nextIdx
		nextIdx++
		args = append(args,
			"-analyzeduration", "100000",
			"-f", "dshow",
			"-rtbufsize", "64M",
			"-audio_buffer_size", "150",
			"-i", "audio="+micDev,
		)
	}

	// 2. Системный звук (WASAPI Loopback TCP) с минимальным анализом
	if lb != nil {
		sysIdx = nextIdx
		nextIdx++
		args = append(args,
			"-probesize", "32768",
			"-analyzeduration", "0",
			"-f", lb.FFmpegFmt,
			"-ar", strconv.Itoa(lb.SampleRate),
			"-ac", strconv.Itoa(lb.Channels),
			"-i", lb.TCPAddr,
		)
	}

	// 3. Видео открываем последним — кодирование стартует сразу с первого кадра без чёрного экрана и лагов
	vidIdx := nextIdx
	if winStream != nil {
		srcH = winStream.Height
		args = append(args,
			"-analyzeduration", "0",
			"-f", "rawvideo",
			"-pix_fmt", "bgra",
			"-video_size", fmt.Sprintf("%dx%d", winStream.Width, winStream.Height),
			"-framerate", strconv.Itoa(winStream.FPS),
			"-i", winStream.TCPAddr,
		)
	} else {
		dda := fmt.Sprintf("ddagrab=framerate=%d:draw_mouse=1", fps)
		if r.Config.Region.IsArea() {
			ox := r.Config.Region.X
			oy := r.Config.Region.Y
			w := r.Config.Region.W
			h := r.Config.Region.H

			if ox < 0 {
				w += ox
				ox = 0
			}
			if oy < 0 {
				h += oy
				oy = 0
			}
			if sw > 0 && ox+w > sw {
				w = sw - ox
			}
			if sh > 0 && oy+h > sh {
				h = sh - oy
			}
			w = w &^ 1
			h = h &^ 1
			if w >= 16 && h >= 16 {
				dda += fmt.Sprintf(":offset_x=%d:offset_y=%d:video_size=%dx%d", ox, oy, w, h)
				srcH = h
			}
		}
		args = append(args,
			"-f", "lavfi",
			"-i", dda,
		)
	}

	// Видеофильтры
	var vfilters []string
	if useDDA {
		vfilters = append(vfilters, "hwdownload", "format=bgra")
	} else {
		vfilters = append(vfilters, "setpts=PTS-STARTPTS")
	}
	if r.Config.OutW > 0 && r.Config.OutH > 0 {
		ow := r.Config.OutW &^ 1
		oh := r.Config.OutH &^ 1
		if ow >= 16 && oh >= 16 {
			vfilters = append(vfilters, fmt.Sprintf("scale=%d:%d", ow, oh))
		}
	} else if r.Config.OutH > 0 {
		oh := r.Config.OutH &^ 1
		if oh >= 16 && (srcH <= 0 || oh < srcH) {
			vfilters = append(vfilters, fmt.Sprintf("scale=-2:%d", oh))
		}
	}
	vfilters = append(vfilters, "format="+enc.pixFmt)
	args = append(args, "-sws_flags", "fast_bilinear", "-vf", strings.Join(vfilters, ","))

	if winStream != nil && fps != winStream.FPS {
		// Если выбрано 60 FPS в режиме окна — дублируем кадры уже в лёгком nv12 перед NVENC
		args = append(args, "-fps_mode", "cfr", "-r", strconv.Itoa(fps))
	}

	// Маппинг видео и аудио по реальным индексам входов
	vidMap := fmt.Sprintf("%d:v", vidIdx)
	switch {
	case sysIdx >= 0 && micIdx >= 0:
		fc := fmt.Sprintf(
			"[%d:a]asetpts=PTS-STARTPTS,aresample=48000:async=1000:min_hard_comp=0.5:first_pts=0,volume=0.5[sys];[%d:a]asetpts=PTS-STARTPTS,aresample=48000:async=1000:min_hard_comp=0.5:first_pts=0,volume=1.15[mic];[sys][mic]amix=inputs=2:duration=shortest:dropout_transition=0:normalize=0,alimiter=limit=0.95:attack=5:release=50[aout]",
			sysIdx, micIdx,
		)
		args = append(args,
			"-filter_complex", fc,
			"-map", vidMap, "-map", "[aout]",
			"-c:a", "aac", "-b:a", "192k",
		)
	case sysIdx >= 0 || micIdx >= 0:
		aIdx := sysIdx
		if aIdx < 0 {
			aIdx = micIdx
		}
		args = append(args,
			"-map", vidMap, "-map", fmt.Sprintf("%d:a", aIdx),
			"-af", "asetpts=PTS-STARTPTS,aresample=48000:async=1000:min_hard_comp=0.5:first_pts=0",
			"-c:a", "aac", "-b:a", "192k",
		)
	default:
		args = append(args, "-map", vidMap)
	}

	args = append(args, enc.argsFn(crf)...)
	args = append(args, "-g", strconv.Itoa(fps), "-movflags", "+faststart", outPath)

	cmd := exec.Command(ffmpegPath, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}

	fmt.Println("FFMPEG:", ffmpegPath, strings.Join(args, " "))
	cmd.Stderr = os.Stderr

	stdin, err := cmd.StdinPipe()
	if err != nil {
		cleanupStreams(lb)
		return fmt.Errorf("stdin pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		cleanupStreams(lb)
		return fmt.Errorf("запуск ffmpeg: %w", err)
	}

	doneCh := make(chan error, 1)
	go func() {
		doneCh <- cmd.Wait()
	}()

	r.cmd = cmd
	r.stdin = stdin
	r.loopback = lb
	r.winStream = winStream
	r.doneCh = doneCh
	r.outputPath = outPath
	r.startedAt = time.Now()
	r.recording = true
	return nil
}

// Stop корректно завершает запись (останавливает стримы, отправляет 'q' в ffmpeg) и возвращает путь к MP4.
func (r *ScreenRecorder) Stop() (string, error) {
	r.mu.Lock()
	if !r.recording {
		r.mu.Unlock()
		return "", nil
	}
	cmd := r.cmd
	stdin := r.stdin
	lb := r.loopback
	ws := r.winStream
	doneCh := r.doneCh
	outPath := r.outputPath

	r.recording = false
	r.cmd = nil
	r.stdin = nil
	r.loopback = nil
	r.winStream = nil
	r.doneCh = nil
	r.mu.Unlock()

	if stdin != nil {
		_, _ = io.WriteString(stdin, "q\n")
		_ = stdin.Close()
	}

	// Сначала даём FFmpeg самому синхронно закрыть видео и звук по 'q'
	exited := false
	select {
	case <-doneCh:
		exited = true
	case <-time.After(1500 * time.Millisecond):
	}

	if ws != nil {
		ws.Stop()
	}
	if lb != nil {
		lb.Stop()
	}

	if !exited {
		select {
		case <-doneCh:
		case <-time.After(3500 * time.Millisecond):
			if cmd != nil && cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			<-doneCh
		}
	}

	if outPath != "" {
		if ff, err := findFFmpegPath(); err == nil {
			trimLeadingVideoGap(ff, outPath)
		}
	}

	r.mu.Lock()
	r.lastOutput = outPath
	r.mu.Unlock()

	return outPath, nil
}

// probeFirstVideoPTS возвращает время (в секундах) первого видеокадра.
func probeFirstVideoPTS(ffmpegPath, mp4Path string) float64 {
	cmd := exec.Command(
		ffmpegPath,
		"-hide_banner",
		"-i", mp4Path,
		"-map", "0:v:0",
		"-frames:v", "1",
		"-vf", "showinfo",
		"-f", "null", "-",
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, _ := cmd.CombinedOutput()

	for _, line := range strings.Split(string(out), "\n") {
		idx := strings.Index(line, "pts_time:")
		if idx < 0 {
			continue
		}
		rest := strings.TrimSpace(line[idx+len("pts_time:"):])
		fields := strings.Fields(rest)
		if len(fields) == 0 {
			continue
		}
		if v, err := strconv.ParseFloat(fields[0], 64); err == nil && v >= 0 {
			return v
		}
	}
	return 0
}

// trimLeadingVideoGap без перекодирования срезает пустое начало, если звук стартовал раньше первого кадра.
func trimLeadingVideoGap(ffmpegPath, mp4Path string) {
	firstPTS := probeFirstVideoPTS(ffmpegPath, mp4Path)
	if firstPTS <= 0.06 {
		return
	}

	cutAt := firstPTS - 0.005
	if cutAt <= 0 {
		return
	}

	tmpPath := mp4Path + ".trim.mp4"
	cmd := exec.Command(
		ffmpegPath,
		"-y",
		"-hide_banner",
		"-loglevel", "error",
		"-ss", fmt.Sprintf("%.3f", cutAt),
		"-i", mp4Path,
		"-map", "0:v:0",
		"-map", "0:a?",
		"-c", "copy",
		"-avoid_negative_ts", "make_zero",
		"-movflags", "+faststart",
		tmpPath,
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Run(); err != nil {
		_ = os.Remove(tmpPath)
		return
	}

	if info, err := os.Stat(tmpPath); err == nil && info.Size() > 0 {
		if err := os.Rename(tmpPath, mp4Path); err != nil {
			_ = os.Remove(tmpPath)
		} else {
			fmt.Printf("OSM RECORDER: срезано пустое начало (%.2fs)\n", firstPTS)
		}
	} else {
		_ = os.Remove(tmpPath)
	}
}
