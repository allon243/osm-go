package ui

import (
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"osm/storage"

	rl "github.com/gen2brain/raylib-go/raylib"
)

const (
	sensorMaxClips   = 25
	defaultMaxAttach = 10
)

type ChatAttachment struct {
	Path    string
	Name    string
	Ext     string // Верхний регистр без точки: PNG, PDF, GO, TXT...
	Size    int64
	IsImage bool
	ImgW    int
	ImgH    int
}

type ClipEntry struct {
	Time      string
	Preview   string
	Text      string
	ImagePath string
	ImgW      int
	ImgH      int
	FilePath  string
	FileExt   string
	FileSize  int64
}

const (
	shredGridCols = 14
	shredGridRows = 6
)

var (
	colShredAmber       = color.RGBA{245, 158, 11, 255}
	colShredAmberBright = color.RGBA{252, 211, 77, 255}
)

type shredParticle struct {
	x, y    float32
	vx, vy  float32
	w, h    float32
	life    float32
	maxLife float32
	col     color.RGBA
}

type SensorModule struct {
	Font rl.Font

	// Активный снимок в превью
	ShotPath string
	ShotW    int
	ShotH    int
	ShotTime string
	shotTex  rl.Texture2D

	// Очередь вложений для отправки в чат (скриншоты + любые файлы)
	Attachments    []ChatAttachment
	MaxAttachments int

	// Асинхронный выбор файлов через Windows-диалог
	pickedCh      chan []string
	dialogBusy    int32
	pickedDirCh   chan string
	dirDialogBusy int32

	// Мониторинг буфера обмена и папок скриншотов
	WatchClipboard bool
	Clips          []ClipEntry
	Scroll         ListScrollbar
	rowMenu        RowActionMenu

	lastClipSeq  uint32
	clipInitDone bool
	lastClipText string
	pollAccum    float32
	dirAccum     float32
	seenFiles    map[string]bool
	dirInitDone  bool

	statusText   string
	statusUntil  float64
	statusDanger bool

	OnRequestAreaCapture  func()
	OnRequestFullCapture  func()
	OnSendShotToBoard     func(imgPath string, w, h int)
	OnOpenChatWithShot    func()
	OnInsertClipToChat    func(text string)
	OnSendClipToBoard     func(text string)
	OnActivity            func(intensity float32)
	OnRequestRecordRegion func()
	OnRequestRecordWindow func()
	OnSendFileToBoard     func(path string)
	HasFileOnBoard        func(path string) bool
	HasTextOnBoard        func(text string) bool
	OnPlayAudio           func(path string)
	OnFileDeleted         func(path string)

	ActiveTab        string // "" = СЕНСОР, "record" = ЗАПИСЬ
	Recorder         *ScreenRecorder
	Actions          *ActionBus
	recResEditor     TextInput
	recResFocused    bool
	recFPSEditor     TextInput
	recFPSFocused    bool
	recDelayEditor   TextInput
	recDelayFocused  bool
	recCountdownEnd  float64
	recWinPickerOpen bool
	recWinWarnOpen   bool
	recWinWarnShown  bool

	recWinList         []WindowInfo
	recWinScroll       ListScrollbar
	recWinRefreshAccum float32

	recAudioDragging bool
	recAudioThumbY   float32
	recAudioThumbH   float32
	recAudioInit     bool

	clipsSavePath   string
	selectedClipIdx int
	lastClickIdx    int
	lastClickAt     float64

	shredDragging        bool
	shredProgress        float32 // 0.0 (сверху) .. 1.0 (у щели)
	shredHoverTime       float32 // Задержка перед раскрытием вверх
	shredWantExpand      bool
	shredExpand          float32 // 0.0 (свёрнут) .. 1.0 (раскрыт вверх)
	shredActive          bool    // Идёт резка (можно отменить)
	shredAnim            float32 // 0.0 .. 1.0
	shredStartDocOff     float32 // Смещение листа при отпускании (бесшовный подхват)
	shredCancelAnim      float32 // Отскок листа при отмене
	shredEntry           ClipEntry
	shredParticles       []shredParticle
	shredSpawnAccum      float32
	shredRng             uint32
	shredGridOrder       []int   // Перемешанный порядок красных квадратов на превью
	shredGridProg        float32 // 0..1 заполнение превью и строки буфера
	shredGridReversing   bool    // Обратное схлопывание квадратов при отмене
	shredDeletedScreen   bool    // Экран «ФАЙЛ УДАЛЁН» до выбора другого файла
	shredDeletedFade     float32
	shredDeletedRecycled bool
	shredDeletedPath     string

	previewLines  []string
	previewScroll ListScrollbar
}

func NewSensorModule(font rl.Font) *SensorModule {
	m := &SensorModule{
		Font:            font,
		MaxAttachments:  defaultMaxAttach,
		pickedCh:        make(chan []string, 4),
		pickedDirCh:     make(chan string, 2),
		WatchClipboard:  true,
		seenFiles:       make(map[string]bool),
		Recorder:        NewScreenRecorder(),
		clipsSavePath:   resolveOSMDataPath("sensor_clips.json"),
		selectedClipIdx: -1,
		lastClickIdx:    -1,
	}
	m.recDelayEditor.SetText(fmt.Sprintf("%d", m.Recorder.Config.DelaySec))
	m.Recorder.ProbeEncoderAsync()
	m.loadClips()
	m.scanRecordingsFolder()
	return m
}

func (m *SensorModule) loadClips() {
	raw, err := os.ReadFile(m.clipsSavePath)
	if err != nil {
		return
	}
	var loaded []ClipEntry
	if err := json.Unmarshal(raw, &loaded); err != nil {
		return
	}
	valid := make([]ClipEntry, 0, len(loaded))
	for _, c := range loaded {
		c.ImagePath = resolveMigratedOSMPath(c.ImagePath)
		c.FilePath = resolveMigratedOSMPath(c.FilePath)
		if c.ImagePath != "" {
			if _, err := os.Stat(c.ImagePath); err != nil {
				continue
			}
		}
		if c.FilePath != "" {
			if _, err := os.Stat(c.FilePath); err != nil {
				continue
			}
		}
		c.Preview = truncateRunes(c.Preview, 80)
		valid = append(valid, c)
		if len(valid) >= sensorMaxClips {
			break
		}
	}
	m.Clips = valid
}

func (m *SensorModule) saveClips() {
	if m.clipsSavePath == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(m.clipsSavePath), 0755); err != nil {
		return
	}
	if raw, err := json.MarshalIndent(m.Clips, "", "  "); err == nil {
		_ = os.WriteFile(m.clipsSavePath, raw, 0644)
	}
}

func (m *SensorModule) scanRecordingsFolder() {
	dir := resolveOSMDataPath("recordings")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}

	existing := make(map[string]bool, len(m.Clips))
	for _, c := range m.Clips {
		if c.FilePath != "" {
			existing[strings.ToLower(c.FilePath)] = true
		}
	}

	type recFile struct {
		path    string
		size    int64
		modTime time.Time
	}
	var found []recFile
	for _, e := range entries {
		if e.IsDir() || !IsVideoFile(e.Name()) {
			continue
		}
		full := filepath.Join(dir, e.Name())
		if existing[strings.ToLower(full)] {
			continue
		}
		if info, err := e.Info(); err == nil {
			found = append(found, recFile{path: full, size: info.Size(), modTime: info.ModTime()})
		}
	}
	if len(found) == 0 {
		return
	}

	sort.Slice(found, func(i, j int) bool {
		return found[i].modTime.Before(found[j].modTime)
	})
	if len(found) > 5 {
		found = found[len(found)-5:]
	}
	for _, f := range found {
		m.pushGenericFileClip(f.path, f.size)
	}
}

func (m *SensorModule) CloseResources() {
	m.recCountdownEnd = 0
	if m.shotTex.ID != 0 {
		rl.UnloadTexture(m.shotTex)
		m.shotTex = rl.Texture2D{}
	}
	if m.Recorder != nil && m.Recorder.IsRecording() {
		_, _ = m.Recorder.Stop()
	}
}

func (m *SensorModule) Unfocus() {
	m.rowMenu.Close()
	m.Scroll.Dragging = false
	m.previewScroll.Dragging = false
	m.recWinScroll.Dragging = false
	m.recResFocused = false
	m.recFPSFocused = false
	m.recDelayFocused = false
	m.recAudioDragging = false
	m.shredDragging = false
	m.shredHoverTime = 0
	m.shredWantExpand = false
	m.cancelShred(true)
}

func (m *SensorModule) HandleEscape() bool {
	if m.shredActive {
		m.cancelShred(true)
		return true
	}
	if m.shredDragging {
		m.shredDragging = false
		m.shredProgress = 0
		return true
	}
	return false
}

func (m *SensorModule) IsInteracting() bool {
	return m.Scroll.Dragging ||
		m.previewScroll.Dragging ||
		m.recWinScroll.Dragging ||
		m.recResEditor.IsDragging() ||
		m.recFPSEditor.IsDragging() ||
		m.recDelayEditor.IsDragging() ||
		m.recAudioDragging ||
		m.shredDragging
}

func (m *SensorModule) IsCountingDown() bool {
	return m.recCountdownEnd > 0
}

func (m *SensorModule) CountdownRemaining() float64 {
	if m.recCountdownEnd <= 0 {
		return 0
	}
	rem := m.recCountdownEnd - rl.GetTime()
	if rem < 0 {
		return 0
	}
	return rem
}

func (m *SensorModule) CancelCountdown() {
	if m.recCountdownEnd > 0 {
		m.recCountdownEnd = 0
		m.setStatus("Отсчёт записи отменён", 1.8)
	}
}

func (m *SensorModule) SetRecordRegion(reg RecordRegion) {
	m.Recorder.Config.Region = reg
	m.Recorder.Config.WindowTitle = ""
	m.Recorder.Config.WindowHWND = 0
	m.recWinPickerOpen = false
	m.setStatus(fmt.Sprintf("Область: %dx%d", reg.W, reg.H), 2.2)
}

func (m *SensorModule) SetRecordWindow(win WindowInfo) {
	m.Recorder.Config.Region = RecordRegion{}
	m.Recorder.Config.WindowTitle = win.Title
	m.Recorder.Config.WindowHWND = win.HWND
	m.recWinPickerOpen = false
	m.setStatus("Окно: "+truncateRunes(win.Title, 26), 2.2)
}

// ActiveRecordRect возвращает экранные границы области/окна для визуальной рамки и счётчика.
func (m *SensorModule) ActiveRecordRect(screenW, screenH float32) (rect rl.Rectangle, targeted bool) {
	cfg := m.Recorder.Config
	if cfg.WindowHWND != 0 {
		if x, y, w, h, ok := GetWindowRectByHWND(cfg.WindowHWND); ok {
			return rl.NewRectangle(float32(x), float32(y), float32(w), float32(h)), true
		}
	}
	if cfg.Region.IsArea() {
		return rl.NewRectangle(float32(cfg.Region.X), float32(cfg.Region.Y), float32(cfg.Region.W), float32(cfg.Region.H)), true
	}
	return rl.NewRectangle(0, 0, screenW, screenH), false
}

func (m *SensorModule) startRecordingNow() {
	if err := m.Recorder.Start(); err != nil {
		m.setStatus(err.Error(), 3.0)
		return
	}
	m.setStatus("Запись экрана начата", 2.0)
	if m.OnActivity != nil {
		m.OnActivity(0.95)
	}
}

func (m *SensorModule) beginRecordingOrCountdown() {
	rec := m.Recorder
	if rec.Config.DelayEnabled && rec.Config.DelaySec > 0 {
		m.recCountdownEnd = rl.GetTime() + float64(rec.Config.DelaySec)
		m.setStatus(fmt.Sprintf("Старт через %d сек...", rec.Config.DelaySec), 1.6)
	} else {
		m.startRecordingNow()
	}
}

// ToggleRecordingCurrent запускает или останавливает запись с текущими параметрами Recorder.Config.
func (m *SensorModule) ToggleRecordingCurrent() {
	rec := m.Recorder
	if rec.IsRecording() {
		outPath, err := rec.Stop()
		if err != nil {
			m.setStatus("Ошибка стопа: "+err.Error(), 3.0)
			return
		}
		if outPath != "" {
			if info, err := os.Stat(outPath); err == nil {
				m.pushGenericFileClip(outPath, info.Size())
			}
			m.setStatus("Сохранено: "+filepath.Base(outPath), 3.0)
			if m.OnActivity != nil {
				m.OnActivity(0.9)
			}
		}
		return
	}
	if m.IsCountingDown() {
		m.CancelCountdown()
		return
	}
	m.beginRecordingOrCountdown()
}

// ToggleRecordWithPreset запускает/останавливает запись по хоткею с заранее заданными параметрами.
func (m *SensorModule) ToggleRecordWithPreset(p storage.HotkeyPresets) {
	rec := m.Recorder
	if rec.IsRecording() {
		outPath, err := rec.Stop()
		if err != nil {
			m.setStatus("Ошибка стопа: "+err.Error(), 3.0)
			return
		}
		if outPath != "" {
			if info, err := os.Stat(outPath); err == nil {
				m.pushGenericFileClip(outPath, info.Size())
			}
			m.setStatus("Сохранено: "+filepath.Base(outPath), 3.0)
			if m.OnActivity != nil {
				m.OnActivity(0.9)
			}
		}
		return
	}
	if m.IsCountingDown() {
		m.CancelCountdown()
		return
	}

	if p.RecFPS >= 1 && p.RecFPS <= 240 {
		rec.Config.FPS = p.RecFPS
	}
	rec.Config.OutW = p.RecOutW
	rec.Config.OutH = p.RecOutH
	m.setRecAudioModeIndex(p.RecAudioMode)
	rec.Config.DelayEnabled = p.RecDelayEnabled
	rec.Config.DelaySec = p.RecDelaySec
	if !p.RecUseLastArea {
		rec.Config.Region = RecordRegion{}
		rec.Config.WindowTitle = ""
		rec.Config.WindowHWND = 0
	}
	m.recFPSEditor.SetText("")
	m.recResEditor.SetText("")
	m.recDelayEditor.SetText(fmt.Sprintf("%d", rec.Config.DelaySec))

	m.beginRecordingOrCountdown()
}

// ApplyHotkeyScreenshot применяет выбранное в преднастройке хоткея действие к готовому снимку.
func (m *SensorModule) ApplyHotkeyScreenshot(action int, imgPath string, w, h int) {
	queueToChat := action == 2
	m.loadPreviewFromPath(imgPath, w, h, queueToChat, true, "Хоткей")

	switch action {
	case 1: // Сенсор + Буфер обмена
		if err := CopyFileToClipboard(imgPath); err == nil {
			m.lastClipSeq = GetClipboardSeqWin()
			m.setStatus("Скриншот скопирован (Ctrl+V)", 2.2)
		}
	case 2: // Сразу в чат
		if m.OnOpenChatWithShot != nil {
			m.OnOpenChatWithShot()
		}
	case 3: // На Доску
		if len(m.Clips) > 0 {
			m.sendClipToBoard(m.Clips[0])
		}
	}
}

func (m *SensorModule) HasShot() bool {
	return m.ShotPath != "" && m.shotTex.ID != 0
}

func (m *SensorModule) HasAttachments() bool {
	return len(m.Attachments) > 0
}

func (m *SensorModule) AttachmentCount() int {
	return len(m.Attachments)
}

func (m *SensorModule) PreviewTexture() rl.Texture2D {
	return m.shotTex
}

func (m *SensorModule) setStatus(msg string, sec float64) {
	m.statusText = msg
	m.statusUntil = rl.GetTime() + sec
	m.statusDanger = false
}

func (m *SensorModule) setDangerStatus(msg string, sec float64) {
	m.statusText = msg
	m.statusUntil = rl.GetTime() + sec
	m.statusDanger = true
}

// OpenFilePicker открывает окно выбора файлов Windows в отдельной горутине, не замораживая оверлей
func (m *SensorModule) OpenFilePicker() {
	if !atomic.CompareAndSwapInt32(&m.dialogBusy, 0, 1) {
		return
	}
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer atomic.StoreInt32(&m.dialogBusy, 0)

		paths := OpenFileDialogWin()
		if len(paths) > 0 {
			m.pickedCh <- paths
		}
	}()
}

func (m *SensorModule) OpenSaveDirPicker() {
	if !atomic.CompareAndSwapInt32(&m.dirDialogBusy, 0, 1) {
		return
	}
	m.setStatus("Выберите папку сохранения...", 2.4)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer atomic.StoreInt32(&m.dirDialogBusy, 0)

		if dir := OpenFolderDialogWin("Выберите папку сохранения файлов ОСМ"); dir != "" {
			m.pickedDirCh <- dir
		}
	}()
}

func isSupportedImageExt(ext string) bool {
	switch strings.ToLower(ext) {
	case ".png", ".jpg", ".jpeg", ".gif":
		return true
	}
	return false
}

func formatFileSize(sz int64) string {
	switch {
	case sz < 1024:
		return fmt.Sprintf("%d Б", sz)
	case sz < 1024*1024:
		return fmt.Sprintf("%.1f КБ", float64(sz)/1024.0)
	default:
		return fmt.Sprintf("%.1f МБ", float64(sz)/(1024.0*1024.0))
	}
}

func attachmentExtColor(ext string) color.RGBA {
	switch strings.ToUpper(ext) {
	case "PDF":
		return color.RGBA{244, 63, 94, 255}
	case "GO", "PY", "JS", "TS", "RS", "CPP", "C", "H", "CS", "JAVA":
		return color.RGBA{56, 189, 248, 255}
	case "JSON", "YAML", "YML", "XML", "CSV", "SQL":
		return color.RGBA{234, 179, 8, 255}
	case "ZIP", "RAR", "7Z", "TAR", "GZ":
		return color.RGBA{168, 85, 247, 255}
	case "MP3", "WAV", "OGG", "FLAC", "M4A":
		return color.RGBA{16, 185, 129, 255}
	case "DOC", "DOCX", "XLS", "XLSX":
		return color.RGBA{99, 102, 241, 255}
	default:
		return color.RGBA{203, 213, 225, 255}
	}
}

func (m *SensorModule) AddFileAttachment(path string) (added bool, msg string) {
	if path == "" {
		return false, ""
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false, "Папки и недоступные файлы пропущены"
	}

	for _, existing := range m.Attachments {
		if strings.EqualFold(existing.Path, path) {
			return false, "Уже в очереди вложений"
		}
	}

	limit := m.MaxAttachments
	if limit <= 0 {
		limit = defaultMaxAttach
	}
	if len(m.Attachments) >= limit {
		return false, fmt.Sprintf("Лимит очереди: %d/%d", len(m.Attachments), limit)
	}

	rawExt := filepath.Ext(path)
	extClean := strings.ToUpper(strings.TrimPrefix(rawExt, "."))
	if extClean == "" {
		extClean = "FILE"
	}

	att := ChatAttachment{
		Path: path,
		Name: filepath.Base(path),
		Ext:  extClean,
		Size: info.Size(),
	}

	if isSupportedImageExt(rawExt) {
		w, h := probeImageSize(path)
		if w > 0 && h > 0 {
			att.IsImage = true
			att.ImgW = w
			att.ImgH = h
		}
	}

	m.Attachments = append(m.Attachments, att)
	return true, fmt.Sprintf("Вложено: %d/%d", len(m.Attachments), limit)
}

func (m *SensorModule) AddFilesBatch(paths []string, addToHistory bool) {
	addedCount := 0
	lastMsg := ""
	for _, p := range paths {
		ok, msg := m.AddFileAttachment(p)
		if ok {
			addedCount++
			if addToHistory {
				m.pushPathToClips(p, "Файл")
			}
		}
		if msg != "" {
			lastMsg = msg
		}
	}
	if addedCount > 0 {
		m.setStatus(fmt.Sprintf("Добавлено: +%d (всего %d/%d)", addedCount, len(m.Attachments), m.MaxAttachments), 2.5)
		if m.OnActivity != nil {
			m.OnActivity(0.85)
		}
	} else if lastMsg != "" {
		m.setStatus(lastMsg, 2.2)
	}
}

func (m *SensorModule) RemoveAttachment(idx int) {
	if idx < 0 || idx >= len(m.Attachments) {
		return
	}
	m.Attachments = append(m.Attachments[:idx], m.Attachments[idx+1:]...)
}

func (m *SensorModule) ClearAttachments() {
	m.Attachments = nil
}

func (m *SensorModule) ConsumeAttachments() []ChatAttachment {
	if len(m.Attachments) == 0 {
		return nil
	}
	out := make([]ChatAttachment, len(m.Attachments))
	copy(out, m.Attachments)
	m.Attachments = nil
	return out
}

// SetScreenshot вызывается из рамки захвата ОСМ («ОБЛАСТЬ» / «ЭКРАН»)
func (m *SensorModule) SetScreenshot(imgPath string, w, h int) {
	m.loadPreviewFromPath(imgPath, w, h, true, true, "ОСМ")
}

func (m *SensorModule) loadPreviewFromPath(imgPath string, w, h int, queueAttach, addToList bool, source string) {
	if imgPath == "" {
		return
	}
	tex, ok := loadSensorTexture(imgPath)
	if !ok {
		m.setStatus("Не удалось загрузить снимок", 2.2)
		return
	}
	if w <= 0 {
		w = int(tex.Width)
	}
	if h <= 0 {
		h = int(tex.Height)
	}

	if m.shotTex.ID != 0 {
		rl.UnloadTexture(m.shotTex)
	}
	m.previewLines = nil
	m.previewScroll.Offset = 0
	m.previewScroll.Dragging = false
	m.shredDeletedScreen = false
	m.shredDeletedRecycled = false
	m.shredDeletedPath = ""
	m.shredGridReversing = false
	m.shredGridProg = 0
	m.shotTex = tex
	m.ShotPath = imgPath
	m.ShotW = w
	m.ShotH = h
	m.ShotTime = time.Now().Format("15:04")

	if queueAttach {
		_, msg := m.AddFileAttachment(imgPath)
		if msg != "" {
			m.setStatus(msg, 2.4)
		}
	} else {
		m.setStatus(fmt.Sprintf("Снимок %dx%d (%s)", w, h, source), 2.2)
	}

	if addToList {
		m.pushImageClip(imgPath, w, h, source)
		m.selectedClipIdx = 0
	}
}

func (m *SensorModule) ClearScreenshot() {
	if m.shotTex.ID != 0 {
		rl.UnloadTexture(m.shotTex)
		m.shotTex = rl.Texture2D{}
	}
	m.ShotPath = ""
	m.ShotW = 0
	m.ShotH = 0
	m.ShotTime = ""
	m.previewLines = nil
	m.previewScroll.Offset = 0
	m.previewScroll.Dragging = false
	m.setStatus("Превью очищено", 1.8)
}

const (
	previewFontSize = float32(9.0)
	previewLineH    = float32(11.5)
	previewMaxRunes = 1500
)

func buildPreviewLines(font rl.Font, text string, maxWidth float32) []string {
	var buf strings.Builder
	count := 0
	remRunes := 0
	for _, r := range text {
		if r == '\r' {
			continue
		}
		if count >= previewMaxRunes {
			remRunes++
			continue
		}
		if r == '\t' {
			buf.WriteString("  ")
		} else {
			buf.WriteRune(r)
		}
		count++
	}

	rawLines := strings.Split(buf.String(), "\n")
	var out []string
	for _, line := range rawLines {
		if line == "" {
			out = append(out, "")
			continue
		}
		runes := []rune(line)
		start := 0
		for start < len(runes) {
			end := start + 1
			for end <= len(runes) {
				sub := string(runes[start:end])
				if rl.MeasureTextEx(font, sub, previewFontSize, 0.35).X > maxWidth && end > start+1 {
					end--
					break
				}
				if end == len(runes) {
					break
				}
				end++
			}
			out = append(out, string(runes[start:end]))
			start = end
		}
	}
	if remRunes > 0 {
		out = append(out, fmt.Sprintf("... (+%d симв.)", remRunes))
	}
	return out
}

func (m *SensorModule) selectClip(idx int) {
	if idx < 0 || idx >= len(m.Clips) {
		m.rowMenu.Close()
		m.selectedClipIdx = -1
		return
	}
	m.selectedClipIdx = idx
	m.previewLines = nil
	m.previewScroll.Offset = 0
	m.previewScroll.Dragging = false
	m.shredDeletedScreen = false
	m.shredGridReversing = false
	m.shredGridProg = 0
	entry := m.Clips[idx]

	switch {
	case entry.ImagePath != "":
		m.loadPreviewFromPath(entry.ImagePath, entry.ImgW, entry.ImgH, false, false, "Просмотр")
	case entry.FilePath != "" && IsVideoFile(entry.FilePath):
		if thumb, w, h, err := ExtractVideoThumbnail(entry.FilePath); err == nil {
			m.loadPreviewFromPath(thumb, w, h, false, false, "Видео")
		} else {
			m.ClearScreenshot()
			m.setStatus(filepath.Base(entry.FilePath), 2.0)
		}
	default:
		if m.shotTex.ID != 0 {
			rl.UnloadTexture(m.shotTex)
			m.shotTex = rl.Texture2D{}
		}
		m.ShotPath = ""
		m.ShotW, m.ShotH = 0, 0

		const maxTextW = float32(150) // ширина previewBoxRect (168) минус отступы и скроллбар
		if entry.FilePath != "" {
			info := fmt.Sprintf("[%s] %s\nРазмер: %s\nДвойной клик — открыть",
				entry.FileExt, filepath.Base(entry.FilePath), formatFileSize(entry.FileSize))
			m.previewLines = buildPreviewLines(m.Font, info, maxTextW)
		} else if entry.Text != "" {
			m.previewLines = buildPreviewLines(m.Font, entry.Text, maxTextW)
		}
	}
}

func (m *SensorModule) openClip(idx int) {
	if idx < 0 || idx >= len(m.Clips) {
		return
	}
	entry := m.Clips[idx]
	switch {
	case entry.ImagePath != "":
		_ = OpenFileWithSystem(entry.ImagePath)
		m.setStatus("Открыто в системе", 1.8)
	case entry.FilePath != "":
		if isVoiceAudioFile(ChatAttachment{Path: entry.FilePath, Ext: entry.FileExt}) && m.OnPlayAudio != nil {
			m.OnPlayAudio(entry.FilePath)
			m.setStatus("Аудио: "+filepath.Base(entry.FilePath), 2.0)
		} else if err := OpenFileWithSystem(entry.FilePath); err != nil {
			m.setStatus("Не удалось открыть файл", 2.2)
		} else {
			m.setStatus("Открыто: "+filepath.Base(entry.FilePath), 2.0)
		}
	case entry.Text != "":
		m.lastClipText = entry.Text
		SetClipboardTextWin(entry.Text)
		m.lastClipSeq = GetClipboardSeqWin()
		m.setStatus("Текст скопирован в буфер", 1.8)
	}
}

func (m *SensorModule) shredRand01() float32 {
	if m.shredRng == 0 {
		m.shredRng = uint32(time.Now().UnixNano()) | 1
	}
	m.shredRng = m.shredRng*1664525 + 1013904223
	return float32((m.shredRng>>8)&0xFFFF) / 65535.0
}

func (m *SensorModule) selectedFilePath() string {
	if m.selectedClipIdx >= 0 && m.selectedClipIdx < len(m.Clips) {
		c := m.Clips[m.selectedClipIdx]
		if c.FilePath != "" {
			return c.FilePath
		}
		if c.ImagePath != "" {
			return c.ImagePath
		}
		return ""
	}
	return m.ShotPath
}

func shredEntryInfo(entry ClipEntry) (targetPath string, willRecycle bool, name string) {
	targetPath = entry.FilePath
	if targetPath == "" {
		targetPath = entry.ImagePath
	}
	if targetPath != "" {
		if CurrentAppSettings().Shredder.RecycleAllFiles {
			willRecycle = true
		} else {
			willRecycle = storage.IsManagedOSMFile(targetPath)
		}
	}
	switch {
	case entry.FilePath != "":
		name = filepath.Base(entry.FilePath)
	case entry.ImagePath != "":
		name = filepath.Base(entry.ImagePath)
	default:
		name = "запись буфера"
	}
	return
}

func sameClipEntry(a, b ClipEntry) bool {
	if a.FilePath != "" || b.FilePath != "" {
		return strings.EqualFold(a.FilePath, b.FilePath)
	}
	if a.ImagePath != "" || b.ImagePath != "" {
		return strings.EqualFold(a.ImagePath, b.ImagePath)
	}
	return a.Time == b.Time && a.Text == b.Text
}

func (m *SensorModule) initShredGridOrder() {
	total := shredGridCols * shredGridRows
	if len(m.shredGridOrder) != total {
		m.shredGridOrder = make([]int, total)
	}
	for i := 0; i < total; i++ {
		m.shredGridOrder[i] = i
	}
	for i := total - 1; i > 0; i-- {
		j := int(m.shredRand01() * float32(i+1))
		if j > i {
			j = i
		}
		m.shredGridOrder[i], m.shredGridOrder[j] = m.shredGridOrder[j], m.shredGridOrder[i]
	}
}

func (m *SensorModule) startShredSelected(docOffFromSlot float32) {
	if m.selectedClipIdx < 0 || m.selectedClipIdx >= len(m.Clips) {
		return
	}
	if m.Actions.RecordDryRun("sensor.shred_latest", "", "Шредер: удалить последний") {
		m.shredProgress = 0
		m.setStatus("Записано в хоткей (файл цел)", 2.2)
		return
	}
	m.shredEntry = m.Clips[m.selectedClipIdx]
	m.shredActive = true
	m.shredAnim = 0
	m.shredStartDocOff = docOffFromSlot
	m.shredCancelAnim = 0
	m.shredSpawnAccum = 0
	m.shredGridProg = 0
	m.shredGridReversing = false
	m.shredDeletedScreen = false
	m.initShredGridOrder()

	_, willRecycle, _ := shredEntryInfo(m.shredEntry)
	if willRecycle {
		m.setDangerStatus("УДАЛЕНИЕ В КОРЗИНУ... (клик — отмена)", 2.2)
	} else {
		m.setDangerStatus("УДАЛЕНИЕ ИЗ СПИСКА... (клик — отмена)", 2.2)
	}
}

func (m *SensorModule) cancelShred(notify bool) {
	if !m.shredActive {
		return
	}
	m.shredActive = false
	m.shredAnim = 0
	m.shredProgress = 0
	m.shredCancelAnim = 1.0
	if m.shredGridProg > 0.01 {
		m.shredGridReversing = true
	}
	if notify {
		m.setStatus("Удаление отменено", 2.0)
	}
}

func (m *SensorModule) spawnShredParticles(count int) {
	bluePalette := [3]color.RGBA{
		{125, 211, 252, 255},
		colBrightCyan,
		ColBorder,
	}
	for i := 0; i < count; i++ {
		isSpark := m.shredRand01() < 0.30
		w := 1.4 + m.shredRand01()*1.1
		h := 3.0 + m.shredRand01()*2.5
		if isSpark {
			w = 1.6
			h = 1.6
		}
		maxLife := 0.30 + m.shredRand01()*0.25
		cIdx := int(m.shredRand01() * 3)
		if cIdx > 2 {
			cIdx = 2
		}
		m.shredParticles = append(m.shredParticles, shredParticle{
			x:       37.0 + (m.shredRand01()*2.0-1.0)*13.0,
			y:       -12.5 + m.shredRand01()*1.5, // Смещение относительно низа шредера (r.Y + r.Height)
			vx:      (m.shredRand01()*2.0 - 1.0) * 16.0,
			vy:      16.0 + m.shredRand01()*18.0,
			w:       w,
			h:       h,
			life:    maxLife,
			maxLife: maxLife,
			col:     bluePalette[cIdx],
		})
	}
}

func (m *SensorModule) stepShredder(dt float32) {
	if dt > 0.05 {
		dt = 0.05
	}

	// Плавное раскрытие/сворачивание области шредера вверх
	targetExp := float32(0)
	if m.shredActive || m.shredDragging || m.shredWantExpand {
		targetExp = 1.0
	}
	expK := dt * 11.0
	if expK > 1 {
		expK = 1
	}
	m.shredExpand += (targetExp - m.shredExpand) * expK
	if math.Abs(float64(targetExp-m.shredExpand)) < 0.005 {
		m.shredExpand = targetExp
	}

	if m.shredCancelAnim > 0 {
		m.shredCancelAnim -= dt * 3.8
		if m.shredCancelAnim < 0 {
			m.shredCancelAnim = 0
		}
	}

	if m.shredDeletedScreen && m.shredDeletedFade < 1.0 {
		m.shredDeletedFade += dt * 4.5
		if m.shredDeletedFade > 1.0 {
			m.shredDeletedFade = 1.0
		}
	}

	if m.shredActive {
		const shredDuration = float32(1.70)
		m.shredAnim += dt / shredDuration
		m.shredGridProg = clamp01f(m.shredAnim)

		// В конце резки частиц чуть больше, синхронно с ускорением подачи
		spawnInterval := float32(0.048)
		if m.shredAnim > 0.72 {
			spawnInterval = 0.028
		}
		if m.shredAnim >= 0.06 && m.shredAnim <= 0.97 {
			m.shredSpawnAccum += dt
			for m.shredSpawnAccum >= spawnInterval {
				m.shredSpawnAccum -= spawnInterval
				m.spawnShredParticles(2)
			}
		}

		if m.shredAnim >= 1.0 {
			m.shredActive = false
			m.shredAnim = 0
			m.shredProgress = 0
			m.shredGridProg = 1.0
			m.spawnShredParticles(9)
			m.finishShred(m.shredEntry)
		}
	} else {
		if m.shredGridReversing {
			m.shredGridProg -= dt * 3.8
			if m.shredGridProg <= 0 {
				m.shredGridProg = 0
				m.shredGridReversing = false
			}
		}
		if !m.shredDragging && m.shredProgress > 0 {
			m.shredProgress -= m.shredProgress * dt * 14.0
			if m.shredProgress < 0.01 {
				m.shredProgress = 0
			}
		}
	}

	if len(m.shredParticles) > 0 {
		alive := m.shredParticles[:0]
		for _, p := range m.shredParticles {
			p.life -= dt
			if p.life <= 0 {
				continue
			}
			p.x += p.vx * dt
			p.y += p.vy * dt
			p.vy += 32.0 * dt
			p.vx *= 1.0 - dt*2.5
			alive = append(alive, p)
		}
		m.shredParticles = alive
	}
}

func (m *SensorModule) finishShred(entry ClipEntry) {
	idx := -1
	for i, c := range m.Clips {
		if sameClipEntry(c, entry) {
			idx = i
			break
		}
	}
	if idx >= 0 {
		m.Clips = append(m.Clips[:idx], m.Clips[idx+1:]...)
		m.saveClips()
		if m.selectedClipIdx == idx {
			m.selectedClipIdx = -1
			m.ClearScreenshot()
		} else if m.selectedClipIdx > idx {
			m.selectedClipIdx--
		}
		m.rowMenu.Close()
	}

	targetPath, willRecycle, name := shredEntryInfo(entry)

	if targetPath != "" {
		for i := len(m.Attachments) - 1; i >= 0; i-- {
			if strings.EqualFold(m.Attachments[i].Path, targetPath) {
				m.Attachments = append(m.Attachments[:i], m.Attachments[i+1:]...)
			}
		}
	}

	recycled := false
	removeErr := false
	if willRecycle {
		if _, err := os.Stat(targetPath); err == nil {
			if err := MoveFileToRecycleBinWin(targetPath); err == nil {
				recycled = true
			} else {
				removeErr = true
			}
		}
	}

	if targetPath != "" && m.OnFileDeleted != nil {
		m.OnFileDeleted(targetPath)
	}

	// Показываем финальный экран «ФАЙЛ УДАЛЁН» поверх собранных красных квадратов до выбора другого файла
	m.shredDeletedScreen = true
	m.shredDeletedFade = 0
	m.shredDeletedRecycled = recycled
	if recycled {
		m.shredDeletedPath = targetPath
	} else {
		m.shredDeletedPath = ""
	}
	m.shredGridProg = 1.0
	m.shredGridReversing = false

	switch {
	case removeErr:
		m.setDangerStatus("Убрано из списка (файл занят)", 2.8)
	case recycled:
		m.setDangerStatus("В Корзине: "+truncateRunes(name, 26), 3.2)
	case targetPath != "":
		m.setStatus("Убрано из списка (внешний файл цел)", 2.4)
	default:
		m.setStatus("Удалено из истории буфера", 2.0)
	}
}

func (m *SensorModule) sendPathToBoard(srcPath string, w, h int) {
	if srcPath == "" || m.OnSendShotToBoard == nil {
		return
	}
	shotsDir := resolveOSMDataPath("board_shots")
	if err := os.MkdirAll(shotsDir, 0755); err != nil {
		return
	}
	dst := filepath.Join(shotsDir, fmt.Sprintf("shot_%d.png", time.Now().UnixNano()))
	if err := saveAsPNGCopy(srcPath, dst); err != nil {
		m.setStatus("Ошибка копирования снимка", 2.0)
		return
	}
	m.OnSendShotToBoard(dst, w, h)
	m.setStatus("Снимок отправлен на доску", 2.0)
}

func (m *SensorModule) sendShotToBoard() {
	if !m.HasShot() {
		return
	}
	m.sendPathToBoard(m.ShotPath, m.ShotW, m.ShotH)
}

func (m *SensorModule) sendSelectedToChat() {
	if m.selectedClipIdx >= 0 && m.selectedClipIdx < len(m.Clips) {
		entry := m.Clips[m.selectedClipIdx]
		switch {
		case entry.ImagePath != "":
			_, _ = m.AddFileAttachment(entry.ImagePath)
			if m.OnOpenChatWithShot != nil {
				m.OnOpenChatWithShot()
			}
		case entry.FilePath != "":
			_, _ = m.AddFileAttachment(entry.FilePath)
			if m.OnOpenChatWithShot != nil {
				m.OnOpenChatWithShot()
			}
		case entry.Text != "":
			if m.OnInsertClipToChat != nil {
				m.OnInsertClipToChat(entry.Text)
			}
		}
		return
	}
	if m.HasShot() {
		_, _ = m.AddFileAttachment(m.ShotPath)
	}
	if m.OnOpenChatWithShot != nil {
		m.OnOpenChatWithShot()
	}
}

func (m *SensorModule) isClipOnBoard(entry ClipEntry) bool {
	switch {
	case entry.FilePath != "":
		return m.HasFileOnBoard != nil && m.HasFileOnBoard(entry.FilePath)
	case entry.ImagePath != "":
		return m.HasFileOnBoard != nil && m.HasFileOnBoard(entry.ImagePath)
	case entry.Text != "":
		return m.HasTextOnBoard != nil && m.HasTextOnBoard(entry.Text)
	}
	return false
}

func (m *SensorModule) sendClipToBoard(entry ClipEntry) {
	already := m.isClipOnBoard(entry)
	switch {
	case entry.ImagePath != "":
		if m.OnSendFileToBoard != nil {
			m.OnSendFileToBoard(entry.ImagePath)
			if already {
				m.setStatus("Уже на доске — показано", 2.0)
			} else {
				m.setStatus("Снимок отправлен на доску", 2.0)
			}
		} else {
			m.sendPathToBoard(entry.ImagePath, entry.ImgW, entry.ImgH)
		}
	case entry.FilePath != "":
		if m.OnSendFileToBoard != nil {
			m.OnSendFileToBoard(entry.FilePath)
			if already {
				m.setStatus("Уже на доске — показано", 2.0)
			} else {
				m.setStatus("Отправлено на доску", 2.0)
			}
		} else {
			m.setStatus("Отправка файлов на доску ещё не подключена", 2.2)
		}
	case entry.Text != "":
		if m.OnSendClipToBoard != nil {
			m.OnSendClipToBoard(entry.Text)
			if already {
				m.setStatus("Уже на доске — показано", 2.0)
			} else {
				m.setStatus("Фрагмент на доске", 1.8)
			}
		}
	}
}

func (m *SensorModule) sendSelectedToBoard() {
	if m.selectedClipIdx >= 0 && m.selectedClipIdx < len(m.Clips) {
		m.sendClipToBoard(m.Clips[m.selectedClipIdx])
		return
	}
	if m.HasShot() {
		if m.OnSendFileToBoard != nil {
			already := m.HasFileOnBoard != nil && m.HasFileOnBoard(m.ShotPath)
			m.OnSendFileToBoard(m.ShotPath)
			if already {
				m.setStatus("Уже на доске — показано", 2.0)
			} else {
				m.setStatus("Снимок отправлен на доску", 2.0)
			}
		} else {
			m.sendShotToBoard()
		}
	}
}

func loadSensorTexture(path string) (rl.Texture2D, bool) {
	f, err := os.Open(path)
	if err != nil {
		return rl.Texture2D{}, false
	}
	defer f.Close()

	img, _, err := image.Decode(f)
	if err != nil {
		return rl.Texture2D{}, false
	}
	rlImg := rl.NewImageFromImage(img)
	tex := rl.LoadTextureFromImage(rlImg)
	rl.UnloadImage(rlImg)
	if tex.ID == 0 {
		return rl.Texture2D{}, false
	}
	rl.SetTextureFilter(tex, rl.FilterBilinear)
	return tex, true
}

func saveAsPNGCopy(src, dst string) error {
	if strings.EqualFold(filepath.Ext(src), ".png") {
		return copySensorFile(src, dst)
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	img, _, err := image.Decode(in)
	if err != nil {
		return err
	}
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()

	return png.Encode(out, img)
}

func copySensorFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()

	_, err = io.Copy(out, in)
	return err
}

func saveRGBAAsSensorPNG(img *image.RGBA) (string, error) {
	dir := resolveOSMDataPath("sensor_shots")
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	dst := filepath.Join(dir, fmt.Sprintf("clip_%d.png", time.Now().UnixNano()))
	f, err := os.Create(dst)
	if err != nil {
		return "", err
	}
	err = png.Encode(f, img)
	_ = f.Close()
	if err != nil {
		return "", err
	}
	return dst, nil
}

// Tick вызывается каждый кадр: ведёт таймер записи, забирает выбранные файлы и следит за буфером
func (m *SensorModule) Tick(dt float32) {
	// 0. Таймер обратного отсчёта старта записи (работает всегда)
	if m.recCountdownEnd > 0 && rl.GetTime() >= m.recCountdownEnd {
		m.recCountdownEnd = 0
		m.startRecordingNow()
	}
	m.stepShredder(dt)

	// 1. Проверяем результат окна выбора файлов Windows
	select {
	case paths := <-m.pickedCh:
		m.AddFilesBatch(paths, true)
	default:
	}

	select {
	case dir := <-m.pickedDirCh:
		if err := SetOSMMediaDir(dir); err != nil {
			m.setStatus("Ошибка папки: "+err.Error(), 2.6)
		} else {
			m.scanRecordingsFolder()
			m.setStatus("Папка сохранения: "+filepath.Base(dir), 2.6)
		}
	default:
	}

	if !m.WatchClipboard {
		return
	}

	// 2. Буфер обмена Windows (файлы, картинки, текст) через WinAPI
	m.pollAccum += dt
	if !m.clipInitDone || m.pollAccum >= 0.25 {
		m.pollAccum = 0
		seq := GetClipboardSeqWin()
		if !m.clipInitDone || seq != m.lastClipSeq {
			text, img, files, ok := ReadClipboardWin()
			if ok {
				isInitial := !m.clipInitDone
				m.clipInitDone = true
				m.lastClipSeq = seq

				switch {
				case len(files) > 0:
					for _, p := range files {
						m.pushPathToClips(p, "Буфер")
					}
					if !isInitial && m.OnActivity != nil {
						m.OnActivity(0.8)
					}

				case img != nil:
					if path, err := saveRGBAAsSensorPNG(img); err == nil {
						w, h := img.Bounds().Dx(), img.Bounds().Dy()
						m.loadPreviewFromPath(path, w, h, false, true, "Буфер")
						if !isInitial && m.OnActivity != nil {
							m.OnActivity(0.85)
						}
					}

				case strings.TrimSpace(text) != "":
					trimmed := strings.TrimSpace(text)
					if trimmed != m.lastClipText {
						m.lastClipText = trimmed
						m.pushTextClip(trimmed, !isInitial)
					}
				}
			}
		}
	}

	// 3. Стандартные папки скриншотов (Win+PrtScn / Lightshot / Snipping Tool)
	m.dirAccum += dt
	if !m.dirInitDone || m.dirAccum >= 2.0 {
		m.dirAccum = 0
		m.scanScreenshotFolders(!m.dirInitDone)
		m.dirInitDone = true
	}
}

func (m *SensorModule) pushPathToClips(path, source string) {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return
	}
	rawExt := filepath.Ext(path)
	if isSupportedImageExt(rawExt) {
		w, h := probeImageSize(path)
		if w > 0 && h > 0 {
			m.pushImageClip(path, w, h, source)
			return
		}
	}
	m.pushGenericFileClip(path, info.Size())
}

func (m *SensorModule) scanScreenshotFolders(initial bool) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return
	}

	dirs := []string{
		filepath.Join(home, "Pictures", "Screenshots"),
		filepath.Join(home, "OneDrive", "Pictures", "Screenshots"),
		filepath.Join(home, "Documents", "Lightshot"),
	}

	type foundFile struct {
		path    string
		modTime time.Time
	}

	var recent []foundFile
	cutoff := time.Now().Add(-24 * time.Hour)

	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			if !isSupportedImageExt(filepath.Ext(e.Name())) {
				continue
			}
			full := filepath.Join(dir, e.Name())
			if m.seenFiles[full] {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			m.seenFiles[full] = true
			if initial && info.ModTime().Before(cutoff) {
				continue
			}
			recent = append(recent, foundFile{path: full, modTime: info.ModTime()})
		}
	}

	if len(recent) == 0 {
		return
	}

	sort.Slice(recent, func(i, j int) bool {
		return recent[i].modTime.After(recent[j].modTime)
	})

	limit := len(recent)
	if initial && limit > 3 {
		limit = 3
	}

	for i := limit - 1; i >= 0; i-- {
		fPath := recent[i].path
		w, h := probeImageSize(fPath)
		if w <= 0 || h <= 0 {
			continue
		}
		m.pushImageClip(fPath, w, h, "Файл")
		if i == 0 && (!initial || !m.HasShot()) {
			m.loadPreviewFromPath(fPath, w, h, false, false, "Файл")
			m.selectedClipIdx = 0
			if !initial && m.OnActivity != nil {
				m.OnActivity(0.8)
			}
		}
	}
}

func (m *SensorModule) adjustSelectionOnPrepend(removedIdx int) {
	if m.selectedClipIdx < 0 {
		return
	}
	if removedIdx >= 0 && m.selectedClipIdx == removedIdx {
		m.selectedClipIdx = 0
		return
	}
	if removedIdx < 0 || m.selectedClipIdx < removedIdx {
		m.selectedClipIdx++
	}
	if m.selectedClipIdx >= len(m.Clips) {
		m.selectedClipIdx = -1
	}
}

func (m *SensorModule) pushTextClip(text string, notify bool) {
	removedIdx := -1
	for i, c := range m.Clips {
		if c.ImagePath == "" && c.FilePath == "" && c.Text == text {
			m.Clips = append(m.Clips[:i], m.Clips[i+1:]...)
			removedIdx = i
			break
		}
	}

	clean := strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ").Replace(text)
	clean = strings.Join(strings.Fields(clean), " ")

	entry := ClipEntry{
		Time:    time.Now().Format("15:04"),
		Preview: truncateRunes(clean, 80),
		Text:    text,
	}
	m.Clips = append([]ClipEntry{entry}, m.Clips...)
	if len(m.Clips) > sensorMaxClips {
		m.Clips = m.Clips[:sensorMaxClips]
	}
	m.adjustSelectionOnPrepend(removedIdx)
	m.rowMenu.Close()

	m.saveClips()

	if notify && m.OnActivity != nil {
		m.OnActivity(0.7)
	}
}

func (m *SensorModule) pushImageClip(path string, w, h int, source string) {
	removedIdx := -1
	for i, c := range m.Clips {
		if strings.EqualFold(c.ImagePath, path) {
			m.Clips = append(m.Clips[:i], m.Clips[i+1:]...)
			removedIdx = i
			break
		}
	}

	entry := ClipEntry{
		Time:      time.Now().Format("15:04"),
		Preview:   fmt.Sprintf("СКРИН %dx%d (%s)", w, h, source),
		ImagePath: path,
		ImgW:      w,
		ImgH:      h,
	}
	m.Clips = append([]ClipEntry{entry}, m.Clips...)
	if len(m.Clips) > sensorMaxClips {
		m.Clips = m.Clips[:sensorMaxClips]
	}
	m.adjustSelectionOnPrepend(removedIdx)
	m.rowMenu.Close()

	m.saveClips()
}

func (m *SensorModule) pushGenericFileClip(path string, size int64) {
	removedIdx := -1
	for i, c := range m.Clips {
		if strings.EqualFold(c.FilePath, path) {
			m.Clips = append(m.Clips[:i], m.Clips[i+1:]...)
			removedIdx = i
			break
		}
	}

	ext := strings.ToUpper(strings.TrimPrefix(filepath.Ext(path), "."))
	if ext == "" {
		ext = "FILE"
	}

	entry := ClipEntry{
		Time:     time.Now().Format("15:04"),
		Preview:  fmt.Sprintf("[%s] %s", ext, filepath.Base(path)),
		FilePath: path,
		FileExt:  ext,
		FileSize: size,
	}
	m.Clips = append([]ClipEntry{entry}, m.Clips...)
	if len(m.Clips) > sensorMaxClips {
		m.Clips = m.Clips[:sensorMaxClips]
	}
	m.adjustSelectionOnPrepend(removedIdx)
	m.rowMenu.Close()

	m.saveClips()
}

// --- Геометрия ---

const (
	sensClipRowH   = float32(27)
	sensClipRowGap = float32(4)
	recWinRowH     = float32(26)
	recWinRowGap   = float32(4)
)

func (m *SensorModule) areaBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-100, cy-114, 46, 22)
}
func (m *SensorModule) fullBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-50, cy-114, 48, 22)
}
func (m *SensorModule) recBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+2, cy-114, 42, 22)
}
func (m *SensorModule) fileBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+48, cy-114, 52, 22)
}
func (m *SensorModule) recBackBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-44, cy-116, 88, 20)
}
func (m *SensorModule) recFullBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-112, cy-76, 72, 20)
}
func (m *SensorModule) recAreaBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-36, cy-76, 72, 20)
}
func (m *SensorModule) recWinBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+40, cy-76, 72, 20)
}
func (m *SensorModule) recFPS30BtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-112, cy-36, 72, 20)
}
func (m *SensorModule) recFPS60BtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-36, cy-36, 72, 20)
}
func (m *SensorModule) recFPSInputRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+40, cy-36, 72, 20)
}
func (m *SensorModule) recQOrigBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-112, cy+4, 52, 20)
}
func (m *SensorModule) recQ1440BtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-57, cy+4, 52, 20)
}
func (m *SensorModule) recQ1080BtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-2, cy+4, 52, 20)
}
func (m *SensorModule) recQ720BtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-112, cy+28, 52, 20)
}
func (m *SensorModule) recQ480BtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-57, cy+28, 52, 20)
}
func (m *SensorModule) recQ360BtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-2, cy+28, 52, 20)
}
func (m *SensorModule) recAudioSliderRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+56, cy+2, 56, 48)
}

func (m *SensorModule) recAudioStopY(cy float32, idx int) float32 {
	// 0: ПК, 1: ОБА, 2: МИК, 3: ВЫКЛ
	return cy + 6 + float32(idx)*13
}

func (m *SensorModule) recAudioModeIndex() int {
	cfg := m.Recorder.Config
	switch {
	case cfg.RecordSys && cfg.RecordMic:
		return 1 // ОБА
	case cfg.RecordSys:
		return 0 // ПК
	case cfg.RecordMic:
		return 2 // МИК
	default:
		return 3 // ВЫКЛ
	}
}

func (m *SensorModule) setRecAudioModeIndex(idx int) {
	switch idx {
	case 0: // ПК
		m.Recorder.Config.RecordSys = true
		m.Recorder.Config.RecordMic = false
	case 1: // ОБА
		m.Recorder.Config.RecordSys = true
		m.Recorder.Config.RecordMic = true
	case 2: // МИК
		m.Recorder.Config.RecordSys = false
		m.Recorder.Config.RecordMic = true
	default: // ВЫКЛ
		m.Recorder.Config.RecordSys = false
		m.Recorder.Config.RecordMic = false
	}
}

func (m *SensorModule) recResInputRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-112, cy+54, 122, 20)
}
func (m *SensorModule) recDelayToggleRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+14, cy+54, 56, 20)
}
func (m *SensorModule) recDelayInputRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+74, cy+54, 38, 20)
}
func (m *SensorModule) recStartStopBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-108, cy+80, 216, 26)
}

// Геометрия подменю выбора окна внутри шестигранника
func (m *SensorModule) recWinBackBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-106, cy-114, 62, 20)
}
func (m *SensorModule) recWinPickScreenBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-40, cy-114, 102, 20)
}
func (m *SensorModule) recWinRefreshBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+66, cy-114, 40, 20)
}
func (m *SensorModule) recWinListViewportRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-118, cy-72, 226, 176)
}
func (m *SensorModule) recWinScrollTrackRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+112, cy-70, 4, 172)
}

func (m *SensorModule) totalRecWinListH() float32 {
	if len(m.recWinList) == 0 {
		return 0
	}
	return float32(len(m.recWinList))*recWinRowH + float32(len(m.recWinList)-1)*recWinRowGap
}

func (m *SensorModule) previewBoxRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-124, cy-86, 168, 68)
}
func (m *SensorModule) previewScrollTrackRect(pBox rl.Rectangle) rl.Rectangle {
	return rl.NewRectangle(pBox.X+pBox.Width-6.5, pBox.Y+5, 3.5, pBox.Height-10)
}
func (m *SensorModule) shotChatBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+50, cy-86, 36, 18)
}
func (m *SensorModule) shotBoardBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+88, cy-86, 36, 18)
}
func (m *SensorModule) recycleBinBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+50, cy-86, 74, 18)
}
func (m *SensorModule) shredderBoxRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+50, cy-65, 74, 47)
}
func (m *SensorModule) shredderAnimRect(cx, cy float32) rl.Rectangle {
	base := m.shredderBoxRect(cx, cy)
	extra := float32(21.0) * easeOutCubic(m.shredExpand)
	return rl.NewRectangle(base.X, base.Y-extra, base.Width, base.Height+extra)
}
func (m *SensorModule) shredCancelBtnRect(shredR rl.Rectangle) rl.Rectangle {
	return rl.NewRectangle(shredR.X+4, shredR.Y+4, shredR.Width-8, 15)
}
func (m *SensorModule) previewWarnBarRect(pBox rl.Rectangle) rl.Rectangle {
	return rl.NewRectangle(pBox.X+3, pBox.Y+pBox.Height-17, pBox.Width-6, 14)
}
func (m *SensorModule) openDirBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-44, cy-10, 42, 19)
}
func (m *SensorModule) pickDirBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+1, cy-10, 36, 19)
}
func (m *SensorModule) clipToggleBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+40, cy-10, 44, 19)
}
func (m *SensorModule) clipClearBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+88, cy-10, 36, 19)
}
func (m *SensorModule) listViewportRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-118, cy+14, 226, 92)
}
func (m *SensorModule) scrollTrackRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+112, cy+16, 4, 88)
}
func (m *SensorModule) clipBoardBtnRect(row rl.Rectangle) rl.Rectangle {
	return rl.NewRectangle(row.X+row.Width-66, row.Y+4, 19, 19)
}
func (m *SensorModule) clipCopyBtnRect(row rl.Rectangle) rl.Rectangle {
	return rl.NewRectangle(row.X+row.Width-44, row.Y+4, 19, 19)
}
func (m *SensorModule) clipChatBtnRect(row rl.Rectangle) rl.Rectangle {
	return rl.NewRectangle(row.X+row.Width-22, row.Y+4, 19, 19)
}

func (m *SensorModule) totalClipListH() float32 {
	if len(m.Clips) == 0 {
		return 0
	}
	return float32(len(m.Clips))*sensClipRowH + float32(len(m.Clips)-1)*sensClipRowGap
}

func (m *SensorModule) Update(cx, cy float32) (consumed bool) {
	mouse := uiMousePos()
	if m.ActiveTab == "record" {
		return m.updateRecordTab(cx, cy, mouse)
	}
	m.rowMenu.Step(len(m.Clips))
	vp := m.listViewportRect(cx, cy)
	track := m.scrollTrackRect(cx, cy)
	inList := rl.CheckCollisionPointRec(mouse, vp) ||
		rl.CheckCollisionPointRec(mouse, rl.NewRectangle(track.X-6, track.Y, track.Width+12, track.Height))

	if m.Scroll.Update(track, vp.Height, m.totalClipListH(), inList) {
		return true
	}

	// Прокрутка и перетаскивание ползунка текстового превью
	pBox := m.previewBoxRect(cx, cy)
	if !m.HasShot() && len(m.previewLines) > 0 {
		pTrack := m.previewScrollTrackRect(pBox)
		inPreview := rl.CheckCollisionPointRec(mouse, pBox)
		contentH := float32(len(m.previewLines)) * previewLineH
		if m.previewScroll.Update(pTrack, pBox.Height-10, contentH, inPreview) {
			return true
		}
	} else {
		m.previewScroll.Dragging = false
	}

	// Шредер: задержка раскрытия вверх, отмена через янтарную кнопку / превью, перетаскивание в щель
	baseShredR := m.shredderBoxRect(cx, cy)
	shredR := m.shredderAnimRect(cx, cy)
	hasSelected := m.selectedClipIdx >= 0 && m.selectedClipIdx < len(m.Clips)
	inBaseShred := rl.CheckCollisionPointRec(mouse, baseShredR)
	inAnimShred := rl.CheckCollisionPointRec(mouse, shredR)

	dtFrame := rl.GetFrameTime()
	if dtFrame > 0.05 {
		dtFrame = 0.05
	}
	if hasSelected && !m.shredActive && !m.shredDragging {
		if m.shredExpand > 0.12 && inAnimShred {
			m.shredWantExpand = true
		} else if inBaseShred {
			m.shredHoverTime += dtFrame
			if m.shredHoverTime >= 0.17 {
				m.shredWantExpand = true
			}
		} else {
			m.shredHoverTime = 0
			m.shredWantExpand = false
		}
	} else if !hasSelected {
		m.shredHoverTime = 0
		m.shredWantExpand = false
	}

	if m.shredActive {
		cancelInPreview := rl.CheckCollisionPointRec(mouse, m.previewWarnBarRect(pBox))
		if (rl.IsMouseButtonPressed(rl.MouseButtonLeft) || rl.IsMouseButtonPressed(rl.MouseButtonRight)) &&
			(inAnimShred || cancelInPreview) {
			m.cancelShred(true)
			return true
		}
	} else if hasSelected {
		if rl.IsMouseButtonPressed(rl.MouseButtonLeft) && inAnimShred && (inBaseShred || m.shredExpand > 0.35) {
			m.shredDragging = true
			m.shredWantExpand = true
			m.shredCancelAnim = 0
			return true
		}
		if m.shredDragging {
			// Верх и низ хода листа внутри расширенного блока
			bodyY := shredR.Y + shredR.Height - 24
			slotY := bodyY + 3.2
			dragTopY := shredR.Y + 13
			dragBotY := slotY + 2
			if rl.IsMouseButtonDown(rl.MouseButtonLeft) {
				p := (mouse.Y - dragTopY) / (dragBotY - dragTopY)
				if p < 0 {
					p = 0
				} else if p > 1 {
					p = 1
				}
				m.shredProgress = p
				return true
			}
			m.shredDragging = false
			if m.shredProgress >= 0.62 {
				const docH = float32(15)
				startTop := shredR.Y + 5
				endTop := slotY - docH*0.52
				curDocY := startTop + (endTop-startTop)*m.shredProgress
				m.startShredSelected(curDocY - slotY)
			}
			return true
		}
	} else {
		m.shredDragging = false
	}

	if rl.IsMouseButtonPressed(rl.MouseButtonRight) {
		if rl.CheckCollisionPointRec(mouse, m.openDirBtnRect(cx, cy)) {
			m.Actions.Record("sensor.open_media_dir", "", "Открыть папку медиа", false)
			if err := OpenFolderInExplorer(OSMMediaRoot()); err != nil {
				m.setStatus("Не удалось открыть папку", 2.0)
			} else {
				m.setStatus("Открыта папка сохранения", 2.0)
			}
			return true
		}
	}

	if !rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
		return false
	}

	showRecycleBtn := m.shredDeletedScreen && m.shredDeletedRecycled && m.shredDeletedPath != "" && !hasSelected

	switch {
	case rl.CheckCollisionPointRec(mouse, m.areaBtnRect(cx, cy)):
		if m.OnRequestAreaCapture != nil {
			m.OnRequestAreaCapture()
		}
		return true

	case rl.CheckCollisionPointRec(mouse, m.fullBtnRect(cx, cy)):
		if m.OnRequestFullCapture != nil {
			m.OnRequestFullCapture()
		}
		return true

	case rl.CheckCollisionPointRec(mouse, m.recBtnRect(cx, cy)):
		m.cancelShred(true)
		m.ActiveTab = "record"
		m.recWinPickerOpen = false
		m.Actions.Record("nav.sensor_tab", "record", "Открыть: Сенсор • Запись", true)
		return true

	case rl.CheckCollisionPointRec(mouse, m.fileBtnRect(cx, cy)):
		m.OpenFilePicker()
		return true

	case showRecycleBtn && rl.CheckCollisionPointRec(mouse, m.recycleBinBtnRect(cx, cy)):
		if err := OpenRecycleBinAndSelect(m.shredDeletedPath); err != nil {
			m.setDangerStatus("Не удалось открыть Корзину", 2.2)
		} else {
			m.setStatus("Корзина: "+truncateRunes(filepath.Base(m.shredDeletedPath), 22), 2.4)
		}
		return true

	case !showRecycleBtn && m.shredExpand < 0.35 && !m.shredActive && (hasSelected || m.HasShot() || m.HasAttachments()) && rl.CheckCollisionPointRec(mouse, m.shotChatBtnRect(cx, cy)):
		m.sendSelectedToChat()
		return true

	case !showRecycleBtn && m.shredExpand < 0.35 && !m.shredActive && (hasSelected || m.HasShot()) && rl.CheckCollisionPointRec(mouse, m.shotBoardBtnRect(cx, cy)):
		m.sendSelectedToBoard()
		return true

	case (m.HasShot() || hasSelected) && rl.CheckCollisionPointRec(mouse, m.previewBoxRect(cx, cy)):
		if hasSelected {
			m.openClip(m.selectedClipIdx)
		} else if m.HasShot() {
			_ = OpenFileWithSystem(m.ShotPath)
		}
		return true

	case rl.CheckCollisionPointRec(mouse, m.openDirBtnRect(cx, cy)):
		m.Actions.Record("sensor.open_dir", "", "Открыть папку ОСМ", false)
		if err := OpenFolderInExplorer(OSMDataRoot()); err != nil {
			m.setStatus("Не удалось открыть папку ОСМ", 2.0)
		} else {
			m.setStatus("Открыта папка данных ОСМ", 2.0)
		}
		return true

	case rl.CheckCollisionPointRec(mouse, m.pickDirBtnRect(cx, cy)):
		if p := m.selectedFilePath(); p == "" {
			m.setStatus("Выберите файл или скриншот", 2.0)
		} else if err := RevealFileInExplorer(p); err != nil {
			m.setDangerStatus("Файл не найден на диске", 2.2)
		} else {
			m.setStatus("В Проводнике: "+truncateRunes(filepath.Base(p), 22), 2.2)
		}
		return true

	case rl.CheckCollisionPointRec(mouse, m.clipToggleBtnRect(cx, cy)):
		m.WatchClipboard = !m.WatchClipboard
		m.Actions.Record("sensor.toggle_clip", "", "Автозахват буфера: вкл/выкл", false)
		if m.WatchClipboard {
			m.clipInitDone = false
			m.setStatus("Мониторинг буфера: ВКЛ", 1.8)
		} else {
			m.setStatus("Мониторинг буфера: ВЫКЛ", 1.8)
		}
		return true

	case rl.CheckCollisionPointRec(mouse, m.clipClearBtnRect(cx, cy)):
		if m.Actions.RecordDryRun("sensor.clear_clips", "", "Очистить список буфера") {
			m.setStatus("Записано в хоткей (список цел)", 2.2)
			return true
		}
		m.cancelShred(false)
		m.rowMenu.Close()
		m.Clips = nil
		m.selectedClipIdx = -1
		m.ClearScreenshot()
		m.saveClips()
		m.Scroll.Offset = 0
		m.lastClipText = ""
		m.setStatus("История буфера очищена", 1.8)
		m.shredDeletedScreen = false
		m.shredDeletedRecycled = false
		m.shredDeletedPath = ""
		m.shredGridReversing = false
		m.shredGridProg = 0
		return true

	case rl.CheckCollisionPointRec(mouse, vp):
		y := vp.Y - m.Scroll.Offset
		for i, entry := range m.Clips {
			row := rl.NewRectangle(vp.X, y, vp.Width, sensClipRowH)
			if rl.CheckCollisionPointRec(mouse, row) {
				kebab := m.rowMenu.KebabRect(row, 19)
				if rl.CheckCollisionPointRec(mouse, kebab) {
					m.rowMenu.Toggle(i)
					return true
				}
				if m.rowMenu.IsOpen(i) {
					brdR := m.rowMenu.SlotRect(kebab, 3, 0, 19, 3)
					cpyR := m.rowMenu.SlotRect(kebab, 3, 1, 19, 3)
					chtR := m.rowMenu.SlotRect(kebab, 3, 2, 19, 3)

					if rl.CheckCollisionPointRec(mouse, brdR) {
						m.rowMenu.Close()
						m.sendClipToBoard(entry)
						return true
					}
					if rl.CheckCollisionPointRec(mouse, cpyR) {
						m.rowMenu.Close()
						if entry.ImagePath != "" {
							if err := CopyFileToClipboard(entry.ImagePath); err != nil {
								m.setStatus("Ошибка буфера: "+err.Error(), 2.5)
							} else {
								m.lastClipSeq = GetClipboardSeqWin()
								m.setStatus("Снимок скопирован (Ctrl+V)", 2.0)
							}
						} else if entry.FilePath != "" {
							if err := CopyFileToClipboard(entry.FilePath); err != nil {
								m.setStatus("Ошибка буфера: "+err.Error(), 2.5)
							} else {
								m.lastClipSeq = GetClipboardSeqWin()
								m.setStatus("Файл скопирован (Ctrl+V)", 2.0)
							}
						} else {
							m.lastClipText = entry.Text
							SetClipboardTextWin(entry.Text)
							m.lastClipSeq = GetClipboardSeqWin()
							m.setStatus("Скопировано в буфер", 1.8)
						}
						return true
					}
					if rl.CheckCollisionPointRec(mouse, chtR) {
						m.rowMenu.Close()
						if entry.ImagePath != "" {
							_, msg := m.AddFileAttachment(entry.ImagePath)
							if msg != "" {
								m.setStatus(msg, 2.0)
							}
						} else if entry.FilePath != "" {
							_, msg := m.AddFileAttachment(entry.FilePath)
							if msg != "" {
								m.setStatus(msg, 2.0)
							}
						} else if m.OnInsertClipToChat != nil {
							m.OnInsertClipToChat(entry.Text)
						}
						return true
					}
					if rl.CheckCollisionPointRec(mouse, m.rowMenu.PanelRect(kebab, 3, 19, 3, 1.0)) {
						return true
					}
				}

				m.rowMenu.Close()
				now := rl.GetTime()
				if m.lastClickIdx == i && now-m.lastClickAt <= 0.50 {
					m.openClip(i)
					m.lastClickIdx = -1
				} else {
					m.cancelShred(true)
					if m.selectedClipIdx != i {
						m.selectClip(i)
					}
					m.lastClickIdx = i
					m.lastClickAt = rl.GetTime()
				}
				return true
			}
			y += sensClipRowH + sensClipRowGap
		}
		m.rowMenu.Close()
		return false
	}

	m.rowMenu.Close()
	return false
}

func (m *SensorModule) updateWindowPicker(cx, cy float32, mouse rl.Vector2) bool {
	vp := m.recWinListViewportRect(cx, cy)
	track := m.recWinScrollTrackRect(cx, cy)

	// Динамическое обновление списка открытых окон каждые 0.5 сек (пока не тянем скроллбар)
	if !m.recWinScroll.Dragging {
		m.recWinRefreshAccum += rl.GetFrameTime()
		if m.recWinRefreshAccum >= 0.5 {
			m.recWinRefreshAccum = 0
			m.recWinList = ListOpenWindows()
			maxOff := m.totalRecWinListH() - vp.Height
			if maxOff < 0 {
				maxOff = 0
			}
			if m.recWinScroll.Offset > maxOff {
				m.recWinScroll.Offset = maxOff
			}
		}
	}

	inList := rl.CheckCollisionPointRec(mouse, vp) ||
		rl.CheckCollisionPointRec(mouse, rl.NewRectangle(track.X-6, track.Y, track.Width+12, track.Height))

	if m.recWinScroll.Update(track, vp.Height, m.totalRecWinListH(), inList) {
		return true
	}

	if !rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
		return false
	}

	switch {
	case rl.CheckCollisionPointRec(mouse, m.recWinBackBtnRect(cx, cy)):
		m.recWinPickerOpen = false
		return true

	case rl.CheckCollisionPointRec(mouse, m.recWinPickScreenBtnRect(cx, cy)):
		m.recWinPickerOpen = false
		if m.OnRequestRecordWindow != nil {
			m.OnRequestRecordWindow()
		}
		return true

	case rl.CheckCollisionPointRec(mouse, m.recWinRefreshBtnRect(cx, cy)):
		m.recWinRefreshAccum = 0
		m.recWinList = ListOpenWindows()
		m.recWinScroll.Offset = 0
		m.setStatus(fmt.Sprintf("Окон найдено: %d", len(m.recWinList)), 1.6)
		return true

	case rl.CheckCollisionPointRec(mouse, vp):
		y := vp.Y - m.recWinScroll.Offset
		for _, w := range m.recWinList {
			row := rl.NewRectangle(vp.X, y, vp.Width, recWinRowH)
			if rl.CheckCollisionPointRec(mouse, row) {
				m.SetRecordWindow(w)
				return true
			}
			y += recWinRowH + recWinRowGap
		}
		return true
	}
	return false
}

func (m *SensorModule) updateRecordTab(cx, cy float32, mouse rl.Vector2) bool {
	if m.recWinWarnOpen {
		if rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
			okBtn := rl.NewRectangle(cx-96, cy+66, 114, 24)
			backBtn := rl.NewRectangle(cx+24, cy+66, 72, 24)
			if rl.CheckCollisionPointRec(mouse, okBtn) {
				m.recWinWarnOpen = false
				m.recWinWarnShown = true
				m.beginRecordingOrCountdown()
				return true
			}
			if rl.CheckCollisionPointRec(mouse, backBtn) {
				m.recWinWarnOpen = false
				return true
			}
		}
		return false
	}
	if m.recWinPickerOpen {
		return m.updateWindowPicker(cx, cy, mouse)
	}

	rec := m.Recorder
	recording := rec.IsRecording()
	counting := m.IsCountingDown()
	locked := recording || counting

	if !locked {
		fpsRect := m.recFPSInputRect(cx, cy)
		if m.recFPSEditor.HandleMouse(fpsRect, m.Font, 9.6) {
			m.recFPSFocused = true
			m.recResFocused = false
			m.recDelayFocused = false
			return true
		}
		if m.recFPSEditor.UpdateKeyboard(m.recFPSFocused) {
			m.applyCustomFPS()
			m.recFPSFocused = false
			return true
		}

		inRect := m.recResInputRect(cx, cy)
		if m.recResEditor.HandleMouse(inRect, m.Font, 9.4) {
			m.recResFocused = true
			m.recFPSFocused = false
			m.recDelayFocused = false
			return true
		}
		if m.recResEditor.UpdateKeyboard(m.recResFocused) {
			m.applyCustomResolution()
			m.recResFocused = false
			return true
		}

		delRect := m.recDelayInputRect(cx, cy)
		if m.recDelayEditor.HandleMouse(delRect, m.Font, 9.4) {
			m.recDelayFocused = true
			m.recResFocused = false
			m.recFPSFocused = false
			return true
		}
		if m.recDelayEditor.UpdateKeyboard(m.recDelayFocused) {
			m.applyCustomDelay()
			m.recDelayFocused = false
			return true
		}

		audioRect := m.recAudioSliderRect(cx, cy)
		if rl.IsMouseButtonPressed(rl.MouseButtonLeft) && rl.CheckCollisionPointRec(mouse, audioRect) {
			m.recAudioDragging = true
			m.recResFocused = false
			m.recFPSFocused = false
			m.recDelayFocused = false
		}
		if m.recAudioDragging {
			if rl.IsMouseButtonDown(rl.MouseButtonLeft) {
				y0 := m.recAudioStopY(cy, 0)
				y3 := m.recAudioStopY(cy, 3)
				my := mouse.Y
				if my < y0 {
					my = y0
				} else if my > y3 {
					my = y3
				}
				bestIdx := 0
				bestDist := float32(1e9)
				for i := 0; i < 4; i++ {
					d := my - m.recAudioStopY(cy, i)
					if d < 0 {
						d = -d
					}
					if d < bestDist {
						bestDist = d
						bestIdx = i
					}
				}
				m.setRecAudioModeIndex(bestIdx)
				return true
			}
			m.recAudioDragging = false
			audNames := [4]string{"ПК", "ОБА", "МИК", "ВЫКЛ"}
			idx := m.recAudioModeIndex()
			m.Actions.Record("rec.set_audio", fmt.Sprintf("%d", idx), "Звук записи: "+audNames[idx], false)
		}
	}

	if !rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
		return false
	}

	if rl.CheckCollisionPointRec(mouse, m.recBackBtnRect(cx, cy)) {
		m.recResFocused = false
		m.recFPSFocused = false
		m.recDelayFocused = false
		m.ActiveTab = ""
		m.Actions.Record("nav.sensor_tab", "", "Открыть: Сенсор • Обзор", true)
		return true
	}

	if rl.CheckCollisionPointRec(mouse, m.recStartStopBtnRect(cx, cy)) {
		if m.Actions.RecordDryRun("rec.toggle", "", "Старт / Стоп записи") {
			m.setStatus("Записано в хоткей (запись не начата)", 2.2)
			return true
		}
		switch {
		case recording:
			outPath, err := rec.Stop()
			if err != nil {
				m.setStatus("Ошибка стопа: "+err.Error(), 3.0)
				return true
			}
			if outPath != "" {
				if info, err := os.Stat(outPath); err == nil {
					m.pushGenericFileClip(outPath, info.Size())
				}
				m.setStatus("Сохранено: "+filepath.Base(outPath), 3.0)
				if m.OnActivity != nil {
					m.OnActivity(0.9)
				}
			}

		case counting:
			m.CancelCountdown()

		default:
			if m.recFPSFocused {
				m.applyCustomFPS()
				m.recFPSFocused = false
			}
			if m.recResFocused {
				m.applyCustomResolution()
				m.recResFocused = false
			}
			if m.recDelayFocused {
				m.applyCustomDelay()
				m.recDelayFocused = false
			}
			if rec.Config.WindowHWND != 0 && !m.recWinWarnShown {
				m.recWinWarnOpen = true
				return true
			}
			m.beginRecordingOrCountdown()
		}
		return true
	}

	if locked {
		return false
	}

	m.recResFocused = false
	m.recFPSFocused = false
	m.recDelayFocused = false

	switch {
	case rl.CheckCollisionPointRec(mouse, m.recFullBtnRect(cx, cy)):
		rec.Config.Region = RecordRegion{}
		rec.Config.WindowTitle = ""
		rec.Config.WindowHWND = 0
		m.Actions.Record("rec.set_source", "full", "Запись: весь экран", false)
		m.setStatus("Режим: весь экран", 1.8)
		return true

	case rl.CheckCollisionPointRec(mouse, m.recAreaBtnRect(cx, cy)):
		if m.OnRequestRecordRegion != nil {
			m.OnRequestRecordRegion()
		}
		return true

	case rl.CheckCollisionPointRec(mouse, m.recWinBtnRect(cx, cy)):
		m.recWinList = ListOpenWindows()
		m.recWinScroll.Offset = 0
		m.recWinRefreshAccum = 0
		m.recWinPickerOpen = true
		return true

	case rl.CheckCollisionPointRec(mouse, m.recDelayToggleRect(cx, cy)):
		rec.Config.DelayEnabled = !rec.Config.DelayEnabled
		if rec.Config.DelayEnabled {
			if rec.Config.DelaySec <= 0 {
				rec.Config.DelaySec = 3
				m.recDelayEditor.SetText("3")
			}
			m.Actions.Record("rec.set_delay", fmt.Sprintf("%d", rec.Config.DelaySec), fmt.Sprintf("Таймер записи: %dс", rec.Config.DelaySec), false)
			m.setStatus(fmt.Sprintf("Задержка: %d сек", rec.Config.DelaySec), 1.8)
		} else {
			m.Actions.Record("rec.set_delay", "0", "Таймер записи: выкл", false)
			m.setStatus("Задержка: ВЫКЛ", 1.8)
		}
		return true

	case rl.CheckCollisionPointRec(mouse, m.recFPS30BtnRect(cx, cy)):
		rec.Config.FPS = 30
		m.recFPSEditor.SetText("")
		m.Actions.Record("rec.set_fps", "30", "Запись: 30 FPS", false)
		return true

	case rl.CheckCollisionPointRec(mouse, m.recFPS60BtnRect(cx, cy)):
		rec.Config.FPS = 60
		m.recFPSEditor.SetText("")
		m.Actions.Record("rec.set_fps", "60", "Запись: 60 FPS", false)
		return true

	case rl.CheckCollisionPointRec(mouse, m.recQOrigBtnRect(cx, cy)):
		rec.Config.OutW, rec.Config.OutH = 0, 0
		m.recResEditor.SetText("")
		m.Actions.Record("rec.set_res", "0x0", "Запись: оригинал", false)
		return true

	case rl.CheckCollisionPointRec(mouse, m.recQ1440BtnRect(cx, cy)):
		rec.Config.OutW, rec.Config.OutH = 0, 1440
		m.recResEditor.SetText("")
		m.Actions.Record("rec.set_res", "0x1440", "Запись: 1440p", false)
		return true

	case rl.CheckCollisionPointRec(mouse, m.recQ1080BtnRect(cx, cy)):
		rec.Config.OutW, rec.Config.OutH = 0, 1080
		m.recResEditor.SetText("")
		m.Actions.Record("rec.set_res", "0x1080", "Запись: 1080p", false)
		return true

	case rl.CheckCollisionPointRec(mouse, m.recQ720BtnRect(cx, cy)):
		rec.Config.OutW, rec.Config.OutH = 0, 720
		m.recResEditor.SetText("")
		m.Actions.Record("rec.set_res", "0x720", "Запись: 720p", false)
		return true

	case rl.CheckCollisionPointRec(mouse, m.recQ480BtnRect(cx, cy)):
		rec.Config.OutW, rec.Config.OutH = 0, 480
		m.recResEditor.SetText("")
		m.Actions.Record("rec.set_res", "0x480", "Запись: 480p", false)
		return true

	case rl.CheckCollisionPointRec(mouse, m.recQ360BtnRect(cx, cy)):
		rec.Config.OutW, rec.Config.OutH = 0, 360
		m.recResEditor.SetText("")
		m.Actions.Record("rec.set_res", "0x360", "Запись: 360p", false)
		return true
	}

	return false
}

func (m *SensorModule) Draw(cx, cy float32, alphaMul float32) {
	mouse := uiMousePos()
	if m.ActiveTab == "record" {
		m.drawRecordTab(cx, cy, mouse, alphaMul)
		return
	}

	// 1. Заголовок
	title := "СЕНСОР • ОБЗОР"
	tw := rl.MeasureTextEx(m.Font, title, 12.5, 0.5).X
	cTitle := ColBorder
	cTitle.A = uint8(255 * alphaMul)
	rl.DrawTextEx(m.Font, title, rl.NewVector2(cx-tw/2, cy-138), 12.5, 0.5, cTitle)

	// 2. Кнопки захвата экрана, записи и выбора файлов
	drawHubBtn(m.Font, m.areaBtnRect(cx, cy), "ОБЛ.", 9.2, false, false, mouse, alphaMul)
	drawHubBtn(m.Font, m.fullBtnRect(cx, cy), "ЭКРАН", 9.2, false, false, mouse, alphaMul)
	recRect := m.recBtnRect(cx, cy)
	isRec := m.Recorder.IsRecording() || m.IsCountingDown()
	recLbl := "REC"
	if isRec {
		recLbl = "  REC"
	}
	drawHubBtn(m.Font, recRect, recLbl, 9.2, isRec, isRec, mouse, alphaMul)
	if isRec {
		dotCol := rl.White
		dotCol.A = uint8(240 * alphaMul)
		rl.DrawCircleV(rl.NewVector2(recRect.X+9, recRect.Y+recRect.Height*0.5), 2.8, dotCol)
	}
	drawHubBtn(m.Font, m.fileBtnRect(cx, cy), "+ ФАЙЛ", 9.2, false, false, mouse, alphaMul)

	// 3. Превью снимка + красные квадраты / экран удаления + кнопки действий и Шредер
	pBox := m.previewBoxRect(cx, cy)
	shredR := m.shredderAnimRect(cx, cy)
	hasSel := m.selectedClipIdx >= 0 && m.selectedClipIdx < len(m.Clips)
	hoverShred := (hasSel && rl.CheckCollisionPointRec(mouse, shredR)) || m.shredDragging
	showWarnBar := m.shredActive || (hasSel && (hoverShred || m.shredExpand > 0.15))

	bg := colInputBG
	bg.A = uint8(255 * alphaMul)
	pBrd := ColLine
	if m.shredDeletedScreen || m.shredActive {
		pBrd = colCloseRed
	} else if showWarnBar {
		pBrd = colShredAmber
	} else if m.HasAttachments() {
		pBrd = colBrightCyan
	}
	pBrd.A = uint8(215 * alphaMul)
	rl.DrawRectangleRounded(pBox, 0.14, 6, bg)

	// 3а. Основное содержимое превью (картинка или текст)
	if m.HasShot() {
		pad := float32(4)
		imgBox := rl.NewRectangle(pBox.X+pad, pBox.Y+pad, pBox.Width-pad*2, pBox.Height-pad*2)
		src := rl.NewRectangle(0, 0, float32(m.shotTex.Width), float32(m.shotTex.Height))
		texAspect := float32(m.shotTex.Width) / float32(m.shotTex.Height)
		boxAspect := imgBox.Width / imgBox.Height
		dst := imgBox
		if texAspect > boxAspect {
			newH := imgBox.Width / texAspect
			dst.Y += (imgBox.Height - newH) * 0.5
			dst.Height = newH
		} else {
			newW := imgBox.Height * texAspect
			dst.X += (imgBox.Width - newW) * 0.5
			dst.Width = newW
		}
		rl.DrawTexturePro(m.shotTex, src, dst, rl.Vector2{}, 0, color.RGBA{255, 255, 255, uint8(245 * alphaMul)})
	} else if len(m.previewLines) > 0 {
		m.drawTextPreview(pBox, alphaMul)
	} else if !m.shredDeletedScreen {
		e1 := "Снимок / файлы"
		e2 := "Захват, + ФАЙЛ или Ctrl+C"
		w1 := rl.MeasureTextEx(m.Font, e1, 10.2, 0.5).X
		w2 := rl.MeasureTextEx(m.Font, e2, 8.8, 0.4).X
		cE := ColMuted
		cE.A = uint8(185 * alphaMul)
		rl.DrawTextEx(m.Font, e1, rl.NewVector2(pBox.X+(pBox.Width-w1)/2, pBox.Y+21), 10.2, 0.5, cE)
		rl.DrawTextEx(m.Font, e2, rl.NewVector2(pBox.X+(pBox.Width-w2)/2, pBox.Y+37), 8.8, 0.4, cE)
	}

	// 3б. Слой красных квадратов и экран «ФАЙЛ УДАЛЁН» (строго ПОД разрешением и подсказками)
	if m.shredGridProg > 0.005 || m.shredDeletedScreen {
		m.drawPreviewShredOverlay(pBox, alphaMul)
	}

	// 3в. Бейдж разрешения поверх квадратов (уходит в верхний угол, если снизу открыта плашка)
	if m.HasShot() {
		badge := fmt.Sprintf("%dx%d • %s", m.ShotW, m.ShotH, m.ShotTime)
		bw := rl.MeasureTextEx(m.Font, badge, 8.5, 0.4).X
		badgeY := pBox.Y + pBox.Height - 15
		if showWarnBar {
			badgeY = pBox.Y + 4
		}
		bRect := rl.NewRectangle(pBox.X+4, badgeY, bw+8, 12)
		rl.DrawRectangleRounded(bRect, 0.35, 4, color.RGBA{2, 6, 23, uint8(235 * alphaMul)})
		cB := colBrightCyan
		cB.A = uint8(240 * alphaMul)
		rl.DrawTextEx(m.Font, badge, rl.NewVector2(bRect.X+4, bRect.Y+2), 8.5, 0.4, cB)
	}

	// 3г. Янтарная плашка предупреждения / кнопка отмены поверх нижней части превью
	if showWarnBar {
		entry := m.shredEntry
		if !m.shredActive {
			entry = m.Clips[m.selectedClipIdx]
		}
		targetPath, willRecycle, _ := shredEntryInfo(entry)

		warnTxt := "УДАЛИТ ИЗ СПИСКА"
		if m.shredActive {
			warnTxt = "ОТМЕНА (КЛИК / ESC)"
		} else if willRecycle {
			warnTxt = "! УДАЛИТ ФАЙЛ В КОРЗИНУ"
		} else if targetPath != "" {
			warnTxt = "УБЕРЁТ ИЗ СПИСКА (ФАЙЛ ЦЕЛ)"
		}

		barR := m.previewWarnBarRect(pBox)
		barHot := m.shredActive && rl.CheckCollisionPointRec(mouse, barR)
		pulse := float32(0.84 + 0.16*math.Sin(rl.GetTime()*8.0))
		barBG := color.RGBA{46, 28, 6, uint8(238 * alphaMul)}
		if barHot {
			barBG = color.RGBA{92, 54, 8, uint8(248 * alphaMul)}
		}
		barBrd := colShredAmber
		if barHot {
			barBrd = colShredAmberBright
		}
		barBrd.A = uint8(245 * alphaMul * pulse)
		rl.DrawRectangleRounded(barR, 0.3, 4, barBG)

		// Сжимающийся янтарный прогресс внутри плашки во время резки
		if m.shredActive {
			remW := (barR.Width - 2) * (1.0 - clamp01f(m.shredAnim))
			if remW > 2 {
				fillC := colShredAmber
				fillC.A = uint8(70 * alphaMul)
				rl.DrawRectangleRounded(rl.NewRectangle(barR.X+1, barR.Y+1, remW, barR.Height-2), 0.25, 4, fillC)
			}
		}

		rl.DrawRectangleRoundedLinesEx(barR, 0.3, 4, 1, barBrd)
		fitW := truncateToWidth(m.Font, warnTxt, 8.2, 0.3, barR.Width-8)
		ww := rl.MeasureTextEx(m.Font, fitW, 8.2, 0.3).X
		wtCol := colShredAmberBright
		if barHot {
			wtCol = rl.White
		}
		wtCol.A = uint8(250 * alphaMul)
		rl.DrawTextEx(m.Font, fitW, rl.NewVector2(barR.X+(barR.Width-ww)*0.5, barR.Y+3), 8.2, 0.3, wtCol)
	}

	rl.DrawRectangleRoundedLinesEx(pBox, 0.14, 6, 1, pBrd)

	// 3д. Кнопка КОРЗИНА (после удаления файла) или > ЧАТ и ДОСКА
	showRecycleBtn := m.shredDeletedScreen && m.shredDeletedRecycled && m.shredDeletedPath != "" && !hasSel
	if showRecycleBtn {
		recR := m.recycleBinBtnRect(cx, cy)
		recHot := rl.CheckCollisionPointRec(mouse, recR)
		recBG := color.RGBA{46, 28, 6, uint8(235 * alphaMul)}
		recBrd := colShredAmber
		recTxt := colShredAmberBright
		if recHot {
			recBG = color.RGBA{92, 54, 8, uint8(248 * alphaMul)}
			recBrd = colShredAmberBright
			recTxt = rl.White
		}
		recBrd.A = uint8(245 * alphaMul)
		recTxt.A = uint8(250 * alphaMul)
		rl.DrawRectangleRounded(recR, 0.3, 6, recBG)
		rl.DrawRectangleRoundedLinesEx(recR, 0.3, 6, 1, recBrd)

		lbl := "КОРЗИНА"
		lw := rl.MeasureTextEx(m.Font, lbl, 8.6, 0.4).X
		rl.DrawTextEx(m.Font, lbl, rl.NewVector2(recR.X+(recR.Width-lw)*0.5, recR.Y+(recR.Height-8.6)*0.5), 8.6, 0.4, recTxt)
	} else {
		btnFade := 1.0 - clamp01f(m.shredExpand*1.4)
		if btnFade > 0.02 {
			chatAlpha := alphaMul * btnFade
			if !hasSel && !m.HasShot() && !m.HasAttachments() {
				chatAlpha *= 0.4
			}
			shotAlpha := alphaMul * btnFade
			if !hasSel && !m.HasShot() {
				shotAlpha *= 0.4
			}
			chatLbl := "> ЧАТ"
			if m.HasAttachments() {
				chatLbl = fmt.Sprintf("> (%d)", len(m.Attachments))
			}
			drawHubBtn(m.Font, m.shotChatBtnRect(cx, cy), chatLbl, 8.6, m.HasAttachments(), false, mouse, chatAlpha)
			selOnBoard := false
			if hasSel {
				selOnBoard = m.isClipOnBoard(m.Clips[m.selectedClipIdx])
			} else if m.HasShot() && m.HasFileOnBoard != nil {
				selOnBoard = m.HasFileOnBoard(m.ShotPath)
			}
			drawHubBtn(m.Font, m.shotBoardBtnRect(cx, cy), "ДОСКА", 8.6, selOnBoard, false, mouse, shotAlpha)
		}
	}

	// Шредер рисуется поверх, чтобы при раскрытии плавно перекрывать ЧАТ / ДОСКА
	m.drawShredderWidget(cx, cy, mouse, alphaMul)

	// 4. Панель буфера обмена и файлов
	cSub := ColMuted
	cSub.A = uint8(220 * alphaMul)
	clipTitle := fmt.Sprintf("БУФЕР (%d)", len(m.Clips))
	rl.DrawTextEx(m.Font, clipTitle, rl.NewVector2(cx-118, cy-5), 10, 0.5, cSub)

	openDirR := m.openDirBtnRect(cx, cy)
	pickDirR := m.pickDirBtnRect(cx, cy)
	drawHubBtn(m.Font, openDirR, "ПАПКА", 8.5, false, false, mouse, alphaMul)

	selPath := m.selectedFilePath()
	pickDirAlpha := alphaMul
	if selPath == "" {
		pickDirAlpha *= 0.45
	}
	drawHubBtn(m.Font, pickDirR, "ПУТЬ", 8.5, false, false, mouse, pickDirAlpha)

	togLbl := "ВЫКЛ"
	if m.WatchClipboard {
		togLbl = "ВКЛ"
	}
	drawHubBtn(m.Font, m.clipToggleBtnRect(cx, cy), togLbl, 9.5, m.WatchClipboard, false, mouse, alphaMul)
	drawHubBtn(m.Font, m.clipClearBtnRect(cx, cy), "ОЧ.", 9.5, false, false, mouse, alphaMul)

	// 5. История буфера (текст, скриншоты, файлы)
	vp := m.listViewportRect(cx, cy)
	hoveredHint := ""
	if rl.CheckCollisionPointRec(mouse, m.areaBtnRect(cx, cy)) {
		hoveredHint = "Скриншот области экрана"
	} else if rl.CheckCollisionPointRec(mouse, m.fullBtnRect(cx, cy)) {
		hoveredHint = "Скриншот всего экрана"
	} else if rl.CheckCollisionPointRec(mouse, m.recBtnRect(cx, cy)) {
		hoveredHint = "Запись экрана и звука"
	} else if rl.CheckCollisionPointRec(mouse, m.fileBtnRect(cx, cy)) {
		hoveredHint = "Выбрать файл с диска"
	} else if showRecycleBtn && rl.CheckCollisionPointRec(mouse, m.recycleBinBtnRect(cx, cy)) {
		hoveredHint = "Открыть в Корзине: " + filepath.Base(m.shredDeletedPath)
	} else if rl.CheckCollisionPointRec(mouse, openDirR) {
		if HasCustomMediaDir() {
			hoveredHint = "ЛКМ: папка ОСМ • ПКМ: папка сохранения"
		} else {
			hoveredHint = "Открыть корневую папку данных ОСМ"
		}
	} else if rl.CheckCollisionPointRec(mouse, pickDirR) {
		if selPath != "" {
			hoveredHint = "Показать в Проводнике: " + filepath.Base(selPath)
		} else {
			hoveredHint = "Выберите файл, чтобы открыть его в Проводнике"
		}
	} else if rl.CheckCollisionPointRec(mouse, m.clipToggleBtnRect(cx, cy)) {
		if m.WatchClipboard {
			hoveredHint = "Автозахват буфера: ВКЛ"
		} else {
			hoveredHint = "Автозахват буфера: ВЫКЛ"
		}
	} else if rl.CheckCollisionPointRec(mouse, m.clipClearBtnRect(cx, cy)) {
		hoveredHint = "Очистить список (файлы целы)"
	}

	uiBeginScissor(int32(vp.X)-1, int32(vp.Y)-1, int32(vp.Width)+2, int32(vp.Height)+2)
	if len(m.Clips) == 0 {
		e1 := "Буфер обмена пуст"
		e2 := "Скопируйте текст, скрин или файл"
		w1 := rl.MeasureTextEx(m.Font, e1, 10.2, 0.5).X
		w2 := rl.MeasureTextEx(m.Font, e2, 9.0, 0.4).X
		cE := ColMuted
		cE.A = uint8(180 * alphaMul)
		rl.DrawTextEx(m.Font, e1, rl.NewVector2(vp.X+(vp.Width-w1)/2, vp.Y+28), 10.2, 0.5, cE)
		rl.DrawTextEx(m.Font, e2, rl.NewVector2(vp.X+(vp.Width-w2)/2, vp.Y+45), 9.0, 0.4, cE)
	} else {
		inVP := rl.CheckCollisionPointRec(mouse, vp)
		y := vp.Y - m.Scroll.Offset
		for i, entry := range m.Clips {
			row := rl.NewRectangle(vp.X, y, vp.Width, sensClipRowH)
			if row.Y+row.Height >= vp.Y-2 && row.Y <= vp.Y+vp.Height+2 {
				isImg := entry.ImagePath != ""
				isFile := entry.FilePath != ""
				isActiveShot := i == m.selectedClipIdx
				onBoard := m.isClipOnBoard(entry)
				hover := inVP && rl.CheckCollisionPointRec(mouse, row)
				if hover {
					if isImg {
						hoveredHint = "Клик — превью • 2x — открыть • ⋮ действия"
					} else if isFile {
						hoveredHint = fmt.Sprintf("%s (%s)", filepath.Base(entry.FilePath), formatFileSize(entry.FileSize))
					} else {
						hoveredHint = truncateRunes(entry.Preview, 48)
					}
				}

				rBG := colInputBG
				rBrd := ColLine
				bA := float32(165)
				if isActiveShot {
					rBG = colSatActive
					rBrd = colBrightCyan
					bA = 230
				} else if hover {
					rBG = colSatHover
					rBrd = ColBorder
					bA = 200
				}
				rBG.A = uint8(float32(rBG.A) * alphaMul)
				rBrd.A = uint8(bA * alphaMul)
				shredRowProg := float32(0)
				if (m.shredActive || m.shredGridReversing) && m.shredGridProg > 0.005 && sameClipEntry(entry, m.shredEntry) {
					shredRowProg = clamp01f(m.shredGridProg)
					rBrd = color.RGBA{
						R: uint8(float32(rBrd.R)*(1-shredRowProg) + float32(colCloseRed.R)*shredRowProg),
						G: uint8(float32(rBrd.G)*(1-shredRowProg) + float32(colCloseRed.G)*shredRowProg),
						B: uint8(float32(rBrd.B)*(1-shredRowProg) + float32(colCloseRed.B)*shredRowProg),
						A: uint8(240 * alphaMul),
					}
				}
				rl.DrawRectangleRounded(row, 0.28, 6, rBG)

				if shredRowProg > 0.005 {
					fillW := (row.Width - 2) * shredRowProg
					fillC := color.RGBA{225, 29, 72, uint8(118 * alphaMul)}
					if fillW >= 8 {
						rl.DrawRectangleRounded(rl.NewRectangle(row.X+1, row.Y+1, fillW, row.Height-2), 0.24, 4, fillC)
					} else if fillW > 1 {
						rl.DrawRectangleRec(rl.NewRectangle(row.X+1, row.Y+1, fillW, row.Height-2), fillC)
					}
					// Квадратный цифровой край на фронте заполнения
					fx := row.X + 1 + fillW
					if fx < row.X+row.Width-4 {
						sq := float32(5.0)
						for k := 0; k < 4; k++ {
							sy := row.Y + 2 + float32(k)*5.8
							jitter := float32(math.Sin(rl.GetTime()*22.0+float64(k*2+i))) * 2.5
							sqX := fx - 2 + jitter
							if sqX >= row.X+1 && sqX+sq <= row.X+row.Width-1 {
								rl.DrawRectangleRec(
									rl.NewRectangle(sqX, sy, sq, sq),
									color.RGBA{244, 63, 94, uint8(185 * alphaMul)},
								)
							}
						}
					}
				}

				rl.DrawRectangleRoundedLinesEx(row, 0.28, 6, 1, rBrd)

				cTime := ColBorder
				if isImg {
					cTime = colBrightCyan
				} else if isFile {
					cTime = attachmentExtColor(entry.FileExt)
				}
				cTime.A = uint8(215 * alphaMul)
				rl.DrawTextEx(m.Font, entry.Time, rl.NewVector2(row.X+6, row.Y+8.5), 8.8, 0.4, cTime)

				cTxt := ColText
				if isImg {
					cTxt = colBrightCyan
				} else if isFile {
					cTxt = attachmentExtColor(entry.FileExt)
				}
				cTxt.A = uint8(235 * alphaMul)
				fitPrev := truncateToWidth(m.Font, entry.Preview, 9.4, 0.4, row.Width-64)
				rl.DrawTextEx(m.Font, fitPrev, rl.NewVector2(row.X+36, row.Y+8), 9.4, 0.4, cTxt)

				kebab := m.rowMenu.KebabRect(row, 19)
				open := m.rowMenu.IsOpen(i)

				if open {
					ease := easeOutCubic(m.rowMenu.Anim)
					drawRowActionPanel(m.rowMenu.PanelRect(kebab, 3, 19, 3, ease), alphaMul*clamp01f(ease*2))
					if ease > 0.12 {
						btnA := alphaMul * clamp01f((ease-0.12)/0.55)
						brdR := m.rowMenu.AnimSlotRect(kebab, 3, 0, 19, 3, ease)
						cpyR := m.rowMenu.AnimSlotRect(kebab, 3, 1, 19, 3, ease)
						chtR := m.rowMenu.AnimSlotRect(kebab, 3, 2, 19, 3, ease)

						drawHubBtn(m.Font, brdR, "Д", 9, onBoard, false, mouse, btnA)
						drawHubBtn(m.Font, cpyR, "К", 9, false, false, mouse, btnA)
						drawHubBtn(m.Font, chtR, ">", 9.5, false, false, mouse, btnA)

						if hover {
							switch {
							case rl.CheckCollisionPointRec(mouse, brdR):
								if onBoard {
									hoveredHint = "Д: уже на доске (клик — показать)"
								} else {
									hoveredHint = "Д: отправить на доску"
								}
							case rl.CheckCollisionPointRec(mouse, cpyR):
								if isFile || isImg {
									hoveredHint = "К: копировать файл (Ctrl+V)"
								} else {
									hoveredHint = "К: вернуть в буфер"
								}
							case rl.CheckCollisionPointRec(mouse, chtR):
								if isImg || isFile {
									hoveredHint = ">: добавить в очередь чата"
								} else {
									hoveredHint = ">: вставить текст в чат"
								}
							}
						}
					}
				}

				drawKebabBtn(kebab, open, onBoard, mouse, alphaMul)
				if hover && rl.CheckCollisionPointRec(mouse, kebab) {
					if open {
						hoveredHint = "Свернуть действия"
					} else {
						hoveredHint = "Действия: доска / копия / в чат"
					}
				}
			}
			y += sensClipRowH + sensClipRowGap
		}
	}
	rl.EndScissorMode()

	m.Scroll.Draw(m.scrollTrackRect(cx, cy), vp.Height, m.totalClipListH(), alphaMul)

	// 6. Нижняя строка статуса
	status := "Три точки — меню • Шредер — в Корзину"
	cSt := ColMuted
	switch {
	case m.shredActive:
		status = "Идёт удаление • нажмите ОТМЕНА или Esc"
		cSt = colShredAmberBright
	case m.shredDragging && hasSel:
		targetPath, willRecycle, name := shredEntryInfo(m.Clips[m.selectedClipIdx])
		if willRecycle {
			status = "ВНИМАНИЕ: " + truncateRunes(name, 20) + " уйдёт в Корзину!"
			cSt = colShredAmberBright
		} else if targetPath != "" {
			status = "Уберёт из списка (внешний файл на диске останется)"
			cSt = colBrightCyan
		} else {
			status = "Удалит запись из истории буфера"
			cSt = colShredAmber
		}
	case hoverShred:
		targetPath, willRecycle, _ := shredEntryInfo(m.Clips[m.selectedClipIdx])
		if willRecycle {
			status = "ШРЕДЕР: потяните вниз — удалит файл в Корзину!"
			cSt = colShredAmber
		} else if targetPath != "" {
			status = "ШРЕДЕР: потяните вниз — убрать из списка (файл цел)"
			cSt = ColText
		} else {
			status = "ШРЕДЕР: потяните вниз — удалить запись буфера"
			cSt = colShredAmber
		}
	case rl.GetTime() < m.statusUntil && m.statusText != "":
		status = m.statusText
		if m.statusDanger {
			cSt = colCloseRed
		} else {
			cSt = colBrightCyan
		}
	case hoveredHint != "":
		status = hoveredHint
		cSt = ColText
	}
	drawHubStatus(m.Font, cx, cy+115, status, cSt, alphaMul)
}

func (m *SensorModule) drawWindowPicker(cx, cy float32, mouse rl.Vector2, alphaMul float32) {
	title := "СЕНСОР • ВЫБОР ОКНА"
	tw := rl.MeasureTextEx(m.Font, title, 12.2, 0.5).X
	cTitle := ColBorder
	cTitle.A = uint8(255 * alphaMul)
	rl.DrawTextEx(m.Font, title, rl.NewVector2(cx-tw/2, cy-138), 12.2, 0.5, cTitle)

	drawHubBtn(m.Font, m.recWinBackBtnRect(cx, cy), "< ЗАПИСЬ", 8.8, false, false, mouse, alphaMul)
	drawHubBtn(m.Font, m.recWinPickScreenBtnRect(cx, cy), "НА ЭКРАНЕ", 8.8, true, false, mouse, alphaMul)
	drawHubBtn(m.Font, m.recWinRefreshBtnRect(cx, cy), "ОБН.", 8.8, false, false, mouse, alphaMul)

	cSub := ColMuted
	cSub.A = uint8(220 * alphaMul)
	subLbl := fmt.Sprintf("ОТКРЫТЫЕ ОКНА (%d):", len(m.recWinList))
	rl.DrawTextEx(m.Font, subLbl, rl.NewVector2(cx-118, cy-88), 9.4, 0.4, cSub)

	vp := m.recWinListViewportRect(cx, cy)
	hoveredTitle := ""

	uiBeginScissor(int32(vp.X)-1, int32(vp.Y)-1, int32(vp.Width)+2, int32(vp.Height)+2)
	if len(m.recWinList) == 0 {
		e1 := "Открытых окон не найдено"
		e2 := "Нажмите ОБН. или НА ЭКРАНЕ"
		w1 := rl.MeasureTextEx(m.Font, e1, 10.0, 0.4).X
		w2 := rl.MeasureTextEx(m.Font, e2, 9.0, 0.4).X
		cE := ColMuted
		cE.A = uint8(185 * alphaMul)
		rl.DrawTextEx(m.Font, e1, rl.NewVector2(vp.X+(vp.Width-w1)/2, vp.Y+64), 10.0, 0.4, cE)
		rl.DrawTextEx(m.Font, e2, rl.NewVector2(vp.X+(vp.Width-w2)/2, vp.Y+82), 9.0, 0.4, cE)
	} else {
		inVP := rl.CheckCollisionPointRec(mouse, vp)
		y := vp.Y - m.recWinScroll.Offset
		for _, w := range m.recWinList {
			row := rl.NewRectangle(vp.X, y, vp.Width, recWinRowH)
			if row.Y+row.Height >= vp.Y-2 && row.Y <= vp.Y+vp.Height+2 {
				selected := m.Recorder.Config.WindowHWND != 0 && m.Recorder.Config.WindowHWND == w.HWND
				hover := inVP && rl.CheckCollisionPointRec(mouse, row)
				if hover {
					hoveredTitle = w.Title
				}

				rBG := colInputBG
				rBrd := ColLine
				bA := float32(165)
				if selected {
					rBG = colSatActive
					rBrd = colBrightCyan
					bA = 235
				} else if hover {
					rBG = colSatHover
					rBrd = ColBorder
					bA = 205
				}
				rBG.A = uint8(float32(rBG.A) * alphaMul)
				rBrd.A = uint8(bA * alphaMul)
				rl.DrawRectangleRounded(row, 0.28, 6, rBG)
				rl.DrawRectangleRoundedLinesEx(row, 0.28, 6, 1, rBrd)

				dimTxt := fmt.Sprintf("%dx%d", w.W, w.H)
				dimW := rl.MeasureTextEx(m.Font, dimTxt, 8.4, 0.3).X
				cDim := ColMuted
				if selected || hover {
					cDim = colBrightCyan
				}
				cDim.A = uint8(220 * alphaMul)
				rl.DrawTextEx(m.Font, dimTxt, rl.NewVector2(row.X+row.Width-dimW-6, row.Y+8.5), 8.4, 0.3, cDim)

				maxTitleW := row.Width - dimW - 18
				fit := truncateToWidth(m.Font, w.Title, 9.4, 0.35, maxTitleW)
				cTxt := ColText
				if selected {
					cTxt = rl.White
				}
				cTxt.A = uint8(240 * alphaMul)
				rl.DrawTextEx(m.Font, fit, rl.NewVector2(row.X+7, row.Y+8), 9.4, 0.35, cTxt)
			}
			y += recWinRowH + recWinRowGap
		}
	}
	rl.EndScissorMode()

	m.recWinScroll.Draw(m.recWinScrollTrackRect(cx, cy), vp.Height, m.totalRecWinListH(), alphaMul)

	status := "Клик по окну или «НА ЭКРАНЕ»"
	cSt := ColMuted
	if rl.GetTime() < m.statusUntil && m.statusText != "" {
		status = m.statusText
		cSt = colBrightCyan
	} else if hoveredTitle != "" {
		status = hoveredTitle
		cSt = ColText
	}
	drawHubStatus(m.Font, cx, cy+115, status, cSt, alphaMul)
}

func (m *SensorModule) drawRecordTab(cx, cy float32, mouse rl.Vector2, alphaMul float32) {
	if m.recWinWarnOpen {
		m.drawWindowWarnCard(cx, cy, mouse, alphaMul)
		return
	}
	if m.recWinPickerOpen {
		m.drawWindowPicker(cx, cy, mouse, alphaMul)
		return
	}

	rec := m.Recorder
	recording := rec.IsRecording()
	counting := m.IsCountingDown()
	locked := recording || counting

	// Заголовок
	title := "СЕНСОР • ЗАПИСЬ"
	tw := rl.MeasureTextEx(m.Font, title, 12.5, 0.5).X
	cTitle := ColBorder
	if recording {
		cTitle = colCloseRed
	} else if counting {
		cTitle = colBrightCyan
	}
	cTitle.A = uint8(255 * alphaMul)
	rl.DrawTextEx(m.Font, title, rl.NewVector2(cx-tw/2, cy-138), 12.5, 0.5, cTitle)

	// Кнопка возврата
	drawHubBtn(m.Font, m.recBackBtnRect(cx, cy), "< СЕНСОР", 9.2, false, false, mouse, alphaMul)

	cfgAlpha := alphaMul
	if locked {
		cfgAlpha = alphaMul * 0.45
	}
	cLbl := ColMuted
	cLbl.A = uint8(220 * alphaMul)

	// 1. Источник: ЭКРАН / ОБЛАСТЬ / ОКНО
	regTitle := "ИСТОЧНИК: ВЕСЬ ЭКРАН"
	if rec.Config.WindowTitle != "" {
		regTitle = "ИСТОЧНИК: " + truncateRunes(rec.Config.WindowTitle, 18)
	} else if rec.Config.Region.IsArea() {
		regTitle = fmt.Sprintf("ИСТОЧНИК: ОБЛАСТЬ %dx%d", rec.Config.Region.W, rec.Config.Region.H)
	}
	rl.DrawTextEx(m.Font, regTitle, rl.NewVector2(cx-112, cy-90), 9.2, 0.4, cLbl)
	isWin := rec.Config.WindowTitle != ""
	isArea := !isWin && rec.Config.Region.IsArea()
	drawHubBtn(m.Font, m.recFullBtnRect(cx, cy), "ЭКРАН", 8.8, !isWin && !isArea, false, mouse, cfgAlpha)
	drawHubBtn(m.Font, m.recAreaBtnRect(cx, cy), "ОБЛАСТЬ", 8.8, isArea, false, mouse, cfgAlpha)
	drawHubBtn(m.Font, m.recWinBtnRect(cx, cy), "ОКНО", 8.8, isWin, false, mouse, cfgAlpha)

	// 2. FPS: 30 / 60 / Свой FPS
	rl.DrawTextEx(m.Font, fmt.Sprintf("ЧАСТОТА КАДРОВ (%d FPS):", rec.Config.FPS), rl.NewVector2(cx-112, cy-50), 9.2, 0.4, cLbl)
	drawHubBtn(m.Font, m.recFPS30BtnRect(cx, cy), "30 FPS", 8.8, rec.Config.FPS == 30, false, mouse, cfgAlpha)
	drawHubBtn(m.Font, m.recFPS60BtnRect(cx, cy), "60 FPS", 8.8, rec.Config.FPS == 60, false, mouse, cfgAlpha)

	fpsRect := m.recFPSInputRect(cx, cy)
	fpsBG := colInputBG
	fpsBG.A = uint8(230 * cfgAlpha)
	fpsBrd := ColBorder
	if m.recFPSFocused {
		fpsBrd = colBrightCyan
	}
	fpsBrd.A = uint8(220 * cfgAlpha)
	rl.DrawRectangleRounded(fpsRect, 0.28, 6, fpsBG)
	rl.DrawRectangleRoundedLinesEx(fpsRect, 0.28, 6, 1, fpsBrd)
	m.recFPSEditor.Draw(
		rl.NewRectangle(fpsRect.X+5, fpsRect.Y+3, fpsRect.Width-10, fpsRect.Height-6),
		m.Font,
		9.6,
		"Свой",
		m.recFPSFocused && !locked,
		cfgAlpha,
	)

	// 3. Качество (слева) + Звук (справа)
	resLbl := "КАЧЕСТВО:"
	if rec.Config.Region.IsArea() {
		resLbl = "КАЧЕСТВО / ОБЛАСТЬ:"
	} else if rec.Config.OutW > 0 && rec.Config.OutH > 0 {
		resLbl = fmt.Sprintf("РАЗМЕР: %dx%d", rec.Config.OutW, rec.Config.OutH)
	}
	rl.DrawTextEx(m.Font, resLbl, rl.NewVector2(cx-112, cy-10), 9.2, 0.4, cLbl)

	audioLbl := "ЗВУК: ВЫКЛ"
	switch {
	case rec.Config.RecordMic && rec.Config.RecordSys:
		audioLbl = "ЗВУК: ОБА"
	case rec.Config.RecordMic:
		audioLbl = "ЗВУК: МИК"
	case rec.Config.RecordSys:
		audioLbl = "ЗВУК: ПК"
	}
	rl.DrawTextEx(m.Font, audioLbl, rl.NewVector2(cx+56, cy-10), 9.0, 0.4, cLbl)

	noCustomW := rec.Config.OutW == 0
	drawHubBtn(m.Font, m.recQOrigBtnRect(cx, cy), "ОРИГ.", 8.5, noCustomW && rec.Config.OutH == 0, false, mouse, cfgAlpha)
	drawHubBtn(m.Font, m.recQ1440BtnRect(cx, cy), "1440p", 8.5, noCustomW && rec.Config.OutH == 1440, false, mouse, cfgAlpha)
	drawHubBtn(m.Font, m.recQ1080BtnRect(cx, cy), "1080p", 8.5, noCustomW && rec.Config.OutH == 1080, false, mouse, cfgAlpha)
	drawHubBtn(m.Font, m.recQ720BtnRect(cx, cy), "720p", 8.5, noCustomW && rec.Config.OutH == 720, false, mouse, cfgAlpha)
	drawHubBtn(m.Font, m.recQ480BtnRect(cx, cy), "480p", 8.5, noCustomW && rec.Config.OutH == 480, false, mouse, cfgAlpha)
	drawHubBtn(m.Font, m.recQ360BtnRect(cx, cy), "360p", 8.5, noCustomW && rec.Config.OutH == 360, false, mouse, cfgAlpha)

	m.drawRecordAudioSlider(cx, cy, mouse, cfgAlpha, locked)

	// Строка 4: Свой размер (слева) + Таймер задержки вкл/выкл и секунды (справа)
	inRect := m.recResInputRect(cx, cy)
	inBG := colInputBG
	inBG.A = uint8(230 * cfgAlpha)
	inBrd := ColBorder
	if m.recResFocused {
		inBrd = colBrightCyan
	}
	inBrd.A = uint8(220 * cfgAlpha)
	rl.DrawRectangleRounded(inRect, 0.28, 6, inBG)
	rl.DrawRectangleRoundedLinesEx(inRect, 0.28, 6, 1, inBrd)
	m.recResEditor.Draw(
		rl.NewRectangle(inRect.X+6, inRect.Y+3, inRect.Width-12, inRect.Height-6),
		m.Font,
		9.4,
		"ШxВ / 480p",
		m.recResFocused && !locked,
		cfgAlpha,
	)

	delTogRect := m.recDelayToggleRect(cx, cy)
	drawHubBtn(m.Font, delTogRect, "ТАЙМЕР", 8.4, rec.Config.DelayEnabled, false, mouse, cfgAlpha)

	delInRect := m.recDelayInputRect(cx, cy)
	delAlpha := cfgAlpha
	if !rec.Config.DelayEnabled && !m.recDelayFocused {
		delAlpha *= 0.55
	}
	delBG := colInputBG
	delBG.A = uint8(230 * delAlpha)
	delBrd := ColBorder
	if m.recDelayFocused {
		delBrd = colBrightCyan
	}
	delBrd.A = uint8(220 * delAlpha)
	rl.DrawRectangleRounded(delInRect, 0.28, 6, delBG)
	rl.DrawRectangleRoundedLinesEx(delInRect, 0.28, 6, 1, delBrd)
	m.recDelayEditor.Draw(
		rl.NewRectangle(delInRect.X+5, delInRect.Y+3, delInRect.Width-14, delInRect.Height-6),
		m.Font,
		9.4,
		"3",
		m.recDelayFocused && !locked,
		delAlpha,
	)
	cUnit := ColMuted
	cUnit.A = uint8(210 * delAlpha)
	rl.DrawTextEx(m.Font, "с", rl.NewVector2(delInRect.X+delInRect.Width-10, delInRect.Y+5), 9.0, 0.3, cUnit)

	// 5. Кнопка Старт / Отмена отсчёта / Стоп
	btnRect := m.recStartStopBtnRect(cx, cy)
	btnLbl := "   НАЧАТЬ ЗАПИСЬ"
	if recording {
		sec := int(rec.Elapsed().Seconds())
		btnLbl = fmt.Sprintf("   СТОП  %02d:%02d", sec/60, sec%60)
	} else if counting {
		remSec := int(math.Ceil(m.CountdownRemaining()))
		if remSec < 1 {
			remSec = 1
		}
		btnLbl = fmt.Sprintf("ОТМЕНА  (%d...)", remSec)
	}
	drawHubBtn(m.Font, btnRect, btnLbl, 10.5, recording || counting, recording, mouse, alphaMul)

	if !counting {
		lblW := rl.MeasureTextEx(m.Font, btnLbl, 10.5, 0.5).X
		iconX := btnRect.X + (btnRect.Width-lblW)*0.5
		if recording {
			sqSz := float32(7.5)
			sqY := btnRect.Y + (btnRect.Height-sqSz)*0.5
			sqCol := rl.White
			sqCol.A = uint8(245 * alphaMul)
			rl.DrawRectangleV(rl.NewVector2(iconX, sqY), rl.NewVector2(sqSz, sqSz), sqCol)
		} else {
			dotCol := colCloseRed
			dotCol.A = uint8(245 * alphaMul)
			rl.DrawCircleV(rl.NewVector2(iconX+4, btnRect.Y+btnRect.Height*0.5), 4.0, dotCol)
		}
	}

	// 6. Статус и подсказки по режимам
	saveTag := "recordings"
	if HasCustomMediaDir() {
		saveTag = filepath.Base(OSMMediaRoot()) + "/recordings"
	}
	status := rec.EncoderLabel() + " • MP4 -> " + saveTag
	cSt := ColMuted
	if rl.GetTime() < m.statusUntil && m.statusText != "" {
		status = m.statusText
		cSt = colBrightCyan
	} else if recording {
		status = "Идёт запись (" + rec.EncoderLabel() + ")..."
		cSt = colCloseRed
	} else if counting {
		status = "Подготовьте экран • клик для отмены"
		cSt = colBrightCyan
	} else if rl.CheckCollisionPointRec(mouse, m.recFullBtnRect(cx, cy)) {
		status = "Весь экран на GPU • 60 FPS и игры"
		cSt = ColText
	} else if rl.CheckCollisionPointRec(mouse, m.recAreaBtnRect(cx, cy)) {
		status = "Зона экрана на GPU • рамка вне кадра"
		cSt = ColText
	} else if rl.CheckCollisionPointRec(mouse, m.recWinBtnRect(cx, cy)) {
		status = "Окно сквозь перекрытия • игры -> ЭКРАН"
		cSt = ColText
	} else if m.recFPSFocused || rl.CheckCollisionPointRec(mouse, fpsRect) {
		status = "Свой FPS от 1 до 240 • Enter"
		cSt = ColText
	} else if m.recResFocused || rl.CheckCollisionPointRec(mouse, inRect) {
		status = "ШxВ (800x600) или высота (480p) • Enter"
		cSt = ColText
	} else if rl.CheckCollisionPointRec(mouse, delTogRect) {
		status = "Задержка перед стартом записи"
		cSt = ColText
	} else if m.recDelayFocused || rl.CheckCollisionPointRec(mouse, delInRect) {
		status = "Секунды задержки (0–30) • Enter"
		cSt = ColText
	}
	drawHubStatus(m.Font, cx, cy+115, status, cSt, alphaMul)
}

func (m *SensorModule) drawWindowWarnCard(cx, cy float32, mouse rl.Vector2, alphaMul float32) {

	title := "ЗАПИСЬ ОКНА • ПАМЯТКА"
	tw := rl.MeasureTextEx(m.Font, title, 11.8, 0.5).X
	cTitle := colBrightCyan
	cTitle.A = uint8(255 * alphaMul)
	rl.DrawTextEx(m.Font, title, rl.NewVector2(cx-tw/2, cy-136), 11.8, 0.5, cTitle)

	box := rl.NewRectangle(cx-112, cy-106, 224, 162)
	bg := colInputBG
	bg.A = uint8(240 * alphaMul)
	brd := ColBorder
	brd.A = uint8(220 * alphaMul)
	rl.DrawRectangleRounded(box, 0.14, 6, bg)
	rl.DrawRectangleRoundedLinesEx(box, 0.14, 6, 1, brd)

	lines := []struct {
		text string
		col  color.RGBA
	}{
		{"Динамический захват окна:", colBrightCyan},
		{"• Работает со всеми программами", ColText},
		{"  и браузерами без чёрного экрана", ColText},
		{"• Окно можно двигать по экрану", ColText},
		{"• Другие окна и ОСМ не попадают", ColText},
		{"  в кадр (снимает сквозь них)", ColText},
		{"", ColText},
		{"Что учесть:", color.RGBA{249, 115, 22, 255}},
		{"• Свёрнутое окно ставит запись на", ColMuted},
		{"  паузу до его разворачивания", ColMuted},
		{"• 3D-игры на 60 FPS лучше писать", ColMuted},
		{"  в режиме «ЭКРАН» (GPU ddagrab)", ColMuted},
	}

	y := box.Y + 8
	for _, ln := range lines {
		if ln.text == "" {
			y += 5
			continue
		}
		c := ln.col
		c.A = uint8(240 * alphaMul)
		rl.DrawTextEx(m.Font, ln.text, rl.NewVector2(box.X+10, y), 9.4, 0.35, c)
		y += 12.6
	}

	okBtn := rl.NewRectangle(cx-96, cy+66, 114, 24)
	backBtn := rl.NewRectangle(cx+24, cy+66, 72, 24)
	drawHubBtn(m.Font, okBtn, "ПОНЯТНО, СТАРТ", 9.2, true, false, mouse, alphaMul)
	drawHubBtn(m.Font, backBtn, "НАЗАД", 9.2, false, false, mouse, alphaMul)

	drawHubStatus(m.Font, cx, cy+115, "Кодек: "+m.Recorder.EncoderLabel(), colBrightCyan, alphaMul)
}

func parseResolutionText(s string) (int, int, bool) {
	clean := strings.TrimSpace(strings.ToLower(s))
	clean = strings.TrimRight(clean, "pр")
	clean = strings.NewReplacer("х", "x", "*", "x", "×", "x", " ", "x").Replace(clean)
	parts := strings.Split(clean, "x")
	var nums []int
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		var v int
		if _, err := fmt.Sscanf(p, "%d", &v); err == nil && v >= 64 && v <= 7680 {
			nums = append(nums, v)
		}
	}
	switch len(nums) {
	case 1:
		return 0, nums[0] &^ 1, true
	case 2:
		return nums[0] &^ 1, nums[1] &^ 1, true
	default:
		return 0, 0, false
	}
}

func (m *SensorModule) applyCustomResolution() bool {
	raw := strings.TrimSpace(m.recResEditor.String())
	if raw == "" {
		return false
	}
	w, h, ok := parseResolutionText(raw)
	if !ok {
		m.setStatus("Формат: 400x400 или 480", 2.2)
		return false
	}

	rec := m.Recorder
	if w == 0 {
		rec.Config.OutW = 0
		rec.Config.OutH = h
		m.recResEditor.SetText(fmt.Sprintf("%dp", h))
		m.setStatus(fmt.Sprintf("Качество: %dp", h), 2.0)
		return true
	}

	if rec.Config.Region.IsArea() {
		rec.Config.Region.W = w
		rec.Config.Region.H = h
		rec.Config.OutW = 0
		rec.Config.OutH = 0
		m.setStatus(fmt.Sprintf("Область: %dx%d", w, h), 2.0)
	} else {
		rec.Config.OutW = w
		rec.Config.OutH = h
		m.setStatus(fmt.Sprintf("Разрешение: %dx%d", w, h), 2.0)
	}
	m.recResEditor.SetText(fmt.Sprintf("%dx%d", w, h))
	return true
}

func (m *SensorModule) applyCustomFPS() bool {
	raw := strings.TrimSpace(m.recFPSEditor.String())
	if raw == "" {
		return false
	}
	var v int
	if _, err := fmt.Sscanf(raw, "%d", &v); err != nil || v < 1 || v > 240 {
		m.setStatus("FPS: число от 1 до 240", 2.0)
		return false
	}
	m.Recorder.Config.FPS = v
	m.recFPSEditor.SetText(fmt.Sprintf("%d", v))
	m.setStatus(fmt.Sprintf("Частота кадров: %d FPS", v), 1.8)
	return true
}

func (m *SensorModule) applyCustomDelay() bool {
	raw := strings.TrimSpace(strings.TrimRight(strings.ToLower(m.recDelayEditor.String()), "сs"))
	if raw == "" {
		return false
	}
	var v int
	if _, err := fmt.Sscanf(raw, "%d", &v); err != nil || v < 0 || v > 30 {
		m.setStatus("Задержка: число от 0 до 30 сек", 2.0)
		return false
	}
	if v == 0 {
		m.Recorder.Config.DelayEnabled = false
		m.Recorder.Config.DelaySec = 0
		m.recDelayEditor.SetText("0")
		m.setStatus("Задержка: ВЫКЛ", 1.8)
		return true
	}
	m.Recorder.Config.DelaySec = v
	m.Recorder.Config.DelayEnabled = true
	m.recDelayEditor.SetText(fmt.Sprintf("%d", v))
	m.setStatus(fmt.Sprintf("Задержка: %d сек", v), 1.8)
	return true
}

func (m *SensorModule) drawRecordAudioSlider(cx, cy float32, mouse rl.Vector2, alphaMul float32, recording bool) {
	modeIdx := m.recAudioModeIndex()
	y0 := m.recAudioStopY(cy, 0)
	y3 := m.recAudioStopY(cy, 3)
	trackX := cx + 63

	targetY := float32(6 + modeIdx*13)
	if m.recAudioDragging && !recording {
		my := mouse.Y - cy
		if my < 6 {
			my = 6
		} else if my > 45 {
			my = 45
		}
		targetY = my*0.55 + targetY*0.45
	}

	targetH := float32(0)
	if modeIdx == 1 {
		targetH = 13.0
	}

	if !m.recAudioInit {
		m.recAudioThumbY = targetY
		m.recAudioThumbH = targetH
		m.recAudioInit = true
	} else {
		dt := rl.GetFrameTime()
		if dt > 0.05 {
			dt = 0.05
		}
		k := dt * 16.0
		if k > 1 {
			k = 1
		}
		m.recAudioThumbY += (targetY - m.recAudioThumbY) * k
		m.recAudioThumbH += (targetH - m.recAudioThumbH) * k
	}

	trackCol := ColLine
	trackCol.A = uint8(190 * alphaMul)
	rl.DrawLineEx(rl.NewVector2(trackX, y0), rl.NewVector2(trackX, y3), 1.6, trackCol)

	labels := [4]string{"ПК", "ОБА", "МИК", "ВЫКЛ"}
	sliderRect := m.recAudioSliderRect(cx, cy)
	inSlider := !recording && rl.CheckCollisionPointRec(mouse, sliderRect)

	for i := 0; i < 4; i++ {
		sy := m.recAudioStopY(cy, i)
		isSecondary := i == 1 || i == 3
		isSelected := modeIdx == i
		isCovered := modeIdx == 1 && (i == 0 || i == 1 || i == 2)
		isHovered := inSlider && mouse.Y >= sy-6.5 && mouse.Y <= sy+6.5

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
		rl.DrawTextEx(m.Font, labels[i], rl.NewVector2(lineEnd+3, sy-fontSize*0.5), fontSize, 0.4, txtCol)
	}

	thumbCol := colBrightCyan
	if modeIdx == 3 {
		thumbCol = colCloseRed
	}
	thumbCol.A = uint8(245 * alphaMul)

	r := float32(3.4)
	absThumbY := cy + m.recAudioThumbY
	if m.recAudioThumbH <= 0.5 {
		rl.DrawCircleV(rl.NewVector2(trackX, absThumbY), r, thumbCol)
	} else {
		topY := absThumbY - m.recAudioThumbH
		botY := absThumbY + m.recAudioThumbH
		rl.DrawRectangleV(rl.NewVector2(trackX-r, topY), rl.NewVector2(r*2, botY-topY), thumbCol)
		rl.DrawCircleV(rl.NewVector2(trackX, topY), r, thumbCol)
		rl.DrawCircleV(rl.NewVector2(trackX, botY), r, thumbCol)
	}
}

func drawShredDocMiniIcon(entry ClipEntry, docX, docY, docW, docH float32, alphaMul float32) {
	icCol := color.RGBA{6, 18, 36, uint8(230 * alphaMul)}
	cx := docX + docW*0.5
	cy := docY + docH*0.54

	switch {
	case entry.FilePath != "" && IsVideoFile(entry.FilePath):
		// Маленький треугольник Play
		rl.DrawTriangle(
			rl.NewVector2(cx-2.4, cy-3.2),
			rl.NewVector2(cx-2.4, cy+3.2),
			rl.NewVector2(cx+3.2, cy),
			icCol,
		)
	case entry.ImagePath != "":
		// Мини-рамка фото с «горкой»
		rl.DrawRectangleLinesEx(rl.NewRectangle(docX+2.6, docY+3.5, docW-5.2, docH-6.5), 1.0, icCol)
		rl.DrawTriangle(
			rl.NewVector2(docX+4.0, docY+docH-3.6),
			rl.NewVector2(cx+0.8, docY+docH-3.6),
			rl.NewVector2(docX+6.5, cy-0.5),
			icCol,
		)
		rl.DrawCircleV(rl.NewVector2(docX+docW-4.8, docY+5.8), 1.1, icCol)
	case entry.FilePath != "" && isVoiceAudioFile(ChatAttachment{Path: entry.FilePath, Ext: entry.FileExt}):
		// Эквалайзер из 3 полосок
		rl.DrawLineEx(rl.NewVector2(cx-3.0, cy-1.8), rl.NewVector2(cx-3.0, cy+2.8), 1.3, icCol)
		rl.DrawLineEx(rl.NewVector2(cx, cy-3.4), rl.NewVector2(cx, cy+3.2), 1.3, icCol)
		rl.DrawLineEx(rl.NewVector2(cx+3.0, cy-1.4), rl.NewVector2(cx+3.0, cy+2.6), 1.3, icCol)
	default:
		// Обычный документ / текст — три строчки
		rl.DrawLineEx(rl.NewVector2(docX+2.6, docY+4.5), rl.NewVector2(docX+docW-2.6, docY+4.5), 1.1, icCol)
		rl.DrawLineEx(rl.NewVector2(docX+2.6, docY+8.0), rl.NewVector2(docX+docW-2.6, docY+8.0), 1.1, icCol)
		rl.DrawLineEx(rl.NewVector2(docX+2.6, docY+11.5), rl.NewVector2(docX+docW-4.4, docY+11.5), 1.1, icCol)
	}
}

func drawRoundedRectGlint(r rl.Rectangle, phase, tailFrac float32, alphaMul float32) {
	inset := float32(1.0)
	x0, y0 := r.X+inset, r.Y+inset
	w, h := r.Width-inset*2, r.Height-inset*2
	if w <= 4 || h <= 4 {
		return
	}
	perim := 2.0 * (w + h)
	ptAt := func(dist float32) rl.Vector2 {
		d := float32(math.Mod(float64(dist), float64(perim)))
		if d < 0 {
			d += perim
		}
		switch {
		case d < w:
			return rl.NewVector2(x0+d, y0)
		case d < w+h:
			return rl.NewVector2(x0+w, y0+(d-w))
		case d < 2*w+h:
			return rl.NewVector2(x0+w-(d-w-h), y0+h)
		default:
			return rl.NewVector2(x0, y0+h-(d-2*w-h))
		}
	}

	const segs = 14
	for s := 0; s < segs; s++ {
		t0 := float32(s) / float32(segs)
		t1 := float32(s+1) / float32(segs)
		p0 := ptAt((phase - tailFrac*(1.0-t0)) * perim)
		p1 := ptAt((phase - tailFrac*(1.0-t1)) * perim)

		// Плавный градиент: алый хвост -> янтарь -> яркий тёпло-белый нос блика
		var c color.RGBA
		if t1 < 0.65 {
			k := t1 / 0.65
			c = color.RGBA{
				R: uint8(244 + 1*k),
				G: uint8(63 + 95*k),
				B: uint8(94 - 83*k),
				A: uint8(230 * t1 * t1 * alphaMul),
			}
		} else {
			k := (t1 - 0.65) / 0.35
			c = color.RGBA{
				R: 255,
				G: uint8(158 + 85*k),
				B: uint8(11 + 195*k),
				A: uint8(250 * t1 * alphaMul),
			}
		}
		rl.DrawLineEx(p0, p1, 1.1+t1*1.1, c)
	}
}

func (m *SensorModule) drawPreviewShredOverlay(pBox rl.Rectangle, alphaMul float32) {
	innerX := pBox.X + 2
	innerY := pBox.Y + 2
	innerW := pBox.Width - 4
	innerH := pBox.Height - 4
	if innerW <= 4 || innerH <= 4 {
		return
	}

	total := shredGridCols * shredGridRows
	if len(m.shredGridOrder) != total {
		m.initShredGridOrder()
	}

	cellW := innerW / float32(shredGridCols)
	cellH := innerH / float32(shredGridRows)

	uiBeginScissor(int32(innerX), int32(innerY), int32(innerW), int32(innerH))

	// Неперекрывающаяся сетка красных квадратов
	for rank, cellIdx := range m.shredGridOrder {
		t0 := (float32(rank) / float32(total)) * 0.88
		age := clamp01f((m.shredGridProg - t0) / 0.12)
		if age <= 0 {
			continue
		}
		col := cellIdx % shredGridCols
		row := cellIdx / shredGridCols
		cx := innerX + float32(col)*cellW
		cy := innerY + float32(row)*cellH

		// Небольшой оттеночный разброс ячеек для живой «мозаики»
		shade := uint8((cellIdx * 29) % 30)
		baseR := uint8(112 + shade)
		baseG := uint8(16 + shade/5)
		baseB := uint8(34 + shade/3)
		if m.shredDeletedScreen {
			baseR = uint8(82 + shade/2)
			baseG = uint8(12 + shade/6)
			baseB = uint8(26 + shade/4)
		}
		fillC := color.RGBA{baseR, baseG, baseB, uint8(242 * age * alphaMul)}
		rl.DrawRectangleRec(rl.NewRectangle(cx, cy, cellW+0.6, cellH+0.6), fillC)

		// Короткая яркая вспышка контура в момент появления квадрата
		if !m.shredDeletedScreen && age < 0.85 {
			flash := (1.0 - age/0.85) * alphaMul
			brdC := color.RGBA{251, 113, 133, uint8(220 * flash)}
			rl.DrawRectangleLinesEx(rl.NewRectangle(cx+0.5, cy+0.5, cellW-0.5, cellH-0.5), 1.0, brdC)
		}
	}

	// Финальный экран после сборки всех квадратов: большой треугольник с «!» и «ФАЙЛ УДАЛЁН»
	if m.shredDeletedScreen {
		f := easeOutCubic(m.shredDeletedFade) * alphaMul
		cx := innerX + innerW*0.5
		triTopY := innerY + 8
		triBotY := innerY + 41
		triHalfW := float32(19.0)

		topPt := rl.NewVector2(cx, triTopY)
		leftPt := rl.NewVector2(cx-triHalfW, triBotY)
		rightPt := rl.NewVector2(cx+triHalfW, triBotY)

		rl.DrawTriangle(topPt, leftPt, rightPt, color.RGBA{44, 10, 18, uint8(225 * f)})
		triBrd := colShredAmberBright
		triBrd.A = uint8(250 * f)
		rl.DrawLineEx(topPt, leftPt, 2.0, triBrd)
		rl.DrawLineEx(leftPt, rightPt, 2.0, triBrd)
		rl.DrawLineEx(rightPt, topPt, 2.0, triBrd)
		rl.DrawCircleV(topPt, 1.0, triBrd)
		rl.DrawCircleV(leftPt, 1.0, triBrd)
		rl.DrawCircleV(rightPt, 1.0, triBrd)

		// Восклицательный знак внутри треугольника
		rl.DrawLineEx(rl.NewVector2(cx, triTopY+11), rl.NewVector2(cx, triBotY-10), 2.4, triBrd)
		rl.DrawCircleV(rl.NewVector2(cx, triBotY-5.5), 1.5, triBrd)

		lbl := "УБРАНО ИЗ СПИСКА"
		if m.shredDeletedRecycled {
			lbl = "ФАЙЛ В КОРЗИНЕ"
		}
		lw := rl.MeasureTextEx(m.Font, lbl, 9.6, 0.45).X
		cLbl := rl.White
		cLbl.A = uint8(248 * f)
		rl.DrawTextEx(m.Font, lbl, rl.NewVector2(cx-lw*0.5, triBotY+5), 9.6, 0.45, cLbl)
	}

	rl.EndScissorMode()
}

func (m *SensorModule) drawShredderWidget(cx, cy float32, mouse rl.Vector2, alphaMul float32) {
	r := m.shredderAnimRect(cx, cy)
	hasSel := m.selectedClipIdx >= 0 && m.selectedClipIdx < len(m.Clips)
	hover := rl.CheckCollisionPointRec(mouse, r)
	now := rl.GetTime()

	effAlpha := alphaMul
	if !hasSel && !m.shredActive && len(m.shredParticles) == 0 && m.shredCancelAnim <= 0 {
		effAlpha *= 0.35
	}

	hotZone := m.shredActive || (m.shredDragging && m.shredProgress >= 0.62)
	isEngaged := m.shredActive || m.shredDragging || (hasSel && (hover || m.shredExpand > 0.08))

	// Корпус шредера остаётся на месте, но слегка вибрирует при работе
	vibX, vibY := float32(0), float32(0)
	if m.shredActive {
		vibX = float32(math.Sin(now*96.0)) * 0.9
		vibY = float32(math.Cos(now*132.0)) * 0.45
	} else if m.shredDragging && m.shredProgress >= 0.62 {
		vibX = float32(math.Sin(now*64.0)) * 0.55
	}

	// Фон и красная обводка опасной области (с бегущим градиентным бликом)
	bg := colInputBG
	bg.A = uint8(244 * effAlpha)
	brd := ColLine
	if isEngaged {
		brd = colCloseRed
		bg = color.RGBA{18, 10, 18, uint8(246 * effAlpha)}
	}
	brd.A = uint8(225 * effAlpha)
	rl.DrawRectangleRounded(r, 0.16, 6, bg)
	rl.DrawRectangleRoundedLinesEx(r, 0.16, 6, 1.1, brd)

	if isEngaged {
		speed := 0.32
		tail := float32(0.18)
		if m.shredActive || hotZone {
			speed = 0.95
			tail = 0.24
		}
		phase := float32(math.Mod(now*speed, 1.0))
		drawRoundedRectGlint(r, phase, tail, effAlpha)
	}

	// Верхняя янтарная кнопка ОТМЕНА (появляется в расширенной шапке во время резки)
	if m.shredActive && m.shredExpand > 0.45 {
		cBtn := m.shredCancelBtnRect(r)
		cHot := rl.CheckCollisionPointRec(mouse, cBtn)
		cA := alphaMul * clamp01f((m.shredExpand-0.45)/0.55)

		cBG := color.RGBA{50, 30, 6, uint8(240 * cA)}
		if cHot {
			cBG = color.RGBA{96, 56, 8, uint8(248 * cA)}
		}
		cBrd := colShredAmber
		if cHot {
			cBrd = colShredAmberBright
		}
		cBrd.A = uint8(245 * cA)
		rl.DrawRectangleRounded(cBtn, 0.32, 4, cBG)

		// Сжимающийся прогрессбар оставшегося времени отмены
		remW := (cBtn.Width - 2) * (1.0 - clamp01f(m.shredAnim))
		if remW > 1.5 {
			pFill := colShredAmber
			pFill.A = uint8(85 * cA)
			rl.DrawRectangleRounded(rl.NewRectangle(cBtn.X+1, cBtn.Y+1, remW, cBtn.Height-2), 0.25, 4, pFill)
		}
		rl.DrawRectangleRoundedLinesEx(cBtn, 0.32, 4, 1.0, cBrd)

		lbl := "ОТМЕНА"
		tw := rl.MeasureTextEx(m.Font, lbl, 7.8, 0.35).X
		tCol := colShredAmberBright
		if cHot {
			tCol = rl.White
		}
		tCol.A = uint8(250 * cA)
		rl.DrawTextEx(m.Font, lbl, rl.NewVector2(cBtn.X+(cBtn.Width-tw)*0.5, cBtn.Y+3.5), 7.8, 0.35, tCol)
	}

	// Якорь корпуса шредера привязан к нижнему краю контейнера — сам механизм не прыгает при раскрытии
	midX := r.X + r.Width*0.5
	bodyW := float32(42)
	bodyH := float32(12)
	bodyX := midX - bodyW*0.5 + vibX
	bodyY := r.Y + r.Height - 24 + vibY
	slotW := float32(30)
	slotX := midX - slotW*0.5 + vibX
	slotY := bodyY + 3.2

	// Подсказка направляющими шевронами вниз, когда блок раскрыт, но файл ещё не тянут
	if hasSel && !m.shredActive && !m.shredDragging && m.shredExpand > 0.55 {
		chevA := (m.shredExpand - 0.55) / 0.45 * effAlpha
		for k := 0; k < 2; k++ {
			cyOff := float32(math.Mod(now*16.0+float64(k)*5.5, 11.0))
			chy := r.Y + 23 + cyOff
			if chy < bodyY-2 {
				fade := float32(math.Sin(float64(cyOff/11.0)*math.Pi)) * chevA
				cc := colBrightCyan
				cc.A = uint8(165 * fade)
				rl.DrawLineEx(rl.NewVector2(midX-4, chy-2), rl.NewVector2(midX, chy+1), 1.1, cc)
				rl.DrawLineEx(rl.NewVector2(midX, chy+1), rl.NewVector2(midX+4, chy-2), 1.1, cc)
			}
		}
	}

	// --- СЛОЙ 1: Задняя/верхняя грань корпуса шредера + тёмный горизонтальный разрез ---
	topLipBG := color.RGBA{18, 42, 72, uint8(248 * effAlpha)}
	bodyBrd := ColBorder
	if hotZone {
		bodyBrd = colBrightCyan
	}
	bodyBrd.A = uint8(235 * effAlpha)
	rl.DrawRectangleRounded(rl.NewRectangle(bodyX, bodyY, bodyW, 6.2), 0.35, 4, topLipBG)
	rl.DrawLineEx(rl.NewVector2(bodyX+2, bodyY), rl.NewVector2(bodyX+bodyW-2, bodyY), 1.0, bodyBrd)
	rl.DrawRectangleRounded(rl.NewRectangle(slotX, slotY, slotW, 3.0), 0.5, 4, color.RGBA{2, 6, 14, uint8(255 * effAlpha)})

	// --- СЛОЙ 2: Голубой документ, честно входящий внутрь горизонтального разреза ---
	showDoc := (hasSel && !m.shredActive) || m.shredActive || m.shredCancelAnim > 0
	if showDoc {
		docW := float32(15)
		docH := float32(15)
		docX := midX - docW*0.5

		startTop := r.Y + 5
		endTop := slotY - docH*0.52
		docY := startTop + (endTop-startTop)*m.shredProgress

		if m.shredActive {
			// Бесшовный старт из точки отпускания + плавное ускорение к концу + мелкая дрожь
			eased := m.shredAnim*0.32 + m.shredAnim*m.shredAnim*0.68
			stutter := float32(math.Sin(float64(m.shredAnim)*math.Pi*14.0)) * 0.014
			feedP := clamp01f(eased + stutter)
			startY := slotY + m.shredStartDocOff
			targetY := slotY + 2.5
			docY = startY + (targetY-startY)*feedP
			docX += float32(math.Sin(now*115.0)) * 1.1
		} else if m.shredCancelAnim > 0 {
			bounce := float32(math.Sin(float64(m.shredCancelAnim)*math.Pi)) * 3.5
			docY = startTop - bounce
		} else if m.shredDragging && m.shredProgress >= 0.62 {
			docX += float32(math.Sin(now*85.0)) * 0.7
		}

		// Обрезаем документ строго внутри горизонтальной прорези (до передней губы щели)
		clipTop := r.Y + 1
		if m.shredActive && m.shredExpand > 0.45 {
			clipTop = r.Y + 20
		}
		clipH := (slotY + 1.8) - clipTop
		if clipH > 2 {
			uiBeginScissor(int32(r.X)+1, int32(clipTop), int32(r.Width)-2, int32(clipH))
			docTopC := color.RGBA{140, 220, 255, uint8(245 * effAlpha)}
			docBotC := color.RGBA{14, 155, 225, uint8(245 * effAlpha)}
			rl.DrawRectangleGradientV(int32(docX), int32(docY), int32(docW), int32(docH), docTopC, docBotC)
			rl.DrawRectangleLinesEx(
				rl.NewRectangle(docX, docY, docW, docH),
				1.0,
				color.RGBA{186, 230, 253, uint8(220 * effAlpha)},
			)

			var docEntry ClipEntry
			if m.shredActive {
				docEntry = m.shredEntry
			} else if hasSel {
				docEntry = m.Clips[m.selectedClipIdx]
			}
			drawShredDocMiniIcon(docEntry, docX, docY, docW, docH, effAlpha)
			rl.EndScissorMode()
		}
	}

	// --- СЛОЙ 3: Передняя нижняя стенка корпуса, сияние щели, боковые ножи и голубые частицы ---
	sideOffset := float32(0)
	if m.shredActive {
		sideOffset = 2.0 + float32(math.Sin(now*74.0))*3.4
	} else if hotZone {
		sideOffset = 1.6 + float32(math.Sin(now*44.0))*1.4
	} else if hasSel && hover {
		sideOffset = 1.6
	}

	jawW := float32(4.5)
	jawH := float32(7.0)
	jawY := bodyY + (bodyH-jawH)*0.5
	leftJawX := bodyX - jawW - 2.0 - sideOffset
	rightJawX := bodyX + bodyW + 2.0 + sideOffset

	rodCol := ColBorder
	rodCol.A = uint8(170 * effAlpha)
	jawCol := colBrightCyan
	jawCol.A = uint8(240 * effAlpha)

	rl.DrawLineEx(rl.NewVector2(leftJawX+jawW, bodyY+bodyH*0.5), rl.NewVector2(bodyX, bodyY+bodyH*0.5), 1.4, rodCol)
	rl.DrawLineEx(rl.NewVector2(bodyX+bodyW, bodyY+bodyH*0.5), rl.NewVector2(rightJawX, bodyY+bodyH*0.5), 1.4, rodCol)
	rl.DrawRectangleRounded(rl.NewRectangle(leftJawX, jawY, jawW, jawH), 0.35, 4, jawCol)
	rl.DrawRectangleRounded(rl.NewRectangle(rightJawX, jawY, jawW, jawH), 0.35, 4, jawCol)

	// Передняя стенка шредера (перекрывает низ щели и создаёт глубину)
	frontY := bodyY + 5.0
	frontH := bodyH - 5.0
	frontTopC := color.RGBA{18, 44, 76, uint8(250 * effAlpha)}
	frontBotC := color.RGBA{9, 22, 42, uint8(250 * effAlpha)}
	rl.DrawRectangleGradientV(int32(bodyX), int32(frontY), int32(bodyW), int32(frontH), frontTopC, frontBotC)
	rl.DrawRectangleRoundedLinesEx(rl.NewRectangle(bodyX, bodyY, bodyW, bodyH), 0.30, 4, 1.0, bodyBrd)

	// Циановый блик резака по нижней кромке прорези
	slotGlow := color.RGBA{125, 211, 252, uint8(175 * effAlpha)}
	if m.shredActive {
		slotGlow.A = uint8((190 + 60*math.Sin(now*38.0)) * float64(alphaMul))
	}
	rl.DrawLineEx(rl.NewVector2(slotX+1, slotY+2.0), rl.NewVector2(slotX+slotW-1, slotY+2.0), 1.1, slotGlow)

	// Быстро бегающие влево-вправо голубые зубцы
	toothShift := float32(0)
	if m.shredActive {
		toothShift = float32(math.Sin(now*90.0)) * 3.0
	} else if hotZone {
		toothShift = float32(math.Sin(now*50.0)) * 1.2
	}
	toothCol := colBrightCyan
	if m.shredActive {
		toothCol = color.RGBA{186, 230, 253, 255}
	}
	toothCol.A = uint8(225 * effAlpha)
	teethY := bodyY + 8.6
	for k := 0; k < 5; k++ {
		tx := slotX + 3.5 + float32(k)*5.6 + toothShift
		if tx >= bodyX+2 && tx <= bodyX+bodyW-3.5 {
			rl.DrawLineEx(rl.NewVector2(tx, teethY), rl.NewVector2(tx+1.8, teethY), 1.6, toothCol)
		}
	}

	// Голубые частицы, вылетающие снизу и плавно растворяющиеся
	for _, p := range m.shredParticles {
		ratio := clamp01f(p.life / p.maxLife)
		c := p.col
		c.A = uint8(240 * ratio * alphaMul)
		rl.DrawRectangleV(rl.NewVector2(r.X+p.x, r.Y+r.Height+p.y), rl.NewVector2(p.w, p.h), c)
	}

	// Подпись внизу контейнера (скрывается, пока сыпятся частицы)
	if !m.shredActive && len(m.shredParticles) == 0 {
		lbl := ""
		lblCol := ColBorder
		switch {
		case m.shredDragging && m.shredProgress >= 0.62:
			lbl = "ОТПУСТИ!"
			lblCol = colShredAmberBright
		case hasSel && hover:
			_, willRecycle, _ := shredEntryInfo(m.Clips[m.selectedClipIdx])
			if willRecycle {
				lbl = "В КОРЗИНУ"
				lblCol = colShredAmber
			} else {
				lbl = "УБРАТЬ"
				lblCol = colBrightCyan
			}
		case hasSel:
			lbl = "УДАЛИТЬ"
			lblCol = ColBorder
		}
		if lbl != "" {
			fs := float32(7.4)
			tw := rl.MeasureTextEx(m.Font, lbl, fs, 0.3).X
			lblCol.A = uint8(230 * effAlpha)
			rl.DrawTextEx(m.Font, lbl, rl.NewVector2(midX-tw*0.5, r.Y+r.Height-10), fs, 0.3, lblCol)
		}
	}
}

func (m *SensorModule) drawTextPreview(pBox rl.Rectangle, alphaMul float32) {
	padX := float32(6)
	padY := float32(5)
	viewH := pBox.Height - padY*2

	uiBeginScissor(int32(pBox.X)+4, int32(pBox.Y)+4, int32(pBox.Width)-11, int32(pBox.Height)-8)
	cTxt := ColText
	cTxt.A = uint8(230 * alphaMul)

	y := pBox.Y + padY - m.previewScroll.Offset
	for _, line := range m.previewLines {
		if y+previewLineH >= pBox.Y+2 && y <= pBox.Y+pBox.Height-2 {
			rl.DrawTextEx(m.Font, line, rl.NewVector2(pBox.X+padX, y), previewFontSize, 0.35, cTxt)
		}
		y += previewLineH
	}
	rl.EndScissorMode()

	contentH := float32(len(m.previewLines)) * previewLineH
	m.previewScroll.Draw(m.previewScrollTrackRect(pBox), viewH, contentH, alphaMul)
}
