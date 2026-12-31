package ui

import (
	"fmt"
	"image/color"
	"math"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"osm/media"
	"osm/storage"

	rl "github.com/gen2brain/raylib-go/raylib"
)

type ttsDownloadResult struct {
	id  string
	err error
}

type SettingsHub struct {
	Font    rl.Font
	ScreenW float32
	ScreenH float32

	State     int
	Side      int
	Progress  float32
	BeamAlpha float32

	CenterX     float32
	CenterY     float32
	MainR       float32
	resizingHex bool

	Modules   []SatModule
	ActiveMod string
	beam      HoloBeam

	cfg storage.AppSettings

	// Вкладка ТЕМА: 0=Акцент, 1=Контур, 2=Фон, 3=Текст
	themeTarget     int
	themeHexInput   *TextInput
	themeHexFocused bool
	themeCatalog    int     // 0=закрыт, 1=Базовые, 2=Мои
	catHoverTarget  int     // На какую кнопку каталога наведён курсор
	catHoverTimer   float32 // Задержка 0.15с перед автооткрытием
	catLeaveTimer   float32 // Короткий буфер при уходе курсора с каталога
	catScroll       float32
	previewBackup   *storage.AppSettings
	creatingStyle   bool
	renamingStyleID string
	styleNameInput  *TextInput

	// Вкладка АВАТАР: 0=Зрачок, 1=Край, 2=Кольцо, 3=Крыло, 4=Луч
	avatarColorTarget int
	avatarHexInput    *TextInput
	avatarHexFocused  bool
	activeSlider      string

	// Вкладка ХОТКЕИ: прокрутка, захват комбинации, переименование и преднастройки
	hotkeysScroll        float32
	captureHotkeyAction  string
	pendingCaptureHotkey string
	renamingHotkeyID     string
	editingHotkeyPreset  string
	hotkeyNameInput      *TextInput

	// Контролы преднастройки записи (аналог СЕНСОР • ЗАПИСЬ)
	recPreFPSEditor     *TextInput
	recPreFPSFocused    bool
	recPreResEditor     *TextInput
	recPreResFocused    bool
	recPreDelayEditor   *TextInput
	recPreDelayFocused  bool
	recPreAudioDragging bool
	recPreAudioThumbY   float32
	recPreAudioThumbH   float32
	recPreAudioInit     bool

	// Вкладка ЯДРО: кэш параметров TTS, загрузка голосов и микрофоны
	ttsCfg            media.TTSConfig
	ttsCatalog        []media.TTSVoiceEntry
	ttsDownloadingID  string
	ttsDownloadPct    int32
	ttsDownloadDoneCh chan ttsDownloadResult
	voiceCfg          media.VoiceConfig
	micDevices        []string
	micProbeCh        chan []string
	micProbing        int32

	// Общий выпадающий список для селекторов в АВАТАР и ЯДРО
	ddOpen       string
	ddHoverID    string
	ddHoverTimer float32
	ddLeaveTimer float32
	ddScroll     float32

	// Вкладка СИД: 0=ВСЁ, 1=ТЕМА, 2=АВАТАР, 3=ХОТКЕИ
	seedScope   int
	seedInput   *TextInput
	seedFocused bool

	// Вкладка ДАННЫЕ: чат, календарь, погода и выбор папок Windows
	cityInput         *TextInput
	cityFocused       bool
	confirmClearChat  bool
	confirmClearUntil float64
	pickedDataRootCh  chan string
	pickedMediaDirCh  chan string
	folderDialogBusy  int32

	hoveredHint string
	statusText  string
	statusUntil float64
	statusErr   bool

	OnSettingsChanged   func()
	GetCoreSeed         func() string
	ApplyCoreSeed       func(seed string) error
	OnOpenHubCore       func()
	OnFinishedClose     func()
	IsHotkeyFailed      func(actionID string) bool
	GetTTSConfig        func() media.TTSConfig
	ApplyTTSConfig      func(media.TTSConfig)
	DeleteTTSModel      func(id string) (string, error)
	TestTTS             func()
	IsTestingTTS        func() bool
	GetVoiceConfig      func() media.VoiceConfig
	ApplyVoiceConfig    func(media.VoiceConfig)
	Actions             *ActionBus
	OnStartRecordHotkey func()
	GetChatStats        func() (msgCount int, tokens int)
	OnClearChat         func()
	OnRefreshWeather    func(city string)
}

func NewSettingsHub(font rl.Font) *SettingsHub {
	s := &SettingsHub{
		Font:              font,
		MainR:             HexMainR,
		Side:              1,
		ActiveMod:         "theme",
		cfg:               CurrentAppSettings(),
		themeHexInput:     NewTextInput(),
		avatarHexInput:    NewTextInput(),
		styleNameInput:    NewTextInput(),
		hotkeyNameInput:   NewTextInput(),
		recPreFPSEditor:   NewTextInput(),
		recPreResEditor:   NewTextInput(),
		recPreDelayEditor: NewTextInput(),
		seedInput:         NewTextInput(),
		cityInput:         NewTextInput(),
		ttsDownloadDoneCh: make(chan ttsDownloadResult, 2),
		micProbeCh:        make(chan []string, 2),
		pickedDataRootCh:  make(chan string, 2),
		pickedMediaDirCh:  make(chan string, 2),
		Modules: []SatModule{
			{ID: "theme", Label: "ТЕМА", Title: "Скины, цвета и прозрачность", Angle: -60},
			{ID: "avatar", Label: "АВАТАР", Title: "Глаз, крыло, слой и автосон", Angle: 0},
			{ID: "keys", Label: "ХОТКЕИ", Title: "Глобальные клавиши и PTT", Angle: 60},
			{ID: "core", Label: "ЯДРО", Title: "ИИ, личность и озвучка", Angle: 120},
			{ID: "data", Label: "ДАННЫЕ", Title: "Папки, шредер и кэш", Angle: 180},
			{ID: "seed", Label: "СИД", Title: "Экспорт и импорт настроек", Angle: -120},
		},
	}
	if s.cfg.SettingsHexR >= 165 && s.cfg.SettingsHexR <= 340 {
		s.MainR = s.cfg.SettingsHexR
	} else {
		s.MainR = 245
	}
	s.syncThemeHexFromModel()
	s.syncAvatarHexFromModel()
	s.refreshSeedInput()
	s.cityInput.SetText(s.cfg.Calendar.WeatherCity)
	return s
}

func (s *SettingsHub) setStatus(msg string, sec float64, isErr bool) {
	s.statusText = msg
	s.statusUntil = rl.GetTime() + sec
	s.statusErr = isErr
}

func (s *SettingsHub) IsVisible() bool {
	return s.State != 0
}

func (s *SettingsHub) IsCapturingHotkey() bool {
	return s.State == 3 && s.ActiveMod == "keys" && s.captureHotkeyAction != ""
}

func (s *SettingsHub) IsInteracting() bool {
	return s.resizingHex ||
		s.activeSlider != "" ||
		s.captureHotkeyAction != "" ||
		s.recPreAudioDragging ||
		s.seedInput.IsDragging() ||
		s.themeHexInput.IsDragging() ||
		s.avatarHexInput.IsDragging() ||
		s.styleNameInput.IsDragging() ||
		s.hotkeyNameInput.IsDragging() ||
		s.recPreFPSEditor.IsDragging() ||
		s.recPreResEditor.IsDragging() ||
		s.recPreDelayEditor.IsDragging() ||
		s.cityInput.IsDragging()
}

func (s *SettingsHub) cancelStylePreview() {
	if s.previewBackup != nil {
		ApplyAppTheme(*s.previewBackup)
		s.previewBackup = nil
	}
}

func (s *SettingsHub) closeThemeCatalog() {
	s.themeCatalog = 0
	s.catHoverTarget = 0
	s.catHoverTimer = 0
	s.catLeaveTimer = 0
	s.cancelStylePreview()
}

func (s *SettingsHub) closeDropdown() {
	s.ddOpen = ""
	s.ddHoverID = ""
	s.ddHoverTimer = 0
	s.ddLeaveTimer = 0
	s.ddScroll = 0
}

func (s *SettingsHub) SetFocused(v bool) {
	if !v {
		s.commitThemeHexIfFocused()
		s.commitAvatarHexIfFocused()
		s.seedFocused = false
		s.themeHexFocused = false
		s.avatarHexFocused = false
		s.creatingStyle = false
		s.renamingStyleID = ""
		s.renamingHotkeyID = ""
		s.editingHotkeyPreset = ""
		s.captureHotkeyAction = ""
		s.recPreFPSFocused = false
		s.recPreResFocused = false
		s.recPreDelayFocused = false
		s.recPreAudioDragging = false
		s.cityFocused = false
		s.confirmClearChat = false
		s.activeSlider = ""
		s.resizingHex = false
		s.closeThemeCatalog()
		s.closeDropdown()
		s.seedInput.CancelDrag()
		s.themeHexInput.CancelDrag()
		s.avatarHexInput.CancelDrag()
		s.styleNameInput.CancelDrag()
		s.hotkeyNameInput.CancelDrag()
		s.recPreFPSEditor.CancelDrag()
		s.recPreResEditor.CancelDrag()
		s.recPreDelayEditor.CancelDrag()
		s.cityInput.CancelDrag()
	}
}

func (s *SettingsHub) uiScale() float32 {
	if s.MainR <= 0 {
		return 1.0
	}
	return s.MainR / float32(HexMainR)
}

func (s *SettingsHub) withScale(fn func()) {
	uiScaleActive = true
	uiScaleFactor = s.uiScale()
	uiScaleOriginX = s.CenterX
	uiScaleOriginY = s.CenterY
	defer func() { uiScaleActive = false }()
	fn()
}

func (s *SettingsHub) clampCenterToScreen() {
	reachX, reachY, _ := s.ClusterExtents()
	pad := float32(12)

	screenW := s.ScreenW
	if screenW <= 0 {
		screenW = float32(rl.GetScreenWidth())
	}
	screenH := s.ScreenH
	if screenH <= 0 {
		screenH = float32(rl.GetScreenHeight())
	}

	s.CenterX = clampHubAxis(s.CenterX, reachX+pad, screenW-reachX-pad)
	s.CenterY = clampHubAxis(s.CenterY, reachY+pad, screenH-reachY-pad)
}

func (s *SettingsHub) ClusterExtents() (reachX, reachY, reachR float32) {
	z := s.uiScale()
	satR := float32(SatHexR) * z
	reachX = s.MainR * hexFlatSideRatio
	reachY = s.MainR
	reachR = s.MainR

	for _, mod := range s.Modules {
		sx, sy := s.satPosition(mod.Angle, 1.0)
		dx := float64(sx - s.CenterX)
		dy := float64(sy - s.CenterY)
		if ex := float32(math.Abs(dx)) + satR*hexFlatSideRatio; ex > reachX {
			reachX = ex
		}
		if ey := float32(math.Abs(dy)) + satR; ey > reachY {
			reachY = ey
		}
		if er := float32(math.Hypot(dx, dy)) + satR; er > reachR {
			reachR = er
		}
	}
	return reachX, reachY, reachR
}

func (s *SettingsHub) PlaceNearAvatar(avatarX, avatarY, avatarR float32) {
	reachX, reachY, _ := s.ClusterExtents()
	gap := float32(18)
	pad := float32(12)

	screenW := s.ScreenW
	if screenW <= 0 {
		screenW = float32(rl.GetScreenWidth())
	}
	screenH := s.ScreenH
	if screenH <= 0 {
		screenH = float32(rl.GetScreenHeight())
	}

	minX, maxX := reachX+pad, screenW-reachX-pad
	minY, maxY := reachY+pad, screenH-reachY-pad

	switch {
	case avatarX-avatarR-gap-reachX >= minX:
		s.Side = -1
		s.CenterX = avatarX - avatarR - gap - reachX
		s.CenterY = clampHubAxis(avatarY, minY, maxY)
	case avatarX+avatarR+gap+reachX <= maxX:
		s.Side = 1
		s.CenterX = avatarX + avatarR + gap + reachX
		s.CenterY = clampHubAxis(avatarY, minY, maxY)
	case avatarY-avatarR-gap-reachY >= minY:
		s.CenterX = clampHubAxis(avatarX, minX, maxX)
		s.CenterY = avatarY - avatarR - gap - reachY
	default:
		s.CenterX = clampHubAxis(avatarX, minX, maxX)
		s.CenterY = clampHubAxis(avatarY, minY, maxY)
	}
}

func (s *SettingsHub) StartOpen(side int, centerX, centerY float32) {
	s.cfg = CurrentAppSettings()
	s.syncThemeHexFromModel()
	s.syncAvatarHexFromModel()
	s.cityInput.SetText(s.cfg.Calendar.WeatherCity)
	s.confirmClearChat = false
	s.refreshCoreAudioLists(false)
	s.refreshSeedInput()
	s.Side = side
	s.CenterX = centerX
	s.CenterY = centerY
	s.State = 1
	s.Progress = 0
	s.BeamAlpha = 210
	s.beam.Reset()
	s.SetFocused(false)
	if s.pendingCaptureHotkey != "" {
		s.ActiveMod = "keys"
		s.captureHotkeyAction = s.pendingCaptureHotkey
		s.pendingCaptureHotkey = ""
		for rl.GetKeyPressed() != 0 {
		}
		s.setStatus("Нажмите комбинацию для нового хоткея (Esc — отмена)", 4.5, false)
	}
}

func (s *SettingsHub) AddRecordedHotkey(steps []storage.ActionStep, autoName string) {
	if len(steps) == 0 {
		return
	}
	id := fmt.Sprintf("u%d", time.Now().UnixNano())
	name := strings.TrimSpace(autoName)
	if name == "" {
		name = fmt.Sprintf("Хоткей %d", len(s.cfg.Hotkeys.Custom)+1)
	}
	s.cfg.Hotkeys.Custom = append(s.cfg.Hotkeys.Custom, storage.CustomHotkey{
		ID:    id,
		Name:  name,
		Combo: storage.HotkeyDisabled,
		Steps: steps,
	})
	s.ActiveMod = "keys"
	s.editingHotkeyPreset = ""
	s.hotkeysScroll = 99999
	s.pendingCaptureHotkey = "custom:" + id
	s.applyLive(true)
}

func (s *SettingsHub) StartClose() {
	s.SetFocused(false)
	if s.State == 3 {
		s.State = 4
		s.BeamAlpha = 0
	} else if s.State == 1 || s.State == 2 {
		s.State = 5
	}
}

func (s *SettingsHub) satPosition(angleDeg float64, expand float32) (float32, float32) {
	z := s.uiScale()
	apothemMain := s.MainR * 0.8660254
	apothemSat := float32(SatHexR) * z * 0.8660254
	targetDist := apothemMain + apothemSat + 12.0*z
	dist := float64(targetDist) * (0.65 + 0.35*float64(expand))
	rad := angleDeg * math.Pi / 180.0
	return s.CenterX + float32(math.Cos(rad)*dist), s.CenterY + float32(math.Sin(rad)*dist)
}

func (s *SettingsHub) hexEdgeSignedDist(x, y float32) float32 {
	dx := float32(math.Abs(float64(x - s.CenterX)))
	dy := float32(math.Abs(float64(y - s.CenterY)))
	apothem := s.MainR * 0.8660254
	dVert := dx - apothem
	dSlant := (dx*0.5 + dy*0.8660254) - apothem
	if dVert > dSlant {
		return dVert
	}
	return dSlant
}

func (s *SettingsHub) hexRadiusForPoint(x, y float32) float32 {
	dx := float32(math.Abs(float64(x - s.CenterX)))
	dy := float32(math.Abs(float64(y - s.CenterY)))
	reqApothem := dx
	if slant := dx*0.5 + dy*0.8660254; slant > reqApothem {
		reqApothem = slant
	}
	return reqApothem / 0.8660254
}

func (s *SettingsHub) ContainsPoint(x, y float32) bool {
	if s.State == 0 {
		return false
	}
	z := s.uiScale()
	if s.hexEdgeSignedDist(x, y) <= 10*z {
		return true
	}
	satHitR := float64(float32(SatHexR)*z) + 6*float64(z)
	for _, mod := range s.Modules {
		sx, sy := s.satPosition(mod.Angle, 1.0)
		if math.Hypot(float64(x-sx), float64(y-sy)) <= satHitR {
			return true
		}
	}
	return false
}

func (s *SettingsHub) closeBtnRect() rl.Rectangle {
	z := s.uiScale()
	sz := 26 * z
	return rl.NewRectangle(s.CenterX-sz*0.5, s.CenterY+s.MainR-46*z, sz, sz)
}

func (s *SettingsHub) applyLive(save bool) {
	s.previewBackup = nil
	if save {
		_ = SaveAndApplyAppSettings(s.cfg)
	} else {
		ApplyAppTheme(s.cfg)
	}
	if !s.themeHexFocused {
		s.syncThemeHexFromModel()
	}
	if !s.avatarHexFocused {
		s.syncAvatarHexFromModel()
	}
	if s.OnSettingsChanged != nil {
		s.OnSettingsChanged()
	}
}

func (s *SettingsHub) currentCoreSeed() string {
	if s.GetCoreSeed != nil {
		return strings.TrimSpace(s.GetCoreSeed())
	}
	return ""
}

func (s *SettingsHub) currentScopeSeed() string {
	switch s.seedScope {
	case 1:
		return s.cfg.EncodeThemeSeed()
	case 2:
		return s.cfg.EncodeAvatarSeed()
	case 3:
		return s.cfg.EncodeHotkeysSeed()
	default:
		return s.cfg.EncodeGlobalSeed(s.currentCoreSeed())
	}
}

func (s *SettingsHub) refreshSeedInput() {
	s.seedInput.SetText(s.currentScopeSeed())
}

func (s *SettingsHub) syncThemeHexFromModel() {
	rgb := *s.themeTargetRGBPtr()
	s.themeHexInput.SetText(fmt.Sprintf("#%02X%02X%02X", rgb.R, rgb.G, rgb.B))
}

func (s *SettingsHub) syncAvatarHexFromModel() {
	rgb := s.avatarPreviewRGB()
	s.avatarHexInput.SetText(fmt.Sprintf("#%02X%02X%02X", rgb.R, rgb.G, rgb.B))
}

func (s *SettingsHub) commitThemeHexIfFocused() {
	if !s.themeHexFocused {
		return
	}
	s.themeHexFocused = false
	if rgb, ok := storage.ParseHexRGB(s.themeHexInput.String()); ok {
		*s.themeTargetRGBPtr() = rgb
		s.cfg.Theme.Preset = "custom"
		s.applyLive(true)
		s.setStatus(fmt.Sprintf("Цвет применён: #%02X%02X%02X", rgb.R, rgb.G, rgb.B), 1.8, false)
	} else {
		s.syncThemeHexFromModel()
		s.setStatus("Неверный HEX (пример: #38BDF8)", 2.2, true)
	}
}

func (s *SettingsHub) commitAvatarHexIfFocused() {
	if !s.avatarHexFocused {
		return
	}
	s.avatarHexFocused = false
	if rgb, ok := storage.ParseHexRGB(s.avatarHexInput.String()); ok {
		s.applyAvatarRGB(rgb, true)
		s.setStatus(fmt.Sprintf("Цвет аватара: #%02X%02X%02X", rgb.R, rgb.G, rgb.B), 1.8, false)
	} else {
		s.syncAvatarHexFromModel()
		s.setStatus("Неверный HEX (пример: #38BDF8)", 2.2, true)
	}
}

func (s *SettingsHub) openFolderPickerAsync(forDataRoot bool) {
	if !atomic.CompareAndSwapInt32(&s.folderDialogBusy, 0, 1) {
		return
	}
	title := "Выберите папку сохранения медиа ОСМ"
	if forDataRoot {
		title = "Выберите корневую папку данных ОСМ"
	}
	s.setStatus("Выберите папку в окне Windows...", 2.6, false)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer atomic.StoreInt32(&s.folderDialogBusy, 0)

		dir := storage.OpenFolderDialogWin(title)
		if dir == "" {
			return
		}
		if forDataRoot {
			s.pickedDataRootCh <- dir
		} else {
			s.pickedMediaDirCh <- dir
		}
	}()
}

// Tick обрабатывает результаты фоновых диалогов выбора папок.
func (s *SettingsHub) Tick() {
	select {
	case dir := <-s.pickedDataRootCh:
		if err := storage.SetOSMDataRoot(dir); err != nil {
			s.setStatus("Ошибка папки данных: "+err.Error(), 2.8, true)
		} else {
			s.cfg = storage.ReloadAppSettings()
			s.applyLive(false)
			s.refreshSeedInput()
			s.setStatus("Папка данных: "+filepath.Base(dir)+" (перезапустите ОСМ)", 3.4, false)
		}
	default:
	}

	select {
	case dir := <-s.pickedMediaDirCh:
		if err := storage.SetOSMMediaDir(dir); err != nil {
			s.setStatus("Ошибка папки медиа: "+err.Error(), 2.8, true)
		} else {
			s.setStatus("Папка медиа: "+filepath.Base(dir), 2.8, false)
		}
	default:
	}

	select {
	case devs := <-s.micProbeCh:
		s.micDevices = devs
	default:
	}

	select {
	case res := <-s.ttsDownloadDoneCh:
		s.ttsDownloadingID = ""
		atomic.StoreInt32(&s.ttsDownloadPct, 0)
		s.ttsCatalog = media.ListTTSCatalog()
		if res.err != nil {
			s.setStatus("Ошибка загрузки: "+res.err.Error(), 3.4, true)
		} else {
			s.ttsCfg.Model = res.id
			s.saveTTSCfg()
			s.setStatus("Голос установлен: "+media.TTSModelDisplayName(res.id), 2.8, false)
		}
	default:
	}
}

func (s *SettingsHub) Update(dt float32, blocked bool) (consumed bool) {
	s.Tick()
	if s.State == 0 {
		return false
	}

	step := dt * 30.0
	switch s.State {
	case 1:
		s.Progress += 0.095 * step
		s.BeamAlpha = 210
		if s.Progress >= 1.0 {
			s.Progress = 1.0
			s.State = 2
		}
	case 2:
		s.BeamAlpha -= 14.0 * step
		if s.BeamAlpha <= 0 {
			s.BeamAlpha = 0
			s.State = 3
			s.beam.Reset()
		}
	case 4:
		s.BeamAlpha += 18.0 * step
		if s.BeamAlpha >= 210 {
			s.BeamAlpha = 210
			s.State = 5
		}
	case 5:
		s.Progress -= 0.11 * step
		if s.Progress <= 0 {
			s.Progress = 0
			s.BeamAlpha = 0
			s.State = 0
			s.beam.Reset()
			if s.OnFinishedClose != nil {
				s.OnFinishedClose()
			}
			return true
		}
	}

	if s.State == 1 || s.State == 2 || s.State == 4 || s.State == 5 {
		s.beam.Update(dt, true, 1.45)
	}

	if s.State != 3 || blocked {
		return false
	}

	// Пошаговый Escape: сначала отменяем активный ввод/каталог/запись клавиш, потом закрываем окно
	if rl.IsKeyPressed(rl.KeyEscape) {
		switch {
		case s.cityFocused:
			s.cityFocused = false
			s.cityInput.SetText(s.cfg.Calendar.WeatherCity)
		case s.captureHotkeyAction != "":
			s.captureHotkeyAction = ""
			s.setStatus("Запись клавиш отменена", 1.6, false)
		case s.renamingHotkeyID != "":
			s.renamingHotkeyID = ""
		case s.recPreFPSFocused || s.recPreResFocused || s.recPreDelayFocused:
			s.recPreFPSFocused = false
			s.recPreResFocused = false
			s.recPreDelayFocused = false
			s.syncRecPresetEditors()
		case s.editingHotkeyPreset != "":
			s.editingHotkeyPreset = ""
		case s.creatingStyle || s.renamingStyleID != "":
			s.creatingStyle = false
			s.renamingStyleID = ""
		case s.themeCatalog != 0:
			s.closeThemeCatalog()
		case s.ddOpen != "":
			s.closeDropdown()
		case s.themeHexFocused:
			s.themeHexFocused = false
			s.syncThemeHexFromModel()
		case s.avatarHexFocused:
			s.avatarHexFocused = false
			s.syncAvatarHexFromModel()
		case s.seedFocused:
			s.seedFocused = false
		default:
			s.StartClose()
		}
		return true
	}

	z := s.uiScale()
	mouse := uiMousePos()
	edgeDist := s.hexEdgeSignedDist(mouse.X, mouse.Y)
	inHex := edgeDist <= 8*z

	// Отпускание активного ползунка — фиксируем настройки на диск
	if s.activeSlider != "" && !rl.IsMouseButtonDown(rl.MouseButtonLeft) {
		prevSlider := s.activeSlider
		s.activeSlider = ""
		if prevSlider == "tts_spd" || prevSlider == "tts_vol" {
			if s.ApplyTTSConfig != nil {
				s.ApplyTTSConfig(s.ttsCfg)
			}
			if prevSlider == "tts_spd" {
				spd := float32(1.0)
				if s.ttsCfg.LengthScale > 0 {
					spd = 1.0 / s.ttsCfg.LengthScale
				}
				s.Actions.Record("tts.set_speed", fmt.Sprintf("%.3f", s.ttsCfg.LengthScale), fmt.Sprintf("Скорость речи: %.2fx", spd), false)
			} else {
				s.Actions.Record("tts.set_volume", fmt.Sprintf("%.2f", s.ttsCfg.Volume), fmt.Sprintf("Громкость речи: %d%%", int(math.Round(float64(s.ttsCfg.Volume*100)))), false)
			}
		} else {
			s.applyLive(true)
		}
		return true
	}

	// Активный ресайз перетаскиванием за контур шестигранника
	if s.resizingHex {
		if rl.IsMouseButtonDown(rl.MouseButtonLeft) {
			newR := clampValFloat(s.hexRadiusForPoint(mouse.X, mouse.Y), 165, 340)
			if math.Abs(float64(newR-s.MainR)) > 0.5 {
				s.MainR = newR
				s.clampCenterToScreen()
			}
			return true
		}
		s.resizingHex = false
		s.cfg.SettingsHexR = s.MainR
		s.applyLive(true)
		return true
	}

	// Быстрый ресайз через Ctrl + Колесо мыши
	ctrlDown := rl.IsKeyDown(rl.KeyLeftControl) || rl.IsKeyDown(rl.KeyRightControl)
	if ctrlDown && inHex && s.activeSlider == "" && s.captureHotkeyAction == "" {
		if wheel := rl.GetMouseWheelMove(); wheel != 0 {
			s.MainR = clampValFloat(s.MainR+wheel*14, 165, 340)
			s.clampCenterToScreen()
			s.cfg.SettingsHexR = s.MainR
			s.applyLive(true)
			return true
		}
	}

	// Начало ресайза по 6 граням (±9 px от линии)
	onBorder := edgeDist >= -9*z && edgeDist <= 9*z
	if s.activeSlider == "" && !s.IsInteracting() && onBorder &&
		rl.IsMouseButtonPressed(rl.MouseButtonLeft) && !rl.CheckCollisionPointRec(mouse, s.closeBtnRect()) {
		s.resizingHex = true
		return true
	}

	if s.activeSlider == "" && s.captureHotkeyAction == "" && !s.IsInteracting() && rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
		if rl.CheckCollisionPointRec(mouse, s.closeBtnRect()) {
			s.StartClose()
			return true
		}
		satHitR := float64(float32(SatHexR) * z * 0.92)
		for _, mod := range s.Modules {
			sx, sy := s.satPosition(mod.Angle, 1.0)
			if math.Hypot(float64(mouse.X-sx), float64(mouse.Y-sy)) <= satHitR {
				s.SetFocused(false)
				s.ActiveMod = mod.ID
				s.Actions.Record("nav.settings_tab", mod.ID, "Настройки: "+mod.Label, true)
				switch mod.ID {
				case "theme":
					s.syncThemeHexFromModel()
				case "avatar":
					s.syncAvatarHexFromModel()
				case "core":
					s.refreshCoreAudioLists(false)
				case "seed":
					s.refreshSeedInput()
				}
				return true
			}
		}
	}

	var tabConsumed bool
	s.withScale(func() {
		scaledMouse := uiMousePos()
		switch s.ActiveMod {
		case "theme":
			tabConsumed = s.updateThemeTab(scaledMouse, dt)
		case "avatar":
			tabConsumed = s.updateAvatarTab(scaledMouse, dt)
		case "keys":
			tabConsumed = s.updateHotkeysTab(scaledMouse)
		case "core":
			tabConsumed = s.updateCoreTab(scaledMouse, dt)
		case "data":
			tabConsumed = s.updateDataTab(scaledMouse)
		case "seed":
			tabConsumed = s.updateSeedTab(scaledMouse)
		}
	})
	return tabConsumed
}

// --- Вспомогательный ползунок ---

func (s *SettingsHub) updateSlider(id string, track rl.Rectangle, val float32, mouse rl.Vector2) (nextVal float32, changed bool, consumed bool) {
	hit := rl.NewRectangle(track.X-6, track.Y-6, track.Width+12, track.Height+12)
	if s.activeSlider == "" && rl.IsMouseButtonPressed(rl.MouseButtonLeft) && rl.CheckCollisionPointRec(mouse, hit) {
		s.activeSlider = id
	}
	if s.activeSlider == id {
		if rl.IsMouseButtonDown(rl.MouseButtonLeft) {
			ratio := clamp01f((mouse.X - track.X) / maxFloat(track.Width, 1))
			return ratio, math.Abs(float64(ratio-val)) > 0.001, true
		}
		s.activeSlider = ""
		return val, false, true
	}
	return val, false, false
}

func (s *SettingsHub) drawSlider(label, valText, hint string, track rl.Rectangle, ratio float32, fillCol color.RGBA, active bool, mouse rl.Vector2, alphaMul float32) {
	cLbl := ColMuted
	cLbl.A = uint8(230 * alphaMul)
	rl.DrawTextEx(s.Font, label, rl.NewVector2(track.X-38, track.Y-3.5), 9.0, 0.35, cLbl)

	hit := rl.NewRectangle(track.X-6, track.Y-6, track.Width+12, track.Height+12)
	hot := active || rl.CheckCollisionPointRec(mouse, hit)
	if hot && hint != "" {
		s.hoveredHint = hint
	}

	trC := ColLine
	trC.A = uint8(200 * alphaMul)
	rl.DrawRectangleRounded(track, 0.6, 4, trC)

	fillW := track.Width * clamp01f(ratio)
	if fillW > 1 {
		fc := fillCol
		fc.A = uint8(240 * alphaMul)
		rl.DrawRectangleRounded(rl.NewRectangle(track.X, track.Y, fillW, track.Height), 0.6, 4, fc)
	}

	kx := track.X + fillW
	ky := track.Y + track.Height*0.5
	kr := float32(4.2)
	kCol := fillCol
	if hot {
		kr = 5.2
		kCol = rl.White
	}
	kCol.A = uint8(250 * alphaMul)
	rl.DrawCircleV(rl.NewVector2(kx, ky), kr, kCol)

	cVal := ColText
	if hot {
		cVal = rl.White
	}
	cVal.A = uint8(235 * alphaMul)
	rl.DrawTextEx(s.Font, valText, rl.NewVector2(track.X+track.Width+7, track.Y-3.5), 8.8, 0.35, cVal)
}

func (s *SettingsHub) themeTargetRGBPtr() *storage.RGB {
	switch s.themeTarget {
	case 1:
		return &s.cfg.Theme.Border
	case 2:
		return &s.cfg.Theme.PanelBG
	case 3:
		return &s.cfg.Theme.Text
	default:
		return &s.cfg.Theme.Accent
	}
}

func (s *SettingsHub) avatarTargetRGBPtr() *storage.RGB {
	switch s.avatarColorTarget {
	case 1:
		return &s.cfg.Avatar.EyeOuter
	case 2:
		return &s.cfg.Avatar.EyeRing
	case 3:
		return &s.cfg.Avatar.WingTint
	case 4:
		return &s.cfg.Avatar.BeamColor
	default:
		return &s.cfg.Avatar.EyeInner
	}
}

func (s *SettingsHub) avatarPreviewRGB() storage.RGB {
	if s.avatarColorTarget == 3 {
		return s.cfg.Avatar.WingTint
	}
	if s.cfg.Avatar.SyncWithTheme {
		switch s.avatarColorTarget {
		case 0:
			return s.cfg.Theme.Accent
		case 1:
			return mixRGB(s.cfg.Theme.PanelBG, s.cfg.Theme.Border, 0.72)
		default:
			return s.cfg.Theme.Border
		}
	}
	return *s.avatarTargetRGBPtr()
}

func (s *SettingsHub) applyAvatarRGB(next storage.RGB, save bool) {
	if s.avatarColorTarget != 3 && s.cfg.Avatar.SyncWithTheme {
		s.cfg.Avatar.EyeInner = s.cfg.Theme.Accent
		s.cfg.Avatar.EyeOuter = mixRGB(s.cfg.Theme.PanelBG, s.cfg.Theme.Border, 0.72)
		s.cfg.Avatar.EyeRing = s.cfg.Theme.Border
		s.cfg.Avatar.BeamColor = s.cfg.Theme.Border
		s.cfg.Avatar.SyncWithTheme = false
	}
	*s.avatarTargetRGBPtr() = next
	s.applyLive(save)
}

func (s *SettingsHub) drawMiniPalette(x, y float32, cols [4]storage.RGB, alphaMul float32) {
	const sz = float32(6.5)
	for i, c := range cols {
		rl.DrawRectangleRounded(
			rl.NewRectangle(x+float32(i)*(sz+1.8), y, sz, sz),
			0.25,
			4,
			c.RGBA(uint8(245*alphaMul)),
		)
	}
}

func drawSettingsCheckIcon(cx, cy, size float32, col color.RGBA) {
	p1 := rl.NewVector2(cx-size*0.48, cy+size*0.04)
	p2 := rl.NewVector2(cx-size*0.12, cy+size*0.40)
	p3 := rl.NewVector2(cx+size*0.52, cy-size*0.38)
	rl.DrawLineEx(p1, p2, 1.5, col)
	rl.DrawLineEx(p2, p3, 1.5, col)
}

func drawSettingsRefreshIcon(cx, cy, radius float32, col color.RGBA) {
	rl.DrawRing(rl.NewVector2(cx, cy), radius-1.35, radius, -55, 250, 20, col)
	// Небольшой треугольник-стрелка в конце дуги
	tip := rl.NewVector2(cx+radius*0.65, cy-radius*0.82)
	rl.DrawTriangle(
		rl.NewVector2(tip.X+2.4, tip.Y+0.8),
		rl.NewVector2(tip.X-2.2, tip.Y-1.6),
		rl.NewVector2(tip.X-1.6, tip.Y+3.0),
		col,
	)
}

type ddTrigger struct {
	id   string
	rect rl.Rectangle
}

type ddOption struct {
	label      string
	selected   bool
	hint       string
	onPick     func()
	deleteHint string
	onDelete   func()
}

func ddRowDelRect(rowR rl.Rectangle) rl.Rectangle {
	return rl.NewRectangle(rowR.X+rowR.Width-18, rowR.Y+2, 16, 16)
}

func (s *SettingsHub) ddPanelRect(anchor rl.Rectangle, panelW float32, itemCount int) (panel rl.Rectangle, maxVis int, openUp bool) {
	cx, cy := s.CenterX, s.CenterY
	if panelW < anchor.Width {
		panelW = anchor.Width
	}
	maxVis = 5
	vis := itemCount
	if vis < 1 {
		vis = 1
	}
	if vis > maxVis {
		vis = maxVis
	}
	h := float32(vis)*22.0 + 8.0

	x := anchor.X
	if x+panelW > cx+114 {
		x = cx + 114 - panelW
	}
	if x < cx-114 {
		x = cx - 114
	}

	yDown := anchor.Y + anchor.Height + 2
	if yDown+h <= cy+106 {
		return rl.NewRectangle(x, yDown, panelW, h), maxVis, false
	}
	yUp := anchor.Y - h - 2
	if yUp < cy-110 {
		yUp = cy - 110
	}
	return rl.NewRectangle(x, yUp, panelW, h), maxVis, true
}

func ddBridgeRect(anchor, panel rl.Rectangle) rl.Rectangle {
	x1 := maxFloat(anchor.X, panel.X)
	x2 := minFloat(anchor.X+anchor.Width, panel.X+panel.Width)
	if x2 <= x1 {
		x1 = anchor.X
		x2 = anchor.X + anchor.Width
	}
	if panel.Y >= anchor.Y+anchor.Height {
		return rl.NewRectangle(x1, anchor.Y+anchor.Height-1, x2-x1, panel.Y-(anchor.Y+anchor.Height)+2)
	}
	return rl.NewRectangle(x1, panel.Y+panel.Height-1, x2-x1, anchor.Y-(panel.Y+panel.Height)+2)
}

func (s *SettingsHub) updateDropdowns(
	mouse rl.Vector2,
	dt float32,
	triggers []ddTrigger,
	allowHover bool,
	getData func(id string) (anchor rl.Rectangle, panelW float32, opts []ddOption),
	onBeforeOpen func(id string),
) (consumed bool, blockBelow bool) {
	_ = dt
	_ = allowHover

	// 1. Если список уже открыт — реагируем только на клики и колесо внутри панели
	if s.ddOpen != "" {
		anchor, panelW, opts := getData(s.ddOpen)
		if anchor.Width <= 0 {
			s.closeDropdown()
		} else {
			panel, _, _ := s.ddPanelRect(anchor, panelW, len(opts))

			if rl.CheckCollisionPointRec(mouse, panel) {
				maxScr := maxFloat(0, float32(len(opts))*22.0-(panel.Height-8))
				if wheel := rl.GetMouseWheelMove(); wheel != 0 && maxScr > 0 {
					s.ddScroll = clampValFloat(s.ddScroll-wheel*22, 0, maxScr)
					return true, true
				}
				if rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
					rowW := panel.Width - 8
					if maxScr > 1 {
						rowW -= 5
					}
					for i, o := range opts {
						ry := panel.Y + 4 + float32(i)*22 - s.ddScroll
						rowR := rl.NewRectangle(panel.X+4, ry, rowW, 20)
						if ry+20 >= panel.Y+2 && ry <= panel.Y+panel.Height-2 && rl.CheckCollisionPointRec(mouse, rowR) {
							if o.onDelete != nil && rl.CheckCollisionPointRec(mouse, ddRowDelRect(rowR)) {
								o.onDelete()
								return true, true
							}
							s.closeDropdown()
							if o.onPick != nil {
								o.onPick()
							}
							return true, true
						}
					}
					return true, true
				}
				return false, true
			}

			if rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
				if rl.CheckCollisionPointRec(mouse, anchor) {
					s.closeDropdown()
					return true, true
				}
				for _, tr := range triggers {
					if tr.id != s.ddOpen && rl.CheckCollisionPointRec(mouse, tr.rect) {
						if onBeforeOpen != nil {
							onBeforeOpen(tr.id)
						}
						s.ddOpen = tr.id
						s.ddScroll = 0
						return true, true
					}
				}
				s.closeDropdown()
				return true, true
			}

			return false, true
		}
	}

	// 2. Ни один список не открыт — открываем строго по клику ЛКМ
	if rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
		for _, tr := range triggers {
			if rl.CheckCollisionPointRec(mouse, tr.rect) {
				if onBeforeOpen != nil {
					onBeforeOpen(tr.id)
				}
				s.ddOpen = tr.id
				s.ddScroll = 0
				return true, true
			}
		}
	}

	return false, false
}

func (s *SettingsHub) drawDropdownTrigger(r rl.Rectangle, label string, fontSize float32, open bool, mouse rl.Vector2, alphaMul float32) {
	drawHubBtn(s.Font, r, "", fontSize, open, false, mouse, alphaMul)
	hot := rl.CheckCollisionPointRec(mouse, r)
	tCol := ColText
	if open || hot {
		tCol = rl.White
	}
	tCol.A = uint8(245 * alphaMul)

	fit := truncateToWidth(s.Font, label, fontSize, 0.25, r.Width-17)
	tw := rl.MeasureTextEx(s.Font, fit, fontSize, 0.25).X
	tx := r.X + (r.Width-10-tw)*0.5 + 1
	if tx < r.X+5 {
		tx = r.X + 5
	}
	rl.DrawTextEx(s.Font, fit, rl.NewVector2(tx, r.Y+(r.Height-fontSize)*0.5), fontSize, 0.25, tCol)

	ax, ay := r.X+r.Width-8, r.Y+r.Height*0.5
	if open {
		rl.DrawTriangle(rl.NewVector2(ax, ay-2.4), rl.NewVector2(ax-2.8, ay+1.8), rl.NewVector2(ax+2.8, ay+1.8), tCol)
	} else {
		rl.DrawTriangle(rl.NewVector2(ax-2.8, ay-1.8), rl.NewVector2(ax, ay+2.4), rl.NewVector2(ax+2.8, ay-1.8), tCol)
	}
}

func (s *SettingsHub) drawDropdownPanel(anchor rl.Rectangle, panelW float32, opts []ddOption, emptyMsg string, mouse rl.Vector2, alphaMul float32) {
	panel, _, _ := s.ddPanelRect(anchor, panelW, len(opts))

	shadow := color.RGBA{2, 6, 18, uint8(160 * alphaMul)}
	rl.DrawRectangleRounded(rl.NewRectangle(panel.X-2, panel.Y-2, panel.Width+4, panel.Height+4), 0.14, 6, shadow)

	pBG := ColBG
	pBG.A = uint8(252 * alphaMul)
	pBrd := colBrightCyan
	pBrd.A = uint8(240 * alphaMul)
	rl.DrawRectangleRounded(panel, 0.14, 6, pBG)
	rl.DrawRectangleRoundedLinesEx(panel, 0.14, 6, 1.2, pBrd)

	if len(opts) == 0 {
		fit := truncateToWidth(s.Font, emptyMsg, 8.4, 0.25, panel.Width-12)
		mw := rl.MeasureTextEx(s.Font, fit, 8.4, 0.25).X
		cM := ColMuted
		cM.A = uint8(225 * alphaMul)
		rl.DrawTextEx(s.Font, fit, rl.NewVector2(panel.X+(panel.Width-mw)*0.5, panel.Y+(panel.Height-8.4)*0.5), 8.4, 0.25, cM)
		return
	}

	totalH := float32(len(opts)) * 22.0
	viewH := panel.Height - 8
	maxScr := maxFloat(0, totalH-viewH)
	s.ddScroll = clampValFloat(s.ddScroll, 0, maxScr)
	rowW := panel.Width - 8
	if maxScr > 1 {
		rowW -= 5
	}

	inPanel := rl.CheckCollisionPointRec(mouse, panel)
	uiBeginScissor(int32(panel.X+2), int32(panel.Y+2), int32(panel.Width-4), int32(panel.Height-4))
	for i, o := range opts {
		ry := panel.Y + 4 + float32(i)*22 - s.ddScroll
		if ry+20 < panel.Y || ry > panel.Y+panel.Height {
			continue
		}
		rowR := rl.NewRectangle(panel.X+4, ry, rowW, 20)
		hot := inPanel && rl.CheckCollisionPointRec(mouse, rowR)

		rBG := colInputBG
		if o.selected {
			rBG = colSatActive
		} else if hot {
			rBG = colSatHover
		}
		rBG.A = uint8(235 * alphaMul)
		rBrd := ColLine
		if hot || o.selected {
			rBrd = colBrightCyan
		}
		rBrd.A = uint8(215 * alphaMul)
		rl.DrawRectangleRounded(rowR, 0.24, 6, rBG)
		rl.DrawRectangleRoundedLinesEx(rowR, 0.24, 6, 1, rBrd)

		maxTextW := rowR.Width - 24
		if o.onDelete != nil {
			maxTextW = rowR.Width - 42
		}

		cName := ColText
		if hot || o.selected {
			cName = rl.White
		}
		cName.A = uint8(245 * alphaMul)
		fit := truncateToWidth(s.Font, o.label, 8.5, 0.25, maxTextW)
		rl.DrawTextEx(s.Font, fit, rl.NewVector2(rowR.X+7, rowR.Y+(rowR.Height-8.5)*0.5), 8.5, 0.25, cName)

		if o.selected {
			checkX := rowR.X + rowR.Width - 10
			if o.onDelete != nil {
				checkX = rowR.X + rowR.Width - 28
			}
			cOk := colBrightCyan
			cOk.A = uint8(245 * alphaMul)
			drawSettingsCheckIcon(checkX, rowR.Y+rowR.Height*0.5, 7.8, cOk)
		}

		delHot := false
		if o.onDelete != nil {
			delR := ddRowDelRect(rowR)
			delHot = inPanel && rl.CheckCollisionPointRec(mouse, delR)
			drawHubBtn(s.Font, delR, "×", 8.8, false, delHot, mouse, alphaMul)
		}

		if delHot && o.deleteHint != "" {
			s.hoveredHint = o.deleteHint
		} else if hot && o.hint != "" {
			s.hoveredHint = o.hint
		}
	}
	rl.EndScissorMode()

	if maxScr > 1 {
		trX := panel.X + panel.Width - 5
		trCol := ColLine
		trCol.A = uint8(135 * alphaMul)
		rl.DrawRectangleRounded(rl.NewRectangle(trX, panel.Y+4, 2.8, viewH), 0.8, 4, trCol)
		thumbH := maxFloat(16, viewH*(viewH/totalH))
		thumbY := panel.Y + 4 + (viewH-thumbH)*clamp01f(s.ddScroll/maxScr)
		thCol := ColBorder
		thCol.A = uint8(230 * alphaMul)
		rl.DrawRectangleRounded(rl.NewRectangle(trX, thumbY, 2.8, thumbH), 0.8, 4, thCol)
	}
}

// --- 1. Вкладка ТЕМА (каталоги БАЗОВЫЕ / МОИ + создание полных скинов + HEX-ввод) ---

func (s *SettingsHub) themeCatalogPanelRect(cx, cy float32) rl.Rectangle {
	itemCount := len(storage.ThemePresets())
	if s.themeCatalog == 2 {
		itemCount = len(s.cfg.CustomStyles)
		if itemCount < 1 {
			itemCount = 1
		}
		if itemCount > 6 {
			itemCount = 6
		}
	}
	h := float32(itemCount)*24.0 + 8.0
	return rl.NewRectangle(cx-114, cy-83, 228, h)
}

func (s *SettingsHub) commitStyleName() {
	name := strings.TrimSpace(s.styleNameInput.String())
	if name == "" {
		s.setStatus("Введите название стиля", 1.8, true)
		return
	}
	if s.creatingStyle {
		id := fmt.Sprintf("s%d", time.Now().UnixNano())
		st := s.cfg.CaptureCustomStyle(id, name)
		s.cfg.CustomStyles = append(s.cfg.CustomStyles, st)
		s.cfg.Theme.Preset = "custom:" + id
		s.creatingStyle = false
		s.applyLive(true)
		s.setStatus("Скин сохранён: "+name, 2.2, false)
		return
	}
	if s.renamingStyleID != "" {
		for i := range s.cfg.CustomStyles {
			if s.cfg.CustomStyles[i].ID == s.renamingStyleID {
				s.cfg.CustomStyles[i].Name = name
				break
			}
		}
		s.renamingStyleID = ""
		s.applyLive(true)
		s.setStatus("Переименовано: "+name, 2.0, false)
	}
}

func (s *SettingsHub) beginPreviewIfNeeded() {
	if s.previewBackup == nil {
		cp := s.cfg
		s.previewBackup = &cp
	}
}

func (s *SettingsHub) updateThemeTab(mouse rl.Vector2, dt float32) bool {
	cx, cy := s.CenterX, s.CenterY
	if dt > 0.05 {
		dt = 0.05
	}

	// 1. Встроенный редактор имени нового / переименовываемого скина
	if s.creatingStyle || s.renamingStyleID != "" {
		inR := rl.NewRectangle(cx-114, cy-106, 172, 21)
		okBtn := rl.NewRectangle(cx+62, cy-106, 24, 21)
		noBtn := rl.NewRectangle(cx+90, cy-106, 24, 21)

		if s.styleNameInput.HandleMouse(inR, s.Font, 9.2) {
			return true
		}
		if s.styleNameInput.UpdateKeyboard(true) {
			s.commitStyleName()
			return true
		}
		if rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
			switch {
			case rl.CheckCollisionPointRec(mouse, okBtn):
				s.commitStyleName()
				return true
			case rl.CheckCollisionPointRec(mouse, noBtn):
				s.creatingStyle = false
				s.renamingStyleID = ""
				return true
			case rl.CheckCollisionPointRec(mouse, inR):
				return true
			default:
				s.creatingStyle = false
				s.renamingStyleID = ""
			}
		}
		return false
	}

	baseBtn := rl.NewRectangle(cx-114, cy-106, 74, 21)
	myBtn := rl.NewRectangle(cx-36, cy-106, 74, 21)
	addBtn := rl.NewRectangle(cx+42, cy-106, 72, 21)

	inBase := rl.CheckCollisionPointRec(mouse, baseBtn)
	inMy := rl.CheckCollisionPointRec(mouse, myBtn)

	// 2. Активный выпадающий каталог (открытие, переключение и закрытие только по клику)
	if s.themeCatalog != 0 {
		panel := s.themeCatalogPanelRect(cx, cy)
		inPanel := rl.CheckCollisionPointRec(mouse, panel)
		inTop := inBase || inMy

		if !inPanel {
			s.cancelStylePreview()
			if !inTop && rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
				s.closeThemeCatalog()
				return true
			}
		}

		if rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
			if inBase {
				if s.themeCatalog == 1 {
					s.closeThemeCatalog()
				} else {
					s.themeCatalog = 1
					s.catScroll = 0
					s.cancelStylePreview()
				}
				return true
			}
			if inMy {
				if s.themeCatalog == 2 {
					s.closeThemeCatalog()
				} else {
					s.themeCatalog = 2
					s.catScroll = 0
					s.cancelStylePreview()
				}
				return true
			}
		}

		if inPanel {
			if s.themeCatalog == 1 {
				presets := storage.ThemePresets()
				previewed := false
				for i, p := range presets {
					rowR := rl.NewRectangle(panel.X+4, panel.Y+4+float32(i)*24, panel.Width-8, 22)
					if rl.CheckCollisionPointRec(mouse, rowR) {
						s.beginPreviewIfNeeded()
						tmp := *s.previewBackup
						tmp.Theme = p.Theme
						tmp.Avatar.SyncWithTheme = true
						tmp.Avatar.WingTint = storage.RGB{R: 255, G: 255, B: 255}
						ApplyAppTheme(tmp)
						previewed = true

						if rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
							s.cfg = tmp
							s.previewBackup = nil
							s.themeCatalog = 0
							s.applyLive(true)
							s.Actions.Record("theme.set_preset", p.ID, "Скин: "+p.Name, false)
							s.setStatus("Скин: "+p.Name, 1.8, false)
							return true
						}
						break
					}
				}
				if !previewed {
					s.cancelStylePreview()
				}
				return rl.IsMouseButtonPressed(rl.MouseButtonLeft)
			}

			// Каталог МОИ (N)
			total := len(s.cfg.CustomStyles)
			maxScr := maxFloat(0, float32(total)*24.0-(panel.Height-8))
			if wheel := rl.GetMouseWheelMove(); wheel != 0 && maxScr > 0 {
				s.catScroll = clampValFloat(s.catScroll-wheel*24, 0, maxScr)
				return true
			}

			previewed := false
			for i, st := range s.cfg.CustomStyles {
				ry := panel.Y + 4 + float32(i)*24 - s.catScroll
				if ry+22 < panel.Y+2 || ry > panel.Y+panel.Height-2 {
					continue
				}
				rowR := rl.NewRectangle(panel.X+4, ry, panel.Width-8, 22)
				renR := rl.NewRectangle(rowR.X+rowR.Width-58, rowR.Y+2, 18, 18)
				updR := rl.NewRectangle(rowR.X+rowR.Width-38, rowR.Y+2, 18, 18)
				delR := rl.NewRectangle(rowR.X+rowR.Width-18, rowR.Y+2, 18, 18)

				if rl.CheckCollisionPointRec(mouse, rowR) {
					onBtn := rl.CheckCollisionPointRec(mouse, renR) ||
						rl.CheckCollisionPointRec(mouse, updR) ||
						rl.CheckCollisionPointRec(mouse, delR)
					if !onBtn {
						s.beginPreviewIfNeeded()
						tmp := *s.previewBackup
						tmp.ApplyCustomStyle(st)
						ApplyAppTheme(tmp)
						previewed = true
					} else {
						s.cancelStylePreview()
					}

					if rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
						switch {
						case rl.CheckCollisionPointRec(mouse, renR):
							s.cancelStylePreview()
							s.themeCatalog = 0
							s.creatingStyle = false
							s.renamingStyleID = st.ID
							s.styleNameInput.SetText(st.Name)
							s.styleNameInput.SelectAll()
							return true
						case rl.CheckCollisionPointRec(mouse, updR):
							s.cancelStylePreview()
							updated := s.cfg.CaptureCustomStyle(st.ID, st.Name)
							s.cfg.CustomStyles[i] = updated
							s.cfg.Theme.Preset = "custom:" + st.ID
							s.applyLive(true)
							s.setStatus("Обновлён скин: "+st.Name, 2.0, false)
							return true
						case rl.CheckCollisionPointRec(mouse, delR):
							s.cancelStylePreview()
							deletedName := st.Name
							s.cfg.CustomStyles = append(s.cfg.CustomStyles[:i], s.cfg.CustomStyles[i+1:]...)
							if s.cfg.Theme.Preset == "custom:"+st.ID {
								s.cfg.Theme.Preset = "custom"
							}
							s.applyLive(true)
							s.setStatus("Удалён скин: "+deletedName, 2.0, false)
							return true
						default:
							if s.previewBackup != nil {
								s.cfg = *s.previewBackup
							}
							s.cfg.ApplyCustomStyle(st)
							s.previewBackup = nil
							s.themeCatalog = 0
							s.applyLive(true)
							s.Actions.Record("theme.set_style", st.ID, "Скин: "+st.Name, false)
							s.setStatus("Скин: "+st.Name, 1.8, false)
							return true
						}
					}
					break
				}
			}
			if !previewed {
				s.cancelStylePreview()
			}
			return rl.IsMouseButtonPressed(rl.MouseButtonLeft)
		}
		return false
	}

	// 3. HEX-поле цвета
	hexRect := rl.NewRectangle(cx-54, cy-46, 94, 21)
	if s.themeHexInput.HandleMouse(hexRect, s.Font, 9.4) {
		s.themeHexFocused = true
		return true
	}
	if s.themeHexInput.UpdateKeyboard(s.themeHexFocused) {
		s.commitThemeHexIfFocused()
		return true
	}

	// 4. Ползунки R / G / B / Прозрачность
	rgb := s.themeTargetRGBPtr()
	tracks := [4]rl.Rectangle{
		rl.NewRectangle(cx-76, cy-10, 152, 4.5),
		rl.NewRectangle(cx-76, cy+12, 152, 4.5),
		rl.NewRectangle(cx-76, cy+34, 152, 4.5),
		rl.NewRectangle(cx-76, cy+56, 152, 4.5),
	}

	if v, ch, cons := s.updateSlider("th_r", tracks[0], float32(rgb.R)/255.0, mouse); cons {
		s.commitThemeHexIfFocused()
		if ch {
			rgb.R = uint8(math.Round(float64(v * 255)))
			s.cfg.Theme.Preset = "custom"
			s.applyLive(false)
		}
		return true
	}
	if v, ch, cons := s.updateSlider("th_g", tracks[1], float32(rgb.G)/255.0, mouse); cons {
		s.commitThemeHexIfFocused()
		if ch {
			rgb.G = uint8(math.Round(float64(v * 255)))
			s.cfg.Theme.Preset = "custom"
			s.applyLive(false)
		}
		return true
	}
	if v, ch, cons := s.updateSlider("th_b", tracks[2], float32(rgb.B)/255.0, mouse); cons {
		s.commitThemeHexIfFocused()
		if ch {
			rgb.B = uint8(math.Round(float64(v * 255)))
			s.cfg.Theme.Preset = "custom"
			s.applyLive(false)
		}
		return true
	}
	opRatio := (s.cfg.Theme.Opacity - 0.60) / 0.40
	if v, ch, cons := s.updateSlider("th_op", tracks[3], opRatio, mouse); cons {
		s.commitThemeHexIfFocused()
		if ch {
			s.cfg.Theme.Opacity = 0.60 + v*0.40
			s.applyLive(false)
		}
		return true
	}

	if !rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
		return false
	}

	if rl.CheckCollisionPointRec(mouse, hexRect) {
		s.themeHexFocused = true
		return true
	}
	s.commitThemeHexIfFocused()

	if inBase {
		s.themeCatalog = 1
		s.catScroll = 0
		return true
	}
	if inMy {
		s.themeCatalog = 2
		s.catScroll = 0
		return true
	}
	if rl.CheckCollisionPointRec(mouse, addBtn) {
		s.closeThemeCatalog()
		s.creatingStyle = true
		s.renamingStyleID = ""
		s.styleNameInput.SetText(fmt.Sprintf("Скин %d", len(s.cfg.CustomStyles)+1))
		s.styleNameInput.SelectAll()
		return true
	}

	for i := 0; i < 4; i++ {
		btn := rl.NewRectangle(cx-114+float32(i)*58, cy-76, 54, 20)
		if rl.CheckCollisionPointRec(mouse, btn) {
			s.themeTarget = i
			s.syncThemeHexFromModel()
			return true
		}
	}

	copyHexBtn := rl.NewRectangle(cx+46, cy-46, 68, 21)
	if rl.CheckCollisionPointRec(mouse, copyHexBtn) {
		hexStr := fmt.Sprintf("#%02X%02X%02X", rgb.R, rgb.G, rgb.B)
		SetClipboardTextWin(hexStr)
		s.setStatus("Скопирован HEX: "+hexStr, 1.8, false)
		return true
	}

	resetBtn := rl.NewRectangle(cx-56, cy+80, 112, 20)
	if rl.CheckCollisionPointRec(mouse, resetBtn) {
		s.cfg.Theme = storage.DefaultThemeSettings()
		s.cfg.Avatar.SyncWithTheme = true
		s.cfg.Avatar.WingTint = storage.RGB{R: 255, G: 255, B: 255}
		s.applyLive(true)
		s.setStatus("Тема сброшена по умолчанию", 2.0, false)
		return true
	}
	return false
}

func (s *SettingsHub) drawThemeTab(mouse rl.Vector2, alphaMul float32) {
	cx, cy := s.CenterX, s.CenterY
	s.drawTabTitle("НАСТРОЙКИ • ТЕМА", alphaMul)

	catOpen := s.themeCatalog != 0
	// При открытом каталоге не подсвечиваем подсказки элементов под ним
	underMouse := mouse
	if catOpen {
		underMouse = rl.NewVector2(-9999, -9999)
	}

	// 1. Верхняя полоса: каталоги скинов или ввод имени нового скина
	if s.creatingStyle || s.renamingStyleID != "" {
		inR := rl.NewRectangle(cx-114, cy-106, 172, 21)
		okBtn := rl.NewRectangle(cx+62, cy-106, 24, 21)
		noBtn := rl.NewRectangle(cx+90, cy-106, 24, 21)

		inBG := colInputBG
		inBG.A = uint8(244 * alphaMul)
		inBrd := colBrightCyan
		inBrd.A = uint8(240 * alphaMul)
		rl.DrawRectangleRounded(inR, 0.25, 6, inBG)
		rl.DrawRectangleRoundedLinesEx(inR, 0.25, 6, 1.1, inBrd)
		s.styleNameInput.Draw(
			rl.NewRectangle(inR.X+5, inR.Y+2, inR.Width-10, inR.Height-4),
			s.Font,
			9.2,
			"Название скина...",
			true,
			alphaMul,
		)
		drawHubBtn(s.Font, okBtn, "", 10.0, true, false, mouse, alphaMul)
		okCol := rl.White
		okCol.A = uint8(245 * alphaMul)
		drawSettingsCheckIcon(okBtn.X+okBtn.Width*0.5, okBtn.Y+okBtn.Height*0.5, 8.5, okCol)
		drawHubBtn(s.Font, noBtn, "×", 10.5, false, rl.CheckCollisionPointRec(mouse, noBtn), mouse, alphaMul)
		if rl.CheckCollisionPointRec(mouse, okBtn) {
			s.hoveredHint = "Сохранить название скина (Enter)"
		} else if rl.CheckCollisionPointRec(mouse, noBtn) {
			s.hoveredHint = "Отменить (Esc)"
		} else if rl.CheckCollisionPointRec(mouse, inR) {
			s.hoveredHint = "Введите имя скина и нажмите Enter"
		}
	} else {
		baseBtn := rl.NewRectangle(cx-114, cy-106, 74, 21)
		myBtn := rl.NewRectangle(cx-36, cy-106, 74, 21)
		addBtn := rl.NewRectangle(cx+42, cy-106, 72, 21)

		myLbl := fmt.Sprintf("МОИ (%d) v", len(s.cfg.CustomStyles))
		drawHubBtn(s.Font, baseBtn, "БАЗОВ. v", 8.2, s.themeCatalog == 1, false, mouse, alphaMul)
		drawHubBtn(s.Font, myBtn, myLbl, 8.0, s.themeCatalog == 2, false, mouse, alphaMul)
		drawHubBtn(s.Font, addBtn, "+ СТИЛЬ", 8.2, false, false, mouse, alphaMul)

		if rl.CheckCollisionPointRec(mouse, baseBtn) {
			s.hoveredHint = "Клик — каталог встроенных скинов"
		} else if rl.CheckCollisionPointRec(mouse, myBtn) {
			s.hoveredHint = "Ваши сохранённые скины (тема + цвета аватара)"
		} else if rl.CheckCollisionPointRec(mouse, addBtn) {
			s.hoveredHint = "Сохранить текущую тему и аватара как новый скин"
		}
	}

	// 2. Выбор редактируемой части темы
	targets := [4]string{"АКЦЕНТ", "КОНТУР", "ФОН", "ТЕКСТ"}
	targetHints := [4]string{
		"Цвет активных кнопок и выделений",
		"Цвет обводок, рамок и заголовков",
		"Цвет фона шестигранников и панелей",
		"Основной цвет текста в интерфейсе",
	}
	for i := 0; i < 4; i++ {
		btn := rl.NewRectangle(cx-114+float32(i)*58, cy-76, 54, 20)
		drawHubBtn(s.Font, btn, targets[i], 8.2, s.themeTarget == i, false, underMouse, alphaMul)
		if rl.CheckCollisionPointRec(underMouse, btn) {
			s.hoveredHint = targetHints[i]
		}
	}

	// 3. Превью цвета + редактируемое HEX-поле + КОП.
	rgb := *s.themeTargetRGBPtr()
	swatch := rl.NewRectangle(cx-114, cy-46, 54, 21)
	rl.DrawRectangleRounded(swatch, 0.3, 6, rgb.RGBA(uint8(255*alphaMul)))
	brd := ColBorder
	brd.A = uint8(230 * alphaMul)
	rl.DrawRectangleRoundedLinesEx(swatch, 0.3, 6, 1, brd)

	hexRect := rl.NewRectangle(cx-54, cy-46, 94, 21)
	hBG := colInputBG
	hBG.A = uint8(240 * alphaMul)
	hBrd := ColBorder
	if s.themeHexFocused {
		hBrd = colBrightCyan
	}
	hBrd.A = uint8(235 * alphaMul)
	rl.DrawRectangleRounded(hexRect, 0.25, 6, hBG)
	rl.DrawRectangleRoundedLinesEx(hexRect, 0.25, 6, 1, hBrd)
	s.themeHexInput.Draw(
		rl.NewRectangle(hexRect.X+5, hexRect.Y+2, hexRect.Width-10, hexRect.Height-4),
		s.Font,
		9.4,
		"#RRGGBB",
		s.themeHexFocused,
		alphaMul,
	)
	if rl.CheckCollisionPointRec(underMouse, hexRect) {
		s.hoveredHint = "HEX-код цвета: вставьте через Ctrl+V и Enter"
	}

	copyHexBtn := rl.NewRectangle(cx+46, cy-46, 68, 21)
	drawHubBtn(s.Font, copyHexBtn, "КОП. HEX", 8.0, false, false, underMouse, alphaMul)
	if rl.CheckCollisionPointRec(underMouse, copyHexBtn) {
		s.hoveredHint = "Скопировать текущий HEX-код в буфер"
	}

	// 4. Ползунки R / G / B / Прозрачность
	tracks := [4]rl.Rectangle{
		rl.NewRectangle(cx-76, cy-10, 152, 4.5),
		rl.NewRectangle(cx-76, cy+12, 152, 4.5),
		rl.NewRectangle(cx-76, cy+34, 152, 4.5),
		rl.NewRectangle(cx-76, cy+56, 152, 4.5),
	}
	s.drawSlider("R", fmt.Sprintf("%3d", rgb.R), "Красный канал (0–255)", tracks[0], float32(rgb.R)/255.0, color.RGBA{248, 113, 113, 255}, s.activeSlider == "th_r", underMouse, alphaMul)
	s.drawSlider("G", fmt.Sprintf("%3d", rgb.G), "Зелёный канал (0–255)", tracks[1], float32(rgb.G)/255.0, color.RGBA{52, 211, 153, 255}, s.activeSlider == "th_g", underMouse, alphaMul)
	s.drawSlider("B", fmt.Sprintf("%3d", rgb.B), "Синий канал (0–255)", tracks[2], float32(rgb.B)/255.0, color.RGBA{96, 165, 250, 255}, s.activeSlider == "th_b", underMouse, alphaMul)
	opRatio := (s.cfg.Theme.Opacity - 0.60) / 0.40
	s.drawSlider("ПРОЗ", fmt.Sprintf("%d%%", int(math.Round(float64(s.cfg.Theme.Opacity*100)))), "Прозрачность окон и панелей ОСМ", tracks[3], opRatio, colBrightCyan, s.activeSlider == "th_op", underMouse, alphaMul)

	resetBtn := rl.NewRectangle(cx-56, cy+80, 112, 20)
	drawHubBtn(s.Font, resetBtn, "СБРОС ТЕМЫ", 8.4, false, false, underMouse, alphaMul)
	if rl.CheckCollisionPointRec(underMouse, resetBtn) {
		s.hoveredHint = "Вернуть стандартную палитру Циан"
	}

	// 5. Выпадающий каталог (рисуется поверх контролов)
	if catOpen {
		panel := s.themeCatalogPanelRect(cx, cy)
		pBG := ColBG
		pBG.A = uint8(250 * alphaMul)
		pBrd := colBrightCyan
		pBrd.A = uint8(240 * alphaMul)
		rl.DrawRectangleRounded(panel, 0.14, 6, pBG)
		rl.DrawRectangleRoundedLinesEx(panel, 0.14, 6, 1.2, pBrd)

		if s.themeCatalog == 1 {
			presets := storage.ThemePresets()
			for i, p := range presets {
				rowR := rl.NewRectangle(panel.X+4, panel.Y+4+float32(i)*24, panel.Width-8, 22)
				hot := rl.CheckCollisionPointRec(mouse, rowR)
				active := strings.EqualFold(s.cfg.Theme.Preset, p.ID)

				rBG := colInputBG
				if active {
					rBG = colSatActive
				} else if hot {
					rBG = colSatHover
				}
				rBG.A = uint8(235 * alphaMul)
				rBrd := ColLine
				if hot || active {
					rBrd = colBrightCyan
				}
				rBrd.A = uint8(215 * alphaMul)
				rl.DrawRectangleRounded(rowR, 0.24, 6, rBG)
				rl.DrawRectangleRoundedLinesEx(rowR, 0.24, 6, 1, rBrd)

				s.drawMiniPalette(rowR.X+7, rowR.Y+7.8, [4]storage.RGB{
					p.Theme.Accent, p.Theme.Border, p.Theme.PanelBG, p.Theme.Text,
				}, alphaMul)

				cName := ColText
				if hot || active {
					cName = rl.White
				}
				cName.A = uint8(245 * alphaMul)
				rl.DrawTextEx(s.Font, p.Name, rl.NewVector2(rowR.X+44, rowR.Y+6), 9.0, 0.35, cName)

				if active {
					cOk := colBrightCyan
					cOk.A = uint8(245 * alphaMul)
					drawSettingsCheckIcon(rowR.X+rowR.Width-11, rowR.Y+rowR.Height*0.5, 8.5, cOk)
				}
				if hot {
					s.hoveredHint = "Клик — применить базовый скин «" + p.Name + "»"
				}
			}
		} else {
			if len(s.cfg.CustomStyles) == 0 {
				msg := "Пусто • нажмите + СТИЛЬ"
				mw := rl.MeasureTextEx(s.Font, msg, 8.6, 0.35).X
				cM := ColMuted
				cM.A = uint8(220 * alphaMul)
				rl.DrawTextEx(s.Font, msg, rl.NewVector2(panel.X+(panel.Width-mw)*0.5, panel.Y+10), 8.6, 0.35, cM)
			} else {
				uiBeginScissor(int32(panel.X+2), int32(panel.Y+2), int32(panel.Width-4), int32(panel.Height-4))
				for i, st := range s.cfg.CustomStyles {
					ry := panel.Y + 4 + float32(i)*24 - s.catScroll
					if ry+22 < panel.Y || ry > panel.Y+panel.Height {
						continue
					}
					rowR := rl.NewRectangle(panel.X+4, ry, panel.Width-8, 22)
					renR := rl.NewRectangle(rowR.X+rowR.Width-58, rowR.Y+2, 18, 18)
					updR := rl.NewRectangle(rowR.X+rowR.Width-38, rowR.Y+2, 18, 18)
					delR := rl.NewRectangle(rowR.X+rowR.Width-18, rowR.Y+2, 18, 18)

					hot := rl.CheckCollisionPointRec(mouse, rowR)
					active := s.cfg.Theme.Preset == "custom:"+st.ID

					rBG := colInputBG
					if active {
						rBG = colSatActive
					} else if hot {
						rBG = colSatHover
					}
					rBG.A = uint8(235 * alphaMul)
					rBrd := ColLine
					if hot || active {
						rBrd = colBrightCyan
					}
					rBrd.A = uint8(215 * alphaMul)
					rl.DrawRectangleRounded(rowR, 0.24, 6, rBG)
					rl.DrawRectangleRoundedLinesEx(rowR, 0.24, 6, 1, rBrd)

					eyeSw := st.EyeInner
					if st.SyncWithTheme {
						eyeSw = st.Theme.Accent
					}
					s.drawMiniPalette(rowR.X+6, rowR.Y+7.8, [4]storage.RGB{
						st.Theme.Accent, st.Theme.Border, st.Theme.PanelBG, eyeSw,
					}, alphaMul)

					fitName := truncateToWidth(s.Font, st.Name, 8.8, 0.3, rowR.Width-104)
					cName := ColText
					if hot || active {
						cName = rl.White
					}
					cName.A = uint8(245 * alphaMul)
					rl.DrawTextEx(s.Font, fitName, rl.NewVector2(rowR.X+42, rowR.Y+6), 8.8, 0.3, cName)

					drawHubBtn(s.Font, renR, "И", 8.0, false, false, mouse, alphaMul)
					drawHubBtn(s.Font, updR, "", 9.0, false, false, mouse, alphaMul)
					updCol := ColText
					if rl.CheckCollisionPointRec(mouse, updR) {
						updCol = rl.White
					}
					updCol.A = uint8(240 * alphaMul)
					drawSettingsRefreshIcon(updR.X+updR.Width*0.5, updR.Y+updR.Height*0.5, 4.6, updCol)
					drawHubBtn(s.Font, delR, "×", 9.5, false, rl.CheckCollisionPointRec(mouse, delR), mouse, alphaMul)

					switch {
					case rl.CheckCollisionPointRec(mouse, renR):
						s.hoveredHint = "Переименовать скин «" + st.Name + "»"
					case rl.CheckCollisionPointRec(mouse, updR):
						s.hoveredHint = "Перезаписать скин текущими цветами"
					case rl.CheckCollisionPointRec(mouse, delR):
						s.hoveredHint = "Удалить скин «" + st.Name + "»"
					case hot:
						s.hoveredHint = "Клик — применить скин «" + st.Name + "»"
					}
				}
				rl.EndScissorMode()
			}
		}
	}

	s.drawTabStatus("Скины, HEX-код и живая палитра", alphaMul)
}

// --- 2. Вкладка АВАТАР ---

func overlayModeLabel(mode string) string {
	switch mode {
	case OverlayModeSmart:
		return "Умный слой"
	case OverlayModeAlwaysTop:
		return "Всегда поверх"
	case OverlayModeNormal:
		return "Обычное окно"
	default:
		return "Скрывать в играх"
	}
}

func (s *SettingsHub) avatarOverlayOptions() []ddOption {
	opts := AvatarOverlayModeOptions()
	out := make([]ddOption, 0, len(opts))
	for _, mode := range opts {
		m := mode
		lbl := overlayModeLabel(m)
		out = append(out, ddOption{
			label:    lbl,
			selected: s.cfg.Avatar.OverlayMode == m,
			hint:     "Режим окна: " + lbl,
			onPick: func() {
				s.cfg.Avatar.OverlayMode = m
				s.applyLive(true)
				s.Actions.Record("avatar.set_overlay", m, "Слой: "+lbl, false)
				s.setStatus("Слой: "+lbl, 2.0, false)
			},
		})
	}
	return out
}

func (s *SettingsHub) updateAvatarTab(mouse rl.Vector2, dt float32) bool {
	cx, cy := s.CenterX, s.CenterY
	overlayBtn := rl.NewRectangle(cx-114, cy+36, 130, 20)
	triggers := []ddTrigger{{id: "dd_overlay", rect: overlayBtn}}

	if cons, blk := s.updateDropdowns(
		mouse, dt, triggers, s.activeSlider == "" && !s.avatarHexFocused,
		func(id string) (rl.Rectangle, float32, []ddOption) {
			return overlayBtn, 148, s.avatarOverlayOptions()
		},
		nil,
	); blk {
		return cons
	}

	hexRect := rl.NewRectangle(cx-58, cy-54, 92, 19)
	if s.avatarHexInput.HandleMouse(hexRect, s.Font, 9.0) {
		s.avatarHexFocused = true
		return true
	}
	if s.avatarHexInput.UpdateKeyboard(s.avatarHexFocused) {
		s.commitAvatarHexIfFocused()
		return true
	}

	rgb := s.avatarPreviewRGB()
	tracks := [5]rl.Rectangle{
		rl.NewRectangle(cx-76, cy-22, 152, 4.5), // R
		rl.NewRectangle(cx-76, cy-4, 152, 4.5),  // G
		rl.NewRectangle(cx-76, cy+14, 152, 4.5), // B
		rl.NewRectangle(cx-76, cy+72, 152, 4.5), // Автосон
		rl.NewRectangle(cx-76, cy+91, 152, 4.5), // Подсказка
	}

	if v, ch, cons := s.updateSlider("av_r", tracks[0], float32(rgb.R)/255.0, mouse); cons {
		s.commitAvatarHexIfFocused()
		if ch {
			rgb.R = uint8(math.Round(float64(v * 255)))
			s.applyAvatarRGB(rgb, false)
		}
		return true
	}
	if v, ch, cons := s.updateSlider("av_g", tracks[1], float32(rgb.G)/255.0, mouse); cons {
		s.commitAvatarHexIfFocused()
		if ch {
			rgb.G = uint8(math.Round(float64(v * 255)))
			s.applyAvatarRGB(rgb, false)
		}
		return true
	}
	if v, ch, cons := s.updateSlider("av_b", tracks[2], float32(rgb.B)/255.0, mouse); cons {
		s.commitAvatarHexIfFocused()
		if ch {
			rgb.B = uint8(math.Round(float64(v * 255)))
			s.applyAvatarRGB(rgb, false)
		}
		return true
	}

	sleepRatio := clamp01f(s.cfg.Avatar.AutoSleepSec / 900.0)
	if v, ch, cons := s.updateSlider("av_sleep", tracks[3], sleepRatio, mouse); cons {
		s.commitAvatarHexIfFocused()
		if ch {
			mins := math.Round(float64(v * 15.0))
			s.cfg.Avatar.AutoSleepSec = float32(mins * 60.0)
			s.applyLive(false)
		}
		return true
	}

	tipRatio := clamp01f((s.cfg.Avatar.TooltipDelaySec - 0.2) / 2.8)
	if v, ch, cons := s.updateSlider("av_tip", tracks[4], tipRatio, mouse); cons {
		s.commitAvatarHexIfFocused()
		if ch {
			s.cfg.Avatar.TooltipDelaySec = float32(math.Round(float64(0.2+v*2.8)*10) / 10)
			s.applyLive(false)
		}
		return true
	}

	if !rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
		return false
	}

	if rl.CheckCollisionPointRec(mouse, hexRect) {
		s.avatarHexFocused = true
		return true
	}
	s.commitAvatarHexIfFocused()

	if rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx+40, cy-54, 72, 19)) {
		hexStr := fmt.Sprintf("#%02X%02X%02X", rgb.R, rgb.G, rgb.B)
		SetClipboardTextWin(hexStr)
		s.setStatus("Скопирован HEX: "+hexStr, 1.8, false)
		return true
	}

	syncBtn := rl.NewRectangle(cx-108, cy-106, 134, 20)
	if rl.CheckCollisionPointRec(mouse, syncBtn) {
		s.cfg.Avatar.SyncWithTheme = !s.cfg.Avatar.SyncWithTheme
		s.applyLive(true)
		return true
	}
	resetAvBtn := rl.NewRectangle(cx+32, cy-106, 76, 20)
	if rl.CheckCollisionPointRec(mouse, resetAvBtn) {
		s.cfg.Avatar = storage.DefaultAvatarSettings()
		s.applyLive(true)
		s.setStatus("Аватар сброшен", 1.8, false)
		return true
	}

	for i := 0; i < 5; i++ {
		btn := rl.NewRectangle(cx-115+float32(i)*47, cy-79, 43, 19)
		if rl.CheckCollisionPointRec(mouse, btn) {
			s.avatarColorTarget = i
			s.syncAvatarHexFromModel()
			return true
		}
	}

	sleepStartBtn := rl.NewRectangle(cx+22, cy+36, 92, 20)
	if rl.CheckCollisionPointRec(mouse, sleepStartBtn) {
		s.cfg.Avatar.StartSleeping = !s.cfg.Avatar.StartSleeping
		s.applyLive(true)
		return true
	}

	return false
}

func (s *SettingsHub) drawAvatarTab(mouse rl.Vector2, alphaMul float32) {
	cx, cy := s.CenterX, s.CenterY
	s.drawTabTitle("НАСТРОЙКИ • АВАТАР", alphaMul)

	underMouse := mouse
	if s.ddOpen == "dd_overlay" {
		underMouse = rl.NewVector2(-9999, -9999)
	}

	syncBtn := rl.NewRectangle(cx-108, cy-106, 134, 20)
	resetAvBtn := rl.NewRectangle(cx+32, cy-106, 76, 20)
	syncLbl := "ГЛАЗ ПО ТЕМЕ: ВЫКЛ"
	if s.cfg.Avatar.SyncWithTheme {
		syncLbl = "ГЛАЗ ПО ТЕМЕ: ВКЛ"
	}
	drawHubBtn(s.Font, syncBtn, syncLbl, 8.4, s.cfg.Avatar.SyncWithTheme, false, mouse, alphaMul)
	drawHubBtn(s.Font, resetAvBtn, "СБРОС", 8.4, false, false, mouse, alphaMul)
	if rl.CheckCollisionPointRec(mouse, syncBtn) {
		s.hoveredHint = "Красить глаз и луч автоматически в цвет темы"
	} else if rl.CheckCollisionPointRec(mouse, resetAvBtn) {
		s.hoveredHint = "Сбросить цвета и поведение аватара"
	}

	parts := [5]string{"ЗРАЧ", "КРАЙ", "КОЛЬЦ", "КРЫЛО", "ЛУЧ"}
	partHints := [5]string{
		"Внутренний цвет зрачка аватара",
		"Внешний градиент радужки глаза",
		"Цвет светящегося кольца вокруг глаза",
		"Оттенок крыла (#FFFFFF = оригинал)",
		"Цвет голографического луча из глаза",
	}
	for i := 0; i < 5; i++ {
		btn := rl.NewRectangle(cx-115+float32(i)*47, cy-79, 43, 19)
		drawHubBtn(s.Font, btn, parts[i], 7.8, s.avatarColorTarget == i, false, mouse, alphaMul)
		if rl.CheckCollisionPointRec(mouse, btn) {
			s.hoveredHint = partHints[i]
		}
	}

	rgb := s.avatarPreviewRGB()
	swatch := rl.NewRectangle(cx-112, cy-54, 48, 19)
	rl.DrawRectangleRounded(swatch, 0.3, 6, rgb.RGBA(uint8(255*alphaMul)))
	brd := ColBorder
	brd.A = uint8(225 * alphaMul)
	rl.DrawRectangleRoundedLinesEx(swatch, 0.3, 6, 1, brd)

	hexRect := rl.NewRectangle(cx-58, cy-54, 92, 19)
	hBG := colInputBG
	hBG.A = uint8(240 * alphaMul)
	hBrd := ColBorder
	if s.avatarHexFocused {
		hBrd = colBrightCyan
	}
	hBrd.A = uint8(235 * alphaMul)
	rl.DrawRectangleRounded(hexRect, 0.25, 6, hBG)
	rl.DrawRectangleRoundedLinesEx(hexRect, 0.25, 6, 1, hBrd)
	s.avatarHexInput.Draw(
		rl.NewRectangle(hexRect.X+5, hexRect.Y+2, hexRect.Width-10, hexRect.Height-4),
		s.Font,
		9.0,
		"#RRGGBB",
		s.avatarHexFocused,
		alphaMul,
	)
	if rl.CheckCollisionPointRec(underMouse, hexRect) {
		s.hoveredHint = "HEX-код цвета аватара (Ctrl+V и Enter)"
	}

	copyBtn := rl.NewRectangle(cx+40, cy-54, 72, 19)
	drawHubBtn(s.Font, copyBtn, "КОП. HEX", 7.8, false, false, underMouse, alphaMul)
	if rl.CheckCollisionPointRec(underMouse, copyBtn) {
		s.hoveredHint = "Скопировать HEX-код в буфер обмена"
	}

	tracks := [5]rl.Rectangle{
		rl.NewRectangle(cx-76, cy-22, 152, 4.5),
		rl.NewRectangle(cx-76, cy-4, 152, 4.5),
		rl.NewRectangle(cx-76, cy+14, 152, 4.5),
		rl.NewRectangle(cx-76, cy+72, 152, 4.5),
		rl.NewRectangle(cx-76, cy+91, 152, 4.5),
	}
	s.drawSlider("R", fmt.Sprintf("%3d", rgb.R), "Красный канал цвета (0–255)", tracks[0], float32(rgb.R)/255.0, color.RGBA{248, 113, 113, 255}, s.activeSlider == "av_r", underMouse, alphaMul)
	s.drawSlider("G", fmt.Sprintf("%3d", rgb.G), "Зелёный канал цвета (0–255)", tracks[1], float32(rgb.G)/255.0, color.RGBA{52, 211, 153, 255}, s.activeSlider == "av_g", underMouse, alphaMul)
	s.drawSlider("B", fmt.Sprintf("%3d", rgb.B), "Синий канал цвета (0–255)", tracks[2], float32(rgb.B)/255.0, color.RGBA{96, 165, 250, 255}, s.activeSlider == "av_b", underMouse, alphaMul)

	overlayBtn := rl.NewRectangle(cx-114, cy+36, 130, 20)
	sleepStartBtn := rl.NewRectangle(cx+22, cy+36, 92, 20)
	s.drawDropdownTrigger(overlayBtn, overlayModeLabel(s.cfg.Avatar.OverlayMode), 8.2, s.ddOpen == "dd_overlay", mouse, alphaMul)
	slStartLbl := "СТАРТ: БОДР."
	if s.cfg.Avatar.StartSleeping {
		slStartLbl = "СТАРТ: СОН"
	}
	drawHubBtn(s.Font, sleepStartBtn, slStartLbl, 8.2, s.cfg.Avatar.StartSleeping, false, mouse, alphaMul)
	if rl.CheckCollisionPointRec(mouse, overlayBtn) {
		s.hoveredHint = "Режим окна поверх других программ и игр"
	} else if rl.CheckCollisionPointRec(mouse, sleepStartBtn) {
		s.hoveredHint = "Запускать ОСМ сразу спящей или активной"
	}

	sleepTxt := "ВЫКЛ"
	if s.cfg.Avatar.AutoSleepSec > 0 {
		sleepTxt = fmt.Sprintf("%dм", int(math.Round(float64(s.cfg.Avatar.AutoSleepSec/60.0))))
	}
	s.drawSlider("СОН", sleepTxt, "Время до автоматического сна (0 = выкл)", tracks[3], clamp01f(s.cfg.Avatar.AutoSleepSec/900.0), colBrightCyan, s.activeSlider == "av_sleep", mouse, alphaMul)

	tipTxt := fmt.Sprintf("%.1fс", s.cfg.Avatar.TooltipDelaySec)
	s.drawSlider("ПОДС", tipTxt, "Задержка перед голограммой подсказки у глаза", tracks[4], clamp01f((s.cfg.Avatar.TooltipDelaySec-0.2)/2.8), colBrightCyan, s.activeSlider == "av_tip", mouse, alphaMul)

	if s.ddOpen == "dd_overlay" {
		s.drawDropdownPanel(overlayBtn, 148, s.avatarOverlayOptions(), "", mouse, alphaMul)
	}

	s.drawTabStatus("Цвета глаза, крыла и поведение", alphaMul)
}

// --- 3. Вкладка ХОТКЕИ (9 глобальных действий + захват клавиш + переименование) ---

func rlKeyToBindName(k int32) (string, bool) {
	if k >= 'A' && k <= 'Z' {
		return string(rune(k)), true
	}
	if k >= '0' && k <= '9' {
		return string(rune(k)), true
	}
	if k >= rl.KeyF1 && k <= rl.KeyF12 {
		return fmt.Sprintf("F%d", k-rl.KeyF1+1), true
	}
	switch k {
	case rl.KeySpace:
		return "Space", true
	case rl.KeyTab:
		return "Tab", true
	case rl.KeyInsert:
		return "Insert", true
	case rl.KeyHome:
		return "Home", true
	case rl.KeyEnd:
		return "End", true
	case rl.KeyPageUp:
		return "PgUp", true
	case rl.KeyPageDown:
		return "PgDn", true
	case rl.KeyUp:
		return "Up", true
	case rl.KeyDown:
		return "Down", true
	case rl.KeyLeft:
		return "Left", true
	case rl.KeyRight:
		return "Right", true
	case '`':
		return "`", true
	case '-':
		return "-", true
	case '=':
		return "=", true
	case '[':
		return "[", true
	case ']':
		return "]", true
	case '\\':
		return `\`, true
	case ';':
		return ";", true
	case '\'':
		return "'", true
	case ',':
		return ",", true
	case '.':
		return ".", true
	case '/':
		return "/", true
	}
	return "", false
}

func isStandaloneHotkeyKey(name string) bool {
	return strings.HasPrefix(name, "F") && len(name) >= 2 ||
		name == "Insert" || name == "Home" || name == "End" || name == "PgUp" || name == "PgDn"
}

type hkRowEntry struct {
	actionID string
	customID string
	label    string
	combo    string
	isCustom bool
	hasPre   bool
	steps    []storage.ActionStep
}

func (s *SettingsHub) hotkeyRows() []hkRowEntry {
	rows := make([]hkRowEntry, 0, len(storage.HotkeyActionOrder)+len(s.cfg.Hotkeys.Custom))
	for _, id := range storage.HotkeyActionOrder {
		rows = append(rows, hkRowEntry{
			actionID: id,
			label:    s.cfg.Hotkeys.LabelFor(id),
			combo:    s.cfg.Hotkeys.BindFor(id),
			hasPre:   hotkeyHasPreset(id),
		})
	}
	for _, c := range s.cfg.Hotkeys.Custom {
		rows = append(rows, hkRowEntry{
			actionID: "custom:" + c.ID,
			customID: c.ID,
			label:    c.Name,
			combo:    c.Combo,
			isCustom: true,
			steps:    c.Steps,
		})
	}
	return rows
}

func (s *SettingsHub) hotkeyLabelByAction(actionID string) string {
	if strings.HasPrefix(actionID, "custom:") {
		cid := strings.TrimPrefix(actionID, "custom:")
		if idx := s.cfg.Hotkeys.FindCustomIndex(cid); idx >= 0 {
			return s.cfg.Hotkeys.Custom[idx].Name
		}
		return cid
	}
	return s.cfg.Hotkeys.LabelFor(actionID)
}

func (s *SettingsHub) setHotkeyComboByAction(actionID, combo string) {
	if strings.HasPrefix(actionID, "custom:") {
		cid := strings.TrimPrefix(actionID, "custom:")
		if idx := s.cfg.Hotkeys.FindCustomIndex(cid); idx >= 0 {
			clean := strings.TrimSpace(combo)
			if clean == "" {
				clean = storage.HotkeyDisabled
			}
			s.cfg.Hotkeys.Custom[idx].Combo = clean
		}
		return
	}
	s.cfg.Hotkeys.SetBind(actionID, combo)
}

func (s *SettingsHub) setHotkeyLabelByAction(actionID, name string) {
	if strings.HasPrefix(actionID, "custom:") {
		cid := strings.TrimPrefix(actionID, "custom:")
		if idx := s.cfg.Hotkeys.FindCustomIndex(cid); idx >= 0 {
			clean := strings.TrimSpace(name)
			if clean != "" {
				s.cfg.Hotkeys.Custom[idx].Name = clean
			}
		}
		return
	}
	s.cfg.Hotkeys.SetLabel(actionID, name)
}

func formatHotkeyStepsHint(steps []storage.ActionStep) string {
	if len(steps) == 0 {
		return ""
	}
	parts := make([]string, 0, len(steps))
	for _, st := range steps {
		if st.Label != "" {
			parts = append(parts, st.Label)
		} else {
			parts = append(parts, st.ID)
		}
	}
	return strings.Join(parts, " -> ")
}

func (s *SettingsHub) commitHotkeyRename() {
	if s.renamingHotkeyID == "" {
		return
	}
	id := s.renamingHotkeyID
	s.renamingHotkeyID = ""
	s.setHotkeyLabelByAction(id, s.hotkeyNameInput.String())
	s.applyLive(true)
	s.setStatus("Название: "+s.hotkeyLabelByAction(id), 1.8, false)
}

func hotkeyHasPreset(actionID string) bool {
	switch actionID {
	case "toggle_record", "screenshot_area", "screenshot_full", "push_to_talk", "quick_chat":
		return true
	}
	return false
}

func (s *SettingsHub) updateHotkeysTab(mouse rl.Vector2) bool {
	if s.editingHotkeyPreset != "" {
		return s.updateHotkeyPresetPanel(mouse)
	}
	cx, cy := s.CenterX, s.CenterY
	rows := s.hotkeyRows()

	// 1. Активная запись комбинации клавиш
	if s.captureHotkeyAction != "" {
		actionID := s.captureHotkeyAction
		if rl.IsKeyPressed(rl.KeyBackspace) || rl.IsKeyPressed(rl.KeyDelete) {
			s.setHotkeyComboByAction(actionID, storage.HotkeyDisabled)
			s.captureHotkeyAction = ""
			s.applyLive(true)
			s.setStatus(s.hotkeyLabelByAction(actionID)+": ВЫКЛ", 2.0, false)
			return true
		}

		for {
			k := rl.GetKeyPressed()
			if k == 0 {
				break
			}
			switch k {
			case rl.KeyLeftControl, rl.KeyRightControl,
				rl.KeyLeftAlt, rl.KeyRightAlt,
				rl.KeyLeftShift, rl.KeyRightShift,
				rl.KeyLeftSuper, rl.KeyRightSuper,
				rl.KeyCapsLock, rl.KeyEscape, rl.KeyBackspace, rl.KeyDelete:
				continue
			}

			keyName, ok := rlKeyToBindName(k)
			if !ok {
				continue
			}

			ctrl := rl.IsKeyDown(rl.KeyLeftControl) || rl.IsKeyDown(rl.KeyRightControl)
			alt := rl.IsKeyDown(rl.KeyLeftAlt) || rl.IsKeyDown(rl.KeyRightAlt)
			shift := rl.IsKeyDown(rl.KeyLeftShift) || rl.IsKeyDown(rl.KeyRightShift)

			if !ctrl && !alt && !shift && !isStandaloneHotkeyKey(keyName) {
				s.setStatus("Добавьте Ctrl / Alt / Shift (или F1–F12)", 2.2, true)
				return true
			}

			var parts []string
			if ctrl {
				parts = append(parts, "Ctrl")
			}
			if alt {
				parts = append(parts, "Alt")
			}
			if shift {
				parts = append(parts, "Shift")
			}
			parts = append(parts, keyName)
			combo := strings.Join(parts, "+")

			for _, other := range rows {
				if other.actionID == actionID {
					continue
				}
				if strings.EqualFold(other.combo, combo) {
					s.setStatus("Занято: "+other.label, 2.4, true)
					return true
				}
			}

			s.setHotkeyComboByAction(actionID, combo)
			s.captureHotkeyAction = ""
			s.applyLive(true)
			s.setStatus(s.hotkeyLabelByAction(actionID)+": "+combo, 2.2, false)
			return true
		}

		if rl.IsMouseButtonPressed(rl.MouseButtonLeft) || rl.IsMouseButtonPressed(rl.MouseButtonRight) {
			s.captureHotkeyAction = ""
			return true
		}
		return true
	}

	vp := rl.NewRectangle(cx-114, cy-80, 228, 184)
	rowStep := float32(25)
	totalH := float32(len(rows)) * rowStep
	maxScr := maxFloat(0, totalH-vp.Height)

	// 2. Переименование строки хоткея
	if s.renamingHotkeyID != "" {
		if s.hotkeyNameInput.UpdateKeyboard(true) {
			s.commitHotkeyRename()
			return true
		}
		for i, rw := range rows {
			if rw.actionID != s.renamingHotkeyID {
				continue
			}
			ry := vp.Y + float32(i)*rowStep - s.hotkeysScroll
			inR := rl.NewRectangle(vp.X+4, ry+2, vp.Width-58, 19)
			okR := rl.NewRectangle(vp.X+vp.Width-50, ry+2, 22, 19)
			noR := rl.NewRectangle(vp.X+vp.Width-24, ry+2, 20, 19)
			if s.hotkeyNameInput.HandleMouse(inR, s.Font, 8.8) {
				return true
			}
			if rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
				switch {
				case rl.CheckCollisionPointRec(mouse, okR):
					s.commitHotkeyRename()
					return true
				case rl.CheckCollisionPointRec(mouse, noR):
					s.renamingHotkeyID = ""
					return true
				case rl.CheckCollisionPointRec(mouse, inR):
					return true
				default:
					s.commitHotkeyRename()
				}
			}
			break
		}
		return false
	}

	// 3. Прокрутка списка колесом
	if rl.CheckCollisionPointRec(mouse, vp) && maxScr > 0 {
		if wheel := rl.GetMouseWheelMove(); wheel != 0 {
			s.hotkeysScroll = clampValFloat(s.hotkeysScroll-wheel*25, 0, maxScr)
			return true
		}
	}

	// 4. ПКМ по строке: встроенный -> сброс на стандарт, свой -> отключить комбинацию
	if rl.IsMouseButtonPressed(rl.MouseButtonRight) && rl.CheckCollisionPointRec(mouse, vp) {
		for i, rw := range rows {
			ry := vp.Y + float32(i)*rowStep - s.hotkeysScroll
			rowR := rl.NewRectangle(vp.X, ry, vp.Width-6, 22)
			if rl.CheckCollisionPointRec(mouse, rowR) {
				if rw.isCustom {
					s.setHotkeyComboByAction(rw.actionID, storage.HotkeyDisabled)
					s.applyLive(true)
					s.setStatus(rw.label+": отключён", 2.0, false)
				} else {
					defBind := s.cfg.Hotkeys.DefaultBindFor(rw.actionID)
					s.cfg.Hotkeys.SetBind(rw.actionID, defBind)
					s.cfg.Hotkeys.SetLabel(rw.actionID, "")
					s.applyLive(true)
					s.setStatus("Сброшено: "+s.cfg.Hotkeys.LabelFor(rw.actionID)+" ("+defBind+")", 2.2, false)
				}
				return true
			}
		}
	}

	if !rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
		return false
	}

	// Верхний ряд: [ХОТК: ВКЛ] [+ ХОТКЕЙ] [СБРОС]
	if rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx-114, cy-106, 82, 20)) {
		s.cfg.Hotkeys.Enabled = !s.cfg.Hotkeys.Enabled
		s.applyLive(true)
		return true
	}
	if rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx-28, cy-106, 88, 20)) {
		if s.OnStartRecordHotkey != nil {
			s.OnStartRecordHotkey()
		}
		return true
	}
	if rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx+64, cy-106, 50, 20)) {
		prevCustom := s.cfg.Hotkeys.Custom
		s.cfg.Hotkeys = storage.DefaultHotkeySettings()
		s.cfg.Hotkeys.Custom = prevCustom
		s.applyLive(true)
		s.setStatus("Базовые хоткеи сброшены (свои сохранены)", 2.2, false)
		return true
	}

	if rl.CheckCollisionPointRec(mouse, vp) {
		for i, rw := range rows {
			ry := vp.Y + float32(i)*rowStep - s.hotkeysScroll
			if ry+22 < vp.Y || ry > vp.Y+vp.Height {
				continue
			}
			rowR := rl.NewRectangle(vp.X, ry, vp.Width-6, 22)
			if !rl.CheckCollisionPointRec(mouse, rowR) {
				continue
			}
			renR := rl.NewRectangle(rowR.X+3, rowR.Y+3, 16, 16)
			clrR := rl.NewRectangle(rowR.X+rowR.Width-19, rowR.Y+3, 16, 16)
			bindR := rl.NewRectangle(rowR.X+rowR.Width-99, rowR.Y+2, 78, 18)
			preR := rl.NewRectangle(rowR.X+rowR.Width-117, rowR.Y+3, 16, 16)

			switch {
			case rl.CheckCollisionPointRec(mouse, renR):
				s.renamingHotkeyID = rw.actionID
				s.hotkeyNameInput.SetText(rw.label)
				s.hotkeyNameInput.SelectAll()
				return true
			case rw.hasPre && rl.CheckCollisionPointRec(mouse, preR):
				s.editingHotkeyPreset = rw.actionID
				if rw.actionID == "toggle_record" {
					s.syncRecPresetEditors()
				}
				return true
			case rl.CheckCollisionPointRec(mouse, clrR):
				if rw.isCustom {
					s.cfg.Hotkeys.RemoveCustom(rw.customID)
					s.applyLive(true)
					s.setStatus("Удалён хоткей: "+rw.label, 2.0, false)
				} else {
					s.cfg.Hotkeys.SetBind(rw.actionID, storage.HotkeyDisabled)
					s.applyLive(true)
					s.setStatus(rw.label+": отключён", 1.8, false)
				}
				return true
			case rl.CheckCollisionPointRec(mouse, bindR) || rl.CheckCollisionPointRec(mouse, rowR):
				s.captureHotkeyAction = rw.actionID
				for rl.GetKeyPressed() != 0 {
				}
				s.setStatus("Нажмите комбинацию (Del — выкл, Esc — отмена)", 4.0, false)
				return true
			}
		}
	}

	return false
}

func (s *SettingsHub) drawHotkeysTab(mouse rl.Vector2, alphaMul float32) {
	if s.editingHotkeyPreset != "" {
		s.drawHotkeyPresetPanel(mouse, alphaMul)
		return
	}
	cx, cy := s.CenterX, s.CenterY
	s.drawTabTitle("НАСТРОЙКИ • ХОТКЕИ", alphaMul)

	enBtn := rl.NewRectangle(cx-114, cy-106, 82, 20)
	addBtn := rl.NewRectangle(cx-28, cy-106, 88, 20)
	resBtn := rl.NewRectangle(cx+64, cy-106, 50, 20)

	enLbl := "ВЫКЛ"
	if s.cfg.Hotkeys.Enabled {
		enLbl = "ХОТК: ВКЛ"
	}
	drawHubBtn(s.Font, enBtn, enLbl, 8.2, s.cfg.Hotkeys.Enabled, false, mouse, alphaMul)
	drawHubBtn(s.Font, addBtn, "+ ХОТКЕЙ", 8.2, false, false, mouse, alphaMul)
	drawHubBtn(s.Font, resBtn, "СБРОС", 8.0, false, false, mouse, alphaMul)

	switch {
	case rl.CheckCollisionPointRec(mouse, enBtn):
		s.hoveredHint = "Включить или приостановить все глобальные хоткеи"
	case rl.CheckCollisionPointRec(mouse, addBtn):
		s.hoveredHint = "Записать свой хоткей на любое действие или цепочку в ОСМ"
	case rl.CheckCollisionPointRec(mouse, resBtn):
		s.hoveredHint = "Сбросить базовые 9 комбинаций (созданные хоткеи сохранятся)"
	}

	rows := s.hotkeyRows()
	vp := rl.NewRectangle(cx-114, cy-80, 228, 184)
	rowStep := float32(25)
	totalH := float32(len(rows)) * rowStep
	maxScr := maxFloat(0, totalH-vp.Height)
	s.hotkeysScroll = clampValFloat(s.hotkeysScroll, 0, maxScr)

	effA := alphaMul
	if !s.cfg.Hotkeys.Enabled {
		effA *= 0.55
	}

	inVP := rl.CheckCollisionPointRec(mouse, vp)
	uiBeginScissor(int32(vp.X), int32(vp.Y), int32(vp.Width), int32(vp.Height))
	for i, rw := range rows {
		ry := vp.Y + float32(i)*rowStep - s.hotkeysScroll
		if ry+22 < vp.Y || ry > vp.Y+vp.Height {
			continue
		}
		rowR := rl.NewRectangle(vp.X, ry, vp.Width-6, 22)

		if s.renamingHotkeyID == rw.actionID {
			inR := rl.NewRectangle(rowR.X+4, rowR.Y+2, rowR.Width-52, 18)
			okR := rl.NewRectangle(rowR.X+rowR.Width-44, rowR.Y+2, 20, 18)
			noR := rl.NewRectangle(rowR.X+rowR.Width-21, rowR.Y+2, 19, 18)

			rl.DrawRectangleRounded(rowR, 0.24, 6, colInputBG)
			rl.DrawRectangleRoundedLinesEx(rowR, 0.24, 6, 1.1, colBrightCyan)
			s.hotkeyNameInput.Draw(rl.NewRectangle(inR.X+3, inR.Y+1, inR.Width-6, inR.Height-2), s.Font, 8.8, "Название...", true, alphaMul)
			drawHubBtn(s.Font, okR, "", 9.0, true, false, mouse, alphaMul)
			okCol := rl.White
			okCol.A = uint8(245 * alphaMul)
			drawSettingsCheckIcon(okR.X+okR.Width*0.5, okR.Y+okR.Height*0.5, 8.0, okCol)
			drawHubBtn(s.Font, noR, "×", 9.5, false, inVP && rl.CheckCollisionPointRec(mouse, noR), mouse, alphaMul)
			if inVP && rl.CheckCollisionPointRec(mouse, okR) {
				s.hoveredHint = "Сохранить название (Enter)"
			} else if inVP && rl.CheckCollisionPointRec(mouse, noR) {
				s.hoveredHint = "Отменить переименование (Esc)"
			}
			continue
		}

		capturing := s.captureHotkeyAction == rw.actionID
		hotRow := inVP && rl.CheckCollisionPointRec(mouse, rowR)

		bg := colInputBG
		brd := ColLine
		if capturing {
			bg = color.RGBA{46, 28, 6, uint8(235 * alphaMul)}
			brd = colShredAmberBright
		} else if hotRow {
			bg = colSatHover
			brd = ColBorder
		} else if rw.isCustom {
			brd = ColBorder
		}
		bg.A = uint8(230 * effA)
		brd.A = uint8(210 * effA)
		rl.DrawRectangleRounded(rowR, 0.24, 6, bg)
		rl.DrawRectangleRoundedLinesEx(rowR, 0.24, 6, 1, brd)

		// Акцентная полоска слева для пользовательских хоткеев
		if rw.isCustom {
			barC := colShredAmber
			barC.A = uint8(225 * effA)
			rl.DrawRectangleRounded(rl.NewRectangle(rowR.X+1, rowR.Y+3, 1.8, rowR.Height-6), 0.9, 4, barC)
		}

		renR := rl.NewRectangle(rowR.X+3, rowR.Y+3, 16, 16)
		clrR := rl.NewRectangle(rowR.X+rowR.Width-19, rowR.Y+3, 16, 16)
		bindR := rl.NewRectangle(rowR.X+rowR.Width-99, rowR.Y+2, 78, 18)
		preR := rl.NewRectangle(rowR.X+rowR.Width-117, rowR.Y+3, 16, 16)

		drawHubBtn(s.Font, renR, "И", 7.6, false, false, mouse, effA)
		if rw.hasPre {
			drawHubBtn(s.Font, preR, "П", 7.6, false, false, mouse, effA)
		}

		nameMaxW := rowR.Width - 124
		if rw.hasPre {
			nameMaxW = rowR.Width - 142
		}
		fitName := truncateToWidth(s.Font, rw.label, 8.4, 0.28, nameMaxW)
		cN := ColText
		if capturing || hotRow {
			cN = rl.White
		}
		cN.A = uint8(240 * effA)
		rl.DrawTextEx(s.Font, fitName, rl.NewVector2(rowR.X+22, rowR.Y+6.3), 8.4, 0.28, cN)

		bindTxt := rw.combo
		isDisabled := rw.combo == "" || strings.EqualFold(rw.combo, storage.HotkeyDisabled)
		if capturing {
			bindTxt = "Нажмите..."
		} else if isDisabled {
			bindTxt = "ВЫКЛ"
		}

		isFailed := s.cfg.Hotkeys.Enabled && !capturing && !isDisabled && s.IsHotkeyFailed != nil && s.IsHotkeyFailed(rw.actionID)

		bBG := color.RGBA{4, 10, 22, uint8(220 * effA)}
		bBrd := ColBorder
		bCol := colBrightCyan
		if capturing {
			bBG = color.RGBA{72, 42, 8, uint8(245 * alphaMul)}
			bBrd = colShredAmberBright
			bCol = colShredAmberBright
		} else if isFailed {
			bBG = color.RGBA{52, 14, 22, uint8(230 * effA)}
			bBrd = colCloseRed
			bCol = colCloseRed
		} else if isDisabled {
			bBrd = ColLine
			bCol = ColMuted
		} else if inVP && rl.CheckCollisionPointRec(mouse, bindR) {
			bBrd = rl.White
			bCol = rl.White
		}
		bBrd.A = uint8(220 * effA)
		bCol.A = uint8(245 * effA)
		rl.DrawRectangleRounded(bindR, 0.3, 6, bBG)
		rl.DrawRectangleRoundedLinesEx(bindR, 0.3, 6, 1, bBrd)

		fitBind := truncateToWidth(s.Font, bindTxt, 8.0, 0.25, bindR.Width-6)
		bw := rl.MeasureTextEx(s.Font, fitBind, 8.0, 0.25).X
		rl.DrawTextEx(s.Font, fitBind, rl.NewVector2(bindR.X+(bindR.Width-bw)*0.5, bindR.Y+5), 8.0, 0.25, bCol)

		drawHubBtn(s.Font, clrR, "×", 8.8, false, inVP && rl.CheckCollisionPointRec(mouse, clrR), mouse, effA)

		if inVP {
			switch {
			case rl.CheckCollisionPointRec(mouse, renR):
				s.hoveredHint = "Переименовать «" + rw.label + "»"
			case rw.hasPre && rl.CheckCollisionPointRec(mouse, preR):
				s.hoveredHint = "Преднастройки для «" + rw.label + "»"
			case rl.CheckCollisionPointRec(mouse, clrR):
				if rw.isCustom {
					s.hoveredHint = "Удалить хоткей «" + rw.label + "»"
				} else {
					s.hoveredHint = "Отключить хоткей «" + rw.label + "»"
				}
			case isFailed && hotRow:
				s.hoveredHint = "Занято другой программой Windows — нажмите ЛКМ для замены"
			case hotRow:
				if rw.isCustom {
					s.hoveredHint = "Действие: " + formatHotkeyStepsHint(rw.steps)
				} else if rw.actionID == "push_to_talk" {
					s.hoveredHint = "Удерживайте для записи голоса • ПКМ — сброс"
				} else {
					s.hoveredHint = "ЛКМ — задать клавиши • ПКМ — сброс на стандарт"
				}
			}
		}
	}
	rl.EndScissorMode()

	if maxScr > 1 {
		trX := vp.X + vp.Width - 3
		trCol := ColLine
		trCol.A = uint8(130 * alphaMul)
		rl.DrawRectangleRounded(rl.NewRectangle(trX, vp.Y+2, 3, vp.Height-4), 0.8, 4, trCol)
		thumbH := maxFloat(22, (vp.Height-4)*(vp.Height/totalH))
		ratio := clamp01f(s.hotkeysScroll / maxScr)
		thumbY := vp.Y + 2 + (vp.Height-4-thumbH)*ratio
		thCol := ColBorder
		thCol.A = uint8(230 * alphaMul)
		rl.DrawRectangleRounded(rl.NewRectangle(trX, thumbY, 3, thumbH), 0.8, 4, thCol)
	}

	s.drawTabStatus("Колесо — прокрутка • ЛКМ — клавиши • + ХОТКЕЙ", alphaMul)
}

func (s *SettingsHub) syncRecPresetEditors() {
	p := s.cfg.Hotkeys.Presets
	if p.RecFPS != 30 && p.RecFPS != 60 && p.RecFPS > 0 {
		s.recPreFPSEditor.SetText(fmt.Sprintf("%d", p.RecFPS))
	} else {
		s.recPreFPSEditor.SetText("")
	}
	if p.RecOutW > 0 && p.RecOutH > 0 {
		s.recPreResEditor.SetText(fmt.Sprintf("%dx%d", p.RecOutW, p.RecOutH))
	} else if p.RecOutH > 0 &&
		p.RecOutH != 1440 && p.RecOutH != 1080 && p.RecOutH != 720 && p.RecOutH != 480 && p.RecOutH != 360 {
		s.recPreResEditor.SetText(fmt.Sprintf("%dp", p.RecOutH))
	} else {
		s.recPreResEditor.SetText("")
	}
	s.recPreDelayEditor.SetText(fmt.Sprintf("%d", p.RecDelaySec))
	s.recPreFPSFocused = false
	s.recPreResFocused = false
	s.recPreDelayFocused = false
	s.recPreAudioDragging = false
}

func (s *SettingsHub) applyRecPreFPS() {
	raw := strings.TrimSpace(s.recPreFPSEditor.String())
	if raw == "" {
		return
	}
	var v int
	if _, err := fmt.Sscanf(raw, "%d", &v); err != nil || v < 1 || v > 240 {
		s.setStatus("FPS: число от 1 до 240", 2.0, true)
		s.syncRecPresetEditors()
		return
	}
	s.cfg.Hotkeys.Presets.RecFPS = v
	s.applyLive(true)
	s.setStatus(fmt.Sprintf("Хоткей REC: %d FPS", v), 1.8, false)
}

func (s *SettingsHub) applyRecPreRes() {
	raw := strings.TrimSpace(s.recPreResEditor.String())
	if raw == "" {
		return
	}
	w, h, ok := parseResolutionText(raw)
	if !ok {
		s.setStatus("Формат: 1280x720 или 480p", 2.2, true)
		s.syncRecPresetEditors()
		return
	}
	s.cfg.Hotkeys.Presets.RecOutW = w
	s.cfg.Hotkeys.Presets.RecOutH = h
	if w == 0 {
		s.recPreResEditor.SetText(fmt.Sprintf("%dp", h))
		s.setStatus(fmt.Sprintf("Хоткей REC: %dp", h), 1.8, false)
	} else {
		s.recPreResEditor.SetText(fmt.Sprintf("%dx%d", w, h))
		s.setStatus(fmt.Sprintf("Хоткей REC: %dx%d", w, h), 1.8, false)
	}
	s.applyLive(true)
}

func (s *SettingsHub) applyRecPreDelay() {
	raw := strings.TrimSpace(strings.TrimRight(strings.ToLower(s.recPreDelayEditor.String()), "сs"))
	if raw == "" {
		return
	}
	var v int
	if _, err := fmt.Sscanf(raw, "%d", &v); err != nil || v < 0 || v > 30 {
		s.setStatus("Задержка: от 0 до 30 сек", 2.0, true)
		s.syncRecPresetEditors()
		return
	}
	s.cfg.Hotkeys.Presets.RecDelaySec = v
	s.cfg.Hotkeys.Presets.RecDelayEnabled = v > 0
	s.recPreDelayEditor.SetText(fmt.Sprintf("%d", v))
	s.applyLive(true)
	if v == 0 {
		s.setStatus("Задержка: ВЫКЛ", 1.8, false)
	} else {
		s.setStatus(fmt.Sprintf("Задержка: %d сек", v), 1.8, false)
	}
}

func (s *SettingsHub) recPreAudioStopY(cy float32, idx int) float32 {
	return cy + 6 + float32(idx)*13
}

func (s *SettingsHub) updateHotkeyPresetPanel(mouse rl.Vector2) bool {
	cx, cy := s.CenterX, s.CenterY
	p := &s.cfg.Hotkeys.Presets

	if s.editingHotkeyPreset == "toggle_record" {
		fpsRect := rl.NewRectangle(cx+40, cy-36, 72, 20)
		if s.recPreFPSEditor.HandleMouse(fpsRect, s.Font, 9.6) {
			s.recPreFPSFocused = true
			s.recPreResFocused = false
			s.recPreDelayFocused = false
			return true
		}
		if s.recPreFPSEditor.UpdateKeyboard(s.recPreFPSFocused) {
			s.applyRecPreFPS()
			s.recPreFPSFocused = false
			return true
		}

		resRect := rl.NewRectangle(cx-112, cy+54, 122, 20)
		if s.recPreResEditor.HandleMouse(resRect, s.Font, 9.4) {
			s.recPreResFocused = true
			s.recPreFPSFocused = false
			s.recPreDelayFocused = false
			return true
		}
		if s.recPreResEditor.UpdateKeyboard(s.recPreResFocused) {
			s.applyRecPreRes()
			s.recPreResFocused = false
			return true
		}

		delRect := rl.NewRectangle(cx+74, cy+54, 38, 20)
		if s.recPreDelayEditor.HandleMouse(delRect, s.Font, 9.4) {
			s.recPreDelayFocused = true
			s.recPreFPSFocused = false
			s.recPreResFocused = false
			return true
		}
		if s.recPreDelayEditor.UpdateKeyboard(s.recPreDelayFocused) {
			s.applyRecPreDelay()
			s.recPreDelayFocused = false
			return true
		}

		// Вертикальный 4-позиционный тумблер звука (как в СЕНСОР • ЗАПИСЬ)
		audioRect := rl.NewRectangle(cx+56, cy+2, 56, 48)
		if rl.IsMouseButtonPressed(rl.MouseButtonLeft) && rl.CheckCollisionPointRec(mouse, audioRect) {
			s.recPreAudioDragging = true
			s.recPreFPSFocused = false
			s.recPreResFocused = false
			s.recPreDelayFocused = false
		}
		if s.recPreAudioDragging {
			if rl.IsMouseButtonDown(rl.MouseButtonLeft) {
				y0 := s.recPreAudioStopY(cy, 0)
				y3 := s.recPreAudioStopY(cy, 3)
				my := clampValFloat(mouse.Y, y0, y3)
				bestIdx := 0
				bestDist := float32(1e9)
				for i := 0; i < 4; i++ {
					d := float32(math.Abs(float64(my - s.recPreAudioStopY(cy, i))))
					if d < bestDist {
						bestDist = d
						bestIdx = i
					}
				}
				if p.RecAudioMode != bestIdx {
					p.RecAudioMode = bestIdx
					s.applyLive(false)
				}
				return true
			}
			s.recPreAudioDragging = false
			s.applyLive(true)
			return true
		}
	}

	if !rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
		return false
	}

	// Сохраняем поля при клике мимо
	if s.recPreFPSFocused {
		s.applyRecPreFPS()
		s.recPreFPSFocused = false
	}
	if s.recPreResFocused {
		s.applyRecPreRes()
		s.recPreResFocused = false
	}
	if s.recPreDelayFocused {
		s.applyRecPreDelay()
		s.recPreDelayFocused = false
	}

	// Верхняя кнопка < НАЗАД по центру (как < СЕНСОР)
	if rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx-44, cy-114, 88, 20)) {
		s.editingHotkeyPreset = ""
		return true
	}

	// Нижняя кнопка СБРОС ПРЕДНАСТРОЕК
	if rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx-86, cy+82, 172, 22)) {
		s.cfg.Hotkeys.Presets = storage.DefaultHotkeyPresets()
		s.applyLive(true)
		if s.editingHotkeyPreset == "toggle_record" {
			s.syncRecPresetEditors()
		}
		s.setStatus("Преднастройки сброшены", 1.8, false)
		return true
	}

	switch s.editingHotkeyPreset {
	case "toggle_record":
		switch {
		case rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx-112, cy-76, 108, 20)):
			p.RecUseLastArea = false
			s.applyLive(true)
			return true
		case rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx+4, cy-76, 108, 20)):
			p.RecUseLastArea = true
			s.applyLive(true)
			return true
		case rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx-112, cy-36, 72, 20)):
			p.RecFPS = 30
			s.recPreFPSEditor.SetText("")
			s.applyLive(true)
			return true
		case rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx-36, cy-36, 72, 20)):
			p.RecFPS = 60
			s.recPreFPSEditor.SetText("")
			s.applyLive(true)
			return true
		case rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx-112, cy+4, 52, 20)):
			p.RecOutW, p.RecOutH = 0, 0
			s.recPreResEditor.SetText("")
			s.applyLive(true)
			return true
		case rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx-57, cy+4, 52, 20)):
			p.RecOutW, p.RecOutH = 0, 1440
			s.recPreResEditor.SetText("")
			s.applyLive(true)
			return true
		case rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx-2, cy+4, 52, 20)):
			p.RecOutW, p.RecOutH = 0, 1080
			s.recPreResEditor.SetText("")
			s.applyLive(true)
			return true
		case rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx-112, cy+28, 52, 20)):
			p.RecOutW, p.RecOutH = 0, 720
			s.recPreResEditor.SetText("")
			s.applyLive(true)
			return true
		case rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx-57, cy+28, 52, 20)):
			p.RecOutW, p.RecOutH = 0, 480
			s.recPreResEditor.SetText("")
			s.applyLive(true)
			return true
		case rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx-2, cy+28, 52, 20)):
			p.RecOutW, p.RecOutH = 0, 360
			s.recPreResEditor.SetText("")
			s.applyLive(true)
			return true
		case rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx+14, cy+54, 56, 20)):
			p.RecDelayEnabled = !p.RecDelayEnabled
			if p.RecDelayEnabled && p.RecDelaySec <= 0 {
				p.RecDelaySec = 3
				s.recPreDelayEditor.SetText("3")
			}
			s.applyLive(true)
			return true
		}

	case "screenshot_area":
		if rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx-112, cy-68, 224, 22)) {
			p.ShotAreaInstant = !p.ShotAreaInstant
			s.applyLive(true)
			return true
		}
		for i := 0; i < 4; i++ {
			col := i % 2
			row := i / 2
			if rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx-112+float32(col)*114, cy-16+float32(row)*26, 110, 22)) {
				p.ShotAreaAction = i
				s.applyLive(true)
				return true
			}
		}

	case "screenshot_full":
		for i := 0; i < 4; i++ {
			col := i % 2
			row := i / 2
			if rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx-112+float32(col)*114, cy-58+float32(row)*26, 110, 22)) {
				p.ShotFullAction = i
				s.applyLive(true)
				return true
			}
		}

	case "push_to_talk":
		if rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx-112, cy-68, 224, 22)) {
			p.VoiceHoldMode = !p.VoiceHoldMode
			s.applyLive(true)
			return true
		}
		if rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx-112, cy-38, 224, 22)) {
			p.VoiceOpenChat = !p.VoiceOpenChat
			s.applyLive(true)
			return true
		}

	case "quick_chat":
		if rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx-112, cy-68, 224, 22)) {
			p.QuickChatExpand = !p.QuickChatExpand
			s.applyLive(true)
			return true
		}
	}

	return false
}

func (s *SettingsHub) drawRecPreAudioSlider(cx, cy float32, mouse rl.Vector2, alphaMul float32) {
	modeIdx := s.cfg.Hotkeys.Presets.RecAudioMode
	y0 := s.recPreAudioStopY(cy, 0)
	y3 := s.recPreAudioStopY(cy, 3)
	trackX := cx + 63

	targetY := float32(6 + modeIdx*13)
	if s.recPreAudioDragging {
		my := clampValFloat(mouse.Y-cy, 6, 45)
		targetY = my*0.55 + targetY*0.45
	}
	targetH := float32(0)
	if modeIdx == 1 {
		targetH = 13.0
	}

	if !s.recPreAudioInit {
		s.recPreAudioThumbY = targetY
		s.recPreAudioThumbH = targetH
		s.recPreAudioInit = true
	} else {
		dt := rl.GetFrameTime()
		if dt > 0.05 {
			dt = 0.05
		}
		k := clamp01f(dt * 16.0)
		s.recPreAudioThumbY += (targetY - s.recPreAudioThumbY) * k
		s.recPreAudioThumbH += (targetH - s.recPreAudioThumbH) * k
	}

	trackCol := ColLine
	trackCol.A = uint8(190 * alphaMul)
	rl.DrawLineEx(rl.NewVector2(trackX, y0), rl.NewVector2(trackX, y3), 1.6, trackCol)

	labels := [4]string{"ПК", "ОБА", "МИК", "ВЫКЛ"}
	hints := [4]string{"Только системный звук", "Системный звук + микрофон", "Только микрофон", "Запись без звука"}
	sliderRect := rl.NewRectangle(cx+56, cy+2, 56, 48)
	inSlider := rl.CheckCollisionPointRec(mouse, sliderRect)

	for i := 0; i < 4; i++ {
		sy := s.recPreAudioStopY(cy, i)
		isSecondary := i == 1 || i == 3
		isSelected := modeIdx == i
		isCovered := modeIdx == 1 && (i == 0 || i == 1 || i == 2)
		isHovered := inSlider && mouse.Y >= sy-6.5 && mouse.Y <= sy+6.5
		if isHovered {
			s.hoveredHint = "Звук: " + hints[i]
		}

		activeCol := colBrightCyan
		if i == 3 {
			activeCol = colCloseRed
		}

		if !isSelected && !isCovered {
			dotR := float32(2.1)
			if isSecondary && !isHovered {
				dotR = 1.5
			}
			dotCol := ColMuted
			if isHovered {
				dotCol = ColText
			}
			dotCol.A = uint8(220 * alphaMul)
			rl.DrawCircleV(rl.NewVector2(trackX, sy), dotR, dotCol)
		}

		lineStart := trackX + 4.5
		lineEnd := trackX + 11.5
		lineCol := ColLine
		if isSelected || isCovered {
			lineCol = activeCol
			lineCol.A = uint8(230 * alphaMul)
		} else if isHovered {
			lineCol = ColBorder
			lineCol.A = uint8(210 * alphaMul)
		} else if isSecondary {
			lineCol.A = uint8(115 * alphaMul)
		} else {
			lineCol.A = uint8(170 * alphaMul)
		}
		rl.DrawLineEx(rl.NewVector2(lineStart, sy), rl.NewVector2(lineEnd, sy), 1.0, lineCol)

		fontSize := float32(8.6)
		txtCol := ColText
		txtAlpha := float32(210)
		if isSecondary {
			if isSelected {
				fontSize = 8.8
				txtCol = activeCol
				txtAlpha = 245
			} else if isHovered {
				fontSize = 8.4
				txtCol = ColText
				txtAlpha = 230
			} else {
				fontSize = 7.3
				txtCol = ColMuted
				txtAlpha = 145
			}
		} else {
			if isSelected || isCovered {
				fontSize = 9.0
				txtCol = activeCol
				txtAlpha = 250
			} else if isHovered {
				fontSize = 8.8
				txtCol = ColText
				txtAlpha = 240
			} else {
				txtCol = ColMuted
				txtAlpha = 195
			}
		}
		txtCol.A = uint8(txtAlpha * alphaMul)
		rl.DrawTextEx(s.Font, labels[i], rl.NewVector2(lineEnd+3, sy-fontSize*0.5), fontSize, 0.4, txtCol)
	}

	thumbCol := colBrightCyan
	if modeIdx == 3 {
		thumbCol = colCloseRed
	}
	thumbCol.A = uint8(245 * alphaMul)

	r := float32(3.4)
	absThumbY := cy + s.recPreAudioThumbY
	if s.recPreAudioThumbH <= 0.5 {
		rl.DrawCircleV(rl.NewVector2(trackX, absThumbY), r, thumbCol)
	} else {
		topY := absThumbY - s.recPreAudioThumbH
		botY := absThumbY + s.recPreAudioThumbH
		rl.DrawRectangleV(rl.NewVector2(trackX-r, topY), rl.NewVector2(r*2, botY-topY), thumbCol)
		rl.DrawCircleV(rl.NewVector2(trackX, topY), r, thumbCol)
		rl.DrawCircleV(rl.NewVector2(trackX, botY), r, thumbCol)
	}
}

func (s *SettingsHub) drawHotkeyPresetPanel(mouse rl.Vector2, alphaMul float32) {
	cx, cy := s.CenterX, s.CenterY
	p := s.cfg.Hotkeys.Presets

	titles := map[string]string{
		"toggle_record":   "ХОТКЕЙ • ЗАПИСЬ",
		"screenshot_area": "ХОТКЕЙ • ОБЛАСТЬ",
		"screenshot_full": "ХОТКЕЙ • ЭКРАН",
		"push_to_talk":    "ХОТКЕЙ • ГОЛОС",
		"quick_chat":      "ХОТКЕЙ • ЧАТ",
	}
	title := titles[s.editingHotkeyPreset]
	if title == "" {
		title = "ХОТКЕЙ • ОПЦИИ"
	}
	s.drawTabTitle(title, alphaMul)

	backR := rl.NewRectangle(cx-44, cy-114, 88, 20)
	drawHubBtn(s.Font, backR, "< НАЗАД", 9.0, false, false, mouse, alphaMul)
	if rl.CheckCollisionPointRec(mouse, backR) {
		s.hoveredHint = "Вернуться к списку хоткеев (Esc)"
	}

	cLbl := ColMuted
	cLbl.A = uint8(220 * alphaMul)

	switch s.editingHotkeyPreset {
	case "toggle_record":
		// 1. Источник (как в СЕНСОР • ЗАПИСЬ)
		srcHdr := "ИСТОЧНИК: ВЕСЬ ЭКРАН"
		if p.RecUseLastArea {
			srcHdr = "ИСТОЧНИК: КАК В СЕНСОРЕ"
		}
		rl.DrawTextEx(s.Font, srcHdr, rl.NewVector2(cx-112, cy-90), 9.2, 0.4, cLbl)
		fullR := rl.NewRectangle(cx-112, cy-76, 108, 20)
		sensR := rl.NewRectangle(cx+4, cy-76, 108, 20)
		drawHubBtn(s.Font, fullR, "ВЕСЬ ЭКРАН", 8.6, !p.RecUseLastArea, false, mouse, alphaMul)
		drawHubBtn(s.Font, sensR, "КАК В СЕНСОРЕ", 8.6, p.RecUseLastArea, false, mouse, alphaMul)
		if rl.CheckCollisionPointRec(mouse, fullR) {
			s.hoveredHint = "Всегда записывать весь экран на GPU"
		} else if rl.CheckCollisionPointRec(mouse, sensR) {
			s.hoveredHint = "Использовать область или окно, выбранные в Сенсоре"
		}

		// 2. FPS: 30 / 60 / Свой
		rl.DrawTextEx(s.Font, fmt.Sprintf("ЧАСТОТА КАДРОВ (%d FPS):", p.RecFPS), rl.NewVector2(cx-112, cy-50), 9.2, 0.4, cLbl)
		fps30R := rl.NewRectangle(cx-112, cy-36, 72, 20)
		fps60R := rl.NewRectangle(cx-36, cy-36, 72, 20)
		fpsInR := rl.NewRectangle(cx+40, cy-36, 72, 20)
		drawHubBtn(s.Font, fps30R, "30 FPS", 8.8, p.RecFPS == 30, false, mouse, alphaMul)
		drawHubBtn(s.Font, fps60R, "60 FPS", 8.8, p.RecFPS == 60, false, mouse, alphaMul)

		fpsBG := colInputBG
		fpsBG.A = uint8(230 * alphaMul)
		fpsBrd := ColBorder
		if s.recPreFPSFocused {
			fpsBrd = colBrightCyan
		}
		fpsBrd.A = uint8(220 * alphaMul)
		rl.DrawRectangleRounded(fpsInR, 0.28, 6, fpsBG)
		rl.DrawRectangleRoundedLinesEx(fpsInR, 0.28, 6, 1, fpsBrd)
		s.recPreFPSEditor.Draw(
			rl.NewRectangle(fpsInR.X+5, fpsInR.Y+3, fpsInR.Width-10, fpsInR.Height-6),
			s.Font, 9.6, "Свой", s.recPreFPSFocused, alphaMul,
		)
		if rl.CheckCollisionPointRec(mouse, fpsInR) {
			s.hoveredHint = "Свой FPS от 1 до 240 • Enter"
		}

		// 3. Качество (слева 2x3) + Звук (справа вертикальный тумблер)
		resLbl := "КАЧЕСТВО:"
		if p.RecOutW > 0 && p.RecOutH > 0 {
			resLbl = fmt.Sprintf("РАЗМЕР: %dx%d", p.RecOutW, p.RecOutH)
		}
		rl.DrawTextEx(s.Font, resLbl, rl.NewVector2(cx-112, cy-10), 9.2, 0.4, cLbl)

		audNames := [4]string{"ЗВУК: ПК", "ЗВУК: ОБА", "ЗВУК: МИК", "ЗВУК: ВЫКЛ"}
		rl.DrawTextEx(s.Font, audNames[p.RecAudioMode], rl.NewVector2(cx+56, cy-10), 9.0, 0.4, cLbl)

		noW := p.RecOutW == 0
		qBtns := []struct {
			r   rl.Rectangle
			lbl string
			h   int
		}{
			{rl.NewRectangle(cx-112, cy+4, 52, 20), "ОРИГ.", 0},
			{rl.NewRectangle(cx-57, cy+4, 52, 20), "1440p", 1440},
			{rl.NewRectangle(cx-2, cy+4, 52, 20), "1080p", 1080},
			{rl.NewRectangle(cx-112, cy+28, 52, 20), "720p", 720},
			{rl.NewRectangle(cx-57, cy+28, 52, 20), "480p", 480},
			{rl.NewRectangle(cx-2, cy+28, 52, 20), "360p", 360},
		}
		for _, qb := range qBtns {
			drawHubBtn(s.Font, qb.r, qb.lbl, 8.5, noW && p.RecOutH == qb.h, false, mouse, alphaMul)
			if rl.CheckCollisionPointRec(mouse, qb.r) {
				s.hoveredHint = "Выходное качество записи: " + qb.lbl
			}
		}

		s.drawRecPreAudioSlider(cx, cy, mouse, alphaMul)

		// 4. Свой размер + Таймер и секунды (как в СЕНСОР • ЗАПИСЬ)
		resInR := rl.NewRectangle(cx-112, cy+54, 122, 20)
		inBG := colInputBG
		inBG.A = uint8(230 * alphaMul)
		inBrd := ColBorder
		if s.recPreResFocused {
			inBrd = colBrightCyan
		}
		inBrd.A = uint8(220 * alphaMul)
		rl.DrawRectangleRounded(resInR, 0.28, 6, inBG)
		rl.DrawRectangleRoundedLinesEx(resInR, 0.28, 6, 1, inBrd)
		s.recPreResEditor.Draw(
			rl.NewRectangle(resInR.X+6, resInR.Y+3, resInR.Width-12, resInR.Height-6),
			s.Font, 9.4, "ШxВ / 480p", s.recPreResFocused, alphaMul,
		)

		delTogR := rl.NewRectangle(cx+14, cy+54, 56, 20)
		drawHubBtn(s.Font, delTogR, "ТАЙМЕР", 8.4, p.RecDelayEnabled, false, mouse, alphaMul)

		delInR := rl.NewRectangle(cx+74, cy+54, 38, 20)
		delAlpha := alphaMul
		if !p.RecDelayEnabled && !s.recPreDelayFocused {
			delAlpha *= 0.55
		}
		delBG := colInputBG
		delBG.A = uint8(230 * delAlpha)
		delBrd := ColBorder
		if s.recPreDelayFocused {
			delBrd = colBrightCyan
		}
		delBrd.A = uint8(220 * delAlpha)
		rl.DrawRectangleRounded(delInR, 0.28, 6, delBG)
		rl.DrawRectangleRoundedLinesEx(delInR, 0.28, 6, 1, delBrd)
		s.recPreDelayEditor.Draw(
			rl.NewRectangle(delInR.X+5, delInR.Y+3, delInR.Width-14, delInR.Height-6),
			s.Font, 9.4, "3", s.recPreDelayFocused, delAlpha,
		)
		cUnit := ColMuted
		cUnit.A = uint8(210 * delAlpha)
		rl.DrawTextEx(s.Font, "с", rl.NewVector2(delInR.X+delInR.Width-10, delInR.Y+5), 9.0, 0.3, cUnit)

		switch {
		case rl.CheckCollisionPointRec(mouse, resInR):
			s.hoveredHint = "Свой размер (1280x720 или 480p) • Enter"
		case rl.CheckCollisionPointRec(mouse, delTogR):
			s.hoveredHint = "Обратный отсчёт перед стартом записи"
		case rl.CheckCollisionPointRec(mouse, delInR):
			s.hoveredHint = "Секунды таймера (0–30) • Enter"
		}

	case "screenshot_area":
		rl.DrawTextEx(s.Font, "РЕЖИМ ВЫДЕЛЕНИЯ ОБЛАСТИ:", rl.NewVector2(cx-112, cy-82), 8.5, 0.35, cLbl)
		instR := rl.NewRectangle(cx-112, cy-68, 224, 22)
		instLbl := "ВЫДЕЛЕНИЕ: С ПОДГОНКОЙ РАМКИ"
		if p.ShotAreaInstant {
			instLbl = "ВЫДЕЛЕНИЕ: СРАЗУ ПРИ ОТПУСКАНИИ"
		}
		drawHubBtn(s.Font, instR, instLbl, 8.3, p.ShotAreaInstant, false, mouse, alphaMul)
		if rl.CheckCollisionPointRec(mouse, instR) {
			s.hoveredHint = "Снимать сразу, как отпустили ЛКМ, или дать подправить рамку"
		}

		rl.DrawTextEx(s.Font, "ДЕЙСТВИЕ ПОСЛЕ СНИМКА:", rl.NewVector2(cx-112, cy-30), 8.5, 0.35, cLbl)
		actLbls := [4]string{"В СЕНСОР", "СЕНСОР + БУФЕР", "СРАЗУ В ЧАТ", "НА ДОСКУ"}
		actHints := [4]string{
			"Сохранить в историю Сенсора в фоне",
			"В Сенсор и сразу скопировать (Ctrl+V)",
			"Прикрепить к сообщению и открыть чат",
			"Добавить карточкой на Доску",
		}
		for i := 0; i < 4; i++ {
			col := i % 2
			row := i / 2
			r := rl.NewRectangle(cx-112+float32(col)*114, cy-16+float32(row)*26, 110, 22)
			drawHubBtn(s.Font, r, actLbls[i], 8.2, p.ShotAreaAction == i, false, mouse, alphaMul)
			if rl.CheckCollisionPointRec(mouse, r) {
				s.hoveredHint = actHints[i]
			}
		}

	case "screenshot_full":
		rl.DrawTextEx(s.Font, "ДЕЙСТВИЕ ПОСЛЕ СНИМКА ЭКРАНА:", rl.NewVector2(cx-112, cy-72), 8.5, 0.35, cLbl)
		actLbls := [4]string{"В СЕНСОР", "СЕНСОР + БУФЕР", "СРАЗУ В ЧАТ", "НА ДОСКУ"}
		actHints := [4]string{
			"Сохранить в историю Сенсора в фоне",
			"В Сенсор и сразу скопировать (Ctrl+V)",
			"Прикрепить к сообщению и открыть чат",
			"Добавить карточкой на Доску",
		}
		for i := 0; i < 4; i++ {
			col := i % 2
			row := i / 2
			r := rl.NewRectangle(cx-112+float32(col)*114, cy-58+float32(row)*26, 110, 22)
			drawHubBtn(s.Font, r, actLbls[i], 8.2, p.ShotFullAction == i, false, mouse, alphaMul)
			if rl.CheckCollisionPointRec(mouse, r) {
				s.hoveredHint = actHints[i]
			}
		}

	case "push_to_talk":
		rl.DrawTextEx(s.Font, "ПОВЕДЕНИЕ ЗАПИСИ ГОЛОСА:", rl.NewVector2(cx-112, cy-82), 8.5, 0.35, cLbl)
		holdR := rl.NewRectangle(cx-112, cy-68, 224, 22)
		chatR := rl.NewRectangle(cx-112, cy-38, 224, 22)
		holdLbl := "РЕЖИМ: НАЖАЛ СТАРТ / НАЖАЛ СТОП"
		if p.VoiceHoldMode {
			holdLbl = "РЕЖИМ: УДЕРЖАНИЕ (PUSH-TO-TALK)"
		}
		chatLbl := "ОТКРЫВАТЬ ЧАТ ПРИ ОТПРАВКЕ: ВЫКЛ"
		if p.VoiceOpenChat {
			chatLbl = "ОТКРЫВАТЬ ЧАТ ПРИ ОТПРАВКЕ: ВКЛ"
		}
		drawHubBtn(s.Font, holdR, holdLbl, 8.2, p.VoiceHoldMode, false, mouse, alphaMul)
		drawHubBtn(s.Font, chatR, chatLbl, 8.2, p.VoiceOpenChat, false, mouse, alphaMul)
		if rl.CheckCollisionPointRec(mouse, holdR) {
			s.hoveredHint = "Удерживать клавиши во время речи или нажимать старт/стоп"
		} else if rl.CheckCollisionPointRec(mouse, chatR) {
			s.hoveredHint = "Показать быстрый чат сразу после отправки голоса"
		}

	case "quick_chat":
		rl.DrawTextEx(s.Font, "ФОРМАТ ОТКРЫТИЯ БЫСТРОГО ЧАТА:", rl.NewVector2(cx-112, cy-82), 8.5, 0.35, cLbl)
		expR := rl.NewRectangle(cx-112, cy-68, 224, 22)
		expLbl := "ОТКРЫВАТЬ: КОМПАКТНАЯ СТРОКА"
		if p.QuickChatExpand {
			expLbl = "ОТКРЫВАТЬ: СРАЗУ С ИСТОРИЕЙ"
		}
		drawHubBtn(s.Font, expR, expLbl, 8.3, p.QuickChatExpand, false, mouse, alphaMul)
		if rl.CheckCollisionPointRec(mouse, expR) {
			s.hoveredHint = "Только поле ввода или сразу развёрнутая история чата"
		}
	}

	resR := rl.NewRectangle(cx-86, cy+82, 172, 22)
	drawHubBtn(s.Font, resR, "СБРОС ПРЕДНАСТРОЕК", 8.6, false, rl.CheckCollisionPointRec(mouse, resR), mouse, alphaMul)
	if rl.CheckCollisionPointRec(mouse, resR) {
		s.hoveredHint = "Вернуть преднастройки всех хоткеев по умолчанию"
	}

	s.drawTabStatus("Сохраняются автоматически в сид хоткеев", alphaMul)
}

// --- 4. Вкладка ЯДРО (озвучка TTS, микрофон и быстрый доступ к личности ИИ) ---

func (s *SettingsHub) refreshCoreAudioLists(forceMics bool) {
	if s.GetTTSConfig != nil {
		s.ttsCfg = s.GetTTSConfig()
	} else {
		s.ttsCfg = media.DefaultTTSConfig()
	}
	if s.GetVoiceConfig != nil {
		s.voiceCfg = s.GetVoiceConfig()
	} else {
		s.voiceCfg = media.DefaultVoiceConfig()
	}
	s.ttsCatalog = media.ListTTSCatalog()

	if forceMics || len(s.micDevices) == 0 {
		s.probeMicDevicesAsync()
	}
}

func (s *SettingsHub) probeMicDevicesAsync() {
	if !atomic.CompareAndSwapInt32(&s.micProbing, 0, 1) {
		return
	}
	go func() {
		defer atomic.StoreInt32(&s.micProbing, 0)
		devs := media.ListAudioDevices()
		select {
		case s.micProbeCh <- devs:
		default:
		}
	}()
}

func (s *SettingsHub) saveTTSCfg() {
	s.ttsCfg.Normalize()
	if s.ApplyTTSConfig != nil {
		s.ApplyTTSConfig(s.ttsCfg)
	}
}

func (s *SettingsHub) saveVoiceCfg() {
	s.voiceCfg.Normalize()
	if s.ApplyVoiceConfig != nil {
		s.ApplyVoiceConfig(s.voiceCfg)
	}
}

func (s *SettingsHub) startDownloadTTSModel(id, displayName string) {
	if s.ttsDownloadingID != "" {
		s.setStatus("Уже идёт загрузка другого голоса...", 2.0, false)
		return
	}
	s.ttsDownloadingID = id
	atomic.StoreInt32(&s.ttsDownloadPct, 1)
	s.setStatus("Скачиваю голос: "+displayName+"...", 3.0, false)

	go func() {
		err := media.DownloadTTSModel(id, func(pct int) {
			atomic.StoreInt32(&s.ttsDownloadPct, int32(pct))
		})
		s.ttsDownloadDoneCh <- ttsDownloadResult{id: id, err: err}
	}()
}

func (s *SettingsHub) coreDropdownData(id string, cx, cy float32) (anchor rl.Rectangle, panelW float32, opts []ddOption, emptyMsg string) {
	switch id {
	case "dd_tts_model":
		anchor = rl.NewRectangle(cx-112, cy-82, 132, 20)
		panelW = 224
		emptyMsg = "Модели не найдены в bin/sherpa/models"
		for _, entry := range s.ttsCatalog {
			e := entry
			lbl := e.DisplayName
			hint := e.Desc
			if !e.Installed {
				lbl += " [скачать]"
				hint = "Скачать и установить: " + e.Desc
			}
			opt := ddOption{
				label:    lbl,
				selected: e.Installed && s.ttsCfg.Model == e.ID,
				hint:     hint,
				onPick: func() {
					if !e.Installed {
						s.startDownloadTTSModel(e.ID, e.DisplayName)
						return
					}
					s.ttsCfg.Model = e.ID
					s.saveTTSCfg()
					s.Actions.Record("tts.set_model", e.ID, "Голос: "+e.DisplayName, false)
					s.setStatus("Голос: "+e.DisplayName, 2.0, false)
				},
			}
			if e.Installed {
				opt.deleteHint = "Удалить модель с диска: " + e.DisplayName
				opt.onDelete = func() {
					if s.ttsDownloadingID == e.ID {
						s.setStatus("Дождитесь окончания загрузки", 2.0, true)
						return
					}
					if s.DeleteTTSModel == nil {
						return
					}
					nextModel, err := s.DeleteTTSModel(e.ID)
					s.ttsCatalog = media.ListTTSCatalog()
					if err != nil {
						s.setStatus("Ошибка удаления: "+err.Error(), 2.8, true)
						return
					}
					s.ttsCfg.Model = nextModel
					s.setStatus("Удалена модель: "+e.DisplayName, 2.2, false)
				}
			}
			opts = append(opts, opt)
		}

	case "dd_tts_effect":
		anchor = rl.NewRectangle(cx+24, cy-82, 88, 20)
		panelW = 148
		for _, eff := range media.TTSEffectOptions() {
			ef := eff
			lbl := media.TTSEffectLabel(ef)
			opts = append(opts, ddOption{
				label:    lbl,
				selected: s.ttsCfg.Effect == ef,
				hint:     media.TTSEffectHint(ef),
				onPick: func() {
					s.ttsCfg.Effect = ef
					s.saveTTSCfg()
					s.Actions.Record("tts.set_effect", ef, "Тембр: "+lbl, false)
					s.setStatus("Тембр: "+lbl, 1.8, false)
				},
			})
		}

	case "dd_mic":
		anchor = rl.NewRectangle(cx-112, cy+2, 194, 20)
		panelW = 224
		opts = append(opts, ddOption{
			label:    "Авто (системный)",
			selected: s.voiceCfg.InputDevice == "",
			hint:     "Использовать системный микрофон Windows",
			onPick: func() {
				s.voiceCfg.InputDevice = ""
				s.saveVoiceCfg()
				s.setStatus("Микрофон: Авто (системный)", 1.8, false)
			},
		})
		for _, dev := range s.micDevices {
			d := dev
			opts = append(opts, ddOption{
				label:    d,
				selected: s.voiceCfg.InputDevice == d,
				hint:     "Микрофон: " + d,
				onPick: func() {
					s.voiceCfg.InputDevice = d
					s.saveVoiceCfg()
					s.setStatus("Микрофон: "+truncateRunes(d, 22), 2.0, false)
				},
			})
		}

	case "dd_voice_fmt":
		anchor = rl.NewRectangle(cx-112, cy+26, 52, 20)
		panelW = 86
		for _, f := range media.VoiceFormatOptions() {
			ext := f
			up := strings.ToUpper(ext)
			opts = append(opts, ddOption{
				label:    up,
				selected: s.voiceCfg.Format == ext,
				hint:     "Формат голосовых: " + up,
				onPick: func() {
					s.voiceCfg.Format = ext
					s.saveVoiceCfg()
					s.setStatus("Формат: "+up, 1.8, false)
				},
			})
		}

	case "dd_voice_br":
		anchor = rl.NewRectangle(cx-56, cy+26, 52, 20)
		panelW = 92
		for _, br := range media.VoiceBitrateOptions() {
			b := br
			lbl := fmt.Sprintf("%d кбит", b)
			opts = append(opts, ddOption{
				label:    lbl,
				selected: s.voiceCfg.BitrateKbps == b,
				hint:     fmt.Sprintf("Битрейт записи: %d кбит/с", b),
				onPick: func() {
					s.voiceCfg.BitrateKbps = b
					s.saveVoiceCfg()
					s.setStatus(fmt.Sprintf("Битрейт: %dk", b), 1.8, false)
				},
			})
		}

	case "dd_voice_sr":
		anchor = rl.NewRectangle(cx, cy+26, 56, 20)
		panelW = 96
		for _, sr := range media.VoiceSampleRateOptions() {
			r := sr
			lbl := fmt.Sprintf("%d Гц", r)
			opts = append(opts, ddOption{
				label:    lbl,
				selected: s.voiceCfg.SampleRate == r,
				hint:     fmt.Sprintf("Частота дискретизации: %d Гц", r),
				onPick: func() {
					s.voiceCfg.SampleRate = r
					s.saveVoiceCfg()
					s.setStatus(fmt.Sprintf("Частота: %d Гц", r), 1.8, false)
				},
			})
		}
	}
	return
}

func (s *SettingsHub) coreDropdownTriggers(cx, cy float32) []ddTrigger {
	return []ddTrigger{
		{id: "dd_tts_model", rect: rl.NewRectangle(cx-112, cy-82, 132, 20)},
		{id: "dd_tts_effect", rect: rl.NewRectangle(cx+24, cy-82, 88, 20)},
		{id: "dd_mic", rect: rl.NewRectangle(cx-112, cy+2, 194, 20)},
		{id: "dd_voice_fmt", rect: rl.NewRectangle(cx-112, cy+26, 52, 20)},
		{id: "dd_voice_br", rect: rl.NewRectangle(cx-56, cy+26, 52, 20)},
		{id: "dd_voice_sr", rect: rl.NewRectangle(cx, cy+26, 56, 20)},
	}
}

func (s *SettingsHub) updateCoreTab(mouse rl.Vector2, dt float32) bool {
	cx, cy := s.CenterX, s.CenterY
	triggers := s.coreDropdownTriggers(cx, cy)

	// 1. Выпадающие списки (открытая панель полностью перекрывает кнопки под собой)
	if cons, blk := s.updateDropdowns(
		mouse, dt, triggers, s.activeSlider == "",
		func(id string) (rl.Rectangle, float32, []ddOption) {
			a, pw, o, _ := s.coreDropdownData(id, cx, cy)
			return a, pw, o
		},
		func(id string) {
			if id == "dd_tts_model" {
				s.ttsCatalog = media.ListTTSCatalog()
			}
		},
	); blk {
		return cons
	}

	// 2. Ползунки скорости и громкости TTS
	spdTrack := rl.NewRectangle(cx-76, cy-48, 152, 4.5)
	volTrack := rl.NewRectangle(cx-76, cy-28, 152, 4.5)

	curSpd := float32(1.0)
	if s.ttsCfg.LengthScale > 0 {
		curSpd = 1.0 / s.ttsCfg.LengthScale
	}
	spdRatio := clamp01f((curSpd - 0.50) / 1.10)
	if v, ch, cons := s.updateSlider("tts_spd", spdTrack, spdRatio, mouse); cons {
		if ch {
			newSpd := float32(math.Round(float64(0.50+v*1.10)*20.0) / 20.0)
			if newSpd < 0.50 {
				newSpd = 0.50
			}
			s.ttsCfg.LengthScale = clampValFloat(1.0/newSpd, 0.50, 2.00)
		}
		return true
	}

	vol := s.ttsCfg.Volume
	if vol <= 0.01 {
		vol = 1.0
	}
	volRatio := clamp01f((vol - 0.10) / 0.90)
	if v, ch, cons := s.updateSlider("tts_vol", volTrack, volRatio, mouse); cons {
		if ch {
			s.ttsCfg.Volume = clampValFloat(float32(math.Round(float64(0.10+v*0.90)*20.0)/20.0), 0.10, 1.00)
		}
		return true
	}

	if !rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
		return false
	}

	switch {
	case rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx-112, cy-106, 142, 20)):
		s.ttsCfg.Enabled = !s.ttsCfg.Enabled
		s.saveTTSCfg()
		s.Actions.Record("tts.toggle", "", "Озвучка: вкл/выкл", false)
		if s.ttsCfg.Enabled {
			s.setStatus("Автоозвучка ответов: ВКЛ", 1.8, false)
		} else {
			s.setStatus("Автоозвучка ответов: ВЫКЛ", 1.8, false)
		}
		return true

	case rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx+34, cy-106, 78, 20)):
		wasPlaying := s.IsTestingTTS != nil && s.IsTestingTTS()
		s.saveTTSCfg()
		if s.TestTTS != nil {
			s.TestTTS()
			if wasPlaying {
				s.setStatus("Тест остановлен", 1.6, false)
			} else {
				s.setStatus("Тест озвучки...", 2.0, false)
			}
		}
		return true

	case rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx+85, cy+2, 27, 20)):
		s.probeMicDevicesAsync()
		s.setStatus("Обновляю список микрофонов...", 1.8, false)
		return true

	case rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx+60, cy+26, 52, 20)):
		if s.voiceCfg.Channels == 1 {
			s.voiceCfg.Channels = 2
		} else {
			s.voiceCfg.Channels = 1
		}
		s.saveVoiceCfg()
		return true

	case rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx-112, cy+50, 224, 20)):
		s.voiceCfg.AutoSend = !s.voiceCfg.AutoSend
		s.saveVoiceCfg()
		return true

	case rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx-112, cy+78, 110, 22)):
		if s.OnOpenHubCore != nil {
			s.OnOpenHubCore()
		}
		return true

	case rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx+2, cy+78, 110, 22)):
		if cs := s.currentCoreSeed(); cs != "" {
			SetClipboardTextWin(cs)
			s.setStatus("Сид характера Ядра скопирован", 2.0, false)
		} else {
			s.setStatus("Сид Ядра пуст", 1.8, true)
		}
		return true
	}

	return false
}

func (s *SettingsHub) drawCoreTab(mouse rl.Vector2, alphaMul float32) {
	cx, cy := s.CenterX, s.CenterY
	s.drawTabTitle("НАСТРОЙКИ • ЯДРО", alphaMul)

	ddActive := s.ddOpen != ""
	underMouse := mouse
	trigMouse := mouse
	if ddActive {
		underMouse = rl.NewVector2(-9999, -9999)
		a, pw, o, _ := s.coreDropdownData(s.ddOpen, cx, cy)
		if a.Width > 0 {
			p, _, _ := s.ddPanelRect(a, pw, len(o))
			if rl.CheckCollisionPointRec(mouse, p) || rl.CheckCollisionPointRec(mouse, ddBridgeRect(a, p)) {
				trigMouse = underMouse
			}
		}
	}

	// 1. Озвучка: Вкл/выкл + Тест (с подсветкой во время проигрывания)
	ttsOnR := rl.NewRectangle(cx-112, cy-106, 142, 20)
	ttsTestR := rl.NewRectangle(cx+34, cy-106, 78, 20)
	ttsLbl := "ОЗВУЧКА: ВЫКЛ"
	if s.ttsCfg.Enabled {
		ttsLbl = "ОЗВУЧКА: ВКЛ"
	}
	drawHubBtn(s.Font, ttsOnR, ttsLbl, 8.4, s.ttsCfg.Enabled, false, underMouse, alphaMul)

	isTesting := s.IsTestingTTS != nil && s.IsTestingTTS()
	testLbl := "ТЕСТ"
	if isTesting {
		testLbl = "  СТОП"
	}
	drawHubBtn(s.Font, ttsTestR, testLbl, 8.4, isTesting, false, underMouse, alphaMul)
	if isTesting {
		pulse := float32(0.55 + 0.45*math.Sin(rl.GetTime()*8.0))
		dotCol := colBrightCyan
		dotCol.A = uint8(255 * pulse * alphaMul)
		rl.DrawCircleV(rl.NewVector2(ttsTestR.X+16, ttsTestR.Y+ttsTestR.Height*0.5), 3.0, dotCol)
	}
	if rl.CheckCollisionPointRec(underMouse, ttsOnR) {
		s.hoveredHint = "Автоматическая озвучка ответов ОСМ"
	} else if rl.CheckCollisionPointRec(underMouse, ttsTestR) {
		if isTesting {
			s.hoveredHint = "Идёт тест озвучки — клик, чтобы остановить"
		} else {
			s.hoveredHint = "Прослушать тестовую фразу с текущей скоростью и громкостью"
		}
	}

	// 2. Селекторы голоса TTS и тембра (DSP)
	modelR := rl.NewRectangle(cx-112, cy-82, 132, 20)
	effR := rl.NewRectangle(cx+24, cy-82, 88, 20)

	modelLbl := media.TTSModelDisplayName(s.ttsCfg.Model)
	if modelLbl == "" {
		modelLbl = "Голос..."
	}
	if s.ttsDownloadingID != "" {
		pct := atomic.LoadInt32(&s.ttsDownloadPct)
		modelLbl = fmt.Sprintf("Загр. %d%%...", pct)
	}
	s.drawDropdownTrigger(modelR, modelLbl, 8.2, s.ddOpen == "dd_tts_model", trigMouse, alphaMul)
	s.drawDropdownTrigger(effR, media.TTSEffectLabel(s.ttsCfg.Effect), 8.0, s.ddOpen == "dd_tts_effect", trigMouse, alphaMul)

	if rl.CheckCollisionPointRec(trigMouse, modelR) {
		if s.ttsDownloadingID != "" {
			s.hoveredHint = fmt.Sprintf("Скачиваю %s (%d%%)...", media.TTSModelDisplayName(s.ttsDownloadingID), atomic.LoadInt32(&s.ttsDownloadPct))
		} else {
			s.hoveredHint = "Выбор или скачивание голоса: " + modelLbl
		}
	} else if rl.CheckCollisionPointRec(trigMouse, effR) {
		s.hoveredHint = "Тембр голоса: " + media.TTSEffectHint(s.ttsCfg.Effect)
	}

	// 3. Ползунки скорости и громкости TTS
	curSpd := float32(1.0)
	if s.ttsCfg.LengthScale > 0 {
		curSpd = 1.0 / s.ttsCfg.LengthScale
	}
	spdRatio := clamp01f((curSpd - 0.50) / 1.10)
	s.drawSlider(
		"СКОР",
		fmt.Sprintf("%.2fx", curSpd),
		"Скорость речи озвучки (0.50x – 1.60x)",
		rl.NewRectangle(cx-76, cy-48, 152, 4.5),
		spdRatio,
		colBrightCyan,
		s.activeSlider == "tts_spd",
		underMouse,
		alphaMul,
	)

	vol := s.ttsCfg.Volume
	if vol <= 0.01 {
		vol = 1.0
	}
	volRatio := clamp01f((vol - 0.10) / 0.90)
	s.drawSlider(
		"ГРОМ",
		fmt.Sprintf("%d%%", int(math.Round(float64(vol*100)))),
		"Громкость озвучки ответов ОСМ (10% – 100%)",
		rl.NewRectangle(cx-76, cy-28, 152, 4.5),
		volRatio,
		colBrightCyan,
		s.activeSlider == "tts_vol",
		underMouse,
		alphaMul,
	)

	// 4. Голосовой ввод (выпадающий список микрофонов + кнопка обновления)
	cLbl := ColMuted
	cLbl.A = uint8(220 * alphaMul)
	rl.DrawTextEx(s.Font, "ГОЛОСОВОЙ ВВОД (МИКРОФОН):", rl.NewVector2(cx-112, cy-12), 8.4, 0.35, cLbl)

	micR := rl.NewRectangle(cx-112, cy+2, 194, 20)
	micRefR := rl.NewRectangle(cx+85, cy+2, 27, 20)

	micName := s.voiceCfg.InputDevice
	if micName == "" {
		micName = "Авто (системный)"
	}
	if atomic.LoadInt32(&s.micProbing) == 1 && len(s.micDevices) == 0 {
		micName = "Поиск микрофонов..."
	}
	s.drawDropdownTrigger(micR, micName, 8.2, s.ddOpen == "dd_mic", trigMouse, alphaMul)

	drawHubBtn(s.Font, micRefR, "", 8.2, false, false, underMouse, alphaMul)
	refCol := ColText
	if rl.CheckCollisionPointRec(underMouse, micRefR) {
		refCol = rl.White
	}
	refCol.A = uint8(240 * alphaMul)
	drawSettingsRefreshIcon(micRefR.X+micRefR.Width*0.5, micRefR.Y+micRefR.Height*0.5, 4.6, refCol)

	if rl.CheckCollisionPointRec(trigMouse, micR) {
		s.hoveredHint = "Выбор микрофона: " + micName
	} else if rl.CheckCollisionPointRec(underMouse, micRefR) {
		s.hoveredHint = "Обновить список микрофонов Windows"
	}

	// 5. Формат / Битрейт / Частота (выпадающие списки) + Каналы
	fmtR := rl.NewRectangle(cx-112, cy+26, 52, 20)
	brR := rl.NewRectangle(cx-56, cy+26, 52, 20)
	srR := rl.NewRectangle(cx, cy+26, 56, 20)
	chR := rl.NewRectangle(cx+60, cy+26, 52, 20)

	chLbl := "МОНО"
	if s.voiceCfg.Channels == 2 {
		chLbl = "СТЕР."
	}
	s.drawDropdownTrigger(fmtR, strings.ToUpper(s.voiceCfg.Format), 8.0, s.ddOpen == "dd_voice_fmt", trigMouse, alphaMul)
	s.drawDropdownTrigger(brR, fmt.Sprintf("%dk", s.voiceCfg.BitrateKbps), 8.0, s.ddOpen == "dd_voice_br", trigMouse, alphaMul)
	s.drawDropdownTrigger(srR, fmt.Sprintf("%dкГц", s.voiceCfg.SampleRate/1000), 7.8, s.ddOpen == "dd_voice_sr", trigMouse, alphaMul)
	drawHubBtn(s.Font, chR, chLbl, 8.2, false, false, underMouse, alphaMul)

	switch {
	case rl.CheckCollisionPointRec(trigMouse, fmtR):
		s.hoveredHint = "Выбор формата аудиофайла голосовых"
	case rl.CheckCollisionPointRec(trigMouse, brR):
		s.hoveredHint = fmt.Sprintf("Выбор битрейта (сейчас %d кбит/с)", s.voiceCfg.BitrateKbps)
	case rl.CheckCollisionPointRec(trigMouse, srR):
		s.hoveredHint = fmt.Sprintf("Выбор частоты (сейчас %d Гц)", s.voiceCfg.SampleRate)
	case rl.CheckCollisionPointRec(underMouse, chR):
		s.hoveredHint = "Переключить каналы (моно / стерео)"
	}

	// 6. Автоотправка голоса + кнопки Ядра
	autoR := rl.NewRectangle(cx-112, cy+50, 224, 20)
	autoLbl := "АВТООТПРАВКА ГОЛОСА: ВЫКЛ"
	if s.voiceCfg.AutoSend {
		autoLbl = "АВТООТПРАВКА ГОЛОСА: ВКЛ"
	}
	drawHubBtn(s.Font, autoR, autoLbl, 8.2, s.voiceCfg.AutoSend, false, underMouse, alphaMul)
	if rl.CheckCollisionPointRec(underMouse, autoR) {
		s.hoveredHint = "Сразу отправлять голосовое или просто класть в очередь чата"
	}

	openCoreBtn := rl.NewRectangle(cx-112, cy+78, 110, 22)
	copyCoreBtn := rl.NewRectangle(cx+2, cy+78, 110, 22)
	drawHubBtn(s.Font, openCoreBtn, "МОДУЛЬ ЯДРО", 8.5, true, false, underMouse, alphaMul)
	drawHubBtn(s.Font, copyCoreBtn, "КОП. СИД ЯДРА", 8.3, false, false, underMouse, alphaMul)
	if rl.CheckCollisionPointRec(underMouse, openCoreBtn) {
		s.hoveredHint = "Открыть соту ЯДРО (модель ИИ, API-ключ и черты)"
	} else if rl.CheckCollisionPointRec(underMouse, copyCoreBtn) {
		s.hoveredHint = "Скопировать сид характера ИИ (без API-ключа)"
	}

	// 7. Активный выпадающий список поверх всех элементов
	if ddActive {
		anchor, panelW, opts, emptyMsg := s.coreDropdownData(s.ddOpen, cx, cy)
		if anchor.Width > 0 {
			s.drawDropdownPanel(anchor, panelW, opts, emptyMsg, mouse, alphaMul)
		}
	}

	s.drawTabStatus("Озвучка, микрофон и характер Ядра", alphaMul)
}

// --- 5. Вкладка ДАННЫЕ (чат, календарь, погода, папки и шредер) ---

func (s *SettingsHub) commitWeatherCity() {
	city := strings.TrimSpace(s.cityInput.String())
	s.cityFocused = false
	s.cfg.Calendar.WeatherCity = city
	s.applyLive(true)
	if s.OnRefreshWeather != nil {
		s.OnRefreshWeather(city)
	}
	if city == "" {
		s.setStatus("Погода: автоопределение по IP", 2.0, false)
	} else {
		s.setStatus("Обновляю погоду: "+city, 2.2, false)
	}
}

func (s *SettingsHub) updateDataTab(mouse rl.Vector2) bool {
	cx, cy := s.CenterX, s.CenterY
	if s.confirmClearChat && rl.GetTime() > s.confirmClearUntil {
		s.confirmClearChat = false
	}

	// Ползунок инерции небесного диска календаря
	inertTrack := rl.NewRectangle(cx-76, cy-74, 152, 4.5)
	if v, ch, cons := s.updateSlider("cal_inert", inertTrack, s.cfg.Calendar.DiskInertia, mouse); cons {
		if ch {
			s.cfg.Calendar.DiskInertia = float32(math.Round(float64(v)*20.0) / 20.0)
			s.applyLive(false)
		}
		return true
	}

	// Поле города для погоды
	cityR := rl.NewRectangle(cx-72, cy-58, 134, 19)
	if s.cityInput.HandleMouse(cityR, s.Font, 8.8) {
		s.cityFocused = true
		return true
	}
	if s.cityInput.UpdateKeyboard(s.cityFocused) {
		s.commitWeatherCity()
		return true
	}

	if !rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
		return false
	}

	if rl.CheckCollisionPointRec(mouse, cityR) {
		s.cityFocused = true
		return true
	}
	if s.cityFocused {
		s.commitWeatherCity()
	}

	// 1. Новый чат (с двойным подтверждением)
	if rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx+36, cy-106, 78, 22)) {
		if s.Actions.RecordDryRun("mem.clear_chat", "", "Новый чат (очистка истории)") {
			s.setStatus("Записано в хоткей (чат цел)", 2.2, false)
			return true
		}
		if !s.confirmClearChat {
			s.confirmClearChat = true
			s.confirmClearUntil = rl.GetTime() + 3.0
			s.setStatus("Нажмите ещё раз для очистки истории", 2.8, false)
			return true
		}
		s.confirmClearChat = false
		if s.OnClearChat != nil {
			s.OnClearChat()
			s.setStatus("Новый диалог начат", 2.0, false)
		}
		return true
	}
	s.confirmClearChat = false

	// 2. Обновить погоду
	if rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx+66, cy-58, 48, 19)) {
		s.commitWeatherCity()
		return true
	}

	// 3. Папка данных
	if rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx-114, cy-19, 86, 19)) {
		s.openFolderPickerAsync(true)
		return true
	}
	if rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx-22, cy-19, 66, 19)) {
		if err := storage.OpenFolderInExplorer(storage.OSMDataRoot()); err != nil {
			s.setStatus("Не удалось открыть папку", 2.0, true)
		} else {
			s.setStatus("Открыта папка данных", 1.8, false)
		}
		return true
	}
	if storage.HasCustomDataRoot() && rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx+50, cy-19, 64, 19)) {
		_ = storage.SetOSMDataRoot("")
		s.cfg = storage.ReloadAppSettings()
		s.applyLive(false)
		s.setStatus("Папка данных: по умолчанию", 2.4, false)
		return true
	}

	// 4. Папка медиа
	if rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx-114, cy+18, 86, 19)) {
		s.openFolderPickerAsync(false)
		return true
	}
	if rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx-22, cy+18, 66, 19)) {
		if err := storage.OpenFolderInExplorer(storage.OSMMediaRoot()); err != nil {
			s.setStatus("Не удалось открыть папку", 2.0, true)
		} else {
			s.setStatus("Открыта папка медиа", 1.8, false)
		}
		return true
	}
	if storage.HasCustomMediaDir() && rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx+50, cy+18, 64, 19)) {
		_ = storage.SetOSMMediaDir("")
		s.setStatus("Папка медиа: по умолчанию", 2.2, false)
		return true
	}

	// 5. Шредер и кэш миниатюр
	if rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx-114, cy+46, 228, 20)) {
		s.cfg.Shredder.RecycleAllFiles = !s.cfg.Shredder.RecycleAllFiles
		s.applyLive(true)
		return true
	}

	if rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx-114, cy+72, 228, 20)) {
		if s.Actions.RecordDryRun("data.clear_cache", "", "Очистить кэш миниатюр") {
			s.setStatus("Записано в хоткей (кэш цел)", 2.2, false)
			return true
		}
		cnt, freed, err := storage.ClearVideoThumbsCache()
		if err != nil {
			s.setStatus("Ошибка очистки кэша", 2.2, true)
		} else if cnt == 0 {
			s.setStatus("Кэш миниатюр уже пуст", 2.0, false)
		} else {
			s.setStatus(fmt.Sprintf("Очищено: %d (%s)", cnt, formatFileSize(freed)), 2.6, false)
		}
		return true
	}

	return false
}

func (s *SettingsHub) drawDataTab(mouse rl.Vector2, alphaMul float32) {
	cx, cy := s.CenterX, s.CenterY
	s.drawTabTitle("НАСТРОЙКИ • ДАННЫЕ", alphaMul)

	// 1. Индикатор контекста чата (токены) + Новый чат
	ctxBox := rl.NewRectangle(cx-114, cy-106, 146, 22)
	clearBtn := rl.NewRectangle(cx+36, cy-106, 78, 22)

	msgCnt, tokens := 0, 0
	if s.GetChatStats != nil {
		msgCnt, tokens = s.GetChatStats()
	}
	perc := clampValF(float64(tokens)/8000.0*100.0, 0, 100)

	bgCtx := colInputBG
	bgCtx.A = uint8(240 * alphaMul)
	ctxBrd := ColBorder
	if perc >= 80 {
		ctxBrd = colCloseRed
	}
	ctxBrd.A = uint8(220 * alphaMul)
	rl.DrawRectangleRounded(ctxBox, 0.28, 6, bgCtx)
	rl.DrawRectangleRoundedLinesEx(ctxBox, 0.28, 6, 1, ctxBrd)

	ctxLbl := fmt.Sprintf("ЧАТ:%d • ~%d ТОК.", msgCnt, tokens)
	cTxt := ColText
	cTxt.A = uint8(235 * alphaMul)
	rl.DrawTextEx(s.Font, ctxLbl, rl.NewVector2(ctxBox.X+6, ctxBox.Y+3.5), 8.6, 0.3, cTxt)

	barTr := rl.NewRectangle(ctxBox.X+6, ctxBox.Y+ctxBox.Height-6, ctxBox.Width-12, 3.0)
	cTr := ColLine
	cTr.A = uint8(175 * alphaMul)
	rl.DrawRectangleRounded(barTr, 0.8, 4, cTr)
	if w := barTr.Width * clamp01f(float32(perc/100.0)); w > 1 {
		rl.DrawRectangleRounded(rl.NewRectangle(barTr.X, barTr.Y, w, barTr.Height), 0.8, 4, ctxBrd)
	}

	clearLbl := "НОВЫЙ ЧАТ"
	if s.confirmClearChat {
		clearLbl = "ТОЧНО?"
	}
	drawHubBtn(s.Font, clearBtn, clearLbl, 8.2, false, s.confirmClearChat || rl.CheckCollisionPointRec(mouse, clearBtn), mouse, alphaMul)

	// 2. Инерция диска календаря
	inertTrack := rl.NewRectangle(cx-76, cy-74, 152, 4.5)
	s.drawSlider(
		"ИНЕР",
		fmt.Sprintf("%d%%", int(math.Round(float64(s.cfg.Calendar.DiskInertia*100)))),
		"Инерция вращения солнца и луны в календаре планов",
		inertTrack,
		s.cfg.Calendar.DiskInertia,
		colBrightCyan,
		s.activeSlider == "cal_inert",
		mouse,
		alphaMul,
	)

	// 3. Город для погоды в календаре
	cLbl := ColMuted
	cLbl.A = uint8(225 * alphaMul)
	rl.DrawTextEx(s.Font, "ГОРОД:", rl.NewVector2(cx-114, cy-53), 8.4, 0.3, cLbl)
	cityR := rl.NewRectangle(cx-72, cy-58, 134, 19)
	cityBtn := rl.NewRectangle(cx+66, cy-58, 48, 19)
	cBG := colInputBG
	cBG.A = uint8(240 * alphaMul)
	cBrd := ColBorder
	if s.cityFocused {
		cBrd = colBrightCyan
	}
	cBrd.A = uint8(230 * alphaMul)
	rl.DrawRectangleRounded(cityR, 0.25, 6, cBG)
	rl.DrawRectangleRoundedLinesEx(cityR, 0.25, 6, 1, cBrd)
	s.cityInput.Draw(rl.NewRectangle(cityR.X+5, cityR.Y+2, cityR.Width-10, cityR.Height-4), s.Font, 8.8, "Авто (по IP)", s.cityFocused, alphaMul)
	drawHubBtn(s.Font, cityBtn, "ОБН.", 8.2, false, false, mouse, alphaMul)

	// 4. Папки данных и медиа
	cPath := ColText
	cPath.A = uint8(235 * alphaMul)

	dPick := rl.NewRectangle(cx-114, cy-19, 86, 19)
	dOpen := rl.NewRectangle(cx-22, cy-19, 66, 19)
	dRes := rl.NewRectangle(cx+50, cy-19, 64, 19)
	dPath := truncateToWidth(s.Font, "ДАННЫЕ: "+storage.OSMDataRoot(), 8.3, 0.25, 228)
	rl.DrawTextEx(s.Font, dPath, rl.NewVector2(cx-114, cy-31), 8.3, 0.25, cPath)
	drawHubBtn(s.Font, dPick, "ВЫБРАТЬ", 8.2, false, false, mouse, alphaMul)
	drawHubBtn(s.Font, dOpen, "ОТКР.", 8.2, false, false, mouse, alphaMul)
	drResetA := alphaMul
	if !storage.HasCustomDataRoot() {
		drResetA *= 0.4
	}
	drawHubBtn(s.Font, dRes, "СБРОС", 8.2, false, false, mouse, drResetA)

	mPick := rl.NewRectangle(cx-114, cy+18, 86, 19)
	mOpen := rl.NewRectangle(cx-22, cy+18, 66, 19)
	mRes := rl.NewRectangle(cx+50, cy+18, 64, 19)
	mPath := truncateToWidth(s.Font, "МЕДИА: "+storage.OSMMediaRoot(), 8.3, 0.25, 228)
	rl.DrawTextEx(s.Font, mPath, rl.NewVector2(cx-114, cy+6), 8.3, 0.25, cPath)
	drawHubBtn(s.Font, mPick, "ВЫБРАТЬ", 8.2, false, false, mouse, alphaMul)
	drawHubBtn(s.Font, mOpen, "ОТКР.", 8.2, false, false, mouse, alphaMul)
	mrResetA := alphaMul
	if !storage.HasCustomMediaDir() {
		mrResetA *= 0.4
	}
	drawHubBtn(s.Font, mRes, "СБРОС", 8.2, false, false, mouse, mrResetA)

	// 5. Шредер и кэш миниатюр
	shredBtn := rl.NewRectangle(cx-114, cy+46, 228, 20)
	cacheBtn := rl.NewRectangle(cx-114, cy+72, 228, 20)
	shredLbl := "ШРЕДЕР: В КОРЗИНУ ТОЛЬКО ОСМ"
	if s.cfg.Shredder.RecycleAllFiles {
		shredLbl = "ШРЕДЕР: В КОРЗИНУ ВСЕ ФАЙЛЫ"
	}
	drawHubBtn(s.Font, shredBtn, shredLbl, 8.2, s.cfg.Shredder.RecycleAllFiles, false, mouse, alphaMul)
	drawHubBtn(s.Font, cacheBtn, "ОЧИСТИТЬ КЭШ МИНИАТЮР", 8.4, false, false, mouse, alphaMul)

	switch {
	case rl.CheckCollisionPointRec(mouse, ctxBox):
		s.hoveredHint = "Размер текущего контекста диалога в токенах"
	case rl.CheckCollisionPointRec(mouse, clearBtn):
		s.hoveredHint = "Начать новый диалог (факты памяти и планы сохранятся)"
	case rl.CheckCollisionPointRec(mouse, cityR):
		s.hoveredHint = "Город для прогноза в календаре (пусто — авто по IP)"
	case rl.CheckCollisionPointRec(mouse, cityBtn):
		s.hoveredHint = "Сохранить город и обновить погоду сейчас"
	case rl.CheckCollisionPointRec(mouse, dPick):
		s.hoveredHint = "Выбрать новую корневую папку для конфигов и данных"
	case rl.CheckCollisionPointRec(mouse, dOpen):
		s.hoveredHint = "Открыть корневую папку данных в Проводнике"
	case rl.CheckCollisionPointRec(mouse, dRes):
		s.hoveredHint = "Вернуть папку данных по умолчанию (%APPDATA%)"
	case rl.CheckCollisionPointRec(mouse, mPick):
		s.hoveredHint = "Выбрать папку для сохранения записей и скриншотов"
	case rl.CheckCollisionPointRec(mouse, mOpen):
		s.hoveredHint = "Открыть папку медиафайлов в Проводнике"
	case rl.CheckCollisionPointRec(mouse, mRes):
		s.hoveredHint = "Вернуть стандартную папку media внутри OSM_Core"
	case rl.CheckCollisionPointRec(mouse, shredBtn):
		s.hoveredHint = "Отправлять в Корзину только файлы ОСМ или любые файлы"
	case rl.CheckCollisionPointRec(mouse, cacheBtn):
		s.hoveredHint = "Удалить временные превью-картинки видеофайлов"
	}

	s.drawTabStatus("Конфиг: config/settings.json", alphaMul)
}

// --- 6. Вкладка СИД (модульные сиды + глобальный сид) ---

func (s *SettingsHub) applySeedFromInput() {
	raw := strings.TrimSpace(s.seedInput.String())
	upper := strings.ToUpper(raw)
	if strings.HasPrefix(upper, "OSM2-") || strings.HasPrefix(upper, "OSM3-") {
		if s.ApplyCoreSeed == nil {
			s.setStatus("Применение сида Ядра недоступно", 2.2, true)
			return
		}
		if err := s.ApplyCoreSeed(raw); err != nil {
			s.setStatus(err.Error(), 2.6, true)
			return
		}
		s.refreshSeedInput()
		s.setStatus("Применён сид характера Ядра", 2.4, false)
		return
	}

	nextCfg := s.cfg
	kind, coreSeed, err := nextCfg.ApplySeed(raw)
	if err != nil {
		s.setStatus(err.Error(), 2.8, true)
		return
	}
	s.cfg = nextCfg
	s.applyLive(true)
	if coreSeed != "" && s.ApplyCoreSeed != nil {
		_ = s.ApplyCoreSeed(coreSeed)
	}
	s.refreshSeedInput()

	names := map[string]string{
		"theme":   "Применён сид ТЕМЫ",
		"avatar":  "Применён сид АВАТАРА",
		"hotkeys": "Применён сид ХОТКЕЕВ",
		"global":  "Применён ГЛОБАЛЬНЫЙ сид",
	}
	s.setStatus(names[kind], 2.6, false)
}

func (s *SettingsHub) updateSeedTab(mouse rl.Vector2) bool {
	cx, cy := s.CenterX, s.CenterY
	inRect := rl.NewRectangle(cx-114, cy-44, 228, 24)

	if s.seedInput.HandleMouse(inRect, s.Font, 9.2) {
		s.seedFocused = true
		return true
	}
	if s.seedInput.UpdateKeyboard(s.seedFocused) {
		s.applySeedFromInput()
		s.seedFocused = false
		return true
	}

	if !rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
		return false
	}

	if rl.CheckCollisionPointRec(mouse, inRect) {
		s.seedFocused = true
		return true
	}
	s.seedFocused = false

	for i := 0; i < 4; i++ {
		btn := rl.NewRectangle(cx-112+float32(i)*57, cy-102, 53, 20)
		if rl.CheckCollisionPointRec(mouse, btn) {
			s.seedScope = i
			s.refreshSeedInput()
			return true
		}
	}

	if rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx-114, cy-12, 72, 22)) {
		seed := s.currentScopeSeed()
		s.seedInput.SetText(seed)
		SetClipboardTextWin(seed)
		scopeNames := [4]string{"Глобальный", "Темы", "Аватара", "Хоткеев"}
		s.setStatus("Скопирован сид: "+scopeNames[s.seedScope], 2.2, false)
		return true
	}

	if rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx-36, cy-12, 72, 22)) {
		txt, _, _, ok := ReadClipboardWin()
		if !ok || strings.TrimSpace(txt) == "" {
			txt = rl.GetClipboardText()
		}
		txt = strings.TrimSpace(txt)
		if txt == "" {
			s.setStatus("Буфер обмена пуст", 2.0, true)
			return true
		}
		s.seedInput.SetText(txt)
		s.applySeedFromInput()
		return true
	}

	if rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx+42, cy-12, 72, 22)) {
		s.applySeedFromInput()
		return true
	}

	if rl.CheckCollisionPointRec(mouse, rl.NewRectangle(cx-76, cy+76, 152, 21)) {
		switch s.seedScope {
		case 1:
			s.cfg.Theme = storage.DefaultThemeSettings()
			s.setStatus("Тема сброшена", 2.0, false)
		case 2:
			s.cfg.Avatar = storage.DefaultAvatarSettings()
			s.setStatus("Аватар сброшен", 2.0, false)
		case 3:
			s.cfg.Hotkeys = storage.DefaultHotkeySettings()
			s.setStatus("Хоткеи сброшены", 2.0, false)
		default:
			prevR := s.cfg.SettingsHexR
			prevStyles := s.cfg.CustomStyles
			s.cfg = storage.DefaultAppSettings()
			s.cfg.SettingsHexR = prevR
			s.cfg.CustomStyles = prevStyles
			s.setStatus("Все настройки сброшены", 2.2, false)
		}
		s.applyLive(true)
		s.refreshSeedInput()
		return true
	}

	return false
}

func (s *SettingsHub) drawSeedTab(mouse rl.Vector2, alphaMul float32) {
	cx, cy := s.CenterX, s.CenterY
	s.drawTabTitle("НАСТРОЙКИ • СИД", alphaMul)

	scopes := [4]string{"ВСЁ", "ТЕМА", "АВАТ.", "КЛАВ."}
	scopeHints := [4]string{
		"Глобальный сид всех настроек разом",
		"Сид только цветовой темы и прозрачности",
		"Сид только внешнего вида и поведения аватара",
		"Сид только назначений горячих клавиш",
	}
	for i := 0; i < 4; i++ {
		btn := rl.NewRectangle(cx-112+float32(i)*57, cy-102, 53, 20)
		drawHubBtn(s.Font, btn, scopes[i], 8.4, s.seedScope == i, false, mouse, alphaMul)
		if rl.CheckCollisionPointRec(mouse, btn) {
			s.hoveredHint = scopeHints[i]
		}
	}

	cLbl := ColMuted
	cLbl.A = uint8(225 * alphaMul)
	prefixes := [4]string{
		"ГЛОБАЛЬНЫЙ СИД (OSM-ALL-...):",
		"СИД ТЕМЫ (OSM-THM-...):",
		"СИД АВАТАРА (OSM-AVA-...):",
		"СИД ХОТКЕЕВ (OSM-KEY-...):",
	}
	rl.DrawTextEx(s.Font, prefixes[s.seedScope], rl.NewVector2(cx-114, cy-60), 8.6, 0.35, cLbl)

	inRect := rl.NewRectangle(cx-114, cy-44, 228, 24)
	inBG := colInputBG
	inBG.A = uint8(240 * alphaMul)
	inBrd := ColBorder
	if s.seedFocused {
		inBrd = colBrightCyan
	}
	inBrd.A = uint8(230 * alphaMul)
	rl.DrawRectangleRounded(inRect, 0.25, 6, inBG)
	rl.DrawRectangleRoundedLinesEx(inRect, 0.25, 6, 1, inBrd)
	s.seedInput.Draw(
		rl.NewRectangle(inRect.X+5, inRect.Y+3, inRect.Width-10, inRect.Height-6),
		s.Font,
		9.2,
		"Вставьте сид OSM-...",
		s.seedFocused,
		alphaMul,
	)

	copyBtn := rl.NewRectangle(cx-114, cy-12, 72, 22)
	pasteBtn := rl.NewRectangle(cx-36, cy-12, 72, 22)
	applyBtn := rl.NewRectangle(cx+42, cy-12, 72, 22)
	drawHubBtn(s.Font, copyBtn, "КОПИР.", 8.5, true, false, mouse, alphaMul)
	drawHubBtn(s.Font, pasteBtn, "ВСТАВ.", 8.5, false, false, mouse, alphaMul)
	drawHubBtn(s.Font, applyBtn, "ПРИМЕН.", 8.5, false, false, mouse, alphaMul)

	infoBox := rl.NewRectangle(cx-114, cy+18, 228, 48)
	iBG := colInputBG
	iBG.A = uint8(210 * alphaMul)
	iBrd := ColLine
	iBrd.A = uint8(180 * alphaMul)
	rl.DrawRectangleRounded(infoBox, 0.2, 6, iBG)
	rl.DrawRectangleRoundedLinesEx(infoBox, 0.2, 6, 1, iBrd)

	cInf := ColText
	cInf.A = uint8(215 * alphaMul)
	rl.DrawTextEx(s.Font, "При вставке тип сида определяется сам:", rl.NewVector2(infoBox.X+8, infoBox.Y+6), 8.2, 0.3, cInf)
	rl.DrawTextEx(s.Font, "ALL — всё • THM / AVA / KEY — разделы", rl.NewVector2(infoBox.X+8, infoBox.Y+19), 8.2, 0.3, colBrightCyan)
	rl.DrawTextEx(s.Font, "API-ключ и пути папок не копируются", rl.NewVector2(infoBox.X+8, infoBox.Y+32), 8.2, 0.3, cLbl)

	resetBtn := rl.NewRectangle(cx-76, cy+76, 152, 21)
	resetLabels := [4]string{"СБРОСИТЬ ВСЁ", "СБРОСИТЬ ТЕМУ", "СБРОСИТЬ АВАТАР", "СБРОСИТЬ ХОТКЕИ"}
	drawHubBtn(s.Font, resetBtn, resetLabels[s.seedScope], 8.4, false, rl.CheckCollisionPointRec(mouse, resetBtn), mouse, alphaMul)

	switch {
	case rl.CheckCollisionPointRec(mouse, inRect):
		s.hoveredHint = "Поле сида: вставьте код и нажмите Enter"
	case rl.CheckCollisionPointRec(mouse, copyBtn):
		s.hoveredHint = "Скопировать выбранный сид в буфер обмена"
	case rl.CheckCollisionPointRec(mouse, pasteBtn):
		s.hoveredHint = "Вставить сид из буфера и сразу применить"
	case rl.CheckCollisionPointRec(mouse, applyBtn):
		s.hoveredHint = "Применить сид из поля ввода"
	case rl.CheckCollisionPointRec(mouse, resetBtn):
		s.hoveredHint = "Сбросить выбранный раздел на значения по умолчанию"
	}

	s.drawTabStatus("Поделитесь сидом для переноса настроек", alphaMul)
}

// --- Общая отрисовка шестигранника настроек ---

func (s *SettingsHub) drawTabTitle(title string, alphaMul float32) {
	const (
		fs   = float32(11.4)
		sp   = float32(0.45)
		maxW = float32(146.0)
	)
	fit := truncateToWidth(s.Font, title, fs, sp, maxW)
	tw := rl.MeasureTextEx(s.Font, fit, fs, sp).X
	cTitle := ColBorder
	cTitle.A = uint8(255 * alphaMul)
	rl.DrawTextEx(s.Font, fit, rl.NewVector2(s.CenterX-tw*0.5, s.CenterY-134), fs, sp, cTitle)
}

func (s *SettingsHub) drawTabStatus(defaultMsg string, alphaMul float32) {
	msg := defaultMsg
	col := ColMuted
	switch {
	case rl.GetTime() < s.statusUntil && s.statusText != "":
		msg = s.statusText
		if s.statusErr {
			col = colCloseRed
		} else {
			col = colBrightCyan
		}
	case s.hoveredHint != "":
		msg = s.hoveredHint
		col = ColText
	}
	drawHubStatus(s.Font, s.CenterX, s.CenterY+115, msg, col, alphaMul)
}

func (s *SettingsHub) DrawBeam(eyeX, eyeY float32) {
	if s.State != 1 && s.State != 2 && s.State != 4 && s.State != 5 {
		return
	}
	if s.BeamAlpha <= 1 || s.Progress <= 0.01 {
		return
	}
	scale := easeOutCubic(s.Progress)
	dx := s.CenterX - eyeX
	dy := s.CenterY - eyeY
	dist := float32(math.Hypot(float64(dx), float64(dy)))
	if dist < 10 {
		return
	}
	px, py := -dy/dist, dx/dist
	maxHalfW := (s.MainR * 0.78) * scale
	edgeA := rl.NewVector2(s.CenterX-px*maxHalfW, s.CenterY-py*maxHalfW)
	edgeB := rl.NewVector2(s.CenterX+px*maxHalfW, s.CenterY+py*maxHalfW)
	s.beam.Draw(rl.NewVector2(eyeX, eyeY), edgeA, edgeB, activeBeamColor(), clamp01f(s.BeamAlpha/210.0), true)
}

func (s *SettingsHub) DrawBody() {
	if s.State == 0 || s.Progress <= 0.01 {
		return
	}

	z := s.uiScale()
	scale := easeOutCubic(s.Progress)
	curR := s.MainR * scale
	curCorner := float32(HexCornerR) * z * scale

	bg := ColBG
	bg.A = uint8(float32(ColBG.A) * scale)
	border := ColBorder
	border.A = uint8(255 * scale)
	inner := colInnerContour
	inner.A = uint8(float32(colInnerContour.A) * scale)

	mousePos := uiMousePos()
	edgeD := s.hexEdgeSignedDist(mousePos.X, mousePos.Y)
	borderThick := 1.8 * z
	onBorder := s.State == 3 && (s.resizingHex || (edgeD >= -9*z && edgeD <= 9*z))
	if onBorder {
		border = colBrightCyan
		borderThick = 2.6 * z
	}

	s.hoveredHint = ""
	if onBorder {
		s.hoveredHint = "Потяните грань или Ctrl+Колесо для размера"
	}

	DrawRoundedHexagon(s.CenterX, s.CenterY, curR, curCorner, bg, border, borderThick)
	if curR > 24 {
		DrawRoundedHexagonOutline(s.CenterX, s.CenterY, curR-8*z, curCorner*0.85, inner, 1.0*z)
	}

	satT := (s.Progress - 0.35) / 0.65
	if satT > 0 {
		if satT > 1 {
			satT = 1
		}
		satEase := easeOutCubic(satT)
		satHitR := float64(float32(SatHexR) * z * 0.92)

		for _, mod := range s.Modules {
			sx, sy := s.satPosition(mod.Angle, satEase)
			r := float32(SatHexR) * z * satEase
			cr := float32(SatCornerR) * z * satEase

			hovered := s.State == 3 && math.Hypot(float64(mousePos.X-sx), float64(mousePos.Y-sy)) <= satHitR
			active := s.ActiveMod == mod.ID
			if hovered {
				s.hoveredHint = mod.Label + ": " + mod.Title
			}

			fill := ColBG
			stroke := ColBorder
			txtCol := ColText
			if active {
				fill = colSatActive
				stroke = colBrightCyan
				txtCol = rl.White
			} else if hovered {
				fill = colSatHover
				stroke = colBrightCyan
				txtCol = rl.White
			}
			fill.A = uint8(float32(fill.A) * satEase)
			stroke.A = uint8(255 * satEase)
			txtCol.A = uint8(255 * satEase)

			DrawRoundedHexagon(sx, sy, r, cr, fill, stroke, 1.4*z)

			if satEase > 0.7 {
				fs := 10.0 * z
				sp := 0.45 * z
				tw := rl.MeasureTextEx(s.Font, mod.Label, fs, sp).X
				rl.DrawTextEx(s.Font, mod.Label, rl.NewVector2(sx-tw*0.5, sy-fs*0.5), fs, sp, txtCol)
			}
		}
	}

	if s.State == 3 || s.Progress > 0.75 {
		alpha := clamp01f((s.Progress - 0.72) / 0.28)
		closeR := s.closeBtnRect()
		hotClose := s.State == 3 && rl.CheckCollisionPointRec(mousePos, closeR)
		if hotClose {
			s.hoveredHint = "Закрыть настройки (Esc или СКМ)"
		}

		cam := rl.Camera2D{
			Offset: rl.NewVector2(s.CenterX, s.CenterY),
			Target: rl.NewVector2(s.CenterX, s.CenterY),
			Zoom:   z,
		}
		s.withScale(func() {
			rl.BeginMode2D(cam)
			scaledMouse := uiMousePos()
			switch s.ActiveMod {
			case "theme":
				s.drawThemeTab(scaledMouse, alpha)
			case "avatar":
				s.drawAvatarTab(scaledMouse, alpha)
			case "keys":
				s.drawHotkeysTab(scaledMouse, alpha)
			case "core":
				s.drawCoreTab(scaledMouse, alpha)
			case "data":
				s.drawDataTab(scaledMouse, alpha)
			case "seed":
				s.drawSeedTab(scaledMouse, alpha)
			}
			rl.EndMode2D()
		})

		// Кнопка закрытия X внизу
		col := ColBorder
		if hotClose {
			col = colCloseRed
			rl.DrawRectangleRounded(closeR, 0.35, 6, color.RGBA{244, 63, 94, 45})
		}
		col.A = uint8(255 * alpha)
		rl.DrawRectangleRoundedLinesEx(closeR, 0.35, 6, 1*z, col)
		cx, cy := closeR.X+closeR.Width*0.5, closeR.Y+closeR.Height*0.5
		rl.DrawLineEx(rl.NewVector2(cx-4.5*z, cy-4.5*z), rl.NewVector2(cx+4.5*z, cy+4.5*z), 1.6*z, col)
		rl.DrawLineEx(rl.NewVector2(cx+4.5*z, cy-4.5*z), rl.NewVector2(cx-4.5*z, cy+4.5*z), 1.6*z, col)
	}
}
