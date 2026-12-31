package ui

import (
	"fmt"
	"image/color"
	"math"

	"osm/media"
	"osm/storage"
	"osm/winapi"

	rl "github.com/gen2brain/raylib-go/raylib"
)

const (
	dragNone     = 0
	dragAvatar   = 1
	dragHub      = 2
	dragSettings = 3

	layerAvatar   = 0
	layerHub      = 1
	layerBoard    = 2
	layerSettings = 3
)

type OSMAvatar struct {
	ScreenW float32
	ScreenH float32

	CenterX     float32
	CenterYBase float32

	animTime   float64
	beamState  int
	beamW      float32
	beamAlpha  float32
	maxBeamW   float32
	beamHeight float32
	chatBeam   HoloBeam

	dragMode        int
	dragStartCursor ScreenPoint
	dragStartTarget rl.Vector2

	wingTex             rl.Texture2D
	font                rl.Font
	Chat                *InvasiveChat
	Hub                 *HexagonHub
	Settings            *SettingsHub
	Capture             *ScreenCapture
	Actions             *ActionBus
	hotkeys             *winapi.GlobalHotkeyManager
	zOrder              []int // Порядок отрисовки от нижнего к верхнему (последний — поверх всех)
	pendingHubOpen      bool
	pendingChatOpen     bool
	pendingSettingsOpen bool
	clickThrough        bool
	shouldExit          bool
	life                avatarLifeState
}

func NewOSMAvatar(onCommand func(string)) *OSMAvatar {
	sw, sh := GetPrimaryScreenSize()
	winW, winH := sw, sh-1

	rl.SetConfigFlags(
		rl.FlagWindowTransparent |
			rl.FlagWindowUndecorated |
			rl.FlagWindowHidden,
	)

	rl.InitWindow(int32(winW), int32(winH), "OSM Avatar")
	rl.SetWindowPosition(0, 0)
	EnableWindowTransparency(rl.GetWindowHandle())
	rl.SetTargetFPS(60)
	rl.SetExitKey(0)

	InitAppTheme()

	font := loadConsolasFont()
	chat := NewInvasiveChat(font)
	chat.OnSend = onCommand

	spawnX := clampValFloat(float32(winW)-90, 95, float32(winW)-55)
	spawnY := clampValFloat(float32(winH)-138, 80, float32(winH)-85)

	a := &OSMAvatar{
		ScreenW:     float32(winW),
		ScreenH:     float32(winH),
		CenterX:     spawnX,
		CenterYBase: spawnY,
		maxBeamW:    125,
		beamHeight:  140,
		wingTex:     BuildWingTexture(),
		font:        font,
		Chat:        chat,
		zOrder:      []int{layerBoard, layerHub, layerSettings, layerAvatar},
	}
	a.initLife()

	a.Hub = NewHexagonHub(font, chat)
	a.Hub.ScreenW = a.ScreenW
	a.Hub.ScreenH = a.ScreenH
	a.Hub.OnFinishedClose = a.onHubClosed
	a.Chat.HoloScreenW = a.ScreenW
	a.Hub.OnBringBoardToFront = func() {
		a.bringToFront(layerBoard)
	}
	a.Hub.OnPlanTriggered = func(p storage.PlanItem) {
		a.Wake()
		if !a.Hub.IsVisible() && a.beamState == 0 {
			a.ToggleQuickChat(true)
		} else {
			winapi.FocusWindowWin(uintptr(rl.GetWindowHandle()))
		}
		// Если автоозвучка выключена — всё равно зачитываем запланированное напоминание
		if !a.Hub.TTS.IsEnabled() {
			a.Hub.TTS.SpeakMessage(len(a.Chat.History)-1, fmt.Sprintf("Напоминание на %s. %s", p.TimeString(), p.Text))
		}
	}

	a.Settings = NewSettingsHub(font)
	a.Settings.ScreenW = a.ScreenW
	a.Settings.ScreenH = a.ScreenH
	a.Settings.OnFinishedClose = a.onSettingsClosed
	a.Settings.OnSettingsChanged = a.syncFromAppSettings
	a.Settings.GetCoreSeed = func() string {
		return a.Hub.Core.Config.EncodeSeed()
	}
	a.Settings.ApplyCoreSeed = func(seed string) error {
		return a.Hub.Core.ApplySeedExternal(seed)
	}
	a.Settings.GetTTSConfig = func() media.TTSConfig {
		return a.Hub.TTS.CurrentConfig()
	}
	a.Settings.ApplyTTSConfig = func(cfg media.TTSConfig) {
		a.Hub.TTS.ApplyConfig(cfg)
		if !cfg.Enabled {
			a.Hub.TTS.Stop()
		}
	}
	a.Settings.DeleteTTSModel = func(id string) (string, error) {
		return a.Hub.TTS.DeleteModel(id)
	}
	a.Hub.TTS.WarmupAsync()

	a.Settings.TestTTS = func() {
		if a.Hub.TTS.IsPlayingMessage(-2) {
			a.Hub.TTS.Stop()
			return
		}
		a.Hub.TTS.SpeakMessage(-2, "Голос ОСМ проверен и готов к работе. Первая фраза стартует сразу, а следующая подготавливается в фоне.")
	}
	a.Settings.IsTestingTTS = func() bool {
		return a.Hub.TTS.IsPlayingMessage(-2)
	}
	a.Settings.GetVoiceConfig = func() media.VoiceConfig {
		return a.Hub.Voice.CurrentConfig()
	}
	a.Settings.ApplyVoiceConfig = func(cfg media.VoiceConfig) {
		a.Hub.Voice.ApplyConfig(cfg)
	}
	a.Settings.GetChatStats = func() (int, int) {
		return a.Hub.Memory.ChatStats()
	}
	a.Settings.OnClearChat = func() {
		if a.Hub.Memory.OnClearChat != nil {
			a.Hub.Memory.OnClearChat()
		}
	}
	a.Settings.OnRefreshWeather = func(city string) {
		a.Hub.Memory.Calendar.RefreshWeather(city, true)
	}
	a.Settings.OnOpenHubCore = func() {
		a.Hub.ActiveMod = "core"
		a.pendingHubOpen = true
		a.Settings.StartClose()
	}

	a.Actions = NewActionBus()
	a.Hub.Actions = a.Actions
	a.Hub.Core.Actions = a.Actions
	a.Hub.Sensor.Actions = a.Actions
	a.Hub.Memory.Actions = a.Actions
	a.Hub.Memory.Calendar.Actions = a.Actions
	a.Hub.Board.Actions = a.Actions
	a.Settings.Actions = a.Actions
	a.Settings.OnStartRecordHotkey = a.startHotkeyLearnMode
	a.registerBuiltinActions()

	a.hotkeys = winapi.NewGlobalHotkeyManager()
	a.Settings.IsHotkeyFailed = func(actionID string) bool {
		return a.hotkeys != nil && a.hotkeys.IsFailed(actionID)
	}
	a.syncHotkeysFromSettings()

	a.Capture = NewScreenCapture(font)
	a.Hub.Board.OnRequestCapture = func() {
		a.Capture.Start(a.ScreenW, a.ScreenH, func(imgPath string, w, h int) {
			a.Hub.Board.AddScreenshotCard(imgPath, w, h)
			a.bringToFront(layerBoard)
			a.Hub.MRI.PulseLobe(LobePerception, 0.9)
		})
	}

	a.Hub.Sensor.OnRequestAreaCapture = func() {
		a.Capture.Start(a.ScreenW, a.ScreenH, func(imgPath string, w, h int) {
			a.Hub.Sensor.SetScreenshot(imgPath, w, h)
			a.bringToFront(layerHub)
			a.Hub.MRI.PulseLobe(LobePerception, 0.95)
		})
	}
	a.Hub.Sensor.OnRequestFullCapture = func() {
		a.Capture.StartFullScreen(a.ScreenW, a.ScreenH, func(imgPath string, w, h int) {
			a.Hub.Sensor.SetScreenshot(imgPath, w, h)
			a.bringToFront(layerHub)
			a.Hub.MRI.PulseLobe(LobePerception, 0.95)
		})
	}
	a.Hub.Sensor.OnRequestRecordRegion = func() {
		a.Capture.StartRegion(a.ScreenW, a.ScreenH, a.Hub.Sensor.Recorder.Config.Region, func(reg RecordRegion) {
			a.Hub.Sensor.SetRecordRegion(reg)
			a.Hub.ActiveMod = "sens"
			a.Hub.Sensor.ActiveTab = "record"
			a.bringToFront(layerHub)
			a.Hub.MRI.PulseLobe(LobePerception, 0.85)
		})
	}
	a.Hub.Sensor.OnRequestRecordWindow = func() {
		a.Capture.StartWindowPick(a.ScreenW, a.ScreenH, func(win WindowInfo) {
			a.Hub.Sensor.SetRecordWindow(win)
			a.Hub.ActiveMod = "sens"
			a.Hub.Sensor.ActiveTab = "record"
			a.bringToFront(layerHub)
			a.Hub.MRI.PulseLobe(LobePerception, 0.85)
		})
	}

	a.clickThrough = true
	SetWindowClickThrough(rl.GetWindowHandle(), true)

	for i := 0; i < 2; i++ {
		rl.BeginDrawing()
		rl.ClearBackground(rl.Blank)
		rl.EndDrawing()
	}
	rl.ClearWindowState(rl.FlagWindowHidden)

	return a
}

// bringToFront поднимает выбранный элемент (Аватар, Хаб или Доску) поверх остальных
func (a *OSMAvatar) bringToFront(layer int) {
	if len(a.zOrder) > 0 && a.zOrder[len(a.zOrder)-1] == layer {
		return
	}
	next := make([]int, 0, len(a.zOrder))
	for _, l := range a.zOrder {
		if l != layer {
			next = append(next, l)
		}
	}
	next = append(next, layer)
	a.zOrder = next

	switch layer {
	case layerAvatar:
		a.Hub.SetFocused(false)
		a.Settings.SetFocused(false)
		a.Hub.Board.Unfocus()
	case layerHub:
		a.Chat.Focused = false
		a.Settings.SetFocused(false)
		a.Hub.Board.Unfocus()
	case layerSettings:
		a.Chat.Focused = false
		a.Hub.SetFocused(false)
		a.Hub.Board.Unfocus()
	case layerBoard:
		a.Chat.Focused = false
		a.Hub.SetFocused(false)
		a.Settings.SetFocused(false)
	}
}

func (a *OSMAvatar) layerContains(layer int, mx, my, eyeX, eyeY float32, chatRect rl.Rectangle) bool {
	pt := rl.NewVector2(mx, my)
	switch layer {
	case layerAvatar:
		if math.Hypot(float64(mx-(a.CenterX-18)), float64(my-(eyeY-5))) <= 82 {
			return true
		}
		if a.beamState != 0 && rl.CheckCollisionPointRec(pt, chatRect) {
			return true
		}
		holoAnchor := a.currentHoloAnchor(eyeX, eyeY)
		if holoR, ok := a.Chat.HoloRect(holoAnchor); ok && rl.CheckCollisionPointRec(pt, holoR) {
			return true
		}
		return false
	case layerHub:
		return a.Hub.IsVisible() && a.Hub.ContainsPoint(mx, my)
	case layerSettings:
		return a.Settings.IsVisible() && a.Settings.ContainsPoint(mx, my)
	case layerBoard:
		return a.Hub.Board.Open && a.Hub.Board.ContainsPoint(mx, my, a.ScreenW, a.ScreenH)
	}
	return false
}

func (a *OSMAvatar) onHubClosed() {
	if a.pendingSettingsOpen {
		a.pendingSettingsOpen = false
		a.openSettingsSmart()
		return
	}
	if a.pendingChatOpen {
		a.pendingChatOpen = false
		a.Chat.RotatePlaceholder()
		a.beamState = 1
		a.bringToFront(layerAvatar)
	}
}

func (a *OSMAvatar) onSettingsClosed() {
	if a.pendingHubOpen {
		a.pendingHubOpen = false
		a.openHubSmart()
		return
	}
	if a.pendingChatOpen {
		a.pendingChatOpen = false
		a.Chat.RotatePlaceholder()
		a.beamState = 1
		a.bringToFront(layerAvatar)
	}
}

func (a *OSMAvatar) OpenSettings() {
	a.Wake()
	a.pendingChatOpen = false
	a.pendingHubOpen = false
	if a.Settings.IsVisible() {
		a.bringToFront(layerSettings)
		return
	}
	if a.Hub.IsVisible() {
		a.pendingSettingsOpen = true
		a.Hub.StartClose()
		return
	}
	if a.beamState != 0 {
		a.pendingSettingsOpen = true
		if a.Chat.Expanded {
			a.Chat.Expanded = false
		}
		switch a.beamState {
		case 1, 2:
			a.beamState = 5
		case 3:
			a.beamState = 4
		}
		return
	}
	a.openSettingsSmart()
}

func (a *OSMAvatar) ToggleSettings() {
	if a.Settings.IsVisible() {
		a.pendingHubOpen = false
		a.pendingChatOpen = false
		a.Settings.StartClose()
		return
	}
	a.OpenSettings()
}

func (a *OSMAvatar) openSettingsSmart() {
	if a.Settings.IsVisible() {
		return
	}
	if cfg := CurrentAppSettings(); cfg.SettingsHexR >= 165 && cfg.SettingsHexR <= 340 {
		a.Settings.MainR = cfg.SettingsHexR
	} else {
		baseR := a.Hub.MainR
		if baseR < 245 {
			baseR = 245
		}
		a.Settings.MainR = clampValFloat(baseR, 165, 340)
	}
	a.Settings.PlaceNearAvatar(a.CenterX-18, a.CenterYBase+5, 82)
	a.Settings.StartOpen(a.Settings.Side, a.Settings.CenterX, a.Settings.CenterY)
	a.bringToFront(layerSettings)
}

func (a *OSMAvatar) requestHubToggle() {
	a.pendingChatOpen = false
	a.pendingSettingsOpen = false

	if a.Hub.IsVisible() {
		a.Hub.StartClose()
		return
	}

	if a.Settings.IsVisible() {
		a.pendingHubOpen = true
		a.Settings.StartClose()
		return
	}

	if a.beamState != 0 {
		a.pendingHubOpen = true
		if a.Chat.Expanded {
			a.Chat.Expanded = false
		}
		switch a.beamState {
		case 1, 2:
			a.beamState = 5
		case 3:
			a.beamState = 4
		}
		return
	}

	a.openHubSmart()
}

func (a *OSMAvatar) openHubSmart() {
	if a.Hub.IsVisible() {
		return
	}

	// (a.CenterX-18, a.CenterYBase+5) и радиус 82 — точный хитбокс аватара с крылом
	a.Hub.PlaceNearAvatar(a.CenterX-18, a.CenterYBase+5, 82)
	a.Hub.StartOpen(a.Hub.Side, a.Hub.CenterX, a.Hub.CenterY)
	a.bringToFront(layerHub)
}

func (a *OSMAvatar) Close() {
	if a.hotkeys != nil {
		a.hotkeys.Close()
	}
	a.Hub.Close()
	rl.UnloadTexture(a.wingTex)
	rl.UnloadFont(a.font)
	rl.CloseWindow()
}

func (a *OSMAvatar) syncHotkeysFromSettings() {
	if a.hotkeys == nil {
		return
	}
	cfg := CurrentAppSettings().Hotkeys
	if !cfg.Enabled {
		a.hotkeys.Apply(nil)
		return
	}
	var binds []winapi.HotkeyBinding
	for _, id := range storage.HotkeyActionOrder {
		combo := cfg.BindFor(id)
		if combo == "" || combo == storage.HotkeyDisabled {
			continue
		}
		binds = append(binds, winapi.HotkeyBinding{
			Action:   id,
			Combo:    combo,
			HoldMode: id == "push_to_talk" && cfg.Presets.VoiceHoldMode,
		})
	}
	for _, c := range cfg.Custom {
		if c.Combo == "" || c.Combo == storage.HotkeyDisabled || len(c.Steps) == 0 {
			continue
		}
		binds = append(binds, winapi.HotkeyBinding{
			Action: "custom:" + c.ID,
			Combo:  c.Combo,
		})
	}
	a.hotkeys.Apply(binds)
}

func (a *OSMAvatar) ToggleQuickChat(expandHistory bool) {
	a.Wake()
	a.pendingHubOpen = false
	a.pendingSettingsOpen = false
	if a.Hub.IsVisible() {
		a.pendingChatOpen = true
		a.Hub.StartClose()
		return
	}
	if a.Settings.IsVisible() {
		a.pendingChatOpen = true
		a.Settings.StartClose()
		return
	}
	if a.beamState == 0 {
		a.Chat.RotatePlaceholder()
		a.Chat.Expanded = expandHistory
		a.beamState = 1
		a.bringToFront(layerAvatar)
		winapi.FocusWindowWin(uintptr(rl.GetWindowHandle()))
	} else if a.beamState == 3 {
		if a.Chat.Expanded {
			a.Chat.Expanded = false
		}
		a.beamState = 4
	}
}

func (a *OSMAvatar) handleHotkeyScreenshot(action int, imgPath string, w, h int) {
	a.Hub.Sensor.ApplyHotkeyScreenshot(action, imgPath, w, h)
	a.Hub.MRI.PulseLobe(LobePerception, 0.95)
	if action == 2 {
		if !a.Hub.IsVisible() {
			a.openHubSmart()
		} else {
			a.bringToFront(layerHub)
		}
		winapi.FocusWindowWin(uintptr(rl.GetWindowHandle()))
	}
}

func (a *OSMAvatar) processGlobalHotkeys() {
	if a.hotkeys == nil || a.life.shuttingDown {
		return
	}
	a.hotkeys.SetPaused(a.Settings.IsCapturingHotkey() || a.Actions.IsRecording())
	presets := CurrentAppSettings().Hotkeys.Presets

	for _, ev := range a.hotkeys.Poll() {
		switch ev.Action {
		case "quick_chat":
			a.ToggleQuickChat(presets.QuickChatExpand)

		case "toggle_hub":
			a.Wake()
			a.requestHubToggle()
			winapi.FocusWindowWin(uintptr(rl.GetWindowHandle()))

		case "screenshot_area":
			a.Wake()
			a.Capture.StartWithInstant(a.ScreenW, a.ScreenH, presets.ShotAreaInstant, func(imgPath string, w, h int) {
				a.handleHotkeyScreenshot(presets.ShotAreaAction, imgPath, w, h)
			})

		case "screenshot_full":
			a.Wake()
			a.Capture.StartFullScreen(a.ScreenW, a.ScreenH, func(imgPath string, w, h int) {
				a.handleHotkeyScreenshot(presets.ShotFullAction, imgPath, w, h)
			})

		case "toggle_record":
			a.Wake()
			a.Hub.Sensor.ToggleRecordWithPreset(presets)

		case "push_to_talk":
			if presets.VoiceHoldMode {
				if !ev.Released {
					a.Wake()
					a.Hub.StartVoicePTT()
				} else {
					a.Hub.StopVoicePTT()
					if presets.VoiceOpenChat && !a.Hub.IsVisible() && a.beamState == 0 {
						a.ToggleQuickChat(true)
					}
				}
			} else if !ev.Released {
				a.Wake()
				wasRec := a.Hub.Voice.Recording
				a.Hub.ToggleVoice()
				if wasRec && presets.VoiceOpenChat && !a.Hub.IsVisible() && a.beamState == 0 {
					a.ToggleQuickChat(true)
				}
			}

		case "toggle_board":
			a.Wake()
			a.Hub.Board.ToggleOpen(a.ScreenW, a.ScreenH)
			if a.Hub.Board.Open {
				a.bringToFront(layerBoard)
				winapi.FocusWindowWin(uintptr(rl.GetWindowHandle()))
			}

		case "open_settings":
			a.ToggleSettings()
			winapi.FocusWindowWin(uintptr(rl.GetWindowHandle()))

		case "toggle_sleep":
			a.SetPower(!a.life.poweredOn)

		default:
			a.execCustomHotkeyAction(ev.Action)
		}
	}
}

func (a *OSMAvatar) Run() {
	for !a.shouldExit && !rl.WindowShouldClose() {
		a.update(rl.GetFrameTime())
		a.draw()
	}
}

func (a *OSMAvatar) RequestExit() {
	a.startShutdown()
}

func (a *OSMAvatar) updateClickThrough(eyeX, eyeY float32, chatRect rl.Rectangle) {
	if a.Capture.Active || a.dragMode != dragNone || a.Chat.IsInteracting() || a.Hub.IsInteracting() ||
		a.Settings.IsInteracting() || a.Hub.Board.IsInteracting() || a.Hub.Board.IsEditing() {
		if a.clickThrough {
			a.clickThrough = false
			SetWindowClickThrough(rl.GetWindowHandle(), false)
		}
		return
	}

	winPos := rl.GetWindowPosition()
	cur := GetGlobalCursorPos()
	mx := float32(cur.X) - winPos.X
	my := float32(cur.Y) - winPos.Y
	pt := rl.NewVector2(mx, my)

	overUI := false

	if math.Hypot(float64(mx-(a.CenterX-18)), float64(my-(eyeY-5))) <= 82 {
		overUI = true
	}

	if !overUI && a.beamState != 0 {
		padRect := rl.NewRectangle(chatRect.X-6, chatRect.Y-6, chatRect.Width+12, chatRect.Height+12)
		if rl.CheckCollisionPointRec(pt, padRect) {
			overUI = true
		}
	}
	if !overUI {
		holoAnchor := a.currentHoloAnchor(eyeX, eyeY)
		if holoR, ok := a.Chat.HoloRect(holoAnchor); ok {
			padHolo := rl.NewRectangle(holoR.X-4, holoR.Y-4, holoR.Width+8, holoR.Height+8)
			if rl.CheckCollisionPointRec(pt, padHolo) {
				overUI = true
			}
		}
	}

	if !overUI && a.Hub.ContainsPoint(mx, my) {
		overUI = true
	}

	if !overUI && a.Settings.ContainsPoint(mx, my) {
		overUI = true
	}

	if !overUI && a.isOverActionRecordBar(mx, my) {
		overUI = true
	}

	if !overUI && a.Hub.Board.ContainsPoint(mx, my, a.ScreenW, a.ScreenH) {
		overUI = true
	}

	wantPass := !overUI
	if wantPass != a.clickThrough {
		a.clickThrough = wantPass
		SetWindowClickThrough(rl.GetWindowHandle(), wantPass)
	}
}

func (a *OSMAvatar) chatOpensUpward() bool {
	return a.CenterYBase+10+a.beamHeight+48 > a.ScreenH-48
}

func (a *OSMAvatar) currentChatRect(eyeX float32) rl.Rectangle {
	if a.chatOpensUpward() {
		return a.Chat.GetRect(eyeX, a.CenterYBase-84, a.beamW*2, a.ScreenW, true)
	}
	beamBottomY := a.CenterYBase + 10 + a.beamHeight
	return a.Chat.GetRect(eyeX, beamBottomY, a.beamW*2, a.ScreenW, false)
}

func (a *OSMAvatar) currentHoloAnchor(eyeX, eyeY float32) rl.Rectangle {
	if a.beamState != 0 {
		return a.currentChatRect(eyeX)
	}
	return rl.NewRectangle(eyeX-124, a.CenterYBase-78, 248, 36)
}

func (a *OSMAvatar) update(dt float32) {
	if !a.life.shuttingDown {
		a.Hub.TickBackground(dt)
		a.processGlobalHotkeys()
	}

	step := dt * 30.0
	prevHoverY := float32(math.Sin(a.animTime) * 8.0)
	winPos := rl.GetWindowPosition()
	curPos := GetGlobalCursorPos()
	curLocalX := float32(curPos.X) - winPos.X
	curLocalY := float32(curPos.Y) - winPos.Y
	mouseOverAvatar := math.Hypot(float64(curLocalX-(a.CenterX-18)), float64(curLocalY-(a.CenterYBase+prevHoverY+5))) <= 82

	a.animTime += float64(dt) * 1.4 * float64(a.stepHoverSpeed(dt, mouseOverAvatar))

	hoverY := float32(math.Sin(a.animTime) * 8.0)
	eyeX := a.CenterX - 25
	eyeY := a.CenterYBase + hoverY + 10
	a.updateLife(dt, eyeX, eyeY)
	chatRect := a.currentChatRect(eyeX)

	if a.life.shuttingDown {
		a.stepChatBeam(step)
		a.Chat.stepAnimations(dt, chatRect, false)
		a.Chat.stepHologram(dt, chatRect, false)
		if a.Hub.IsVisible() {
			a.Hub.Update(dt, true)
		}
		if a.Settings.IsVisible() {
			a.Settings.Update(dt, true)
		}
		if !a.clickThrough {
			a.clickThrough = true
			SetWindowClickThrough(rl.GetWindowHandle(), true)
		}
		return
	}

	a.updateClickThrough(eyeX, eyeY, chatRect)

	if a.Capture.Active {
		a.Capture.Update(a.ScreenW, a.ScreenH)
		return
	}

	if !rl.IsWindowFocused() {
		a.Chat.Focused = false
		a.Hub.SetFocused(false)
		a.Settings.SetFocused(false)
		a.Hub.Board.Unfocus()
	}

	mouse := uiMousePos()

	// 1. Анимация ЛКМ-чата, автономной голограммы и физика доски крутятся плавно
	a.stepChatBeam(step)
	chatRect = a.currentChatRect(eyeX)
	if a.beamState == 0 {
		holoAllowed := !(a.Hub.IsVisible() && a.Hub.ActiveMod == "")
		a.Chat.stepHologram(dt, a.currentHoloAnchor(eyeX, eyeY), holoAllowed)
	}

	// 2. Если уже тянем Аватар или Хаб — продолжаем перетаскивание без переключения слоёв
	if a.dragMode != dragNone {
		if a.Hub.Board.Open {
			a.Hub.Board.Update(dt, a.ScreenW, a.ScreenH, true)
		}
		if a.Hub.IsVisible() {
			a.Hub.Update(dt, true)
		}
		if a.Settings.IsVisible() {
			a.Settings.Update(dt, true)
		}
		a.stepWindowDrag()
		return
	}

	if a.handleActionRecordBarInput(mouse) {
		return
	}

	// 3. При любом новом клике мыши поднимаем наверх тот слой, в который реально попали
	anyInteracting := a.Chat.IsInteracting() || a.Hub.IsInteracting() || a.Settings.IsInteracting() || a.Hub.Board.IsInteracting()
	anyPress := rl.IsMouseButtonPressed(rl.MouseButtonLeft) ||
		rl.IsMouseButtonPressed(rl.MouseButtonRight) ||
		rl.IsMouseButtonPressed(rl.MouseButtonMiddle)

	if anyPress && !anyInteracting {
		for i := len(a.zOrder) - 1; i >= 0; i-- {
			layer := a.zOrder[i]
			if a.layerContains(layer, mouse.X, mouse.Y, eyeX, eyeY, chatRect) {
				a.bringToFront(layer)
				break
			}
		}
	}

	// 4. Раздаём ввод строго сверху вниз по Z-порядку (верхний слой перехватывает клики, колесо и Esc)
	consumed := false
	mouseCovered := false
	distToEye := float32(math.Hypot(float64(mouse.X-eyeX), float64(mouse.Y-eyeY)))

	orderSnap := make([]int, len(a.zOrder))
	copy(orderSnap, a.zOrder)

	for i := len(orderSnap) - 1; i >= 0; i-- {
		layer := orderSnap[i]
		hit := a.layerContains(layer, mouse.X, mouse.Y, eyeX, eyeY, chatRect)
		blocked := consumed || mouseCovered

		switch layer {
		case layerBoard:
			if a.Hub.Board.Open {
				if a.Hub.Board.Update(dt, a.ScreenW, a.ScreenH, blocked) {
					consumed = true
				}
			}

		case layerHub:
			if a.Hub.IsVisible() {
				hubConsumed := a.Hub.Update(dt, blocked)
				if !blocked && !hubConsumed && hit && rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
					a.dragMode = dragHub
					a.dragStartCursor = GetGlobalCursorPos()
					a.dragStartTarget = rl.NewVector2(a.Hub.CenterX, a.Hub.CenterY)
					hubConsumed = true
				}
				if hubConsumed {
					consumed = true
				}
			}

		case layerSettings:
			if a.Settings.IsVisible() {
				setConsumed := a.Settings.Update(dt, blocked)
				if !blocked && !setConsumed && hit && rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
					a.dragMode = dragSettings
					a.dragStartCursor = GetGlobalCursorPos()
					a.dragStartTarget = rl.NewVector2(a.Settings.CenterX, a.Settings.CenterY)
					setConsumed = true
				}
				if setConsumed {
					consumed = true
				}
			}

		case layerAvatar:
			if !blocked {
				if a.handleIndicatorInput(mouse, a.CenterX, a.CenterYBase+hoverY) {
					consumed = true
				}
				if !consumed && a.beamState != 0 {
					if rl.IsKeyPressed(rl.KeyEscape) {
						a.pendingHubOpen = false
						if a.Chat.Expanded {
							a.Chat.Expanded = false
						}
						switch a.beamState {
						case 1, 2:
							a.beamState = 5
						case 3:
							a.beamState = 4
						}
						consumed = true
					} else if a.Chat.Update(chatRect, true) {
						a.resetOSMIdle()
						consumed = true
					}
				} else if !consumed && rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
					holoAnchor := a.currentHoloAnchor(eyeX, eyeY)
					if panel, ok := a.Chat.HoloRect(holoAnchor); ok && rl.CheckCollisionPointRec(mouse, panel) {
						if rl.CheckCollisionPointRec(mouse, a.Chat.holoCloseRect(panel)) {
							a.Chat.holoDismissed = true
						} else {
							a.ToggleQuickChat(true)
						}
						consumed = true
					}
				}

				if !consumed && rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
					switch {
					case distToEye <= 18:
						a.resetOSMIdle()
						if !a.life.poweredOn {
							a.SetPower(true)
							consumed = true
							break
						}
						a.pendingHubOpen = false
						a.pendingSettingsOpen = false
						if a.Hub.IsVisible() {
							a.pendingChatOpen = true
							a.Hub.StartClose()
						} else if a.Settings.IsVisible() {
							a.pendingChatOpen = true
							a.Settings.StartClose()
						} else if a.beamState == 0 {
							a.Chat.RotatePlaceholder()
							a.beamState = 1
							a.bringToFront(layerAvatar)
						} else if a.beamState == 3 {
							if a.Chat.Expanded {
								a.Chat.Expanded = false
							}
							a.beamState = 4
						}
						consumed = true

					case math.Hypot(float64(mouse.X-(a.CenterX-18)), float64(mouse.Y-(eyeY-5))) <= 82:
						a.resetOSMIdle()
						a.dragMode = dragAvatar
						a.dragStartCursor = GetGlobalCursorPos()
						a.dragStartTarget = rl.NewVector2(a.CenterX, a.CenterYBase)
						consumed = true
					}
				}

				if !consumed && rl.IsMouseButtonPressed(rl.MouseButtonRight) && distToEye <= 35 {
					a.Wake()
					a.requestHubToggle()
					consumed = true
				}

				if !consumed && rl.IsMouseButtonPressed(rl.MouseButtonMiddle) && distToEye <= 35 {
					a.Wake()
					a.ToggleSettings()
					consumed = true
				}
			}
		}

		if hit {
			mouseCovered = true
		}
	}
}

func (a *OSMAvatar) stepChatBeam(step float32) {
	if a.Hub.IsVisible() || a.Settings.IsVisible() {
		return
	}
	dt := step / 30.0

	switch a.beamState {
	case 1:
		a.beamW += 14.0 * step
		a.beamAlpha = 205.0
		if a.beamW >= a.maxBeamW {
			a.beamW = a.maxBeamW
			a.beamState = 2
			a.Chat.Focused = true
		}
	case 2:
		a.beamAlpha -= 16.0 * step
		if a.beamAlpha <= 0 {
			a.beamAlpha = 0
			a.beamState = 3
			a.chatBeam.Reset()
		}
	case 4:
		a.beamAlpha += 20.0 * step
		if a.beamAlpha >= 205.0 {
			a.beamAlpha = 205.0
			a.beamState = 5
		}
	case 5:
		a.beamW -= 16.0 * step
		if a.beamW <= 0 {
			a.beamW = 0
			a.beamState = 0
			a.Chat.Focused = false
			a.chatBeam.Reset()
			if a.pendingSettingsOpen {
				a.pendingSettingsOpen = false
				a.openSettingsSmart()
				return
			}
			if a.pendingHubOpen {
				a.pendingHubOpen = false
				a.openHubSmart()
				return
			}
		}
	}

	if a.beamState == 1 || a.beamState == 2 || a.beamState == 4 || a.beamState == 5 {
		a.chatBeam.Update(dt, true, 1.2)
	}
}

func (a *OSMAvatar) drawChatBeam(eyeX, eyeY float32, chatRect rl.Rectangle) {
	targetHW := chatRect.Width * 0.5
	if targetHW <= 1 || a.beamAlpha <= 1 {
		return
	}
	targetCX := chatRect.X + targetHW
	targetY := chatRect.Y
	if a.chatOpensUpward() {
		targetY = chatRect.Y + chatRect.Height
	}
	edgeA := rl.NewVector2(targetCX-targetHW, targetY)
	edgeB := rl.NewVector2(targetCX+targetHW, targetY)
	a.chatBeam.Draw(rl.NewVector2(eyeX, eyeY), edgeA, edgeB, activeBeamColor(), clamp01f(a.beamAlpha/205.0), true)
}

func (a *OSMAvatar) stepWindowDrag() {
	if !rl.IsMouseButtonDown(rl.MouseButtonLeft) {
		a.dragMode = dragNone
		return
	}

	cur := GetGlobalCursorPos()
	dx := float32(cur.X - a.dragStartCursor.X)
	dy := float32(cur.Y - a.dragStartCursor.Y)

	if a.dragMode == dragAvatar {
		nx := clampValFloat(a.dragStartTarget.X+dx, 95, a.ScreenW-55)
		ny := clampValFloat(a.dragStartTarget.Y+dy, 80, a.ScreenH-85)
		a.CenterX = nx
		a.CenterYBase = ny
	} else if a.dragMode == dragHub {
		reachX, reachY, _ := a.Hub.ClusterExtents()
		const pad = 12.0
		a.Hub.CenterX = clampHubAxis(a.dragStartTarget.X+dx, reachX+pad, a.ScreenW-reachX-pad)
		a.Hub.CenterY = clampHubAxis(a.dragStartTarget.Y+dy, reachY+pad, a.ScreenH-reachY-pad)
	} else if a.dragMode == dragSettings {
		reachX, reachY, _ := a.Settings.ClusterExtents()
		const pad = 12.0
		a.Settings.CenterX = clampHubAxis(a.dragStartTarget.X+dx, reachX+pad, a.ScreenW-reachX-pad)
		a.Settings.CenterY = clampHubAxis(a.dragStartTarget.Y+dy, reachY+pad, a.ScreenH-reachY-pad)
	}
}

func (a *OSMAvatar) drawAvatarLayer(centerX, centerY, eyeX, eyeY float32) {
	chatRect := a.currentChatRect(eyeX)
	if !a.Hub.IsVisible() && !a.Settings.IsVisible() && (a.beamState == 1 || a.beamState == 2 || a.beamState == 4 || a.beamState == 5) {
		a.drawChatBeam(eyeX+a.life.pupilOffX, eyeY+a.life.pupilOffY, chatRect)
	}

	wt := activeWingTintColor()
	wingTint := color.RGBA{wt.R, wt.G, wt.B, uint8(255 * a.avatarFadeAlpha())}
	rl.DrawTextureV(a.wingTex, rl.NewVector2(centerX-wingOriginX, centerY-wingOriginY), wingTint)

	a.drawAvatarEye(eyeX, eyeY)
	a.drawAvatarIndicators(centerX, centerY)

	a.Chat.HoloOrigin = rl.NewVector2(eyeX+a.life.pupilOffX, eyeY+a.life.pupilOffY)
	a.Chat.hasHoloOrigin = true
	if !a.Hub.IsVisible() && !a.Settings.IsVisible() && a.beamState != 0 {
		a.Chat.Draw(chatRect)
	} else if a.beamState == 0 && !(a.Hub.IsVisible() && a.Hub.ActiveMod == "") {
		a.Chat.DrawStandaloneHologram(a.currentHoloAnchor(eyeX, eyeY))
	}
}

func (a *OSMAvatar) draw() {
	rl.BeginDrawing()
	rl.ClearBackground(rl.Blank)

	if a.Capture.IsHidingOverlay() {
		rl.EndDrawing()
		return
	}
	if a.Capture.Active {
		a.Capture.Draw(a.ScreenW, a.ScreenH)
		rl.EndDrawing()
		return
	}

	hoverY := float32(math.Sin(a.animTime) * 8.0)
	centerX := a.CenterX
	centerY := a.CenterYBase + hoverY
	eyeX := centerX - 25
	eyeY := centerY + 10

	// Рисуем строго от нижнего слоя к верхнему (последний кликнутый — поверх остальных)
	rl.SetBlendFactorsSeparate(0x0302, 0x0303, 1, 0x0303, 0x8006, 0x8006)
	rl.BeginBlendMode(rl.BlendCustomSeparate)
	a.drawRecordBoundsOverlay()
	for _, layer := range a.zOrder {
		switch layer {
		case layerBoard:
			if a.Hub.Board.Open {
				a.Hub.Board.Draw(a.ScreenW, a.ScreenH)
			}
		case layerHub:
			if a.Hub.IsVisible() {
				a.Hub.DrawBeam(eyeX+a.life.pupilOffX, eyeY+a.life.pupilOffY)
				a.Hub.DrawBody()
			}
		case layerSettings:
			if a.Settings.IsVisible() {
				a.Settings.DrawBeam(eyeX+a.life.pupilOffX, eyeY+a.life.pupilOffY)
				a.Settings.DrawBody()
			}
		case layerAvatar:
			a.drawAvatarLayer(centerX, centerY, eyeX, eyeY)
		}
	}
	a.drawRecordCountdownOverlay()
	a.drawActionRecordBar()
	rl.EndBlendMode()

	rl.EndDrawing()
}

// drawRecordBoundsOverlay рисует тонкую рамку строго снаружи записываемой области/окна.
func (a *OSMAvatar) drawRecordBoundsOverlay() {
	isRec := a.Hub.Sensor.Recorder.IsRecording()
	isCD := a.Hub.Sensor.IsCountingDown()
	if !isRec && !isCD {
		return
	}
	r, targeted := a.Hub.Sensor.ActiveRecordRect(a.ScreenW, a.ScreenH)
	if !targeted || r.Width < 16 || r.Height < 16 {
		return
	}

	pulse := float32(0.65 + 0.35*math.Sin(rl.GetTime()*5.5))
	col := colCloseRed
	if isCD {
		col = colBrightCyan
	}
	col.A = uint8(220 * pulse)

	// Сдвиг наружу на 2 px, чтобы сама рамка не попадала в кадр ddagrab
	outer := rl.NewRectangle(r.X-2, r.Y-2, r.Width+4, r.Height+4)
	rl.DrawRectangleLinesEx(outer, 2.0, col)
}

// drawRecordCountdownOverlay рисует крупный обратный отсчёт перед стартом записи.
func (a *OSMAvatar) drawRecordCountdownOverlay() {
	if !a.Hub.Sensor.IsCountingDown() {
		return
	}
	rem := a.Hub.Sensor.CountdownRemaining()
	sec := int(math.Ceil(rem))
	if sec < 1 {
		sec = 1
	}

	r, _ := a.Hub.Sensor.ActiveRecordRect(a.ScreenW, a.ScreenH)
	cx := clampValFloat(r.X+r.Width*0.5, 90, a.ScreenW-90)
	cy := clampValFloat(r.Y+r.Height*0.5, 70, a.ScreenH-70)

	boxW, boxH := float32(138), float32(94)
	box := rl.NewRectangle(cx-boxW*0.5, cy-boxH*0.5, boxW, boxH)
	rl.DrawRectangleRounded(box, 0.24, 8, color.RGBA{8, 16, 34, 225})
	rl.DrawRectangleRoundedLinesEx(box, 0.24, 8, 1.5, colBrightCyan)

	hdr := "ЗАПИСЬ ЧЕРЕЗ"
	hw := rl.MeasureTextEx(a.font, hdr, 10.5, 0.5).X
	rl.DrawTextEx(a.font, hdr, rl.NewVector2(cx-hw*0.5, box.Y+12), 10.5, 0.5, ColMuted)

	numStr := fmt.Sprintf("%d", sec)
	nw := rl.MeasureTextEx(a.font, numStr, 46, 1.0).X
	rl.DrawTextEx(a.font, numStr, rl.NewVector2(cx-nw*0.5, box.Y+28), 46, 1.0, colBrightCyan)

	// Полоска доли текущей секунды
	frac := float32(rem - math.Floor(rem))
	if frac <= 0.001 {
		frac = 1.0
	}
	barW := boxW - 28
	barX := box.X + 14
	barY := box.Y + boxH - 12
	rl.DrawRectangleRounded(rl.NewRectangle(barX, barY, barW, 3.5), 0.5, 4, ColLine)
	rl.DrawRectangleRounded(rl.NewRectangle(barX, barY, barW*frac, 3.5), 0.5, 4, colBrightCyan)
}

func loadConsolasFont() rl.Font {
	ranges := [][2]rune{
		{0x0020, 0x007E}, // Базовая латиница и ASCII
		{0x00A0, 0x017F}, // Латиница-1 и расширенная («», °, ±, ×, ÷, §, диакритика)
		{0x0400, 0x04FF}, // Вся кириллица (русский, украинский і/ї/є/ґ и др.)
		{0x2010, 0x2049}, // Тире, кавычки, маркеры, многоточие …
		{0x20A0, 0x20CF}, // Валюты (€, ₴, ₽, £, ¥)
		{0x2100, 0x214F}, // Спецсимволы (№, ™, ℃)
		{0x2190, 0x21FF}, // Стрелки (← ↑ → ↓ ⇒)
		{0x2200, 0x22FF}, // Математика (≈, ≠, ≤, ≥, ∞, √, ∑)
		{0x2500, 0x25FF}, // Рамки, блоки (▌, █) и геометрические фигуры (▲ ▼ ▶ ●)
		{0x2600, 0x26FF}, // Символы (★, ⚠, ⚡, ♪)
		{0x2700, 0x27BF}, // Значки (✓, ✔, ✕, ✗)
	}
	var runes []rune
	for _, rg := range ranges {
		for r := rg[0]; r <= rg[1]; r++ {
			runes = append(runes, r)
		}
	}

	font := rl.LoadFontEx(`C:\Windows\Fonts\consola.ttf`, 24, runes)
	rl.SetTextureFilter(font.Texture, rl.FilterBilinear)
	return font
}
