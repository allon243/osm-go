package media

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"osm/storage"
)

var procShellExecuteW = syscall.NewLazyDLL("shell32.dll").NewProc("ShellExecuteW")

// OpenFileWithSystem открывает файл стандартным приложением Windows без окна консоли.
func OpenFileWithSystem(path string) error {
	if path == "" {
		return fmt.Errorf("пустой путь")
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		absPath = path
	}
	verbPtr, _ := syscall.UTF16PtrFromString("open")
	pathPtr, _ := syscall.UTF16PtrFromString(absPath)

	r, _, _ := procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(verbPtr)),
		uintptr(unsafe.Pointer(pathPtr)),
		0,
		0,
		1, // SW_SHOWNORMAL
	)
	if r <= 32 {
		return fmt.Errorf("ShellExecuteW вернул код %d", r)
	}
	return nil
}

// IsVideoFile проверяет, является ли файл видео.
func IsVideoFile(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp4", ".mkv", ".avi", ".mov", ".webm", ".wmv":
		return true
	}
	return false
}

// ExtractVideoThumbnail сохраняет 1 кадр видео в PNG-кэш и возвращает путь и размеры.
func ExtractVideoThumbnail(videoPath string) (string, int, int, error) {
	if videoPath == "" {
		return "", 0, 0, fmt.Errorf("пустой путь")
	}
	thumbsDir := storage.ResolveOSMDataPath("video_thumbs")
	if err := os.MkdirAll(thumbsDir, 0755); err != nil {
		return "", 0, 0, err
	}

	sum := sha1.Sum([]byte(strings.ToLower(videoPath)))
	thumbPath := filepath.Join(thumbsDir, "thumb_"+hex.EncodeToString(sum[:8])+".png")

	// Если превью уже есть в кэше — сразу возвращаем
	if w, h := ProbeImageSize(thumbPath); w > 0 && h > 0 {
		return thumbPath, w, h, nil
	}

	ffmpegPath, err := findFFmpegPath()
	if err != nil {
		return "", 0, 0, err
	}

	// Пробуем взять кадр на 0.5 сек (чтобы не попасть на чёрный первый кадр), при неудаче — с 0.0 сек
	tryExtract := func(seek string) bool {
		cmd := exec.Command(
			ffmpegPath,
			"-hide_banner", "-loglevel", "error",
			"-ss", seek,
			"-i", videoPath,
			"-vframes", "1",
			"-y", thumbPath,
		)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		return cmd.Run() == nil
	}

	if !tryExtract("00:00:00.5") {
		if !tryExtract("00:00:00.0") {
			return "", 0, 0, fmt.Errorf("не удалось извлечь кадр из видео")
		}
	}

	w, h := ProbeImageSize(thumbPath)
	if w <= 0 || h <= 0 {
		return "", 0, 0, fmt.Errorf("превью-кадр повреждён")
	}
	return thumbPath, w, h, nil
}
