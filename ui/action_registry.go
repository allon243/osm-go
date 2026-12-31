package ui

import (
	"fmt"
	"image/color"
	"math"
	"strconv"
	"strings"

	"osm/storage"
	"osm/winapi"

	rl "github.com/gen2brain/raylib-go/raylib"
)

func (a *OSMAvatar) registerBuiltinActions() {
	b := a.Actions
	if b == nil {
		return
	}

	// --- Навигация (сохраняется только если пользователь не делал других действий) ---
	b.Register("nav.hub_mod", func(param string) {
		a.Wake()
		a.Hub.unfocusAllModules()
		a.Hub.ActiveMod = param
		a.Hub.chatFocused = (param == "")
		if !a.Hub.IsVisible() {
			a.openHubSmart()
		} else {
			a.bringToFront(layerHub)
		}
		winapi.FocusWindowWin(uintptr(rl.GetWindowHandle()))
	})

	b.Register("nav.sensor_tab", func(param string) {
		a.Wake()
		a.Hub.unfocusAllModules()
		a.Hub.ActiveMod = "sens"
		a.Hub.Sensor.ActiveTab = param
		if !a.Hub.IsVisible() {
			a.openHubSmart()
		} else {
			a.bringToFront(layerHub)
		}
		winapi.FocusWindowWin(uintptr(rl.GetWindowHandle()))
	})

	b.Register("nav.core_tab", func(param string) {
		a.Wake()
		a.Hub.unfocusAllModules()
		a.Hub.ActiveMod = "core"
		a.Hub.Core.ActiveTab = param
		if !a.Hub.IsVisible() {
			a.openHubSmart()
		} else {
			a.bringToFront(layerHub)
		}
		winapi.FocusWindowWin(uintptr(rl.GetWindowHandle()))
	})

	b.Register("nav.settings_tab", func(param string) {
		a.Settings.ActiveMod = param
		a.OpenSettings()
		winapi.FocusWindowWin(uintptr(rl.GetWindowHandle()))
	})

	// --- Озвучка TTS (в фоне) ---
	b.Register("tts.toggle", func(string) {
		a.Hub.TTS.Toggle()
	})

	b.Register("tts.set_model", func(param string) {
		cfg := a.Hub.TTS.CurrentConfig()
		cfg.Model = param
		a.Hub.TTS.ApplyConfig(cfg)
	})

	b.Register("tts.set_speed", func(param string) {
		if v, err := strconv.ParseFloat(param, 32); err == nil && v >= 0.5 && v <= 2.0 {
			cfg := a.Hub.TTS.CurrentConfig()
			cfg.LengthScale = float32(v)
			a.Hub.TTS.ApplyConfig(cfg)
		}
	})

	b.Register("tts.set_volume", func(param string) {
		if v, err := strconv.ParseFloat(param, 32); err == nil && v >= 0.05 && v <= 1.0 {
			cfg := a.Hub.TTS.CurrentConfig()
			cfg.Volume = float32(v)
			a.Hub.TTS.ApplyConfig(cfg)
		}
	})

	b.Register("tts.set_effect", func(param string) {
		cfg := a.Hub.TTS.CurrentConfig()
		cfg.Effect = param
		a.Hub.TTS.ApplyConfig(cfg)
	})

	// --- Сенсор, буфер, шредер и запись экрана (в фоне) ---
	b.Register("sensor.toggle_clip", func(string) {
		s := a.Hub.Sensor
		s.WatchClipboard = !s.WatchClipboard
		if s.WatchClipboard {
			s.clipInitDone = false
			s.setStatus("Мониторинг буфера: ВКЛ", 1.8)
		} else {
			s.setStatus("Мониторинг буфера: ВЫКЛ", 1.8)
		}
	})

	b.Register("sensor.clear_clips", func(string) {
		s := a.Hub.Sensor
		s.cancelShred(false)
		s.rowMenu.Close()
		s.Clips = nil
		s.selectedClipIdx = -1
		s.ClearScreenshot()
		s.saveClips()
		s.Scroll.Offset = 0
		s.lastClipText = ""
		s.shredDeletedScreen = false
		s.shredDeletedRecycled = false
		s.shredDeletedPath = ""
		s.shredGridReversing = false
		s.shredGridProg = 0
		s.setStatus("История буфера очищена", 1.8)
	})

	b.Register("sensor.shred_latest", func(string) {
		s := a.Hub.Sensor
		if len(s.Clips) == 0 {
			return
		}
		s.finishShred(s.Clips[0])
		a.Hub.MRI.PulseLobe(LobePerception, 0.75)
	})

	b.Register("sensor.open_dir", func(string) {
		_ = storage.OpenFolderInExplorer(storage.OSMDataRoot())
	})

	b.Register("sensor.open_media_dir", func(string) {
		_ = storage.OpenFolderInExplorer(storage.OSMMediaRoot())
	})

	b.Register("rec.set_source", func(param string) {
		if param == "full" {
			rec := a.Hub.Sensor.Recorder
			rec.Config.Region = RecordRegion{}
			rec.Config.WindowTitle = ""
			rec.Config.WindowHWND = 0
		}
	})

	b.Register("rec.set_fps", func(param string) {
		if fps, err := strconv.Atoi(param); err == nil && fps >= 1 && fps <= 240 {
			a.Hub.Sensor.Recorder.Config.FPS = fps
			a.Hub.Sensor.recFPSEditor.SetText("")
		}
	})

	b.Register("rec.set_res", func(param string) {
		var w, h int
		if _, err := fmt.Sscanf(param, "%dx%d", &w, &h); err == nil {
			a.Hub.Sensor.Recorder.Config.OutW = w
			a.Hub.Sensor.Recorder.Config.OutH = h
			a.Hub.Sensor.recResEditor.SetText("")
		}
	})

	b.Register("rec.set_audio", func(param string) {
		if idx, err := strconv.Atoi(param); err == nil && idx >= 0 && idx <= 3 {
			a.Hub.Sensor.setRecAudioModeIndex(idx)
		}
	})

	b.Register("rec.set_delay", func(param string) {
		if sec, err := strconv.Atoi(param); err == nil && sec >= 0 && sec <= 30 {
			a.Hub.Sensor.Recorder.Config.DelaySec = sec
			a.Hub.Sensor.Recorder.Config.DelayEnabled = sec > 0
			a.Hub.Sensor.recDelayEditor.SetText(fmt.Sprintf("%d", sec))
		}
	})

	b.Register("rec.toggle", func(string) {
		a.Wake()
		a.Hub.Sensor.ToggleRecordingCurrent()
	})

	// --- Ядро ИИ (в фоне) ---
	b.Register("core.set_role", func(param string) {
		if idx, err := strconv.Atoi(param); err == nil && idx >= 0 && idx < len(CoreRoles) {
			c := a.Hub.Core
			c.Config.RoleIdx = idx
			c.SeedInput.SetText(c.Config.EncodeSeed())
			c.saveConfig()
			c.pulseMRI(LobeThought, 0.55)
		}
	})

	b.Register("core.set_arch", func(param string) {
		if idx, err := strconv.Atoi(param); err == nil && idx >= 0 && idx < len(CoreArchetypes) {
			c := a.Hub.Core
			c.Config.ApplyArchetype(idx)
			c.SeedInput.SetText(c.Config.EncodeSeed())
			c.saveConfig()
			c.pulseMRI(LobeThought, 0.7)
		}
	})

	b.Register("core.randomize", func(string) {
		a.Hub.Core.randomizeSeed()
	})

	b.Register("core.set_local", func(param string) {
		c := a.Hub.Core
		c.Config.LocalMode = (param == "1")
		c.saveConfig()
		if c.Config.LocalMode {
			c.ProbeLocalModelsAsync()
		}
	})

	b.Register("core.set_model", func(param string) {
		if strings.TrimSpace(param) != "" {
			a.Hub.Core.selectModel(param)
		}
	})

	// --- Темы, скины, аватар и кэш (в фоне) ---
	b.Register("theme.set_preset", func(param string) {
		if th, ok := storage.ThemeByPreset(param); ok {
			cfg := CurrentAppSettings()
			cfg.Theme = th
			cfg.Avatar.SyncWithTheme = true
			cfg.Avatar.WingTint = storage.RGB{R: 255, G: 255, B: 255}
			_ = SaveAndApplyAppSettings(cfg)
			a.Settings.cfg = cfg
			a.syncFromAppSettings()
		}
	})

	b.Register("theme.set_style", func(param string) {
		cfg := CurrentAppSettings()
		for _, st := range cfg.CustomStyles {
			if st.ID == param {
				cfg.ApplyCustomStyle(st)
				_ = SaveAndApplyAppSettings(cfg)
				a.Settings.cfg = cfg
				a.syncFromAppSettings()
				break
			}
		}
	})

	b.Register("avatar.set_overlay", func(param string) {
		cfg := CurrentAppSettings()
		cfg.Avatar.OverlayMode = param
		_ = SaveAndApplyAppSettings(cfg)
		a.Settings.cfg = cfg
		a.syncFromAppSettings()
	})

	b.Register("data.clear_cache", func(string) {
		_, _, _ = storage.ClearVideoThumbsCache()
	})

	b.Register("nav.calendar", func(string) {
		a.Wake()
		a.Hub.unfocusAllModules()
		a.Hub.ActiveMod = "mem"
		a.Hub.Memory.CalendarOpen = true
		if !a.Hub.IsVisible() {
			a.openHubSmart()
		} else {
			a.bringToFront(layerHub)
		}
		winapi.FocusWindowWin(uintptr(rl.GetWindowHandle()))
	})

	b.Register("mem.clear_chat", func(string) {
		if a.Hub.Memory.OnClearChat != nil {
			a.Hub.Memory.OnClearChat()
		}
	})

	b.Register("cal.open_today", func(string) {
		a.Wake()
		a.Hub.unfocusAllModules()
		a.Hub.ActiveMod = "mem"
		a.Hub.Memory.CalendarOpen = true
		a.Hub.Memory.Calendar.syncToNow()
		a.Hub.Memory.Calendar.dayViewOpen = true
		if !a.Hub.IsVisible() {
			a.openHubSmart()
		} else {
			a.bringToFront(layerHub)
		}
		winapi.FocusWindowWin(uintptr(rl.GetWindowHandle()))
	})

	b.Register("cal.refresh_weather", func(string) {
		a.Hub.Memory.Calendar.RefreshWeather(CurrentAppSettings().Calendar.WeatherCity, true)
	})

	b.Register("mem.toggle_pins_ctx", func(string) {
		m := a.Hub.Memory
		m.SharePinsToAI = !m.SharePinsToAI
		m.save()
	})

	b.Register("mem.toggle_board_ctx", func(string) {
		m := a.Hub.Memory
		m.ShareBoardToAI = !m.ShareBoardToAI
		m.save()
	})

	b.Register("board.toggle_cluster", func(string) {
		b := a.Hub.Board
		b.ClusterActive = !b.ClusterActive
		if !b.ClusterActive {
			b.save()
		}
	})

	b.Register("board.toggle_auto", func(string) {
		a.Hub.Board.AutoLinksOn = !a.Hub.Board.AutoLinksOn
	})

	b.Register("board.toggle_lens", func(string) {
		a.Hub.Board.LensEnabled = !a.Hub.Board.LensEnabled
	})

	b.Register("board.toggle_bg", func(string) {
		a.Hub.Board.TransparentBG = !a.Hub.Board.TransparentBG
	})

}

func (a *OSMAvatar) execCustomHotkeyAction(action string) bool {
	if !strings.HasPrefix(action, "custom:") {
		return false
	}
	id := strings.TrimPrefix(action, "custom:")
	cfg := CurrentAppSettings().Hotkeys
	for _, c := range cfg.Custom {
		if c.ID == id {
			a.Actions.Execute(c.Steps)
			return true
		}
	}
	return false
}

// --- Режим живой записи нового хоткея и верхняя плашка управления ---

func (a *OSMAvatar) startHotkeyLearnMode() {
	if a.Actions == nil {
		return
	}
	a.Actions.StartRecording()
	a.pendingChatOpen = false
	a.pendingSettingsOpen = false
	if a.Settings.IsVisible() {
		a.pendingHubOpen = true
		a.Settings.StartClose()
	} else if !a.Hub.IsVisible() {
		a.openHubSmart()
	} else {
		a.bringToFront(layerHub)
	}
}

func (a *OSMAvatar) finishHotkeyLearnMode() {
	if a.Actions == nil || !a.Actions.HasRecordedAction() {
		return
	}
	steps, autoName := a.Actions.Finalize()
	if len(steps) == 0 {
		return
	}
	a.Settings.AddRecordedHotkey(steps, autoName)
	a.OpenSettings()
	winapi.FocusWindowWin(uintptr(rl.GetWindowHandle()))
}

func (a *OSMAvatar) cancelHotkeyLearnMode() {
	if a.Actions == nil {
		return
	}
	a.Actions.CancelRecording()
	a.Settings.ActiveMod = "keys"
	a.OpenSettings()
	winapi.FocusWindowWin(uintptr(rl.GetWindowHandle()))
}

func (a *OSMAvatar) actionRecordBarRects() (bar, undoBtn, saveBtn, cancelBtn rl.Rectangle) {
	w := minFloat(780, a.ScreenW-28)
	if w < 440 {
		w = 440
	}
	h := float32(48)
	x := (a.ScreenW - w) * 0.5
	y := float32(16)
	bar = rl.NewRectangle(x, y, w, h)
	btnH := float32(32)
	btnY := y + (h-btnH)*0.5
	cancelBtn = rl.NewRectangle(x+w-102, btnY, 92, btnH)
	saveBtn = rl.NewRectangle(cancelBtn.X-120, btnY, 112, btnH)
	undoBtn = rl.NewRectangle(saveBtn.X-42, btnY, 34, btnH)
	return
}

func (a *OSMAvatar) isOverActionRecordBar(x, y float32) bool {
	if !a.Actions.IsRecording() {
		return false
	}
	bar, _, _, _ := a.actionRecordBarRects()
	return rl.CheckCollisionPointRec(rl.NewVector2(x, y), bar)
}

func (a *OSMAvatar) handleActionRecordBarInput(mouse rl.Vector2) bool {
	if !a.Actions.IsRecording() {
		return false
	}
	bar, undoBtn, saveBtn, cancelBtn := a.actionRecordBarRects()
	if !rl.CheckCollisionPointRec(mouse, bar) {
		return false
	}
	if rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
		switch {
		case rl.CheckCollisionPointRec(mouse, cancelBtn):
			a.cancelHotkeyLearnMode()
		case rl.CheckCollisionPointRec(mouse, saveBtn):
			if a.Actions.HasRecordedAction() {
				a.finishHotkeyLearnMode()
			}
		case rl.CheckCollisionPointRec(mouse, undoBtn):
			a.Actions.UndoLastStep()
		}
	}
	return true
}

func (a *OSMAvatar) drawActionRecordBar() {
	if !a.Actions.IsRecording() {
		return
	}
	bar, undoBtn, saveBtn, cancelBtn := a.actionRecordBarRects()
	mouse := uiMousePos()
	hasSteps := a.Actions.HasRecordedAction()

	shadow := color.RGBA{2, 6, 18, 185}
	rl.DrawRectangleRounded(rl.NewRectangle(bar.X-3, bar.Y-2, bar.Width+6, bar.Height+6), 0.32, 8, shadow)

	bg := ColBG
	bg.A = 250
	rl.DrawRectangleRounded(bar, 0.32, 8, bg)
	rl.DrawRectangleRoundedLinesEx(bar, 0.32, 8, 1.8, colShredAmber)

	// Пульсирующая янтарная точка записи
	pulse := float32(0.55 + 0.45*math.Sin(rl.GetTime()*6.5))
	dotCol := colShredAmberBright
	dotCol.A = uint8(255 * pulse)
	rl.DrawCircleV(rl.NewVector2(bar.X+19, bar.Y+bar.Height*0.5), 5.4, dotCol)

	tag := "ЗАПИСЬ ХОТКЕЯ"
	if n := a.Actions.StepCount(); n > 0 {
		tag = fmt.Sprintf("ХОТКЕЙ [%d]", n)
	}
	const (
		tagFS = float32(14.5)
		sumFS = float32(14.0)
	)
	tagW := rl.MeasureTextEx(a.font, tag, tagFS, 0.5).X
	rl.DrawTextEx(a.font, tag, rl.NewVector2(bar.X+33, bar.Y+(bar.Height-tagFS)*0.5), tagFS, 0.5, colShredAmberBright)

	sumX := bar.X + 33 + tagW + 14
	sumMaxW := undoBtn.X - sumX - 12
	if sumMaxW > 50 {
		sumTxt := truncateToWidth(a.font, a.Actions.ActiveSummary(), sumFS, 0.45, sumMaxW)
		cSum := rl.White
		if !hasSteps {
			cSum = ColText
		}
		rl.DrawTextEx(a.font, sumTxt, rl.NewVector2(sumX, bar.Y+(bar.Height-sumFS)*0.5), sumFS, 0.45, cSum)
	}

	undoA := float32(1.0)
	if !hasSteps {
		undoA = 0.35
	}
	drawHubBtn(a.font, undoBtn, "<-", 13.0, false, false, mouse, undoA)

	saveA := float32(1.0)
	if !hasSteps {
		saveA = 0.4
	}
	drawHubBtn(a.font, saveBtn, "ЗАПИСАТЬ", 12.5, hasSteps, false, mouse, saveA)
	drawHubBtn(a.font, cancelBtn, "ОТМЕНА", 12.5, false, rl.CheckCollisionPointRec(mouse, cancelBtn), mouse, 1.0)
}
