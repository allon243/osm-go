package storage

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

const (
	SeedPrefixTheme  = "OSM-THM-"
	SeedPrefixAvatar = "OSM-AVA-"
	SeedPrefixKeys   = "OSM-KEY-"
	SeedPrefixGlobal = "OSM-ALL-"

	HotkeyDisabled = "NONE"
)

var HotkeyActionOrder = []string{
	"quick_chat",
	"toggle_hub",
	"screenshot_area",
	"screenshot_full",
	"toggle_record",
	"push_to_talk",
	"toggle_board",
	"open_settings",
	"toggle_sleep",
}

type RGB struct {
	R uint8 `json:"r"`
	G uint8 `json:"g"`
	B uint8 `json:"b"`
}

func (c RGB) RGBA(a uint8) color.RGBA {
	return color.RGBA{R: c.R, G: c.G, B: c.B, A: a}
}

func ParseHexRGB(raw string) (RGB, bool) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "#")
	if len(s) == 3 {
		s = string([]byte{s[0], s[0], s[1], s[1], s[2], s[2]})
	}
	if len(s) != 6 {
		return RGB{}, false
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return RGB{}, false
	}
	return RGB{
		R: uint8((v >> 16) & 0xFF),
		G: uint8((v >> 8) & 0xFF),
		B: uint8(v & 0xFF),
	}, true
}

type ThemeSettings struct {
	Preset  string  `json:"p"` // cyan | amber | emerald | crimson | violet | mono | custom
	Accent  RGB     `json:"a"` // Яркий акцент (кнопки, выделение)
	Border  RGB     `json:"b"` // Основные обводки и заголовки
	PanelBG RGB     `json:"g"` // Фон окон и полей
	Text    RGB     `json:"t"` // Основной цвет текста
	Opacity float32 `json:"o"` // Прозрачность окон 0.60 .. 1.00
}

type ThemePreset struct {
	ID    string
	Name  string
	Theme ThemeSettings
}

func ThemePresets() []ThemePreset {
	return []ThemePreset{
		{
			ID:   "cyan",
			Name: "ЦИАН",
			Theme: ThemeSettings{
				Preset:  "cyan",
				Accent:  RGB{56, 189, 248},
				Border:  RGB{14, 165, 233},
				PanelBG: RGB{8, 16, 34},
				Text:    RGB{226, 232, 240},
				Opacity: 0.96,
			},
		},
		{
			ID:   "amber",
			Name: "ЯНТАРЬ",
			Theme: ThemeSettings{
				Preset:  "amber",
				Accent:  RGB{251, 191, 36},
				Border:  RGB{245, 158, 11},
				PanelBG: RGB{24, 16, 8},
				Text:    RGB{254, 243, 199},
				Opacity: 0.96,
			},
		},
		{
			ID:   "emerald",
			Name: "ИЗУМРУД",
			Theme: ThemeSettings{
				Preset:  "emerald",
				Accent:  RGB{52, 211, 153},
				Border:  RGB{16, 185, 129},
				PanelBG: RGB{7, 24, 20},
				Text:    RGB{209, 250, 229},
				Opacity: 0.96,
			},
		},
		{
			ID:   "crimson",
			Name: "АЛЫЙ",
			Theme: ThemeSettings{
				Preset:  "crimson",
				Accent:  RGB{251, 113, 133},
				Border:  RGB{244, 63, 94},
				PanelBG: RGB{26, 10, 18},
				Text:    RGB{255, 228, 230},
				Opacity: 0.96,
			},
		},
		{
			ID:   "violet",
			Name: "НЕОН",
			Theme: ThemeSettings{
				Preset:  "violet",
				Accent:  RGB{192, 132, 252},
				Border:  RGB{168, 85, 247},
				PanelBG: RGB{18, 11, 32},
				Text:    RGB{243, 232, 255},
				Opacity: 0.96,
			},
		},
		{
			ID:   "mono",
			Name: "МОНО",
			Theme: ThemeSettings{
				Preset:  "mono",
				Accent:  RGB{226, 232, 240},
				Border:  RGB{148, 163, 184},
				PanelBG: RGB{14, 17, 22},
				Text:    RGB{241, 245, 249},
				Opacity: 0.96,
			},
		},
	}
}

func ThemeByPreset(id string) (ThemeSettings, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, p := range ThemePresets() {
		if p.ID == id {
			return p.Theme, true
		}
	}
	return ThemeSettings{}, false
}

type AvatarSettings struct {
	OverlayMode     string  `json:"om"` // hide_fullscreen | smart | always_top | normal
	StartSleeping   bool    `json:"ss"`
	AutoSleepSec    float32 `json:"as"` // 0 = выкл
	TooltipDelaySec float32 `json:"td"` // 0.1 .. 5.0
	SyncWithTheme   bool    `json:"st"` // Красить глаз и луч в цвет активной темы
	EyeInner        RGB     `json:"ei"` // Центр зрачка
	EyeOuter        RGB     `json:"eo"` // Край радужки
	EyeRing         RGB     `json:"er"` // Кольцо глаза
	WingTint        RGB     `json:"wt"` // Оттенок крыла (255,255,255 = оригинал)
	BeamColor       RGB     `json:"bc"` // Цвет голографического луча
}

type CustomStyle struct {
	ID            string        `json:"id"`
	Name          string        `json:"name"`
	Theme         ThemeSettings `json:"theme"`
	SyncWithTheme bool          `json:"st"`
	EyeInner      RGB           `json:"ei"`
	EyeOuter      RGB           `json:"eo"`
	EyeRing       RGB           `json:"er"`
	WingTint      RGB           `json:"wt"`
	BeamColor     RGB           `json:"bc"`
}

type HotkeyPresets struct {
	Initialized     bool `json:"init,omitempty"`
	RecFPS          int  `json:"rf"`           // 30, 60 или свой FPS (1..240)
	RecOutW         int  `json:"rw,omitempty"` // 0 = пропорционально по RecOutH или оригинал
	RecOutH         int  `json:"rh"`           // 0 = оригинал, 1440, 1080, 720, 480, 360
	RecAudioMode    int  `json:"ra"`           // 0=ПК, 1=ОБА, 2=МИК, 3=ВЫКЛ
	RecDelayEnabled bool `json:"rd"`           // false = старт сразу, true = отсчёт
	RecDelaySec     int  `json:"rs"`           // 0..30
	RecUseLastArea  bool `json:"ru"`           // false = весь экран, true = как выбрано в Сенсоре
	ShotAreaAction  int  `json:"saa"`          // 0=Сенсор, 1=Сенсор+Буфер, 2=В чат, 3=На Доску
	ShotAreaInstant bool `json:"sai"`          // true = снимать сразу при отпускании ЛКМ
	ShotFullAction  int  `json:"sfa"`          // 0=Сенсор, 1=Сенсор+Буфер, 2=В чат, 3=На Доску
	VoiceHoldMode   bool `json:"vh"`           // true = удержание (PTT), false = нажал/нажал
	VoiceOpenChat   bool `json:"vc"`           // открывать чат при отправке голоса
	QuickChatExpand bool `json:"qe"`           // сразу раскрывать историю быстрого чата
}

func DefaultHotkeyPresets() HotkeyPresets {
	return HotkeyPresets{
		Initialized:     true,
		RecFPS:          60,
		RecOutH:         0,
		RecAudioMode:    1, // ОБА (ПК + микрофон)
		RecDelayEnabled: false,
		RecDelaySec:     3,
		RecUseLastArea:  false,
		ShotAreaAction:  1, // Сенсор + Буфер (Ctrl+V)
		ShotAreaInstant: true,
		ShotFullAction:  1, // Сенсор + Буфер (Ctrl+V)
		VoiceHoldMode:   true,
		VoiceOpenChat:   false,
		QuickChatExpand: false,
	}
}

type ActionStep struct {
	ID    string `json:"id"`
	Param string `json:"p,omitempty"`
	Label string `json:"l,omitempty"`
}

type CustomHotkey struct {
	ID    string       `json:"id"`
	Name  string       `json:"n"`
	Combo string       `json:"c"`
	Steps []ActionStep `json:"s"`
}

type HotkeySettings struct {
	Enabled        bool              `json:"en"`
	QuickChat      string            `json:"qc"`
	ToggleHub      string            `json:"th"`
	ScreenshotArea string            `json:"sa"`
	ScreenshotFull string            `json:"sf"`
	ToggleRecord   string            `json:"tr"`
	PushToTalk     string            `json:"pt"`
	ToggleBoard    string            `json:"tb"`
	OpenSettings   string            `json:"os"`
	ToggleSleep    string            `json:"ts"`
	Labels         map[string]string `json:"lb,omitempty"`
	Presets        HotkeyPresets     `json:"pr"`
	Custom         []CustomHotkey    `json:"cu,omitempty"`
}

type ShredderSettings struct {
	RecycleAllFiles bool `json:"ra"` // false = только файлы ОСМ, true = любые файлы из списка
}

type CalendarSettings struct {
	Initialized bool    `json:"init,omitempty"`
	DiskInertia float32 `json:"in"`           // 0.0 (резкая остановка) .. 1.0 (долгий накат)
	WeatherCity string  `json:"wc,omitempty"` // Пусто = автоопределение по IP
}

func DefaultCalendarSettings() CalendarSettings {
	return CalendarSettings{
		Initialized: true,
		DiskInertia: 0.65,
		WeatherCity: "",
	}
}

func (c *CalendarSettings) Normalize() {
	if !c.Initialized {
		*c = DefaultCalendarSettings()
		return
	}
	if c.DiskInertia < 0 {
		c.DiskInertia = 0
	} else if c.DiskInertia > 1 {
		c.DiskInertia = 1
	}
	c.WeatherCity = strings.TrimSpace(c.WeatherCity)
}

// AppSettings — единый файл настроек ОСМ (config/settings.json).
// API-ключ и локальные пути намеренно НЕ входят в сид, чтобы сидом можно было безопасно делиться.
type AppSettings struct {
	Version      int              `json:"v"`
	SettingsHexR float32          `json:"settings_r,omitempty"`
	Theme        ThemeSettings    `json:"theme"`
	Avatar       AvatarSettings   `json:"avatar"`
	Hotkeys      HotkeySettings   `json:"hotkeys"`
	Shredder     ShredderSettings `json:"shredder"`
	Calendar     CalendarSettings `json:"calendar"`
	CustomStyles []CustomStyle    `json:"custom_styles,omitempty"`
}

func (s *AppSettings) ApplyCustomStyle(st CustomStyle) {
	s.Theme = st.Theme
	s.Theme.Preset = "custom:" + st.ID
	s.Theme.Normalize()
	s.Avatar.SyncWithTheme = st.SyncWithTheme
	s.Avatar.EyeInner = st.EyeInner
	s.Avatar.EyeOuter = st.EyeOuter
	s.Avatar.EyeRing = st.EyeRing
	s.Avatar.WingTint = st.WingTint
	s.Avatar.BeamColor = st.BeamColor
	s.Avatar.Normalize()
}

func (s AppSettings) CaptureCustomStyle(id, name string) CustomStyle {
	t := s.Theme
	t.Preset = "custom:" + id
	t.Normalize()
	return CustomStyle{
		ID:            id,
		Name:          strings.TrimSpace(name),
		Theme:         t,
		SyncWithTheme: s.Avatar.SyncWithTheme,
		EyeInner:      s.Avatar.EyeInner,
		EyeOuter:      s.Avatar.EyeOuter,
		EyeRing:       s.Avatar.EyeRing,
		WingTint:      s.Avatar.WingTint,
		BeamColor:     s.Avatar.BeamColor,
	}
}

func DefaultThemeSettings() ThemeSettings {
	return ThemePresets()[0].Theme
}

func DefaultAvatarSettings() AvatarSettings {
	return AvatarSettings{
		OverlayMode:     "hide_fullscreen",
		StartSleeping:   true,
		AutoSleepSec:    300.0,
		TooltipDelaySec: 1.15,
		SyncWithTheme:   true,
		EyeInner:        RGB{56, 189, 248},
		EyeOuter:        RGB{2, 132, 199},
		EyeRing:         RGB{14, 165, 233},
		WingTint:        RGB{255, 255, 255},
		BeamColor:       RGB{14, 165, 233},
	}
}

func DefaultHotkeySettings() HotkeySettings {
	return HotkeySettings{
		Enabled:        true,
		QuickChat:      "Ctrl+Alt+Space",
		ToggleHub:      "Ctrl+Alt+H",
		ScreenshotArea: "Ctrl+Alt+S",
		ScreenshotFull: "Ctrl+Alt+P",
		ToggleRecord:   "Ctrl+Alt+F9",
		PushToTalk:     "Ctrl+Alt+V",
		ToggleBoard:    "Ctrl+Alt+B",
		OpenSettings:   "Ctrl+Alt+O",
		ToggleSleep:    "Ctrl+Alt+Z",
		Presets:        DefaultHotkeyPresets(),
	}
}

func DefaultHotkeyLabel(actionID string) string {
	switch actionID {
	case "quick_chat":
		return "Быстрый чат"
	case "toggle_hub":
		return "Шестигранный хаб"
	case "screenshot_area":
		return "Скрин области"
	case "screenshot_full":
		return "Скрин экрана"
	case "toggle_record":
		return "Старт / Стоп REC"
	case "push_to_talk":
		return "Голос (удержание)"
	case "toggle_board":
		return "Доска"
	case "open_settings":
		return "Настройки ОСМ"
	case "toggle_sleep":
		return "Сон / Пробуждение"
	default:
		return actionID
	}
}

func (h HotkeySettings) DefaultBindFor(actionID string) string {
	def := DefaultHotkeySettings()
	return def.BindFor(actionID)
}

func (h HotkeySettings) LabelFor(actionID string) string {
	if h.Labels != nil {
		if custom := strings.TrimSpace(h.Labels[actionID]); custom != "" {
			return custom
		}
	}
	return DefaultHotkeyLabel(actionID)
}

func (h *HotkeySettings) SetLabel(actionID, name string) {
	clean := strings.TrimSpace(name)
	if clean == "" || clean == DefaultHotkeyLabel(actionID) {
		if h.Labels != nil {
			delete(h.Labels, actionID)
			if len(h.Labels) == 0 {
				h.Labels = nil
			}
		}
		return
	}
	if h.Labels == nil {
		h.Labels = make(map[string]string)
	}
	h.Labels[actionID] = clean
}

func (h HotkeySettings) BindFor(actionID string) string {
	switch actionID {
	case "quick_chat":
		return h.QuickChat
	case "toggle_hub":
		return h.ToggleHub
	case "screenshot_area":
		return h.ScreenshotArea
	case "screenshot_full":
		return h.ScreenshotFull
	case "toggle_record":
		return h.ToggleRecord
	case "push_to_talk":
		return h.PushToTalk
	case "toggle_board":
		return h.ToggleBoard
	case "open_settings":
		return h.OpenSettings
	case "toggle_sleep":
		return h.ToggleSleep
	default:
		return HotkeyDisabled
	}
}

func (h *HotkeySettings) SetBind(actionID, combo string) {
	clean := strings.TrimSpace(combo)
	if clean == "" {
		clean = HotkeyDisabled
	}
	switch actionID {
	case "quick_chat":
		h.QuickChat = clean
	case "toggle_hub":
		h.ToggleHub = clean
	case "screenshot_area":
		h.ScreenshotArea = clean
	case "screenshot_full":
		h.ScreenshotFull = clean
	case "toggle_record":
		h.ToggleRecord = clean
	case "push_to_talk":
		h.PushToTalk = clean
	case "toggle_board":
		h.ToggleBoard = clean
	case "open_settings":
		h.OpenSettings = clean
	case "toggle_sleep":
		h.ToggleSleep = clean
	}
}

func DefaultAppSettings() AppSettings {
	return AppSettings{
		Version: 1,
		Theme:   DefaultThemeSettings(),
		Avatar:  DefaultAvatarSettings(),
		Hotkeys: DefaultHotkeySettings(),
		Shredder: ShredderSettings{
			RecycleAllFiles: false,
		},
		Calendar: DefaultCalendarSettings(),
	}
}

func (t *ThemeSettings) Normalize() {
	if t.Preset == "" {
		t.Preset = "cyan"
	}
	if t.Opacity < 0.60 || t.Opacity > 1.00 {
		t.Opacity = 0.96
	}
	if t.Accent == (RGB{}) && t.Border == (RGB{}) {
		*t = DefaultThemeSettings()
	}
	if t.Text == (RGB{}) {
		t.Text = RGB{226, 232, 240}
	}
}

func (a *AvatarSettings) Normalize() {
	switch strings.ToLower(strings.TrimSpace(a.OverlayMode)) {
	case "hide_fullscreen", "smart", "always_top", "normal":
		a.OverlayMode = strings.ToLower(strings.TrimSpace(a.OverlayMode))
	default:
		a.OverlayMode = "hide_fullscreen"
	}
	if a.AutoSleepSec < 0 {
		a.AutoSleepSec = 0
	}
	if a.AutoSleepSec > 3600 {
		a.AutoSleepSec = 3600
	}
	if a.TooltipDelaySec < 0.1 || a.TooltipDelaySec > 5.0 {
		a.TooltipDelaySec = 1.15
	}
	if a.EyeInner == (RGB{}) && a.EyeOuter == (RGB{}) {
		def := DefaultAvatarSettings()
		a.EyeInner = def.EyeInner
		a.EyeOuter = def.EyeOuter
		a.EyeRing = def.EyeRing
		a.BeamColor = def.BeamColor
	}
	if a.WingTint == (RGB{}) {
		a.WingTint = RGB{255, 255, 255}
	}
}

func (h *HotkeySettings) Normalize() {
	def := DefaultHotkeySettings()
	for _, id := range HotkeyActionOrder {
		if strings.TrimSpace(h.BindFor(id)) == "" {
			h.SetBind(id, def.BindFor(id))
		}
	}
	if !h.Presets.Initialized {
		h.Presets = DefaultHotkeyPresets()
		return
	}
	if h.Presets.RecFPS < 1 || h.Presets.RecFPS > 240 {
		h.Presets.RecFPS = 60
	}
	if h.Presets.RecOutW < 0 {
		h.Presets.RecOutW = 0
	}
	if h.Presets.RecOutH < 0 {
		h.Presets.RecOutH = 0
	}
	if h.Presets.RecAudioMode < 0 || h.Presets.RecAudioMode > 3 {
		h.Presets.RecAudioMode = 1
	}
	if h.Presets.RecDelaySec < 0 || h.Presets.RecDelaySec > 30 {
		h.Presets.RecDelaySec = 3
	}
	if h.Presets.ShotAreaAction < 0 || h.Presets.ShotAreaAction > 3 {
		h.Presets.ShotAreaAction = 1
	}
	if h.Presets.ShotFullAction < 0 || h.Presets.ShotFullAction > 3 {
		h.Presets.ShotFullAction = 1
	}

	if len(h.Custom) > 0 {
		clean := h.Custom[:0]
		for i, c := range h.Custom {
			if len(c.Steps) == 0 {
				continue
			}
			c.ID = strings.TrimSpace(c.ID)
			if c.ID == "" {
				c.ID = fmt.Sprintf("hk%d", i+1)
			}
			c.Name = strings.TrimSpace(c.Name)
			if c.Name == "" {
				c.Name = c.Steps[len(c.Steps)-1].Label
				if c.Name == "" {
					c.Name = "Хоткей " + strconv.Itoa(i+1)
				}
			}
			c.Combo = strings.TrimSpace(c.Combo)
			if c.Combo == "" {
				c.Combo = HotkeyDisabled
			}
			clean = append(clean, c)
		}
		h.Custom = clean
	}
}

func (h *HotkeySettings) FindCustomIndex(id string) int {
	for i, c := range h.Custom {
		if c.ID == id {
			return i
		}
	}
	return -1
}

func (h *HotkeySettings) RemoveCustom(id string) bool {
	idx := h.FindCustomIndex(id)
	if idx < 0 {
		return false
	}
	h.Custom = append(h.Custom[:idx], h.Custom[idx+1:]...)
	return true
}

func (s *AppSettings) Normalize() {
	if s.Version <= 0 {
		s.Version = 1
	}
	s.Theme.Normalize()
	s.Avatar.Normalize()
	s.Hotkeys.Normalize()
	s.Calendar.Normalize()
}

// --- Загрузка / сохранение единого settings.json с мягким подхватом старого avatar_config.json ---

var (
	appSettingsMu     sync.RWMutex
	appSettingsLoaded bool
	appSettingsCache  AppSettings
)

type legacyAvatarJSON struct {
	OverlayMode     string  `json:"overlay_mode"`
	StartSleeping   bool    `json:"start_sleeping"`
	AutoSleepSec    float32 `json:"auto_sleep_sec"`
	TooltipDelaySec float32 `json:"tooltip_delay_sec"`
}

func SettingsFilePath() string {
	return ResolveOSMDataPath("settings.json")
}

func LoadAppSettings() AppSettings {
	appSettingsMu.RLock()
	if appSettingsLoaded {
		cp := appSettingsCache
		appSettingsMu.RUnlock()
		return cp
	}
	appSettingsMu.RUnlock()

	appSettingsMu.Lock()
	defer appSettingsMu.Unlock()
	if appSettingsLoaded {
		return appSettingsCache
	}

	cfg := DefaultAppSettings()
	raw, err := os.ReadFile(SettingsFilePath())
	if err == nil {
		var loaded AppSettings
		if json.Unmarshal(raw, &loaded) == nil {
			cfg = loaded
		}
	} else {
		// Первый запуск: подхватываем параметры из старого avatar_config.json
		if legRaw, lErr := os.ReadFile(ResolveOSMDataPath("avatar_config.json")); lErr == nil {
			var leg legacyAvatarJSON
			if json.Unmarshal(legRaw, &leg) == nil {
				cfg.Avatar.OverlayMode = leg.OverlayMode
				cfg.Avatar.StartSleeping = leg.StartSleeping
				cfg.Avatar.AutoSleepSec = leg.AutoSleepSec
				cfg.Avatar.TooltipDelaySec = leg.TooltipDelaySec
			}
		}
	}

	cfg.Normalize()
	appSettingsCache = cfg
	appSettingsLoaded = true
	return cfg
}

func SaveAppSettings(cfg AppSettings) error {
	cfg.Normalize()
	path := SettingsFilePath()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, raw, 0644); err != nil {
		return err
	}

	appSettingsMu.Lock()
	appSettingsCache = cfg
	appSettingsLoaded = true
	appSettingsMu.Unlock()
	return nil
}

// ReloadAppSettings сбрасывает кэш (например, после смены корневой папки данных).
func ReloadAppSettings() AppSettings {
	appSettingsMu.Lock()
	appSettingsLoaded = false
	appSettingsMu.Unlock()
	return LoadAppSettings()
}

// --- Модульные сиды и глобальный сид ---

type globalSeedPayload struct {
	V   int              `json:"v"`
	T   ThemeSettings    `json:"t"`
	A   AvatarSettings   `json:"a"`
	K   HotkeySettings   `json:"k"`
	Sh  ShredderSettings `json:"sh"`
	Cal *float32         `json:"cal,omitempty"` // Инерция диска календаря (город остаётся локальным)
	C   string           `json:"c,omitempty"`   // Сид характера Ядра (без API-ключа)
}

func encodeSeedPayload(prefix string, v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return prefix + base64.RawURLEncoding.EncodeToString(raw)
}

func decodeSeedPayload(rawSeed, prefix string, out any) error {
	b64 := strings.TrimPrefix(rawSeed, prefix)
	data, err := base64.RawURLEncoding.DecodeString(b64)
	if err != nil {
		return fmt.Errorf("повреждён формат сида")
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("не удалось прочитать данные сида")
	}
	return nil
}

func (s AppSettings) EncodeThemeSeed() string {
	s.Theme.Normalize()
	return encodeSeedPayload(SeedPrefixTheme, s.Theme)
}

func (s AppSettings) EncodeAvatarSeed() string {
	s.Avatar.Normalize()
	return encodeSeedPayload(SeedPrefixAvatar, s.Avatar)
}

func (s AppSettings) EncodeHotkeysSeed() string {
	s.Hotkeys.Normalize()
	return encodeSeedPayload(SeedPrefixKeys, s.Hotkeys)
}

func (s AppSettings) EncodeGlobalSeed(coreSeed string) string {
	s.Normalize()
	inertia := s.Calendar.DiskInertia
	return encodeSeedPayload(SeedPrefixGlobal, globalSeedPayload{
		V:   s.Version,
		T:   s.Theme,
		A:   s.Avatar,
		K:   s.Hotkeys,
		Sh:  s.Shredder,
		Cal: &inertia,
		C:   strings.TrimSpace(coreSeed),
	})
}

// ApplySeed распознаёт префикс сида и применяет либо конкретный аспект, либо все настройки разом.
// Возвращает kind: "theme", "avatar", "hotkeys", "global", а также coreSeed (если был внутри глобального сида).
func (s *AppSettings) ApplySeed(seed string) (kind string, coreSeed string, err error) {
	clean := strings.TrimSpace(seed)
	if clean == "" {
		return "", "", fmt.Errorf("сид пуст")
	}

	upper := strings.ToUpper(clean)
	switch {
	case strings.HasPrefix(upper, SeedPrefixTheme):
		var t ThemeSettings
		if err := decodeSeedPayload(clean[len(SeedPrefixTheme):], "", &t); err != nil {
			return "", "", err
		}
		t.Normalize()
		s.Theme = t
		return "theme", "", nil

	case strings.HasPrefix(upper, SeedPrefixAvatar):
		var a AvatarSettings
		if err := decodeSeedPayload(clean[len(SeedPrefixAvatar):], "", &a); err != nil {
			return "", "", err
		}
		a.Normalize()
		s.Avatar = a
		return "avatar", "", nil

	case strings.HasPrefix(upper, SeedPrefixKeys):
		var k HotkeySettings
		if err := decodeSeedPayload(clean[len(SeedPrefixKeys):], "", &k); err != nil {
			return "", "", err
		}
		k.Normalize()
		s.Hotkeys = k
		return "hotkeys", "", nil

	case strings.HasPrefix(upper, SeedPrefixGlobal):
		var g globalSeedPayload
		if err := decodeSeedPayload(clean[len(SeedPrefixGlobal):], "", &g); err != nil {
			return "", "", err
		}
		g.T.Normalize()
		g.A.Normalize()
		g.K.Normalize()
		s.Theme = g.T
		s.Avatar = g.A
		s.Hotkeys = g.K
		s.Shredder = g.Sh
		if g.Cal != nil {
			s.Calendar.Initialized = true
			s.Calendar.DiskInertia = *g.Cal
		}
		s.Normalize()
		return "global", strings.TrimSpace(g.C), nil

	default:
		return "", "", fmt.Errorf("неизвестный формат сида (нужен OSM-THM / AVA / KEY / ALL)")
	}
}
