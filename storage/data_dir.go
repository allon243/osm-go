package storage

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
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

var osmPathFolders = map[string]string{
	"settings.json":      "config",
	"avatar_config.json": "config",
	"core_config.json":   "config",
	"tts_config.json":    "config",
	"voice_config.json":  "config",
	"board.json":         "data",
	"pins.json":          "data",
	"memory_facts.json":  "data",
	"monitor_pins.json":  "data",
	"sensor_clips.json":  "data",
	"chat_state.json":    "data",
	"recordings":         "media",
	"sensor_shots":       "media",
	"board_shots":        "media",
	"chat_shots":         "media",
	"voice_msgs":         "media",
	"video_thumbs":       "cache",
}

func DefaultOSMDataRoot() string {
	appData := os.Getenv("APPDATA")
	if appData == "" {
		appData, _ = os.UserConfigDir()
	}
	return filepath.Join(appData, "OSM_Core")
}

func storagePointerFile() string {
	return filepath.Join(DefaultOSMDataRoot(), "storage_paths.json")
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
	if err == nil {
		var cfg osmStoragePaths
		if json.Unmarshal(raw, &cfg) == nil {
			cfg.DataRoot = strings.TrimSpace(cfg.DataRoot)
			cfg.MediaDir = strings.TrimSpace(cfg.MediaDir)
			osmStorageCfg = cfg
		}
	}

	dataRoot := osmStorageCfg.DataRoot
	if dataRoot == "" {
		dataRoot = DefaultOSMDataRoot()
	}
	mediaRoot := osmStorageCfg.MediaDir
	if mediaRoot == "" {
		mediaRoot = filepath.Join(dataRoot, "media")
	}
	migrateLegacyOSMData(dataRoot, mediaRoot)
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
	return DefaultOSMDataRoot()
}

func OSMMediaRoot() string {
	ensureStoragePathsLoaded()
	osmStorageMu.RLock()
	media := osmStorageCfg.MediaDir
	osmStorageMu.RUnlock()
	if media != "" {
		return media
	}
	return filepath.Join(OSMDataRoot(), "media")
}

func HasCustomMediaDir() bool {
	ensureStoragePathsLoaded()
	osmStorageMu.RLock()
	defer osmStorageMu.RUnlock()
	return osmStorageCfg.MediaDir != ""
}

func HasCustomDataRoot() bool {
	ensureStoragePathsLoaded()
	osmStorageMu.RLock()
	defer osmStorageMu.RUnlock()
	return osmStorageCfg.DataRoot != ""
}

// ClearVideoThumbsCache удаляет временные миниатюры видео из cache/video_thumbs.
func ClearVideoThumbsCache() (removed int, freedBytes int64, err error) {
	dir := ResolveOSMDataPath("video_thumbs")
	entries, readErr := os.ReadDir(dir)
	if os.IsNotExist(readErr) {
		return 0, 0, nil
	}
	if readErr != nil {
		return 0, 0, readErr
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		full := filepath.Join(dir, e.Name())
		if info, infoErr := e.Info(); infoErr == nil {
			freedBytes += info.Size()
		}
		if rmErr := os.Remove(full); rmErr == nil {
			removed++
		}
	}
	return removed, freedBytes, nil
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

func ResolveOSMDataPath(filename string) string {
	folder := osmPathFolders[strings.ToLower(filepath.Base(strings.TrimSpace(filename)))]
	switch folder {
	case "media":
		return filepath.Join(OSMMediaRoot(), filename)
	case "config", "data", "cache":
		return filepath.Join(OSMDataRoot(), folder, filename)
	default:
		return filepath.Join(OSMDataRoot(), filename)
	}
}

func migrateLegacyOSMData(dataRoot, mediaRoot string) {
	for name, folder := range osmPathFolders {
		source := filepath.Join(dataRoot, name)
		targetRoot := filepath.Join(dataRoot, folder)
		if folder == "media" {
			targetRoot = mediaRoot
		}
		if err := migrateOSMEntry(source, filepath.Join(targetRoot, name)); err != nil {
			log.Printf("OSM data migration failed for %q: %v", source, err)
		}
	}
}

func migrateOSMEntry(source, target string) error {
	if strings.EqualFold(filepath.Clean(source), filepath.Clean(target)) {
		return nil
	}
	info, err := os.Lstat(source)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := os.Lstat(target); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
		return err
	}
	if err := os.Rename(source, target); err == nil {
		return nil
	}
	if _, err := os.Lstat(target); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	copied, err := copyOSMEntry(source, target, info)
	if err != nil {
		return err
	}
	if !copied {
		return nil
	}
	return os.RemoveAll(source)
}

func copyOSMEntry(source, target string, info os.FileInfo) (bool, error) {
	if info.IsDir() {
		tmp, err := os.MkdirTemp(filepath.Dir(target), ".osm-migrate-*")
		if err != nil {
			return false, err
		}
		defer os.RemoveAll(tmp)
		if err := copyOSMDirectory(source, tmp); err != nil {
			return false, err
		}
		if _, err := os.Lstat(target); err == nil {
			return false, nil
		} else if !os.IsNotExist(err) {
			return false, err
		}
		if err := os.Rename(tmp, target); err != nil {
			if _, statErr := os.Lstat(target); statErr == nil {
				return false, nil
			}
			return false, err
		}
		return true, nil
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("unsupported file type %s", info.Mode().Type())
	}
	input, err := os.Open(source)
	if err != nil {
		return false, err
	}
	defer input.Close()
	tmp, err := os.CreateTemp(filepath.Dir(target), ".osm-migrate-*")
	if err != nil {
		return false, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := io.Copy(tmp, input); err != nil {
		tmp.Close()
		return false, err
	}
	if err := tmp.Chmod(info.Mode().Perm()); err != nil {
		tmp.Close()
		return false, err
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}
	if _, err := os.Lstat(target); err == nil {
		return false, nil
	} else if !os.IsNotExist(err) {
		return false, err
	}
	if err := os.Rename(tmpName, target); err != nil {
		if _, statErr := os.Lstat(target); statErr == nil {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func copyOSMDirectory(source, target string) error {
	entries, err := os.ReadDir(source)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		src := filepath.Join(source, entry.Name())
		dst := filepath.Join(target, entry.Name())
		info, err := os.Lstat(src)
		if err != nil {
			return err
		}
		if info.IsDir() {
			if err := os.Mkdir(dst, info.Mode().Perm()); err != nil {
				return err
			}
			if err := copyOSMDirectory(src, dst); err != nil {
				return err
			}
			continue
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("unsupported file type %s at %q", info.Mode().Type(), src)
		}
		if _, err := copyOSMEntry(src, dst, info); err != nil {
			return err
		}
	}
	return nil
}

func ResolveMigratedOSMPath(path string) string {
	if path == "" {
		return path
	}
	dataRoot := OSMDataRoot()
	mediaRoot := OSMMediaRoot()
	clean := strings.ToLower(filepath.Clean(path))
	roots := []string{dataRoot, DefaultOSMDataRoot()}
	for name, folder := range osmPathFolders {
		if folder != "media" && folder != "cache" {
			continue
		}
		newRoot := filepath.Join(dataRoot, folder)
		if folder == "media" {
			newRoot = mediaRoot
		}
		for _, oldRoot := range roots {
			oldDir := filepath.Join(oldRoot, name)
			rel, err := filepath.Rel(strings.ToLower(filepath.Clean(oldDir)), clean)
			if err != nil || rel == "." || rel == ".." ||
				strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
				continue
			}
			if _, err := os.Stat(path); err == nil {
				return path
			}
			newPath := filepath.Join(newRoot, name, rel)
			if _, err := os.Stat(newPath); err == nil {
				return newPath
			}
		}
	}
	return path
}

func IsManagedOSMFile(path string) bool {
	if path == "" {
		return false
	}
	clean := strings.ToLower(filepath.Clean(path))
	roots := []string{OSMMediaRoot(), OSMDataRoot(), DefaultOSMDataRoot()}
	for _, root := range roots {
		if root == "" {
			continue
		}
		for sub, folder := range osmPathFolders {
			if folder != "media" {
				continue
			}
			for _, base := range []string{root, filepath.Join(root, "media")} {
				dir := strings.ToLower(filepath.Clean(filepath.Join(base, sub)))
				if strings.HasPrefix(clean, dir+string(os.PathSeparator)) {
					return true
				}
			}
		}
	}
	return false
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
	osmDirShell32              = syscall.NewLazyDLL("shell32.dll")
	osmDirOle32                = syscall.NewLazyDLL("ole32.dll")
	osmDirSHBrowseForFolderW   = osmDirShell32.NewProc("SHBrowseForFolderW")
	osmDirSHGetPathFromIDListW = osmDirShell32.NewProc("SHGetPathFromIDListW")
	osmDirCoInitializeEx       = osmDirOle32.NewProc("CoInitializeEx")
	osmDirCoUninitialize       = osmDirOle32.NewProc("CoUninitialize")
	osmDirCoTaskMemFree        = osmDirOle32.NewProc("CoTaskMemFree")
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
