package ui

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

type osmStoragePaths struct {
	DataRoot string `json:"data_root,omitempty"`
	MediaDir string `json:"media_dir,omitempty"`
}

var (
	osmStorageMu     sync.RWMutex
	osmStorageLoaded bool
	osmStorageCfg    osmStoragePaths
)

func defaultOSMDataRoot() string {
	appData := os.Getenv("APPDATA")
	if appData == "" {
		appData, _ = os.UserConfigDir()
	}
	return filepath.Join(appData, "OSM_Core")
}

func storagePointerFile() string {
	return filepath.Join(defaultOSMDataRoot(), "storage_paths.json")
}

func ensureStoragePathsLoaded() {
	osmStorageMu.RLock()
	loaded := osmStorageLoaded
	osmStorageMu.RUnlock()
	if loaded {
		return
	}

	osmStorageMu.Lock()
	defer osmStorageMu.Unlock()
	if osmStorageLoaded {
		return
	}
	osmStorageLoaded = true

	raw, err := os.ReadFile(storagePointerFile())
	if err != nil {
		return
	}
	var cfg osmStoragePaths
	if json.Unmarshal(raw, &cfg) == nil {
		cfg.DataRoot = strings.TrimSpace(cfg.DataRoot)
		cfg.MediaDir = strings.TrimSpace(cfg.MediaDir)
		osmStorageCfg = cfg
	}
}

func saveStoragePathsLocked() error {
	ptr := storagePointerFile()
	if err := os.MkdirAll(filepath.Dir(ptr), 0755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(osmStorageCfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(ptr, raw, 0644)
}

func OSMDataRoot() string {
	ensureStoragePathsLoaded()
	osmStorageMu.RLock()
	custom := osmStorageCfg.DataRoot
	osmStorageMu.RUnlock()
	if custom != "" {
		return custom
	}
	return defaultOSMDataRoot()
}

func OSMMediaRoot() string {
	ensureStoragePathsLoaded()
	osmStorageMu.RLock()
	media := osmStorageCfg.MediaDir
	osmStorageMu.RUnlock()
	if media != "" {
		return media
	}
	return OSMDataRoot()
}

func HasCustomMediaDir() bool {
	ensureStoragePathsLoaded()
	osmStorageMu.RLock()
	defer osmStorageMu.RUnlock()
	return osmStorageCfg.MediaDir != ""
}

func SetOSMMediaDir(dir string) error {
	ensureStoragePathsLoaded()
	clean := strings.TrimSpace(dir)
	if clean != "" {
		clean = filepath.Clean(clean)
		if err := os.MkdirAll(clean, 0755); err != nil {
			return err
		}
	}
	osmStorageMu.Lock()
	osmStorageCfg.MediaDir = clean
	err := saveStoragePathsLocked()
	osmStorageMu.Unlock()
	return err
}

func SetOSMDataRoot(dir string) error {
	ensureStoragePathsLoaded()
	clean := strings.TrimSpace(dir)
	if clean != "" {
		clean = filepath.Clean(clean)
		if err := os.MkdirAll(clean, 0755); err != nil {
			return err
		}
	}
	osmStorageMu.Lock()
	osmStorageCfg.DataRoot = clean
	err := saveStoragePathsLocked()
	osmStorageMu.Unlock()
	return err
}

func isOSMMediaSubdir(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "recordings", "sensor_shots", "voice_msgs", "board_shots":
		return true
	}
	return false
}

func resolveOSMDataPath(filename string) string {
	if isOSMMediaSubdir(filename) {
		return filepath.Join(OSMMediaRoot(), filename)
	}
	return filepath.Join(OSMDataRoot(), filename)
}

func OpenFolderInExplorer(dir string) error {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return fmt.Errorf("пустой путь")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	return exec.Command("explorer.exe", filepath.Clean(dir)).Start()
}

// --- Нативный Windows-диалог выбора папки (SHBrowseForFolderW) ---

type osmBrowseInfoW struct {
	hwndOwner      uintptr
	pidlRoot       uintptr
	pszDisplayName *uint16
	lpszTitle      *uint16
	ulFlags        uint32
	lpfn           uintptr
	lParam         uintptr
	iImage         int32
}

var (
	osmDirShell32               = syscall.NewLazyDLL("shell32.dll")
	osmDirOle32                 = syscall.NewLazyDLL("ole32.dll")
	osmDirSHBrowseForFolderW    = osmDirShell32.NewProc("SHBrowseForFolderW")
	osmDirSHGetPathFromIDListW  = osmDirShell32.NewProc("SHGetPathFromIDListW")
	osmDirCoInitializeEx        = osmDirOle32.NewProc("CoInitializeEx")
	osmDirCoUninitialize        = osmDirOle32.NewProc("CoUninitialize")
	osmDirCoTaskMemFree         = osmDirOle32.NewProc("CoTaskMemFree")
)

func OpenFolderDialogWin(title string) string {
	const (
		coinitApartmentThreaded = 0x2
		bifReturnOnlyFSDirs     = 0x00000001
		bifNewDialogStyle       = 0x00000040
	)

	hr, _, _ := osmDirCoInitializeEx.Call(0, coinitApartmentThreaded)
	if hr == 0 || hr == 1 {
		defer osmDirCoUninitialize.Call()
	}

	displayBuf := make([]uint16, 260)
	titlePtr, err := syscall.UTF16PtrFromString(title)
	if err != nil {
		return ""
	}

	bi := osmBrowseInfoW{
		pszDisplayName: &displayBuf[0],
		lpszTitle:      titlePtr,
		ulFlags:        bifReturnOnlyFSDirs | bifNewDialogStyle,
	}

	pidl, _, _ := osmDirSHBrowseForFolderW.Call(uintptr(unsafe.Pointer(&bi)))
	if pidl == 0 {
		return ""
	}
	defer osmDirCoTaskMemFree.Call(pidl)

	pathBuf := make([]uint16, 1024)
	ok, _, _ := osmDirSHGetPathFromIDListW.Call(pidl, uintptr(unsafe.Pointer(&pathBuf[0])))
	if ok == 0 {
		return ""
	}
	return strings.TrimSpace(syscall.UTF16ToString(pathBuf))
}
