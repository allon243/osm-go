package ui

import (
	"fmt"
	"image"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

var (
	user32                         = syscall.NewLazyDLL("user32.dll")
	procGetCursorPos               = user32.NewProc("GetCursorPos")
	procGetSystemMetrics           = user32.NewProc("GetSystemMetrics")
	procGetWindowLongW             = user32.NewProc("GetWindowLongW")
	procSetWindowLongW             = user32.NewProc("SetWindowLongW")
	procSetWindowPos               = user32.NewProc("SetWindowPos")
	procGetForegroundWindow        = user32.NewProc("GetForegroundWindow")
	procGetLastInputInfo           = user32.NewProc("GetLastInputInfo")
	procSetLayeredWindowAttributes = user32.NewProc("SetLayeredWindowAttributes")
	procGetDC                      = user32.NewProc("GetDC")
	procReleaseDC                  = user32.NewProc("ReleaseDC")
	procGetClipboardSequenceNumber = user32.NewProc("GetClipboardSequenceNumber")
	procOpenClipboard              = user32.NewProc("OpenClipboard")
	procCloseClipboard             = user32.NewProc("CloseClipboard")
	procEmptyClipboard             = user32.NewProc("EmptyClipboard")
	procGetClipboardData           = user32.NewProc("GetClipboardData")
	procSetClipboardData           = user32.NewProc("SetClipboardData")
	procIsClipboardFormatAvailable = user32.NewProc("IsClipboardFormatAvailable")

	dwmapi                        = syscall.NewLazyDLL("dwmapi.dll")
	procDwmEnableBlurBehindWindow = dwmapi.NewProc("DwmEnableBlurBehindWindow")

	gdi32                      = syscall.NewLazyDLL("gdi32.dll")
	procCreateRectRgn          = gdi32.NewProc("CreateRectRgn")
	procDeleteObject           = gdi32.NewProc("DeleteObject")
	procCreateCompatibleDC     = gdi32.NewProc("CreateCompatibleDC")
	procDeleteDC               = gdi32.NewProc("DeleteDC")
	procCreateCompatibleBitmap = gdi32.NewProc("CreateCompatibleBitmap")
	procSelectObject           = gdi32.NewProc("SelectObject")
	procBitBlt                 = gdi32.NewProc("BitBlt")
	procGetDIBits              = gdi32.NewProc("GetDIBits")
	procGetObjectW             = gdi32.NewProc("GetObjectW")

	shell32            = syscall.NewLazyDLL("shell32.dll")
	procDragQueryFileW = shell32.NewProc("DragQueryFileW")
	procSHQueryUserNotificationState = shell32.NewProc("SHQueryUserNotificationState")

	comdlg32             = syscall.NewLazyDLL("comdlg32.dll")
	procGetOpenFileNameW = comdlg32.NewProc("GetOpenFileNameW")

	versionDLL                 = syscall.NewLazyDLL("version.dll")
	procGetFileVersionInfoSize = versionDLL.NewProc("GetFileVersionInfoSizeW")
	procGetFileVersionInfo     = versionDLL.NewProc("GetFileVersionInfoW")
	procVerQueryValue          = versionDLL.NewProc("VerQueryValueW")

	kernel32                    = syscall.NewLazyDLL("kernel32.dll")
	procOpenProcess             = kernel32.NewProc("OpenProcess")
	procCloseHandle             = kernel32.NewProc("CloseHandle")
	procGetProcessTimes         = kernel32.NewProc("GetProcessTimes")
	procK32GetProcessMemoryInfo = kernel32.NewProc("K32GetProcessMemoryInfo")
	procGlobalAlloc             = kernel32.NewProc("GlobalAlloc")
	procGlobalLock              = kernel32.NewProc("GlobalLock")
	procGlobalUnlock            = kernel32.NewProc("GlobalUnlock")
	procGlobalSize              = kernel32.NewProc("GlobalSize")

	procMonitorFromWindow          = user32.NewProc("MonitorFromWindow")
	procGetMonitorInfoW            = user32.NewProc("GetMonitorInfoW")
	procGetWindowRectWin           = user32.NewProc("GetWindowRect")
	procGetClassNameWin            = user32.NewProc("GetClassNameW")
	procIsIconicWin                = user32.NewProc("IsIconic")
)

type ScreenPoint struct {
	X int32
	Y int32
}

type dwmBlurBehind struct {
	Flags                 uint32
	Enable                int32
	RgnBlur               uintptr
	TransitionOnMaximized int32
}

type winFileTime struct {
	LowDateTime  uint32
	HighDateTime uint32
}

func (ft winFileTime) ticks100ns() uint64 {
	return (uint64(ft.HighDateTime) << 32) | uint64(ft.LowDateTime)
}

type processMemoryCountersEx struct {
	CB                         uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
	PrivateUsage               uintptr
}

type processMemoryCountersEx2 struct {
	CB                         uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
	PrivateUsage               uintptr
	PrivateWorkingSetSize      uintptr
	SharedCommitUsage          uint64
}

type bitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

type bitmapInfo struct {
	Header bitmapInfoHeader
	Colors [3]uint32
}

type winBitmap struct {
	Type       int32
	Width      int32
	Height     int32
	WidthBytes int32
	Planes     uint16
	BitsPixel  uint16
	Bits       uintptr
}

type openFileNameW struct {
	LStructSize       uint32
	HwndOwner         uintptr
	HInstance         uintptr
	LpstrFilter       *uint16
	LpstrCustomFilter *uint16
	NMaxCustFilter    uint32
	NFilterIndex      uint32
	LpstrFile         *uint16
	NMaxFile          uint32
	LpstrFileTitle    *uint16
	NMaxFileTitle     uint32
	LpstrInitialDir   *uint16
	LpstrTitle        *uint16
	Flags             uint32
	NFileOffset       uint16
	NFileExtension    uint16
	LpstrDefExt       *uint16
	LCustData         uintptr
	LpfnHook          uintptr
	LpTemplateName    *uint16
	PvReserved        unsafe.Pointer
	DwReserved        uint32
	FlagsEx           uint32
}

func GetGlobalCursorPos() ScreenPoint {
	var pt ScreenPoint
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	return pt
}

func GetPrimaryScreenSize() (int, int) {
	const (
		smCXScreen = 0
		smCYScreen = 1
	)
	w, _, _ := procGetSystemMetrics.Call(smCXScreen)
	h, _, _ := procGetSystemMetrics.Call(smCYScreen)
	if w == 0 || h == 0 {
		return 1920, 1080
	}
	return int(w), int(h)
}

func EnableWindowTransparency(hwnd unsafe.Pointer) {
	if hwnd == nil {
		return
	}
	const (
		dwmBBEnable     = 0x00000001
		dwmBBBlurRegion = 0x00000002
	)
	rgn, _, _ := procCreateRectRgn.Call(0, 0, ^uintptr(0), ^uintptr(0))
	defer procDeleteObject.Call(rgn)

	bb := dwmBlurBehind{
		Flags:   dwmBBEnable | dwmBBBlurRegion,
		Enable:  1,
		RgnBlur: rgn,
	}
	procDwmEnableBlurBehindWindow.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&bb)))
}

func SetWindowClickThrough(hwnd unsafe.Pointer, enabled bool) {
	if hwnd == nil {
		return
	}
	const (
		wsExTransparent = 0x00000020
		wsExLayered     = 0x00080000
	)
	gwlExStyle := ^uintptr(19) // -20 (GWL_EXSTYLE)

	exStyle, _, _ := procGetWindowLongW.Call(uintptr(hwnd), gwlExStyle)
	if enabled {
		exStyle |= wsExTransparent | wsExLayered
		procSetWindowLongW.Call(uintptr(hwnd), gwlExStyle, exStyle)
		procSetLayeredWindowAttributes.Call(uintptr(hwnd), 0, 0, 0)
	} else {
		exStyle &^= wsExTransparent | wsExLayered
		procSetWindowLongW.Call(uintptr(hwnd), gwlExStyle, exStyle)
	}
}

// SetWindowTopmost включает или выключает режим «поверх всех окон» без перехвата фокуса.
func SetWindowTopmost(hwnd unsafe.Pointer, topmost bool) {
	if hwnd == nil {
		return
	}
	const (
		swpNoSize     = 0x0001
		swpNoMove     = 0x0002
		swpNoActivate = 0x0010
	)
	insertAfter := ^uintptr(1) // HWND_NOTOPMOST (-2)
	if topmost {
		insertAfter = ^uintptr(0) // HWND_TOPMOST (-1)
	}
	procSetWindowPos.Call(
		uintptr(hwnd),
		insertAfter,
		0, 0, 0, 0,
		swpNoMove|swpNoSize|swpNoActivate,
	)
}


// OpenFileDialogWin открывает стандартный диалог Windows с выбором одного или нескольких файлов
func OpenFileDialogWin() []string {
	const (
		ofnAllowMultiSelect = 0x00000200
		ofnExplorer         = 0x00080000
		ofnFileMustExist    = 0x00001000
		ofnPathMustExist    = 0x00000800
		ofnNoChangeDir      = 0x00000008
	)

	filterStr := "Все файлы (*.*)\x00*.*\x00" +
		"Изображения (*.png;*.jpg;*.jpeg;*.gif)\x00*.png;*.jpg;*.jpeg;*.gif\x00" +
		"Документы и код (*.pdf;*.txt;*.md;*.go;*.py;*.json;*.csv)\x00*.pdf;*.txt;*.md;*.go;*.py;*.json;*.csv\x00\x00"
	filterUTF16 := utf16.Encode([]rune(filterStr))
	titleUTF16, _ := syscall.UTF16FromString("ОСМ — прикрепить файлы")

	buf := make([]uint16, 32768)
	ofn := openFileNameW{
		LStructSize: uint32(unsafe.Sizeof(openFileNameW{})),
		LpstrFilter: &filterUTF16[0],
		LpstrFile:   &buf[0],
		NMaxFile:    uint32(len(buf)),
		LpstrTitle:  &titleUTF16[0],
		Flags:       ofnAllowMultiSelect | ofnExplorer | ofnFileMustExist | ofnPathMustExist | ofnNoChangeDir,
	}

	ret, _, _ := procGetOpenFileNameW.Call(uintptr(unsafe.Pointer(&ofn)))
	runtime.KeepAlive(filterUTF16)
	runtime.KeepAlive(titleUTF16)
	runtime.KeepAlive(buf)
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
		return parts
	}

	dir := parts[0]
	out := make([]string, 0, len(parts)-1)
	for _, name := range parts[1:] {
		out = append(out, filepath.Join(dir, name))
	}
	return out
}

// GetClipboardSeqWin возвращает счётчик изменений буфера обмена Windows без его блокировки
func GetClipboardSeqWin() uint32 {
	r, _, _ := procGetClipboardSequenceNumber.Call()
	return uint32(r)
}

// ReadClipboardWin читает файлы (CF_HDROP), картинку (CF_BITMAP) или текст (CF_UNICODETEXT)
func ReadClipboardWin() (text string, img *image.RGBA, files []string, ok bool) {
	const (
		cfBitmap      = 2
		cfUnicodeText = 13
		cfHDrop       = 15
	)
	r, _, _ := procOpenClipboard.Call(0)
	if r == 0 {
		return "", nil, nil, false
	}
	defer procCloseClipboard.Call()

	// 1. Скопированные файлы из Проводника (Ctrl+C на файлах)
	if avail, _, _ := procIsClipboardFormatAvailable.Call(cfHDrop); avail != 0 {
		if hDrop, _, _ := procGetClipboardData.Call(cfHDrop); hDrop != 0 {
			cnt, _, _ := procDragQueryFileW.Call(hDrop, 0xFFFFFFFF, 0, 0)
			if cnt > 20 {
				cnt = 20
			}
			for i := uintptr(0); i < cnt; i++ {
				nLen, _, _ := procDragQueryFileW.Call(hDrop, i, 0, 0)
				if nLen == 0 || nLen > 4096 {
					continue
				}
				buf := make([]uint16, nLen+1)
				procDragQueryFileW.Call(hDrop, i, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
				runtime.KeepAlive(buf)
				if p := strings.TrimSpace(syscall.UTF16ToString(buf)); p != "" {
					files = append(files, p)
				}
			}
			if len(files) > 0 {
				return "", nil, files, true
			}
		}
	}

	// 2. Картинка в буфере (Win+Shift+S, PrtScn, Lightshot, ShareX)
	if avail, _, _ := procIsClipboardFormatAvailable.Call(cfBitmap); avail != 0 {
		if hBmp, _, _ := procGetClipboardData.Call(cfBitmap); hBmp != 0 {
			if captured, imgOK := hbitmapToRGBA(hBmp); imgOK {
				return "", captured, nil, true
			}
		}
	}

	// 3. Текст в буфере (UTF-16 -> UTF-8)
	if avail, _, _ := procIsClipboardFormatAvailable.Call(cfUnicodeText); avail != 0 {
		if hMem, _, _ := procGetClipboardData.Call(cfUnicodeText); hMem != 0 {
			if ptr, _, _ := procGlobalLock.Call(hMem); ptr != 0 {
				sizeBytes, _, _ := procGlobalSize.Call(hMem)
				if sizeBytes >= 2 {
					rawPtr := *(*unsafe.Pointer)(unsafe.Pointer(&ptr))
					u16 := unsafe.Slice((*uint16)(rawPtr), sizeBytes/2)
					text = syscall.UTF16ToString(u16)
				}
				procGlobalUnlock.Call(hMem)
				return text, nil, nil, true
			}
		}
	}

	return "", nil, nil, true
}

// SetClipboardTextWin записывает Unicode-текст в буфер обмена Windows
func SetClipboardTextWin(text string) bool {
	const (
		cfUnicodeText = 13
		gmemMoveable  = 0x0002
	)
	u16, err := syscall.UTF16FromString(text)
	if err != nil {
		return false
	}
	if r, _, _ := procOpenClipboard.Call(0); r == 0 {
		return false
	}
	defer procCloseClipboard.Call()

	procEmptyClipboard.Call()

	sizeBytes := uintptr(len(u16) * 2)
	hMem, _, _ := procGlobalAlloc.Call(gmemMoveable, sizeBytes)
	if hMem == 0 {
		return false
	}
	ptr, _, _ := procGlobalLock.Call(hMem)
	if ptr == 0 {
		return false
	}
	rawPtr := *(*unsafe.Pointer)(unsafe.Pointer(&ptr))
	dst := unsafe.Slice((*uint16)(rawPtr), len(u16))
	copy(dst, u16)
	procGlobalUnlock.Call(hMem)

	res, _, _ := procSetClipboardData.Call(cfUnicodeText, hMem)
	return res != 0
}

func hbitmapToRGBA(hBmp uintptr) (*image.RGBA, bool) {
	var bm winBitmap
	res, _, _ := procGetObjectW.Call(hBmp, unsafe.Sizeof(bm), uintptr(unsafe.Pointer(&bm)))
	if res == 0 || bm.Width <= 0 || bm.Height <= 0 {
		return nil, false
	}
	w, h := int(bm.Width), int(bm.Height)
	if w > 8192 || h > 8192 {
		return nil, false
	}

	screenDC, _, _ := procGetDC.Call(0)
	if screenDC == 0 {
		return nil, false
	}
	defer procReleaseDC.Call(0, screenDC)

	bi := bitmapInfo{
		Header: bitmapInfoHeader{
			Size:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
			Width:       int32(w),
			Height:      -int32(h),
			Planes:      1,
			BitCount:    32,
			Compression: 0,
		},
	}

	buf := make([]byte, w*h*4)
	lines, _, _ := procGetDIBits.Call(
		screenDC,
		hBmp,
		0,
		uintptr(h),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&bi)),
		0,
	)
	runtime.KeepAlive(&bi)
	runtime.KeepAlive(buf)
	if lines == 0 {
		return nil, false
	}

	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(buf); i += 4 {
		img.Pix[i+0] = buf[i+2] // R
		img.Pix[i+1] = buf[i+1] // G
		img.Pix[i+2] = buf[i+0] // B
		img.Pix[i+3] = 255      // A
	}
	return img, true
}

// CaptureScreenRectRGBA захватывает чистую прямоугольную область основного экрана в *image.RGBA
func CaptureScreenRectRGBA(x, y, w, h int) (*image.RGBA, error) {
	sw, sh := GetPrimaryScreenSize()
	if x < 0 {
		w += x
		x = 0
	}
	if y < 0 {
		h += y
		y = 0
	}
	if x+w > sw {
		w = sw - x
	}
	if y+h > sh {
		h = sh - y
	}
	if w < 4 || h < 4 {
		return nil, fmt.Errorf("область захвата слишком мала")
	}

	screenDC, _, _ := procGetDC.Call(0)
	if screenDC == 0 {
		return nil, fmt.Errorf("GetDC failed")
	}
	defer procReleaseDC.Call(0, screenDC)

	memDC, _, _ := procCreateCompatibleDC.Call(screenDC)
	if memDC == 0 {
		return nil, fmt.Errorf("CreateCompatibleDC failed")
	}
	defer procDeleteDC.Call(memDC)

	bmp, _, _ := procCreateCompatibleBitmap.Call(screenDC, uintptr(w), uintptr(h))
	if bmp == 0 {
		return nil, fmt.Errorf("CreateCompatibleBitmap failed")
	}
	defer procDeleteObject.Call(bmp)

	oldObj, _, _ := procSelectObject.Call(memDC, bmp)
	defer procSelectObject.Call(memDC, oldObj)

	const srcCopy = 0x00CC0020
	ok, _, _ := procBitBlt.Call(
		memDC, 0, 0, uintptr(w), uintptr(h),
		screenDC, uintptr(x), uintptr(y),
		srcCopy,
	)
	if ok == 0 {
		return nil, fmt.Errorf("BitBlt failed")
	}

	bi := bitmapInfo{
		Header: bitmapInfoHeader{
			Size:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
			Width:       int32(w),
			Height:      -int32(h),
			Planes:      1,
			BitCount:    32,
			Compression: 0,
		},
	}

	buf := make([]byte, w*h*4)
	lines, _, _ := procGetDIBits.Call(
		memDC, bmp, 0, uintptr(h),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&bi)),
		0,
	)
	runtime.KeepAlive(&bi)
	runtime.KeepAlive(buf)
	if lines == 0 {
		return nil, fmt.Errorf("GetDIBits failed")
	}

	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(buf); i += 4 {
		img.Pix[i+0] = buf[i+2] // R
		img.Pix[i+1] = buf[i+1] // G
		img.Pix[i+2] = buf[i+0] // B
		img.Pix[i+3] = 255      // A
	}
	return img, nil
}

// GetProcessMetricsWin возвращает Private Working Set (как в Диспетчере задач) и тики CPU процесса
func GetProcessMetricsWin(pid int32) (privateMB float64, cpuTicks100ns uint64, ok bool) {
	const processQueryLimitedInfo = 0x1000
	h, _, _ := procOpenProcess.Call(processQueryLimitedInfo, 0, uintptr(pid))
	if h == 0 {
		return 0, 0, false
	}
	defer procCloseHandle.Call(h)

	var memBytes uint64
	var ex2 processMemoryCountersEx2
	ex2.CB = uint32(unsafe.Sizeof(ex2))
	res, _, _ := procK32GetProcessMemoryInfo.Call(h, uintptr(unsafe.Pointer(&ex2)), uintptr(ex2.CB))
	if res != 0 {
		if ex2.PrivateWorkingSetSize > 0 {
			memBytes = uint64(ex2.PrivateWorkingSetSize)
		} else if ex2.PrivateUsage > 0 {
			memBytes = uint64(ex2.PrivateUsage)
		} else {
			memBytes = uint64(ex2.WorkingSetSize)
		}
	} else {
		var ex1 processMemoryCountersEx
		ex1.CB = uint32(unsafe.Sizeof(ex1))
		res1, _, _ := procK32GetProcessMemoryInfo.Call(h, uintptr(unsafe.Pointer(&ex1)), uintptr(ex1.CB))
		if res1 != 0 {
			if ex1.PrivateUsage > 0 {
				memBytes = uint64(ex1.PrivateUsage)
			} else {
				memBytes = uint64(ex1.WorkingSetSize)
			}
		}
	}

	var creation, exit, kernel, user winFileTime
	if tRes, _, _ := procGetProcessTimes.Call(
		h,
		uintptr(unsafe.Pointer(&creation)),
		uintptr(unsafe.Pointer(&exit)),
		uintptr(unsafe.Pointer(&kernel)),
		uintptr(unsafe.Pointer(&user)),
	); tRes != 0 {
		cpuTicks100ns = kernel.ticks100ns() + user.ticks100ns()
	}

	return float64(memBytes) / (1024.0 * 1024.0), cpuTicks100ns, true
}

// GetExeDescription читает название приложения из метаданных .exe (как в Диспетчере задач Windows)
func GetExeDescription(exePath string) string {
	if exePath == "" {
		return ""
	}
	pathPtr, err := syscall.UTF16PtrFromString(exePath)
	if err != nil {
		return ""
	}

	var dummy uint32
	size, _, _ := procGetFileVersionInfoSize.Call(
		uintptr(unsafe.Pointer(pathPtr)),
		uintptr(unsafe.Pointer(&dummy)),
	)
	if size == 0 {
		return ""
	}

	buf := make([]byte, size)
	defer runtime.KeepAlive(buf)

	ok, _, _ := procGetFileVersionInfo.Call(
		uintptr(unsafe.Pointer(pathPtr)),
		0,
		size,
		uintptr(unsafe.Pointer(&buf[0])),
	)
	if ok == 0 {
		return ""
	}

	var langs [][2]uint16
	if transSub, err := syscall.UTF16PtrFromString(`\VarFileInfo\Translation`); err == nil {
		var transPtr unsafe.Pointer
		var transLen uint32
		res, _, _ := procVerQueryValue.Call(
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(unsafe.Pointer(transSub)),
			uintptr(unsafe.Pointer(&transPtr)),
			uintptr(unsafe.Pointer(&transLen)),
		)
		if res != 0 && transPtr != nil && transLen >= 4 {
			pairs := unsafe.Slice((*uint16)(transPtr), transLen/2)
			for i := 0; i+1 < len(pairs); i += 2 {
				langs = append(langs, [2]uint16{pairs[i], pairs[i+1]})
			}
		}
	}
	langs = append(langs,
		[2]uint16{0x0409, 0x04B0},
		[2]uint16{0x0419, 0x04B0},
		[2]uint16{0x0409, 0x04E4},
	)

	for _, field := range []string{"FileDescription", "ProductName"} {
		for _, lc := range langs {
			sub := fmt.Sprintf(`\StringFileInfo\%04x%04x\%s`, lc[0], lc[1], field)
			subPtr, err := syscall.UTF16PtrFromString(sub)
			if err != nil {
				continue
			}
			var valPtr unsafe.Pointer
			var valLen uint32
			res, _, _ := procVerQueryValue.Call(
				uintptr(unsafe.Pointer(&buf[0])),
				uintptr(unsafe.Pointer(subPtr)),
				uintptr(unsafe.Pointer(&valPtr)),
				uintptr(unsafe.Pointer(&valLen)),
			)
			if res != 0 && valPtr != nil && valLen > 0 {
				s := strings.TrimSpace(syscall.UTF16ToString(unsafe.Slice((*uint16)(valPtr), valLen)))
				if s != "" {
					return s
				}
			}
		}
	}
	return ""
}

type lastInputInfo struct {
	cbSize uint32
	dwTime uint32
}

// GetLastInputTick возвращает системное время (в мс) последнего нажатия клавиши или движения мыши.
func GetLastInputTick() uint32 {
	var info lastInputInfo
	info.cbSize = uint32(unsafe.Sizeof(info))
	r, _, _ := procGetLastInputInfo.Call(uintptr(unsafe.Pointer(&info)))
	if r == 0 {
		return 0
	}
	return info.dwTime
}

// GetForegroundWindowInfo возвращает активное окно системы, его заголовок и экранные границы.
func GetForegroundWindowInfo() (hwnd uintptr, title string, x, y, w, h int, ok bool) {
	hwnd, _, _ = procGetForegroundWindow.Call()
	if hwnd == 0 {
		return 0, "", 0, 0, 0, 0, false
	}
	title = GetWindowTitleByHWND(hwnd)
	x, y, w, h, ok = GetWindowRectByHWND(hwnd)
	return hwnd, title, x, y, w, h, ok
}

const (
	WinLayerNormal  = 0 // Обычное окно (перекрывается активными программами)
	WinLayerTopmost = 1 // Поверх всех обычных окон
	WinLayerBehind  = 2 // Убрать вниз под полноэкранные игры и видео
)

type winRect struct {
	left, top, right, bottom int32
}

type winMonitorInfo struct {
	cbSize    uint32
	rcMonitor winRect
	rcWork    winRect
	dwFlags   uint32
}

// SetWindowLayerWin переключает Z-слой окна без перехвата фокуса.
func SetWindowLayerWin(hwnd unsafe.Pointer, layer int) {
	if hwnd == nil {
		return
	}
	const (
		swpNoSize     = 0x0001
		swpNoMove     = 0x0002
		swpNoActivate = 0x0010
		flags         = swpNoMove | swpNoSize | swpNoActivate
	)
	hwndTopmost := ^uintptr(0)   // HWND_TOPMOST (-1)
	hwndNoTopmost := ^uintptr(1) // HWND_NOTOPMOST (-2)
	hwndBottom := uintptr(1)     // HWND_BOTTOM (1)

	switch layer {
	case WinLayerTopmost:
		procSetWindowPos.Call(uintptr(hwnd), hwndTopmost, 0, 0, 0, 0, flags)
	case WinLayerBehind:
		procSetWindowPos.Call(uintptr(hwnd), hwndNoTopmost, 0, 0, 0, 0, flags)
		procSetWindowPos.Call(uintptr(hwnd), hwndBottom, 0, 0, 0, 0, flags)
	default:
		procSetWindowPos.Call(uintptr(hwnd), hwndNoTopmost, 0, 0, 0, 0, flags)
	}
}

// IsFullscreenGameOrVideoActive определяет игры (Direct3D/Borderless) и полноэкранное видео на том же мониторе.
func IsFullscreenGameOrVideoActive(selfHWND unsafe.Pointer) bool {
	fg, _, _ := procGetForegroundWindow.Call()
	if fg == 0 || fg == uintptr(selfHWND) {
		return false
	}
	if iconic, _, _ := procIsIconicWin.Call(fg); iconic != 0 {
		return false
	}

	// Отсекаем рабочий стол и системные панели
	clsBuf := make([]uint16, 128)
	procGetClassNameWin.Call(fg, uintptr(unsafe.Pointer(&clsBuf[0])), uintptr(len(clsBuf)))
	switch syscall.UTF16ToString(clsBuf) {
	case "Progman", "WorkerW", "Shell_TrayWnd", "Shell_SecondaryTrayWnd",
		"NotifyIconOverflowWindow", "Windows.UI.Core.CoreWindow",
		"DV2ControlHost", "TopLevelWindowForOverflowXamlIsland":
		return false
	}

	// Проверяем, находится ли полноэкранное окно на том же мониторе, что и ОСМ
	const (
		monitorDefaultToPrimary = 1
		monitorDefaultToNearest = 2
	)
	monSelf, _, _ := procMonitorFromWindow.Call(uintptr(selfHWND), monitorDefaultToPrimary)
	monFg, _, _ := procMonitorFromWindow.Call(fg, monitorDefaultToNearest)
	if monSelf != 0 && monFg != 0 && monSelf != monFg {
		return false
	}

	// Уровень 1: системный детектор Windows (D3D-игры, презентации, плееры, фуллскрин-видео)
	var quns uint32
	if hr, _, _ := procSHQueryUserNotificationState.Call(uintptr(unsafe.Pointer(&quns))); hr == 0 {
		// 2 = QUNS_BUSY, 3 = QUNS_RUNNING_D3D_FULL_SCREEN, 4 = QUNS_PRESENTATION_MODE
		if quns == 2 || quns == 3 || quns == 4 {
			return true
		}
	}

	// Уровень 2: Borderless-игры и браузерное видео, перекрывающие весь монитор целиком
	var mi winMonitorInfo
	mi.cbSize = uint32(unsafe.Sizeof(mi))
	if okM, _, _ := procGetMonitorInfoW.Call(monFg, uintptr(unsafe.Pointer(&mi))); okM == 0 {
		return false
	}
	var rc winRect
	if okR, _, _ := procGetWindowRectWin.Call(fg, uintptr(unsafe.Pointer(&rc))); okR == 0 {
		return false
	}

	coversMonitor := rc.left <= mi.rcMonitor.left+1 &&
		rc.top <= mi.rcMonitor.top+1 &&
		rc.right >= mi.rcMonitor.right-1 &&
		rc.bottom >= mi.rcMonitor.bottom-1
	if !coversMonitor {
		return false
	}

	// Если панель задач видна, а окно накрыло весь экран поверх неё — это точно фуллскрин
	taskbarVisible := mi.rcWork.left != mi.rcMonitor.left ||
		mi.rcWork.top != mi.rcMonitor.top ||
		mi.rcWork.right != mi.rcMonitor.right ||
		mi.rcWork.bottom != mi.rcMonitor.bottom
	if taskbarVisible {
		return true
	}

	// При автоскрытии панели задач отличаем borderless от обычного развёрнутого окна по отсутствию заголовка
	gwlStyle := ^uintptr(15) // -16 (GWL_STYLE)
	const wsCaption = 0x00C00000
	style, _, _ := procGetWindowLongW.Call(fg, gwlStyle)
	return (style & wsCaption) != wsCaption
}
