package ui

import (
	"image/color"
	"math"
	"math/rand"
	"strings"

	rl "github.com/gen2brain/raylib-go/raylib"
)

const (
	OverlayModeHideFullscreen = "hide_fullscreen" // Поверх всех обычных окон, прячется в играх/видео
	OverlayModeSmart          = "smart"           // Аватар поверх, Хаб/Доска уступают окнам
	OverlayModeAlwaysTop      = "always_top"      // Всегда поверх всех окон
	OverlayModeNormal         = "normal"          // Обычное окно

	avatarEyeTrackRadius = 260.0        // Радиус слежения за мышкой вокруг глаза
	avatarMouseIdleSec   = float32(3.0) // Через сколько секунд простоя мыши начинается осмотр стола

	avatarIndNone     = -1
	avatarIndGreen    = 0 // Верхний: пульс системы / запись
	avatarIndActivity = 1 // Средний: многоцветный индикатор активности
	avatarIndPower    = 2 // Нижний: красная кнопка вкл/выкл (ЛКМ) и выход (ПКМ)

	avatarTipNone = 0
	avatarTipInd  = 1 // Карточка 3-х индикаторов
	avatarTipEye  = 2 // Карточка глаза

	deskEvtNone           = 0
	deskEvtWindowSwitch   = 1
	deskEvtTyping         = 2
	deskEvtFullscreenGame = 3
)

// AvatarConfig — корешок настроек аватара и режима «поверх всех окон» (для будущего окна настроек).
type AvatarConfig struct {
	OverlayMode     string  `json:"overlay_mode"`      // hide_fullscreen | smart | always_top | normal
	StartSleeping   bool    `json:"start_sleeping"`    // Запуск в спящем режиме
	AutoSleepSec    float32 `json:"auto_sleep_sec"`    // Автосон при бездействии (сек; 0 = выкл)
	TooltipDelaySec float32 `json:"tooltip_delay_sec"` // Задержка удержания мыши перед показом подсказки
}

func DefaultAvatarConfig() AvatarConfig {
	return AvatarConfig{
		OverlayMode:     OverlayModeHideFullscreen,
		StartSleeping:   true,
		AutoSleepSec:    300.0,
		TooltipDelaySec: 1.15,
	}
}

func (c *AvatarConfig) Normalize() {
	switch strings.ToLower(strings.TrimSpace(c.OverlayMode)) {
	case OverlayModeHideFullscreen, OverlayModeSmart, OverlayModeAlwaysTop, OverlayModeNormal:
		c.OverlayMode = strings.ToLower(strings.TrimSpace(c.OverlayMode))
	default:
		c.OverlayMode = OverlayModeHideFullscreen
	}
	if c.AutoSleepSec < 0 {
		c.AutoSleepSec = 0
	}
	if c.TooltipDelaySec < 0.1 || c.TooltipDelaySec > 5.0 {
		c.TooltipDelaySec = 1.15
	}
}

func AvatarOverlayModeOptions() []string {
	return []string{
		OverlayModeHideFullscreen,
		OverlayModeSmart,
		OverlayModeAlwaysTop,
		OverlayModeNormal,
	}
}

type avatarLifeState struct {
	cfg AvatarConfig

	poweredOn  bool
	eyePower   float32 // 0.0 (выкл/сон) .. 1.0 (активна)
	osmIdleSec float32
	hoverSpeed float32

	// Плавное выключение ОСМ (анимация сна + растворение)
	shuttingDown  bool
	shutdownFade  float32
	shutdownTimer float32

	// Z-порядок окна и детектор полноэкранных игр/видео
	curWinLayer     int
	fsPollAccum     float32
	fullscreenBlock bool

	// Живой взгляд и случайный осмотр рабочего стола
	pupilOffX     float32
	pupilOffY     float32
	roamTargetX   float32
	roamTargetY   float32
	roamHoldTimer float32

	// Отслеживание мыши и событий рабочего стола
	lastCursor    ScreenPoint
	cursorInit    bool
	cursorIdleSec float32
	lastInputTick uint32
	inputTickInit bool

	eventPollAccum float32
	lastFgHWND     uintptr
	lastFgTitle    string
	activeEvent    int
	eventTimer     float32
	typingTimer    float32
	fullscreenApp  bool
	eventGlanceX   float32
	eventGlanceY   float32

	// Пульсация глаза под озвучку и получение ответа ИИ
	speechSmooth float32
	speakingNow  bool
	lastChatLen  int
	chatLenInit  bool
	aiReplyTimer float32

	// Наведение на индикаторы / глаз и проекционная подсказка с задержкой удержания
	hoveredInd     int
	hoveredEye     bool
	lastHoveredInd int

	tipPendingKind int
	tipShownKind   int
	tipDelayAccum  float32
	tipAnim        float32
	tipBeam        HoloBeam
	beamSrcOffX    float32
	beamSrcOffY    float32
	beamSrcInit    bool
}

func loadAvatarConfig() AvatarConfig {
	app := CurrentAppSettings()
	cfg := AvatarConfig{
		OverlayMode:     app.Avatar.OverlayMode,
		StartSleeping:   app.Avatar.StartSleeping,
		AutoSleepSec:    app.Avatar.AutoSleepSec,
		TooltipDelaySec: app.Avatar.TooltipDelaySec,
	}
	cfg.Normalize()
	return cfg
}

func saveAvatarConfig(cfg AvatarConfig) {
	cfg.Normalize()
	app := CurrentAppSettings()
	app.Avatar.OverlayMode = cfg.OverlayMode
	app.Avatar.StartSleeping = cfg.StartSleeping
	app.Avatar.AutoSleepSec = cfg.AutoSleepSec
	app.Avatar.TooltipDelaySec = cfg.TooltipDelaySec
	_ = SaveAndApplyAppSettings(app)
}

func (a *OSMAvatar) syncFromAppSettings() {
	a.life.cfg = loadAvatarConfig()
	a.syncWindowOverlayLayer()
	a.syncHotkeysFromSettings()
}

func (a *OSMAvatar) CurrentAvatarConfig() AvatarConfig {
	a.life.cfg.Normalize()
	return a.life.cfg
}

func (a *OSMAvatar) ApplyAvatarConfig(cfg AvatarConfig) {
	cfg.Normalize()
	a.life.cfg = cfg
	saveAvatarConfig(cfg)
	a.syncWindowOverlayLayer()
}

func (a *OSMAvatar) SetOverlayMode(mode string) {
	cfg := a.CurrentAvatarConfig()
	cfg.OverlayMode = mode
	a.ApplyAvatarConfig(cfg)
}

func (a *OSMAvatar) initLife() {
	cfg := loadAvatarConfig()
	startOn := !cfg.StartSleeping
	startPower := float32(0.0)
	startHover := float32(0.0)
	if startOn {
		startPower = 1.0
		startHover = 1.0
	}

	a.life = avatarLifeState{
		cfg:            cfg,
		poweredOn:      startOn,
		eyePower:       startPower,
		hoverSpeed:     startHover,
		shutdownFade:   1.0,
		curWinLayer:    -1,
		roamHoldTimer:  1.5,
		hoveredInd:     avatarIndNone,
		lastHoveredInd: avatarIndPower,
	}
}

func (a *OSMAvatar) startShutdown() {
	if a.life.shuttingDown {
		return
	}
	a.life.shuttingDown = true
	a.life.shutdownFade = 1.0
	a.life.shutdownTimer = 0
	a.dragMode = dragNone
	a.pendingHubOpen = false
	a.pendingChatOpen = false
	a.pendingSettingsOpen = false
	a.dismissTooltips()
	a.life.hoveredInd = avatarIndNone
	a.life.hoveredEye = false

	if a.Capture.Active {
		a.Capture.Cancel()
	}
	if a.Hub.Board.Open {
		a.Hub.Board.Close()
	}
	a.Hub.Player.Stop()
	a.Hub.TTS.Stop()
	a.SetPower(false)
}

func (a *OSMAvatar) avatarFadeAlpha() float32 {
	if !a.life.shuttingDown {
		return 1.0
	}
	t := clamp01f(a.life.shutdownFade)
	return t * t * (3.0 - 2.0*t)
}

// Wake пробуждает ОСМ из спящего режима (например, при обращении или команде).
func (a *OSMAvatar) Wake() {
	if a.life.shuttingDown {
		return
	}
	a.life.osmIdleSec = 0
	if !a.life.poweredOn {
		a.SetPower(true)
	}
}

// SetPower мягко включает или выключает (усыпляет) аватар ОСМ.
func (a *OSMAvatar) SetPower(on bool) {
	if a.life.shuttingDown && on {
		return
	}
	a.life.osmIdleSec = 0
	if a.life.poweredOn == on {
		return
	}
	a.life.poweredOn = on
	if on {
		a.Hub.MRI.PulseAll()
		return
	}

	// При выключении аккуратно сворачиваем активные окна ОСМ
	a.pendingHubOpen = false
	a.pendingChatOpen = false
	a.pendingSettingsOpen = false
	a.Hub.TTS.Stop()
	if a.Hub.IsVisible() {
		a.Hub.StartClose()
	}
	if a.Settings.IsVisible() {
		a.Settings.StartClose()
	}
	if a.beamState != 0 {
		a.Chat.Expanded = false
		switch a.beamState {
		case 1, 2:
			a.beamState = 5
		case 3:
			a.beamState = 4
		}
	}
}

func (a *OSMAvatar) IsSleeping() bool {
	return !a.life.poweredOn
}

func (a *OSMAvatar) resetOSMIdle() {
	a.life.osmIdleSec = 0
}

func (a *OSMAvatar) dismissTooltips() {
	a.life.tipPendingKind = avatarTipNone
	a.life.tipDelayAccum = 0
}

func (a *OSMAvatar) stepHoverSpeed(dt float32, mouseOverAvatar bool) float32 {
	if dt > 0.05 {
		dt = 0.05
	}
	target := float32(1.0)
	if !a.life.poweredOn || mouseOverAvatar {
		target = 0.0
	}

	rate := float32(9.5)
	if target > 0.5 {
		rate = 5.5
	}
	a.life.hoverSpeed += (target - a.life.hoverSpeed) * clamp01f(dt*rate)
	if target == 0 && a.life.hoverSpeed < 0.005 {
		a.life.hoverSpeed = 0
	}
	return a.life.hoverSpeed
}

// syncWindowOverlayLayer управляет режимом «поверх всех окон» с учётом выбранного режима и фуллскрин-игр/видео.
func (a *OSMAvatar) syncWindowOverlayLayer() {
	wantLayer := WinLayerTopmost

	switch {
	case a.Capture.Active || a.Hub.Sensor.IsCountingDown():
		wantLayer = WinLayerTopmost

	case a.life.cfg.OverlayMode == OverlayModeAlwaysTop:
		wantLayer = WinLayerTopmost

	case a.life.cfg.OverlayMode == OverlayModeNormal:
		wantLayer = WinLayerNormal

	case a.life.cfg.OverlayMode == OverlayModeSmart:
		if a.life.fullscreenBlock {
			wantLayer = WinLayerBehind
		} else if (a.Hub.IsVisible() || a.Settings.IsVisible() || a.Hub.Board.Open) && !rl.IsWindowFocused() {
			wantLayer = WinLayerNormal
		} else {
			wantLayer = WinLayerTopmost
		}

	default:
		if a.life.fullscreenBlock {
			wantLayer = WinLayerBehind
		} else {
			wantLayer = WinLayerTopmost
		}
	}

	if wantLayer != a.life.curWinLayer {
		a.life.curWinLayer = wantLayer
		SetWindowLayerWin(rl.GetWindowHandle(), wantLayer)
	}
}

// indicatorPositions возвращает экранные координаты трёх индикаторов вдоль правой дуги крыла.
func (a *OSMAvatar) indicatorPositions(centerX, centerY float32) [3]rl.Vector2 {
	return [3]rl.Vector2{
		{X: centerX + 11, Y: centerY + 2}, // 0: Зелёный (система / запись)
		{X: centerX + 8, Y: centerY + 16}, // 1: Многоцветный (активность)
		{X: centerX + 1, Y: centerY + 29}, // 2: Красный (вкл/выкл и выход)
	}
}

func (a *OSMAvatar) hitTestIndicator(mouse rl.Vector2, centerX, centerY float32) int {
	pts := a.indicatorPositions(centerX, centerY)
	bestIdx := avatarIndNone
	bestDist := 9.5
	for i := 0; i < 3; i++ {
		d := math.Hypot(float64(mouse.X-pts[i].X), float64(mouse.Y-pts[i].Y))
		if d <= bestDist {
			bestDist = d
			bestIdx = i
		}
	}
	return bestIdx
}

func (a *OSMAvatar) isPointCoveredAboveAvatar(x, y float32) bool {
	if a.dragMode != dragNone || a.Capture.Active {
		return true
	}
	for i := len(a.zOrder) - 1; i >= 0; i-- {
		layer := a.zOrder[i]
		if layer == layerAvatar {
			return false
		}
		switch layer {
		case layerHub:
			if a.Hub.IsVisible() && a.Hub.ContainsPoint(x, y) {
				return true
			}
		case layerSettings:
			if a.Settings.IsVisible() && a.Settings.ContainsPoint(x, y) {
				return true
			}
		case layerBoard:
			if a.Hub.Board.Open && a.Hub.Board.ContainsPoint(x, y, a.ScreenW, a.ScreenH) {
				return true
			}
		}
	}
	return false
}

func (a *OSMAvatar) handleIndicatorInput(mouse rl.Vector2, centerX, centerY float32) bool {
	idx := a.hitTestIndicator(mouse, centerX, centerY)
	a.life.hoveredInd = idx
	if idx == avatarIndNone {
		return false
	}

	if idx == avatarIndPower {
		if rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
			a.SetPower(!a.life.poweredOn)
			return true
		}
		if rl.IsMouseButtonPressed(rl.MouseButtonRight) {
			a.RequestExit()
			return true
		}
	}
	return false
}

func (a *OSMAvatar) updateLife(dt, eyeX, eyeY float32) {
	if dt > 0.05 {
		dt = 0.05
	}
	l := &a.life

	// 0. Проверяем полноэкранные игры/видео (работает даже во сне) и обновляем Z-слой окна
	l.fsPollAccum += dt
	if l.curWinLayer == -1 || l.fsPollAccum >= 0.25 {
		l.fsPollAccum = 0
		l.fullscreenBlock = IsFullscreenGameOrVideoActive(rl.GetWindowHandle())
	}
	a.syncWindowOverlayLayer()

	// 1. Плавное разгорание / затухание глаза
	targetPower := float32(0)
	if l.poweredOn {
		targetPower = 1
	}
	if l.eyePower < targetPower {
		l.eyePower += dt * 1.65
		if l.eyePower > 1 {
			l.eyePower = 1
		}
	} else if l.eyePower > targetPower {
		l.eyePower -= dt * 1.45
		if l.eyePower < 0 {
			l.eyePower = 0
		}
	}

	// 2. Пульсация глаза в ритм озвучки (TTS)
	rawSpeech, speaking := a.Hub.TTS.SpeechPulse()
	l.speakingNow = speaking
	if speaking {
		l.osmIdleSec = 0
		if !l.poweredOn {
			a.SetPower(true)
		}
	}
	spLerp := clamp01f(dt * 18.0)
	l.speechSmooth += (rawSpeech - l.speechSmooth) * spLerp
	if !speaking && l.speechSmooth < 0.01 {
		l.speechSmooth = 0
	}

	// 2.1. Получение ответа от ИИ и печать голограммы
	curChatLen := len(a.Chat.History)
	if !l.chatLenInit {
		l.lastChatLen = curChatLen
		l.chatLenInit = true
	} else {
		if curChatLen > l.lastChatLen {
			for i := l.lastChatLen; i < curChatLen; i++ {
				if a.Chat.History[i].Sender == "ОСМ" {
					l.aiReplyTimer = 2.6
					l.osmIdleSec = 0
				}
			}
		}
		l.lastChatLen = curChatLen
	}
	if l.aiReplyTimer > 0 {
		l.aiReplyTimer -= dt
		if l.aiReplyTimer < 0 {
			l.aiReplyTimer = 0
		}
	}
	holoTyping := !a.Chat.Expanded && a.Chat.holoAlpha > 0.05 && int(a.Chat.holoVisible) < len(a.Chat.holoFullRunes)
	if holoTyping && l.aiReplyTimer < 0.35 {
		l.aiReplyTimer = 0.35
	}

	// 3. Автоуход в спящий режим при долгом бездействии
	busy := a.Chat.IsThinking() || speaking ||
		a.Hub.Voice.Recording || a.Hub.Sensor.Recorder.IsRecording() || a.Hub.Sensor.IsCountingDown() ||
		a.Hub.IsVisible() || a.Settings.IsVisible() || a.Hub.Board.Open || a.beamState != 0 || a.Capture.Active || a.dragMode != dragNone

	if busy {
		l.osmIdleSec = 0
	} else if l.poweredOn && l.cfg.AutoSleepSec > 0 {
		l.osmIdleSec += dt
		if l.osmIdleSec >= l.cfg.AutoSleepSec {
			a.SetPower(false)
		}
	}

	// 4. Движение мыши и таймер простоя курсора
	cur := GetGlobalCursorPos()
	winPos := rl.GetWindowPosition()
	localX := float32(cur.X) - winPos.X
	localY := float32(cur.Y) - winPos.Y

	if !l.cursorInit {
		l.lastCursor = cur
		l.cursorInit = true
	}
	cursorMoved := cur.X != l.lastCursor.X || cur.Y != l.lastCursor.Y
	if cursorMoved {
		l.cursorIdleSec = 0
		l.lastCursor = cur
	} else {
		l.cursorIdleSec += dt
	}

	// 5. Наведение на индикаторы и глаз + задержка удержания перед показом подсказки
	centerY := eyeY - 10
	uiOverlayOpen := a.Hub.IsVisible() || a.Settings.IsVisible() || a.beamState != 0
	if l.shuttingDown || a.isPointCoveredAboveAvatar(localX, localY) {
		l.hoveredInd = avatarIndNone
		l.hoveredEye = false
	} else {
		l.hoveredInd = a.hitTestIndicator(rl.NewVector2(localX, localY), a.CenterX, centerY)
		l.hoveredEye = !uiOverlayOpen &&
			l.hoveredInd == avatarIndNone &&
			math.Hypot(float64(localX-eyeX), float64(localY-eyeY)) <= 18.5
	}

	curTipTarget := avatarTipNone
	switch {
	case l.hoveredInd != avatarIndNone:
		curTipTarget = avatarTipInd
		l.lastHoveredInd = l.hoveredInd
	case l.hoveredEye:
		curTipTarget = avatarTipEye
	}

	if curTipTarget == avatarTipEye &&
		(rl.IsMouseButtonPressed(rl.MouseButtonLeft) || rl.IsMouseButtonPressed(rl.MouseButtonRight)) {
		l.tipDelayAccum = 0
		l.tipPendingKind = avatarTipNone
		if l.tipShownKind == avatarTipEye {
			l.tipAnim = 0
			l.tipShownKind = avatarTipNone
		}
		curTipTarget = avatarTipNone
	}

	wasHidden := l.tipAnim <= 0.01
	prevKind := l.tipShownKind

	delay := l.cfg.TooltipDelaySec
	if delay < 0.1 {
		delay = 1.15
	}

	if curTipTarget != avatarTipNone {
		if curTipTarget == l.tipShownKind && l.tipAnim > 0.05 {
			l.tipPendingKind = curTipTarget
			l.tipDelayAccum = delay
			l.tipAnim += dt * 8.5
			if l.tipAnim > 1 {
				l.tipAnim = 1
			}
		} else {
			if curTipTarget != l.tipPendingKind {
				l.tipPendingKind = curTipTarget
				l.tipDelayAccum = 0
			} else {
				l.tipDelayAccum += dt
			}

			if l.tipDelayAccum >= delay {
				l.tipShownKind = curTipTarget
				l.tipAnim += dt * 8.5
				if l.tipAnim > 1 {
					l.tipAnim = 1
				}
			} else if l.tipAnim > 0 {
				l.tipAnim -= dt * 7.5
				if l.tipAnim <= 0 {
					l.tipAnim = 0
					l.tipShownKind = avatarTipNone
				}
			}
		}
	} else {
		l.tipPendingKind = avatarTipNone
		l.tipDelayAccum = 0
		l.tipAnim -= dt * 7.5
		if l.tipAnim <= 0 {
			l.tipAnim = 0
			l.tipShownKind = avatarTipNone
		}
	}

	// Для глаза точка старта всегда строго на самом глазе/зрачке; между 3 диодами луч скользит плавно
	var tgtOffX, tgtOffY float32
	if l.tipShownKind == avatarTipEye {
		tgtOffX = (eyeX + l.pupilOffX) - a.CenterX
		tgtOffY = (eyeY + l.pupilOffY) - centerY
	} else {
		activeIdx := l.lastHoveredInd
		if activeIdx < 0 || activeIdx > 2 {
			activeIdx = avatarIndPower
		}
		pts := a.indicatorPositions(a.CenterX, centerY)
		tgtOffX = pts[activeIdx].X - a.CenterX
		tgtOffY = pts[activeIdx].Y - centerY
	}

	if !l.beamSrcInit || wasHidden || l.tipShownKind != prevKind || l.tipShownKind == avatarTipEye {
		l.beamSrcOffX = tgtOffX
		l.beamSrcOffY = tgtOffY
		l.beamSrcInit = true
	} else {
		k := clamp01f(dt * 18.0)
		l.beamSrcOffX += (tgtOffX - l.beamSrcOffX) * k
		l.beamSrcOffY += (tgtOffY - l.beamSrcOffY) * k
	}

	if l.tipAnim > 0.01 {
		l.tipBeam.Update(dt, l.tipAnim > 0.08, 0.55)
	} else {
		l.tipBeam.Reset()
	}

	// 6. Мониторинг событий на рабочем столе (только когда ОСМ включена)
	if l.poweredOn {
		a.pollDesktopEvents(dt, eyeX, eyeY, cursorMoved)
	} else {
		l.eventTimer = 0
		l.typingTimer = 0
		l.activeEvent = deskEvtNone
	}

	// 7. Расчёт целевой точки взгляда зрачка
	speakingActive := a.Chat.IsThinking() || l.speakingNow || l.speechSmooth > 0.03 || l.aiReplyTimer > 0
	var targetX, targetY float32
	switch {
	case !l.poweredOn || l.eyePower < 0.99 || speakingActive:
		// Во сне, при переходе питания и во время ответа/озвучки глаз смотрит ровно вперёд
		targetX, targetY = 0, 0

	case a.Hub.IsVisible():
		dx := float64(a.Hub.CenterX - eyeX)
		dy := float64(a.Hub.CenterY - eyeY)
		ang := math.Atan2(dy, dx)
		targetX = float32(math.Cos(ang) * 7.5)
		targetY = float32(math.Sin(ang) * 7.5)

	case a.Settings.IsVisible():
		dx := float64(a.Settings.CenterX - eyeX)
		dy := float64(a.Settings.CenterY - eyeY)
		ang := math.Atan2(dy, dx)
		targetX = float32(math.Cos(ang) * 7.5)
		targetY = float32(math.Sin(ang) * 7.5)

	case a.beamState != 0:
		if a.chatOpensUpward() {
			targetX, targetY = 0, -8
		} else {
			targetX, targetY = 0, 8
		}

	default:
		dx := float64(localX - eyeX)
		dy := float64(localY - eyeY)
		distToMouse := math.Hypot(dx, dy)

		if distToMouse <= avatarEyeTrackRadius && l.cursorIdleSec < avatarMouseIdleSec {
			ang := math.Atan2(dy, dx)
			dist := math.Min(8.0, distToMouse*0.05)
			targetX = float32(math.Cos(ang) * dist)
			targetY = float32(math.Sin(ang) * dist)
		} else if l.eventTimer > 0 || l.typingTimer > 0 {
			targetX = l.eventGlanceX
			targetY = l.eventGlanceY
		} else {
			l.roamHoldTimer -= dt
			if l.roamHoldTimer <= 0 {
				a.pickRandomDesktopGaze(eyeX, eyeY)
			}
			targetX = l.roamTargetX
			targetY = l.roamTargetY
		}
	}

	gazeSpeed := dt * 9.5
	if !l.poweredOn || l.eyePower < 0.99 || speakingActive {
		gazeSpeed = dt * 8.0
	}
	if gazeSpeed > 1 {
		gazeSpeed = 1
	}
	l.pupilOffX += (targetX - l.pupilOffX) * gazeSpeed
	l.pupilOffY += (targetY - l.pupilOffY) * gazeSpeed

	// 8. Завершение выключения после анимации сна
	if l.shuttingDown {
		l.shutdownTimer += dt
		sleepDone := l.eyePower <= 0.01 && !a.Hub.IsVisible() && !a.Settings.IsVisible() && a.beamState == 0 && l.tipAnim <= 0.02
		if sleepDone {
			l.shutdownFade -= dt * 3.4
			if l.shutdownFade <= 0 {
				l.shutdownFade = 0
				a.shouldExit = true
			}
		} else if l.shutdownTimer >= 2.2 {
			a.shouldExit = true
		}
	}
}

func (a *OSMAvatar) pickRandomDesktopGaze(eyeX, eyeY float32) {
	l := &a.life

	if rand.Float32() < 0.20 {
		l.roamTargetX = 0
		l.roamTargetY = 0
		l.roamHoldTimer = 0.8 + rand.Float32()*1.2
		return
	}

	marginX := a.ScreenW * 0.08
	marginY := a.ScreenH * 0.08
	lookX := marginX + rand.Float32()*(a.ScreenW-marginX*2)
	lookY := marginY + rand.Float32()*(a.ScreenH-marginY*2)

	dx := float64(lookX - eyeX)
	dy := float64(lookY - eyeY)
	ang := math.Atan2(dy, dx)
	dist := 2.8 + rand.Float64()*4.7

	l.roamTargetX = float32(math.Cos(ang) * dist)
	l.roamTargetY = float32(math.Sin(ang) * dist)
	l.roamHoldTimer = 1.0 + rand.Float32()*2.4
}

func (a *OSMAvatar) pollDesktopEvents(dt, eyeX, eyeY float32, cursorMoved bool) {
	l := &a.life

	if l.eventTimer > 0 {
		l.eventTimer -= dt
		if l.eventTimer <= 0 {
			l.eventTimer = 0
			if l.typingTimer <= 0 {
				l.activeEvent = deskEvtNone
			}
		}
	}
	if l.typingTimer > 0 {
		l.typingTimer -= dt
		if l.typingTimer <= 0 {
			l.typingTimer = 0
			if l.eventTimer <= 0 {
				l.activeEvent = deskEvtNone
			}
		}
	}

	tick := GetLastInputTick()
	if !l.inputTickInit {
		l.lastInputTick = tick
		l.inputTickInit = true
	} else if tick != l.lastInputTick {
		l.lastInputTick = tick
		if !cursorMoved && !rl.IsWindowFocused() {
			l.typingTimer = 0.75
			if l.eventTimer <= 0 {
				l.activeEvent = deskEvtTyping
			}
		}
	}

	l.eventPollAccum += dt
	if l.eventPollAccum < 0.25 {
		return
	}
	l.eventPollAccum = 0

	hwnd, title, wx, wy, ww, wh, ok := GetForegroundWindowInfo()
	selfHWND := uintptr(rl.GetWindowHandle())
	if !ok || hwnd == 0 || hwnd == selfHWND {
		l.fullscreenApp = false
		return
	}

	isFull := l.fullscreenBlock
	l.fullscreenApp = isFull

	winPos := rl.GetWindowPosition()
	targetSX := float32(wx) + float32(ww)*0.5 - winPos.X
	targetSY := float32(wy) + minFloat(float32(wh)*0.28, 180) - winPos.Y
	ang := math.Atan2(float64(targetSY-eyeY), float64(targetSX-eyeX))

	if hwnd != l.lastFgHWND || (title != "" && title != l.lastFgTitle) {
		prevInit := l.lastFgHWND != 0
		l.lastFgHWND = hwnd
		l.lastFgTitle = title
		if prevInit {
			l.eventGlanceX = float32(math.Cos(ang) * 7.2)
			l.eventGlanceY = float32(math.Sin(ang) * 7.2)
			l.eventTimer = 1.45
			if isFull {
				l.activeEvent = deskEvtFullscreenGame
			} else {
				l.activeEvent = deskEvtWindowSwitch
			}
			a.Hub.MRI.PulseLobe(LobePerception, 0.32)
		}
	} else if l.typingTimer > 0 {
		l.eventGlanceX = float32(math.Cos(ang) * 6.0)
		l.eventGlanceY = float32(math.Sin(ang) * 6.0)
	}
}

func (a *OSMAvatar) drawAvatarEye(eyeX, eyeY float32) {
	l := &a.life
	p := clamp01f(l.eyePower)
	pEase := easeOutCubic(p)
	fade := a.avatarFadeAlpha()

	rl.DrawCircleV(rl.NewVector2(eyeX, eyeY), 18, color.RGBA{15, 23, 42, uint8(255 * fade)})

	ringBase := activeEyeRingColor()
	innerBase := activeEyeInnerColor()
	outerBase := activeEyeOuterColor()

	ringCol := color.RGBA{
		R: uint8(30 + float32(int(ringBase.R)-30)*pEase),
		G: uint8(41 + float32(int(ringBase.G)-41)*pEase),
		B: uint8(59 + float32(int(ringBase.B)-59)*pEase),
		A: uint8(255 * fade),
	}
	if l.speechSmooth > 0.03 && p > 0.5 {
		boost := l.speechSmooth
		ringCol = color.RGBA{
			R: uint8(clampValFloat(float32(ringCol.R)+boost*95, 0, 255)),
			G: uint8(clampValFloat(float32(ringCol.G)+boost*95, 0, 255)),
			B: uint8(clampValFloat(float32(ringCol.B)+boost*95, 0, 255)),
			A: uint8(255 * fade),
		}
	}
	rl.DrawRing(rl.NewVector2(eyeX, eyeY), 17, 19, 0, 360, 48, ringCol)

	if p <= 0.015 {
		rl.DrawCircleV(rl.NewVector2(eyeX, eyeY), 5, color.RGBA{22, 32, 52, uint8(180 * fade)})
		return
	}

	speech := l.speechSmooth * pEase

	if speech > 0.03 {
		rl.DrawCircleV(
			rl.NewVector2(eyeX, eyeY),
			16.2,
			color.RGBA{innerBase.R, innerBase.G, innerBase.B, uint8(52 * speech * fade)},
		)
		rl.DrawRing(
			rl.NewVector2(eyeX, eyeY),
			15.2,
			16.8,
			0, 360, 40,
			color.RGBA{innerBase.R, innerBase.G, innerBase.B, uint8(145 * speech * fade)},
		)
	}

	pupilX := eyeX + l.pupilOffX
	pupilY := eyeY + l.pupilOffY

	pupilR := 5.0 + 3.0*pEase
	alpha := uint8(255 * pEase * pEase * fade)
	innerCol := color.RGBA{
		R: uint8(clampValFloat(float32(innerBase.R)+speech*95, 0, 255)),
		G: uint8(clampValFloat(float32(innerBase.G)+speech*95, 0, 255)),
		B: uint8(clampValFloat(float32(innerBase.B)+speech*95, 0, 255)),
		A: alpha,
	}
	outerCol := color.RGBA{outerBase.R, outerBase.G, outerBase.B, alpha}
	rl.DrawCircleGradient(rl.NewVector2(pupilX, pupilY), pupilR, innerCol, outerCol)

	if speech > 0.03 {
		coreR := 1.8 + 4.0*speech
		rl.DrawCircleV(
			rl.NewVector2(pupilX, pupilY),
			coreR,
			color.RGBA{224, 242, 254, uint8(190 * speech * fade)},
		)
	}
}

func (a *OSMAvatar) drawAvatarIndicators(centerX, centerY float32) {
	pts := a.indicatorPositions(centerX, centerY)
	now := rl.GetTime()
	p := easeOutCubic(a.life.eyePower)
	isRec := a.Hub.Sensor.Recorder.IsRecording() || a.Hub.Sensor.IsCountingDown() || a.Hub.Voice.Recording

	// --- 0. Верхний (зелёный): системный пульс / запись экрана и голоса ---
	var greenCol color.RGBA
	greenGlow := float32(0)
	if p > 0.05 {
		if isRec {
			blink := float32(0.5 + 0.5*math.Sin(now*9.0))
			greenCol = color.RGBA{34, 211, 138, uint8((165 + 90*blink) * p)}
			greenGlow = (0.45 + 0.55*blink) * p
		} else {
			wave := math.Sin(now * 2.4)
			blink := float32(0)
			if wave > 0.35 {
				blink = float32((wave - 0.35) / 0.65)
			}
			greenCol = color.RGBA{
				R: uint8(16 + 18*blink),
				G: uint8(95 + 135*blink),
				B: uint8(65 + 65*blink),
				A: uint8((155 + 100*blink) * p),
			}
			greenGlow = blink * 0.55 * p
		}
	} else {
		greenCol = color.RGBA{30, 41, 59, 175}
	}

	// --- 1. Средний (многоцветный): индикатор активности ---
	var actCol color.RGBA
	actGlow := float32(0)
	actStatus := "Ожидание"
	if p > 0.05 {
		switch {
		case a.Chat.IsThinking():
			pulse := float32(0.5 + 0.5*math.Sin(now*7.5))
			actCol = color.RGBA{245, 158, 11, uint8((180 + 75*pulse) * p)}
			actGlow = (0.5 + 0.5*pulse) * p
			actStatus = "ИИ думает..."
		case a.life.speakingNow:
			s := a.life.speechSmooth
			actCol = color.RGBA{
				R: uint8(245 + 10*s),
				G: uint8(158 + 42*s),
				B: uint8(11 + 32*s),
				A: uint8((175 + 80*s) * p),
			}
			actGlow = (0.4 + 0.6*s) * p
			actStatus = "Озвучка речи"
		case a.life.aiReplyTimer > 0:
			pulse := float32(0.5 + 0.5*math.Sin(now*6.0))
			actCol = color.RGBA{245, 158, 11, uint8((180 + 70*pulse) * p)}
			actGlow = (0.35 + 0.4*pulse) * clamp01f(a.life.aiReplyTimer/0.6) * p
			actStatus = "Ответ ИИ"
		case a.life.typingTimer > 0:
			// Спокойная телеметрия набора текста (бирюзово-голубой ритм, не уведомление)
			cadence := float32(0.45 + 0.55*(0.5+0.5*math.Sin(now*13.0)))
			actCol = color.RGBA{34, 211, 238, uint8((145 + 85*cadence) * p)}
			actGlow = 0.32 * cadence * p
			actStatus = "Ввод текста"
		case a.life.activeEvent == deskEvtWindowSwitch:
			actCol = color.RGBA{56, 189, 248, uint8(225 * p)}
			actGlow = 0.45 * p
			actStatus = "Смена окна/вкладки"
		case a.life.fullscreenApp:
			pulse := float32(0.5 + 0.5*math.Sin(now*3.0))
			actCol = color.RGBA{129, 140, 248, uint8((170 + 70*pulse) * p)}
			actGlow = (0.35 + 0.35*pulse) * p
			actStatus = "Полноэкранный режим"
		default:
			mri := a.Hub.MRI.TotalActivity()
			if mri > 0.25 {
				actCol = color.RGBA{56, 189, 248, uint8(230 * p)}
				actGlow = clamp01f(mri) * 0.6 * p
				actStatus = "Активность ядра"
			} else {
				actCol = color.RGBA{14, 165, 233, uint8(170 * p)}
				actGlow = 0.2 * p
			}
		}
	} else {
		actCol = color.RGBA{30, 41, 59, 175}
		actStatus = "Спящий режим"
	}

	// --- 2. Нижний (красный): кнопка вкл/выкл и быстрый выход ---
	var pwrCol color.RGBA
	pwrGlow := float32(0)
	if a.life.poweredOn {
		pwrCol = color.RGBA{244, 63, 94, 250}
		pwrGlow = 0.55
		if a.life.hoveredInd == avatarIndPower {
			pwrCol = color.RGBA{255, 92, 118, 255}
			pwrGlow = 0.9
		}
	} else {
		breath := float32(0.35 + 0.65*(0.5+0.5*math.Sin(now*1.8)))
		pwrCol = color.RGBA{
			R: uint8(110 + 95*breath),
			G: uint8(22 + 18*breath),
			B: uint8(35 + 22*breath),
			A: 240,
		}
		pwrGlow = 0.25 * breath
		if a.life.hoveredInd == avatarIndPower {
			pwrCol = color.RGBA{244, 63, 94, 255}
			pwrGlow = 0.8
		}
	}

	cols := [3]color.RGBA{greenCol, actCol, pwrCol}
	glows := [3]float32{greenGlow, actGlow, pwrGlow}
	radii := [3]float32{3.2, 3.4, 4.2}

	fade := a.avatarFadeAlpha()
	for i := 0; i < 3; i++ {
		pt := pts[i]
		r := radii[i]
		if a.life.hoveredInd == i {
			r += 0.25
		}

		if glows[i] > 0.04 {
			haloCol := cols[i]
			haloCol.A = uint8(72 * glows[i] * fade)
			rl.DrawCircleV(pt, r+2.2, haloCol)

			ringCol := cols[i]
			ringCol.A = uint8(145 * glows[i] * fade)
			rl.DrawRing(pt, r+0.3, r+1.0, 0, 360, 24, ringCol)
		}

		ledCol := cols[i]
		ledCol.A = uint8(float32(ledCol.A) * fade)
		rl.DrawCircleV(pt, r, ledCol)
	}

	if a.life.tipAnim > 0.01 {
		switch a.life.tipShownKind {
		case avatarTipInd:
			a.drawIndicatorHoloCard(centerX, centerY, cols, isRec, actStatus)
		case avatarTipEye:
			a.drawEyeHoloCard(centerX, centerY)
		}
	}
}

type holoTipRow struct {
	text   string
	dotCol color.RGBA
	hot    bool
}

func (a *OSMAvatar) drawIndicatorHoloCard(centerX, centerY float32, cols [3]color.RGBA, isRec bool, actStatus string) {
	l := &a.life

	activeIdx := l.hoveredInd
	if activeIdx == avatarIndNone {
		activeIdx = l.lastHoveredInd
	}
	if activeIdx < 0 || activeIdx > 2 {
		activeIdx = avatarIndPower
	}

	sensorRow := "Сенсоры: активны"
	if !l.poweredOn {
		sensorRow = "Сенсоры: пауза (сон)"
	} else if isRec {
		sensorRow = "Сенсоры: запись (REC)"
	}
	actRow := "Активность: " + actStatus
	pwrRow := "Питание: ЛКМ сон • ПКМ выход"
	if !l.poweredOn {
		pwrRow = "Питание: ЛКМ вкл • ПКМ выход"
	}

	dotCols := cols
	if !l.poweredOn {
		dotCols[0] = color.RGBA{100, 116, 139, 220}
		dotCols[1] = color.RGBA{100, 116, 139, 220}
	}

	accent := cols[activeIdx]
	if !l.poweredOn && activeIdx != avatarIndPower {
		accent = ColBorder
	}

	rows := []holoTipRow{
		{text: sensorRow, dotCol: dotCols[0], hot: activeIdx == 0},
		{text: actRow, dotCol: dotCols[1], hot: activeIdx == 1},
		{text: pwrRow, dotCol: dotCols[2], hot: activeIdx == 2},
	}

	a.drawProjectedHoloCard(centerX, centerY, "ОСМ • ИНДИКАТОРЫ", accent, rows)
}

func (a *OSMAvatar) drawEyeHoloCard(centerX, centerY float32) {
	l := &a.life

	var lmbText, rmbText string
	if !l.poweredOn {
		lmbText = "ЛКМ: разбудить ОСМ"
		rmbText = "ПКМ: разбудить и открыть хаб"
	} else {
		if a.beamState != 0 {
			lmbText = "ЛКМ: свернуть быстрый чат"
		} else {
			lmbText = "ЛКМ: быстрый чат"
		}
		if a.Hub.IsVisible() {
			rmbText = "ПКМ: закрыть шестигранный хаб"
		} else {
			rmbText = "ПКМ: шестигранный хаб"
		}
	}

	accent := colBrightCyan
	if !l.poweredOn {
		accent = ColBorder
	}

	rows := []holoTipRow{
		{text: lmbText, dotCol: colBrightCyan, hot: true},
		{text: rmbText, dotCol: ColBorder, hot: false},
		{text: "СКМ: окно настроек ОСМ", dotCol: colBrightCyan, hot: false},
		{text: "Крыло: перетащить аватар", dotCol: color.RGBA{148, 163, 184, 240}, hot: false},
	}

	a.drawProjectedHoloCard(centerX, centerY, "ОСМ • ГЛАЗ", accent, rows)
}

func (a *OSMAvatar) drawProjectedHoloCard(centerX, centerY float32, header string, accent color.RGBA, rows []holoTipRow) {
	l := &a.life
	ease := easeOutCubic(l.tipAnim)

	const (
		hdrSize  = float32(10.5)
		rowSize  = float32(12.5)
		rowSpace = float32(0.5)
		rowH     = float32(25.0)
	)

	maxTextW := rl.MeasureTextEx(a.font, header, hdrSize, 0.5).X
	for _, r := range rows {
		if w := rl.MeasureTextEx(a.font, r.text, rowSize, rowSpace).X; w > maxTextW {
			maxTextW = w
		}
	}
	cardW := maxFloat(236, maxTextW+38)
	cardH := float32(33) + float32(len(rows))*rowH

	const gap = float32(24)
	wingL := centerX - 85
	wingR := centerX + 32
	wingT := centerY - 55
	wingB := centerY + 78

	const (
		sideRight = 0
		sideAbove = 1
		sideLeft  = 2
		sideBelow = 3
	)

	chatUp := a.beamState != 0 && a.chatOpensUpward()
	side := sideRight
	switch {
	case wingR+gap+cardW <= a.ScreenW-10:
		side = sideRight
	case !chatUp && wingT-gap-cardH >= 10:
		side = sideAbove
	case wingL-gap-cardW >= 10:
		side = sideLeft
	case wingT-gap-cardH >= 10:
		side = sideAbove
	default:
		side = sideBelow
	}

	var bx, by float32
	slide := (1.0 - ease) * 10.0
	switch side {
	case sideRight:
		bx = wingR + gap - slide
		by = clampValFloat(centerY+14-cardH*0.5, 10, a.ScreenH-cardH-10)
	case sideAbove:
		bx = clampValFloat(centerX-cardW+28, 10, a.ScreenW-cardW-10)
		by = wingT - gap - cardH + slide
	case sideLeft:
		bx = clampValFloat(wingL-gap-cardW+slide, 10, a.ScreenW-cardW-10)
		by = clampValFloat(centerY+14-cardH*0.5, 10, a.ScreenH-cardH-10)
	case sideBelow:
		bx = clampValFloat(centerX-cardW*0.5, 10, a.ScreenW-cardW-10)
		by = clampValFloat(wingB+gap-slide, 10, a.ScreenH-cardH-10)
	}
	card := rl.NewRectangle(bx, by, cardW, cardH)

	src := rl.NewVector2(centerX+l.beamSrcOffX, centerY+l.beamSrcOffY)

	var edgeA, edgeB rl.Vector2
	switch side {
	case sideRight:
		edgeA = rl.NewVector2(card.X, card.Y+12)
		edgeB = rl.NewVector2(card.X, card.Y+card.Height-12)
	case sideLeft:
		edgeA = rl.NewVector2(card.X+card.Width, card.Y+12)
		edgeB = rl.NewVector2(card.X+card.Width, card.Y+card.Height-12)
	case sideAbove:
		edgeA = rl.NewVector2(card.X+14, card.Y+card.Height)
		edgeB = rl.NewVector2(card.X+card.Width-14, card.Y+card.Height)
	case sideBelow:
		edgeA = rl.NewVector2(card.X+14, card.Y)
		edgeB = rl.NewVector2(card.X+card.Width-14, card.Y)
	}

	l.tipBeam.Draw(src, edgeA, edgeB, accent, ease*0.92, false)

	bg := color.RGBA{10, 18, 36, uint8(246 * ease)}
	brd := color.RGBA{accent.R, accent.G, accent.B, uint8(235 * ease)}
	rl.DrawRectangleRounded(card, 0.14, 8, bg)
	rl.DrawRectangleRoundedLinesEx(card, 0.14, 8, 1.3, brd)

	hdrCol := color.RGBA{accent.R, accent.G, accent.B, uint8(235 * ease)}
	rl.DrawTextEx(a.font, header, rl.NewVector2(card.X+11, card.Y+7), hdrSize, 0.5, hdrCol)

	divY := card.Y + 23
	divCol := ColLine
	divCol.A = uint8(190 * ease)
	rl.DrawLineEx(rl.NewVector2(card.X+10, divY), rl.NewVector2(card.X+card.Width-10, divY), 1.0, divCol)

	startY := divY + 5
	for i, rw := range rows {
		ry := startY + float32(i)*rowH
		rowRect := rl.NewRectangle(card.X+6, ry, card.Width-12, rowH-2)

		if rw.hot {
			hiBG := color.RGBA{rw.dotCol.R, rw.dotCol.G, rw.dotCol.B, uint8(42 * ease)}
			hiBrd := color.RGBA{rw.dotCol.R, rw.dotCol.G, rw.dotCol.B, uint8(155 * ease)}
			rl.DrawRectangleRounded(rowRect, 0.3, 6, hiBG)
			rl.DrawRectangleRoundedLinesEx(rowRect, 0.3, 6, 1.0, hiBrd)
		}

		dotPos := rl.NewVector2(rowRect.X+10, rowRect.Y+rowRect.Height*0.5)
		dCol := color.RGBA{rw.dotCol.R, rw.dotCol.G, rw.dotCol.B, uint8(255 * ease)}
		if rw.hot {
			gCol := color.RGBA{rw.dotCol.R, rw.dotCol.G, rw.dotCol.B, uint8(90 * ease)}
			rl.DrawCircleV(dotPos, 6.2, gCol)
		}
		rl.DrawCircleV(dotPos, 3.8, dCol)

		txtCol := ColText
		if rw.hot {
			txtCol = rl.White
			txtCol.A = uint8(255 * ease)
		} else {
			txtCol.A = uint8(205 * ease)
		}
		rl.DrawTextEx(
			a.font,
			rw.text,
			rl.NewVector2(rowRect.X+21, rowRect.Y+(rowRect.Height-rowSize)*0.5),
			rowSize,
			rowSpace,
			txtCol,
		)
	}
}
