package ui

import (
	"os"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

type WindowInfo struct {
	HWND  uintptr
	Title string
	X     int
	Y     int
	W     int
	H     int
}

type wpRect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

var (
	wpUser32 = syscall.NewLazyDLL("user32.dll")
	wpDwmapi = syscall.NewLazyDLL("dwmapi.dll")

	wpEnumWindows              = wpUser32.NewProc("EnumWindows")
	wpIsWindow                 = wpUser32.NewProc("IsWindow")
	wpIsWindowVisible          = wpUser32.NewProc("IsWindowVisible")
	wpIsIconic                 = wpUser32.NewProc("IsIconic")
	wpGetWindowTextLengthW     = wpUser32.NewProc("GetWindowTextLengthW")
	wpGetWindowTextW           = wpUser32.NewProc("GetWindowTextW")
	wpGetClassNameW            = wpUser32.NewProc("GetClassNameW")
	wpGetWindowRect            = wpUser32.NewProc("GetWindowRect")
	wpGetWindowLongW           = wpUser32.NewProc("GetWindowLongW")
	wpGetWindow                = wpUser32.NewProc("GetWindow")
	wpGetWindowThreadProcessId = wpUser32.NewProc("GetWindowThreadProcessId")
	wpDwmGetWindowAttribute    = wpDwmapi.NewProc("DwmGetWindowAttribute")

	wpShowWindow               = wpUser32.NewProc("ShowWindow")
	wpSetForegroundWindow      = wpUser32.NewProc("SetForegroundWindow")

)

var (
	wpEnumMu   sync.Mutex
	wpEnumSelf uint32
	wpEnumOut  []WindowInfo
	wpEnumCB   = syscall.NewCallback(wpEnumWindowsProc)
)

func wpIsCloaked(hwnd uintptr) bool {
	var cloaked uint32
	hr, _, _ := wpDwmGetWindowAttribute.Call(
		hwnd,
		14, // DWMWA_CLOAKED
		uintptr(unsafe.Pointer(&cloaked)),
		unsafe.Sizeof(cloaked),
	)
	return hr == 0 && cloaked != 0
}

func wpFetchRect(hwnd uintptr) (x, y, w, h int, ok bool) {
	var rc wpRect
	hr, _, _ := wpDwmGetWindowAttribute.Call(
		hwnd,
		9, // DWMWA_EXTENDED_FRAME_BOUNDS — точные видимые границы без теней DWM
		uintptr(unsafe.Pointer(&rc)),
		unsafe.Sizeof(rc),
	)
	if hr != 0 {
		ret, _, _ := wpGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
		if ret == 0 {
			return 0, 0, 0, 0, false
		}
	}
	w = int(rc.Right - rc.Left)
	h = int(rc.Bottom - rc.Top)
	if w < 16 || h < 16 {
		return 0, 0, 0, 0, false
	}
	return int(rc.Left), int(rc.Top), w, h, true
}

func GetWindowTitleByHWND(hwnd uintptr) string {
	if hwnd == 0 {
		return ""
	}
	n, _, _ := wpGetWindowTextLengthW.Call(hwnd)
	if n == 0 {
		return ""
	}
	buf := make([]uint16, n+1)
	wpGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), n+1)
	return strings.TrimSpace(syscall.UTF16ToString(buf))
}

func IsWindowAlive(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	ret, _, _ := wpIsWindow.Call(hwnd)
	return ret != 0
}

func IsWindowMinimized(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	ret, _, _ := wpIsIconic.Call(hwnd)
	return ret != 0
}

func GetWindowRectByHWND(hwnd uintptr) (x, y, w, h int, ok bool) {
	if hwnd == 0 || !IsWindowAlive(hwnd) {
		return 0, 0, 0, 0, false
	}
	vis, _, _ := wpIsWindowVisible.Call(hwnd)
	if vis == 0 || IsWindowMinimized(hwnd) || wpIsCloaked(hwnd) {
		return 0, 0, 0, 0, false
	}
	return wpFetchRect(hwnd)
}

func wpEnumWindowsProc(hwnd uintptr, _ uintptr) uintptr {
	vis, _, _ := wpIsWindowVisible.Call(hwnd)
	if vis == 0 {
		return 1
	}
	if iconic, _, _ := wpIsIconic.Call(hwnd); iconic != 0 {
		return 1
	}

	var pid uint32
	wpGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid == wpEnumSelf {
		return 1
	}

	if wpIsCloaked(hwnd) {
		return 1
	}

	gwlExStyle := -20
	exStyle, _, _ := wpGetWindowLongW.Call(hwnd, uintptr(gwlExStyle))
	const (
		wsExToolWindow = 0x00000080
		wsExAppWindow  = 0x00040000
	)
	if exStyle&wsExToolWindow != 0 && exStyle&wsExAppWindow == 0 {
		return 1
	}
	owner, _, _ := wpGetWindow.Call(hwnd, 4) // GW_OWNER
	if owner != 0 && exStyle&wsExAppWindow == 0 {
		return 1
	}

	title := GetWindowTitleByHWND(hwnd)
	if title == "" || title == "Program Manager" {
		return 1
	}

	clsBuf := make([]uint16, 128)
	wpGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&clsBuf[0])), uintptr(len(clsBuf)))
	cls := syscall.UTF16ToString(clsBuf)
	switch cls {
	case "Progman", "WorkerW", "Shell_TrayWnd", "Shell_SecondaryTrayWnd", "Windows.UI.Core.CoreWindow":
		return 1
	}

	x, y, w, h, ok := wpFetchRect(hwnd)
	if !ok || w < 60 || h < 40 {
		return 1
	}

	wpEnumOut = append(wpEnumOut, WindowInfo{
		HWND:  hwnd,
		Title: title,
		X:     x,
		Y:     y,
		W:     w,
		H:     h,
	})
	return 1
}

// ListOpenWindows возвращает видимые окна рабочего стола в Z-порядке (от верхнего к нижнему),
// исключая само приложение ОСМ, свёрнутые и скрытые системные окна.
func ListOpenWindows() []WindowInfo {
	wpEnumMu.Lock()
	defer wpEnumMu.Unlock()

	wpEnumSelf = uint32(os.Getpid())
	wpEnumOut = wpEnumOut[:0]
	wpEnumWindows.Call(wpEnumCB, 0)

	res := make([]WindowInfo, len(wpEnumOut))
	copy(res, wpEnumOut)
	return res
}

func BringWindowToFront(hwnd uintptr) {
	if hwnd == 0 || !IsWindowAlive(hwnd) {
		return
	}
	if IsWindowMinimized(hwnd) {
		wpShowWindow.Call(hwnd, 9) // SW_RESTORE
	}
	wpSetForegroundWindow.Call(hwnd)
}
