package ui

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"
)

const (
	boardFileKindNote  = iota // Обычный стикер (без FilePath)
	boardFileKindImage        // Изображение (.png, .jpg, .jpeg, .gif)
	boardFileKindVideo        // Видео (IsVideoFile)
	boardFileKindAudio        // Аудио (.mp3, .wav, .ogg, .flac, .m4a...)
	boardFileKindText         // Текст и код (.txt, .md, .go, .py, .json...)
	boardFileKindOther        // Остальные файлы (.pdf, .zip, .exe...)
)

const boardMaxPreviewBytes = 64 * 1024 // Лимит чтения для превью на карточке (64 КБ)

type boardFileMeta struct {
	ready bool
	ext   string
	size  int64
	kind  int
	ok    bool
}

type boardTextPreview struct {
	ready     bool
	content   string
	lines     []string
	truncated bool
	size      int64
	errMsg    string
}

func boardFileExtUpper(path string) string {
	ext := strings.ToUpper(strings.TrimPrefix(filepath.Ext(path), "."))
	if ext == "" {
		return "FILE"
	}
	return ext
}

func detectBoardFileKind(path string) int {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	// Форматы, которые напрямую декодирует loadTextureUnicode в board.go
	case ".png", ".jpg", ".jpeg", ".gif":
		return boardFileKindImage
	case ".mp3", ".wav", ".ogg", ".flac", ".m4a", ".aac", ".opus", ".wma":
		return boardFileKindAudio
	case ".txt", ".md", ".go", ".py", ".js", ".ts", ".jsx", ".tsx", ".rs",
		".c", ".cpp", ".cc", ".h", ".hpp", ".cs", ".java", ".kt", ".lua",
		".json", ".yaml", ".yml", ".toml", ".ini", ".cfg", ".conf", ".env",
		".csv", ".tsv", ".xml", ".html", ".htm", ".css", ".scss", ".sql",
		".log", ".sh", ".bat", ".ps1", ".mod", ".sum", ".gitignore":
		return boardFileKindText
	}
	if IsVideoFile(path) {
		return boardFileKindVideo
	}
	return boardFileKindOther
}

func boardCardKind(c BoardCard) int {
	if c.FilePath == "" {
		if c.ImagePath != "" {
			return boardFileKindImage
		}
		return boardFileKindNote
	}
	return detectBoardFileKind(c.FilePath)
}

func boardFileKindLabel(kind int) string {
	switch kind {
	case boardFileKindImage:
		return "ФОТО"
	case boardFileKindVideo:
		return "ВИДЕО"
	case boardFileKindAudio:
		return "АУДИО"
	case boardFileKindText:
		return "ТЕКСТ"
	default:
		return "ФАЙЛ"
	}
}

func loadBoardFileMeta(path string) boardFileMeta {
	meta := boardFileMeta{
		ready: true,
		ext:   boardFileExtUpper(path),
		kind:  detectBoardFileKind(path),
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return meta
	}
	meta.size = info.Size()
	meta.ok = true
	return meta
}

func readBoardTextPreview(path string) boardTextPreview {
	out := boardTextPreview{ready: true}

	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		out.errMsg = "Файл недоступен"
		return out
	}
	out.size = info.Size()

	f, err := os.Open(path)
	if err != nil {
		out.errMsg = "Не удалось открыть"
		return out
	}
	defer f.Close()

	raw, err := io.ReadAll(io.LimitReader(f, boardMaxPreviewBytes+1))
	if err != nil {
		out.errMsg = "Ошибка чтения"
		return out
	}

	if len(raw) > boardMaxPreviewBytes {
		out.truncated = true
		raw = raw[:boardMaxPreviewBytes]
		// Если срез разрезал многобайтовый символ UTF-8, убираем до 3 хвостовых байтов
		for trim := 0; trim < utf8.UTFMax-1 && len(raw) > 0; trim++ {
			if utf8.Valid(raw) {
				break
			}
			raw = raw[:len(raw)-1]
		}
	}

	if bytes.IndexByte(raw, 0) >= 0 {
		out.errMsg = "Бинарный файл"
		return out
	}
	if !utf8.Valid(raw) {
		out.errMsg = "Неподдерживаемая кодировка"
		return out
	}

	s := strings.ReplaceAll(string(raw), "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.ReplaceAll(s, "\t", "  ")
	out.content = s
	out.lines = strings.Split(s, "\n")
	return out
}

// --- Быстрый кеш длительности аудио (OGG/WAV мгновенно + фоновый ffmpeg) ---

var (
	audioDurMu      sync.Mutex
	audioDurCache   = make(map[string]int)
	audioDurProbing = make(map[string]bool)
	reFFmpegDur     = regexp.MustCompile(`Duration:\s*(\d+):(\d+):(\d+(?:\.\d+)?)`)
)

func cachedAudioDurationSec(path string) int {
	if strings.TrimSpace(path) == "" {
		return 0
	}

	audioDurMu.Lock()
	if sec, ok := audioDurCache[path]; ok {
		audioDurMu.Unlock()
		return sec
	}
	if audioDurProbing[path] {
		audioDurMu.Unlock()
		return 0
	}
	audioDurMu.Unlock()

	if sec := probeAudioDurationFast(path); sec > 0 {
		audioDurMu.Lock()
		audioDurCache[path] = sec
		audioDurMu.Unlock()
		return sec
	}

	audioDurMu.Lock()
	if audioDurProbing[path] {
		audioDurMu.Unlock()
		return 0
	}
	audioDurProbing[path] = true
	audioDurMu.Unlock()

	go func(p string) {
		sec := probeAudioDurationFFmpeg(p)
		audioDurMu.Lock()
		audioDurCache[p] = sec
		delete(audioDurProbing, p)
		audioDurMu.Unlock()
	}(path)

	return 0
}

func probeAudioDurationFast(path string) int {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".ogg", ".opus":
		return probeOggDurationSec(path)
	case ".wav":
		return probeWavDurationSec(path)
	}
	return 0
}

func probeOggDurationSec(path string) int {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil || info.Size() < 27 {
		return 0
	}

	head := make([]byte, 4096)
	nHead, _ := f.Read(head)
	head = head[:nHead]

	var sampleRate, preSkip uint64
	if idx := bytes.Index(head, []byte("OpusHead")); idx >= 0 && idx+12 <= len(head) {
		sampleRate = 48000 // По стандарту Ogg Opus гранула всегда в 48 кГц
		preSkip = uint64(binary.LittleEndian.Uint16(head[idx+10 : idx+12]))
	} else if idx := bytes.Index(head, []byte("\x01vorbis")); idx >= 0 && idx+16 <= len(head) {
		sampleRate = uint64(binary.LittleEndian.Uint32(head[idx+12 : idx+16]))
	}
	if sampleRate == 0 {
		return 0
	}

	tailLen := info.Size()
	if tailLen > 65536 {
		tailLen = 65536
	}
	if _, err := f.Seek(info.Size()-tailLen, io.SeekStart); err != nil {
		return 0
	}
	tail, err := io.ReadAll(io.LimitReader(f, tailLen))
	if err != nil || len(tail) < 27 {
		return 0
	}

	for i := len(tail) - 27; i >= 0; i-- {
		if tail[i] == 'O' && tail[i+1] == 'g' && tail[i+2] == 'g' && tail[i+3] == 'S' && tail[i+4] == 0 {
			granule := binary.LittleEndian.Uint64(tail[i+6 : i+14])
			if granule != 0xFFFFFFFFFFFFFFFF && granule > preSkip {
				dur := float64(granule-preSkip) / float64(sampleRate)
				sec := int(math.Round(dur))
				if dur > 0 && sec == 0 {
					sec = 1
				}
				return sec
			}
		}
	}
	return 0
}

func probeWavDurationSec(path string) int {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()

	var hdr [12]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		return 0
	}
	if string(hdr[0:4]) != "RIFF" || string(hdr[8:12]) != "WAVE" {
		return 0
	}

	var byteRate, dataSize uint32
	var chunkHdr [8]byte
	for {
		if _, err := io.ReadFull(f, chunkHdr[:]); err != nil {
			break
		}
		id := string(chunkHdr[0:4])
		sz := binary.LittleEndian.Uint32(chunkHdr[4:8])
		pad := int64(sz & 1)

		switch id {
		case "fmt ":
			if sz >= 16 {
				var fmtBuf [16]byte
				if _, err := io.ReadFull(f, fmtBuf[:]); err != nil {
					return 0
				}
				byteRate = binary.LittleEndian.Uint32(fmtBuf[8:12])
				if _, err := f.Seek(int64(sz)-16+pad, io.SeekCurrent); err != nil {
					return 0
				}
			} else if _, err := f.Seek(int64(sz)+pad, io.SeekCurrent); err != nil {
				return 0
			}
		case "data":
			dataSize = sz
			if byteRate > 0 {
				dur := float64(dataSize) / float64(byteRate)
				sec := int(math.Round(dur))
				if dur > 0 && sec == 0 {
					sec = 1
				}
				return sec
			}
			if _, err := f.Seek(int64(sz)+pad, io.SeekCurrent); err != nil {
				return 0
			}
		default:
			if _, err := f.Seek(int64(sz)+pad, io.SeekCurrent); err != nil {
				return 0
			}
		}
	}

	if byteRate > 0 && dataSize > 0 {
		dur := float64(dataSize) / float64(byteRate)
		sec := int(math.Round(dur))
		if dur > 0 && sec == 0 {
			sec = 1
		}
		return sec
	}
	return 0
}

func findBoardFFmpeg() string {
	candidates := []string{filepath.Join("bin", "ffmpeg.exe"), "ffmpeg.exe"}
	if exePath, err := os.Executable(); err == nil {
		dir := filepath.Dir(exePath)
		candidates = append([]string{
			filepath.Join(dir, "bin", "ffmpeg.exe"),
			filepath.Join(dir, "ffmpeg.exe"),
		}, candidates...)
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	if p, err := exec.LookPath("ffmpeg"); err == nil {
		return p
	}
	return ""
}

func probeAudioDurationFFmpeg(path string) int {
	ff := findBoardFFmpeg()
	if ff == "" {
		return 0
	}
	cmd := exec.Command(ff, "-hide_banner", "-i", path)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, _ := cmd.CombinedOutput()
	m := reFFmpegDur.FindSubmatch(out)
	if len(m) < 4 {
		return 0
	}
	hh, _ := strconv.Atoi(string(m[1]))
	mm, _ := strconv.Atoi(string(m[2]))
	ss, _ := strconv.ParseFloat(string(m[3]), 64)
	dur := float64(hh*3600+mm*60) + ss
	sec := int(math.Round(dur))
	if dur > 0 && sec == 0 {
		sec = 1
	}
	return sec
}

// --- Системный диалог выбора файлов Windows (поддерживает множественный выбор) ---

type boardOpenFileNameW struct {
	lStructSize       uint32
	hwndOwner         uintptr
	hInstance         uintptr
	lpstrFilter       *uint16
	lpstrCustomFilter *uint16
	nMaxCustFilter    uint32
	nFilterIndex      uint32
	lpstrFile         *uint16
	nMaxFile          uint32
	lpstrFileTitle    *uint16
	nMaxFileTitle     uint32
	lpstrInitialDir   *uint16
	lpstrTitle        *uint16
	Flags             uint32
	nFileOffset       uint16
	nFileExtension    uint16
	lpstrDefExt       *uint16
	lCustData         uintptr
	lpfnHook          uintptr
	lpTemplateName    *uint16
	pvReserved        uintptr
	dwReserved        uint32
	FlagsEx           uint32
}

var (
	boardComdlg32         = syscall.NewLazyDLL("comdlg32.dll")
	boardGetOpenFileNameW = boardComdlg32.NewProc("GetOpenFileNameW")
)

func openBoardFilesDialogWin() []string {
	const (
		ofnAllowMultiSelect = 0x00000200
		ofnPathMustExist    = 0x00000800
		ofnFileMustExist    = 0x00001000
		ofnNoChangeDir      = 0x00000008
		ofnExplorer         = 0x00080000
	)

	filter := utf16.Encode([]rune("Все файлы (*.*)\x00*.*\x00\x00"))
	title := utf16.Encode([]rune("Добавить файлы на доску ОСМ\x00"))
	buf := make([]uint16, 32768)

	var ofn boardOpenFileNameW
	ofn.lStructSize = uint32(unsafe.Sizeof(ofn))
	ofn.lpstrFilter = &filter[0]
	ofn.nFilterIndex = 1
	ofn.lpstrFile = &buf[0]
	ofn.nMaxFile = uint32(len(buf))
	ofn.lpstrTitle = &title[0]
	ofn.Flags = ofnExplorer | ofnAllowMultiSelect | ofnPathMustExist | ofnFileMustExist | ofnNoChangeDir

	ret, _, _ := boardGetOpenFileNameW.Call(uintptr(unsafe.Pointer(&ofn)))
	if ret == 0 {
		return nil
	}

	var parts []string
	start := 0
	for i := 0; i < len(buf); i++ {
		if buf[i] == 0 {
			if i == start {
				break
			}
			parts = append(parts, syscall.UTF16ToString(buf[start:i]))
			start = i + 1
		}
	}

	if len(parts) == 0 {
		return nil
	}
	if len(parts) == 1 {
		return []string{parts[0]}
	}

	dir := parts[0]
	out := make([]string, 0, len(parts)-1)
	for _, name := range parts[1:] {
		if name != "" {
			out = append(out, filepath.Join(dir, name))
		}
	}
	return out
}
