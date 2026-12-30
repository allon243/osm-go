package winapi

import (
	"fmt"
	"path/filepath"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

var procGlobalFree = syscall.NewLazyDLL("kernel32.dll").NewProc("GlobalFree")

const (
	cfHDrop      = 15
	gmemMoveable = 0x0002
	gmemZeroInit = 0x0040
)

// dropFiles соответствует WinAPI-структуре DROPFILES (ровно 20 байт).
type dropFiles struct {
	pFiles uint32
	ptX    int32
	ptY    int32
	fNC    uint32
	fWide  uint32
}

// CopyFileToClipboard кладёт файл в буфер обмена Windows как CF_HDROP (для Ctrl+V).
func CopyFileToClipboard(path string) error {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("абсолютный путь: %w", err)
	}

	u16 := utf16.Encode([]rune(absPath))
	u16 = append(u16, 0, 0)

	headerSize := int(unsafe.Sizeof(dropFiles{})) // 20 байт
	totalSize := headerSize + len(u16)*2

	hMem, _, err := procGlobalAlloc.Call(gmemMoveable|gmemZeroInit, uintptr(totalSize))
	if hMem == 0 {
		return fmt.Errorf("GlobalAlloc: %w", err)
	}

	ptr, _, err := procGlobalLock.Call(hMem)
	if ptr == 0 {
		procGlobalFree.Call(hMem)
		return fmt.Errorf("GlobalLock: %w", err)
	}

	hdr := (*dropFiles)(unsafe.Pointer(ptr))
	hdr.pFiles = uint32(headerSize)
	hdr.fWide = 1

	dst := unsafe.Slice((*uint16)(unsafe.Pointer(ptr+uintptr(headerSize))), len(u16))
	copy(dst, u16)
	procGlobalUnlock.Call(hMem)

	r, _, err := procOpenClipboard.Call(0)
	if r == 0 {
		procGlobalFree.Call(hMem)
		return fmt.Errorf("OpenClipboard: %w", err)
	}
	defer procCloseClipboard.Call()

	procEmptyClipboard.Call()

	r, _, err = procSetClipboardData.Call(cfHDrop, hMem)
	if r == 0 {
		procGlobalFree.Call(hMem)
		return fmt.Errorf("SetClipboardData: %w", err)
	}
	return nil
}
