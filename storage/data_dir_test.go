package storage

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMigrateLegacyOSMDataAndResolveMovedMediaPath(t *testing.T) {
	root := t.TempDir()
	write := func(path, contents string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0644); err != nil {
			t.Fatal(err)
		}
	}

	legacyConfig := filepath.Join(root, "core_config.json")
	newConfig := filepath.Join(root, "config", "core_config.json")
	write(legacyConfig, "legacy")
	write(newConfig, "new")
	legacyRecording := filepath.Join(root, "recordings", "clip.mp4")
	write(legacyRecording, "recording")
	legacyThumbnail := filepath.Join(root, "video_thumbs", "thumb.png")
	write(legacyThumbnail, "thumbnail")

	migrateLegacyOSMData(root, filepath.Join(root, "media"))

	config, err := os.ReadFile(newConfig)
	if err != nil {
		t.Fatal(err)
	}
	if string(config) != "new" {
		t.Fatalf("existing config was overwritten: %q", config)
	}
	if _, err := os.Stat(legacyConfig); err != nil {
		t.Fatalf("legacy config should remain when destination exists: %v", err)
	}

	movedRecording := filepath.Join(root, "media", "recordings", "clip.mp4")
	contents, err := os.ReadFile(movedRecording)
	if err != nil {
		t.Fatal(err)
	}
	if string(contents) != "recording" {
		t.Fatalf("migrated recording contents = %q", contents)
	}
	if _, err := os.Stat(filepath.Join(root, "recordings")); !os.IsNotExist(err) {
		t.Fatalf("legacy recordings directory should be moved, stat error = %v", err)
	}
	movedThumbnail := filepath.Join(root, "cache", "video_thumbs", "thumb.png")
	if got, err := os.ReadFile(movedThumbnail); err != nil || string(got) != "thumbnail" {
		t.Fatalf("migrated thumbnail = %q, err = %v", got, err)
	}

	osmStorageMu.Lock()
	oldLoaded, oldConfig := osmStorageLoaded, osmStorageCfg
	osmStorageLoaded = true
	osmStorageCfg = osmStoragePaths{DataRoot: root}
	osmStorageMu.Unlock()
	defer func() {
		osmStorageMu.Lock()
		osmStorageLoaded, osmStorageCfg = oldLoaded, oldConfig
		osmStorageMu.Unlock()
	}()

	if got := ResolveMigratedOSMPath(legacyRecording); got != movedRecording {
		t.Fatalf("ResolveMigratedOSMPath() = %q, want %q", got, movedRecording)
	}
	if got := ResolveMigratedOSMPath(legacyThumbnail); got != movedThumbnail {
		t.Fatalf("ResolveMigratedOSMPath() = %q, want %q", got, movedThumbnail)
	}
}
