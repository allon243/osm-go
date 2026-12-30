package ui

import (
	"image/color"
	"sync"

	"osm/storage"
)

var (
	themeMu        sync.RWMutex
	activeSettings = storage.DefaultAppSettings()
	themeInited    bool
)

func mixRGB(a, b storage.RGB, t float32) storage.RGB {
	t = clamp01f(t)
	return storage.RGB{
		R: uint8(float32(a.R)*(1-t) + float32(b.R)*t),
		G: uint8(float32(a.G)*(1-t) + float32(b.G)*t),
		B: uint8(float32(a.B)*(1-t) + float32(b.B)*t),
	}
}

func scaleRGB(c storage.RGB, k float32) storage.RGB {
	return storage.RGB{
		R: uint8(clampValFloat(float32(c.R)*k, 0, 255)),
		G: uint8(clampValFloat(float32(c.G)*k, 0, 255)),
		B: uint8(clampValFloat(float32(c.B)*k, 0, 255)),
	}
}

// InitAppTheme загружает config/settings.json при старте и применяет палитру.
func InitAppTheme() storage.AppSettings {
	cfg := storage.LoadAppSettings()
	ApplyAppTheme(cfg)
	return cfg
}

// CurrentAppSettings возвращает актуальную копию единых настроек ОСМ.
func CurrentAppSettings() storage.AppSettings {
	themeMu.RLock()
	inited := themeInited
	cp := activeSettings
	themeMu.RUnlock()
	if !inited {
		return InitAppTheme()
	}
	return cp
}

// ApplyAppTheme обновляет цвета всего интерфейса и аватара в реальном времени (без записи на диск).
func ApplyAppTheme(cfg storage.AppSettings) {
	cfg.Normalize()

	themeMu.Lock()
	activeSettings = cfg
	themeInited = true
	themeMu.Unlock()

	t := cfg.Theme
	opA := uint8(clampValFloat(t.Opacity*255.0, 150, 255))

	ColBG = t.PanelBG.RGBA(opA)
	ColBorder = t.Border.RGBA(255)
	ColText = t.Text.RGBA(255)
	ColLine = mixRGB(t.PanelBG, t.Text, 0.22).RGBA(255)
	ColMuted = t.Border.RGBA(145)

	colBrightCyan = t.Accent.RGBA(255)
	colInnerContour = t.Border.RGBA(70)
	colSatHover = mixRGB(t.PanelBG, t.Border, 0.24).RGBA(255)
	colSatActive = mixRGB(t.PanelBG, t.Border, 0.38).RGBA(255)
	colInputBG = scaleRGB(t.PanelBG, 0.68).RGBA(opA)
}

// SaveAndApplyAppSettings применяет настройки и сохраняет config/settings.json.
func SaveAndApplyAppSettings(cfg storage.AppSettings) error {
	ApplyAppTheme(cfg)
	return storage.SaveAppSettings(cfg)
}

func activeEyeInnerColor() color.RGBA {
	cfg := CurrentAppSettings()
	if cfg.Avatar.SyncWithTheme {
		return cfg.Theme.Accent.RGBA(255)
	}
	return cfg.Avatar.EyeInner.RGBA(255)
}

func activeEyeOuterColor() color.RGBA {
	cfg := CurrentAppSettings()
	if cfg.Avatar.SyncWithTheme {
		return mixRGB(cfg.Theme.PanelBG, cfg.Theme.Border, 0.72).RGBA(255)
	}
	return cfg.Avatar.EyeOuter.RGBA(255)
}

func activeEyeRingColor() color.RGBA {
	cfg := CurrentAppSettings()
	if cfg.Avatar.SyncWithTheme {
		return cfg.Theme.Border.RGBA(255)
	}
	return cfg.Avatar.EyeRing.RGBA(255)
}

func activeWingTintColor() color.RGBA {
	cfg := CurrentAppSettings()
	return cfg.Avatar.WingTint.RGBA(255)
}

func activeBeamColor() color.RGBA {
	cfg := CurrentAppSettings()
	if cfg.Avatar.SyncWithTheme {
		return cfg.Theme.Border.RGBA(255)
	}
	return cfg.Avatar.BeamColor.RGBA(255)
}
