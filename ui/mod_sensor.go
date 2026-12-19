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
	pickedCh   chan []string
	dialogBusy int32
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

	statusText  string
	statusUntil float64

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
	HasFileOnBoard func(path string) bool
	HasTextOnBoard func(text string) bool
	OnPlayAudio           func(path string)
	OnFileDeleted func(path string)

	ActiveTab        string // "" = СЕНСОР, "record" = ЗАПИСЬ
	Recorder         *ScreenRecorder
	recResEditor     TextInput
	recResFocused    bool
	recFPSEditor     TextInput
	recFPSFocused    bool
	recDelayEditor   TextInput
	recDelayFocused  bool
	recCountdownEnd  float64
	recWinPickerOpen bool
	recWinWarnOpen  bool
	recWinWarnShown bool

	recWinList       []WindowInfo
	recWinScroll     ListScrollbar
	recWinRefreshAccum float32

	recAudioDragging bool
	recAudioThumbY   float32
	recAudioThumbH   float32
	recAudioInit     bool

	clipsSavePath   string
	selectedClipIdx int
	lastClickIdx    int
	lastClickAt     float64

	shredDragging bool
	shredProgress float32 // 0.0 (сверху) .. 1.0 (в шредере)
	shredEatAnim  float32 // >0 во время анимации поглощения и вибрации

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

func isManagedOSMFile(path string) bool {
	if path == "" {
		return false
	}
	clean := strings.ToLower(filepath.Clean(path))
	subs := []string{"recordings", "sensor_shots", "voice_msgs", "board_shots"}
	roots := []string{OSMMediaRoot(), OSMDataRoot(), defaultOSMDataRoot()}
	for _, root := range roots {
		if root == "" {
			continue
		}
		for _, sub := range subs {
			dir := strings.ToLower(filepath.Clean(filepath.Join(root, sub)))
			if strings.HasPrefix(clean, dir+string(os.PathSeparator)) {
				return true
			}
		}
	}
	return false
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

func (m *SensorModule) shredSelectedClip() {
	if m.selectedClipIdx < 0 || m.selectedClipIdx >= len(m.Clips) {
		return
	}
	entry := m.Clips[m.selectedClipIdx]
	targetPath := entry.FilePath
	if targetPath == "" {
		targetPath = entry.ImagePath
	}

	m.Clips = append(m.Clips[:m.selectedClipIdx], m.Clips[m.selectedClipIdx+1:]...)
	m.saveClips()
	m.selectedClipIdx = -1
	m.ClearScreenshot()

	if targetPath != "" {
		for i := len(m.Attachments) - 1; i >= 0; i-- {
			if strings.EqualFold(m.Attachments[i].Path, targetPath) {
				m.Attachments = append(m.Attachments[:i], m.Attachments[i+1:]...)
			}
		}
	}

	deletedFromDisk := false
	removeErr := false
	if isManagedOSMFile(targetPath) {
		if err := os.Remove(targetPath); err == nil {
			deletedFromDisk = true
		} else if !os.IsNotExist(err) {
			removeErr = true
		}
	}

	if targetPath != "" && m.OnFileDeleted != nil {
		m.OnFileDeleted(targetPath)
	}

	switch {
	case removeErr:
		m.setStatus("Убрано из списка (файл занят)", 2.2)
	case deletedFromDisk:
		m.setStatus("Удалено с диска и из списка", 2.2)
	case targetPath != "":
		m.setStatus("Убрано из списка (внешний файл цел)", 2.2)
	default:
		m.setStatus("Убрано из истории буфера", 2.0)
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

func probeImageSize(path string) (int, int) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return 0, 0
	}
	return cfg.Width, cfg.Height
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
func (m *SensorModule) shredderBoxRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+50, cy-65, 74, 47)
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

	// Перетаскивание иконки файла в Шредер
	shredR := m.shredderBoxRect(cx, cy)
	hasSelected := m.selectedClipIdx >= 0 && m.selectedClipIdx < len(m.Clips)
	if hasSelected {
		if rl.IsMouseButtonPressed(rl.MouseButtonLeft) && rl.CheckCollisionPointRec(mouse, shredR) {
			m.shredDragging = true
			return true
		}
		if m.shredDragging {
			topY := shredR.Y + 11
			botY := shredR.Y + shredR.Height - 10
			if rl.IsMouseButtonDown(rl.MouseButtonLeft) {
				p := (mouse.Y - topY) / (botY - topY)
				if p < 0 {
					p = 0
				} else if p > 1 {
					p = 1
				}
				m.shredProgress = p
				return true
			}
			m.shredDragging = false
			if m.shredProgress >= 0.78 {
				m.shredEatAnim = 1.0
				m.shredSelectedClip()
			}
			return true
		}
	} else {
		m.shredDragging = false
	}

	if rl.IsMouseButtonPressed(rl.MouseButtonRight) {
		if rl.CheckCollisionPointRec(mouse, m.openDirBtnRect(cx, cy)) {
			if err := OpenFolderInExplorer(OSMMediaRoot()); err != nil {
				m.setStatus("Не удалось открыть папку", 2.0)
			} else {
				m.setStatus("Открыта папка сохранения", 2.0)
			}
			return true
		}
		if rl.CheckCollisionPointRec(mouse, m.pickDirBtnRect(cx, cy)) {
			if HasCustomMediaDir() {
				_ = SetOSMMediaDir("")
				m.setStatus("Папка сохранения: по умолчанию", 2.2)
			} else {
				m.setStatus("Уже используется папка по умолчанию", 1.8)
			}
			return true
		}
	}

	if !rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
		return false
	}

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
		m.ActiveTab = "record"
		m.recWinPickerOpen = false
		return true

	case rl.CheckCollisionPointRec(mouse, m.fileBtnRect(cx, cy)):
		m.OpenFilePicker()
		return true

	case (hasSelected || m.HasShot() || m.HasAttachments()) && rl.CheckCollisionPointRec(mouse, m.shotChatBtnRect(cx, cy)):
		m.sendSelectedToChat()
		return true

	case (hasSelected || m.HasShot()) && rl.CheckCollisionPointRec(mouse, m.shotBoardBtnRect(cx, cy)):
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
		if err := OpenFolderInExplorer(OSMDataRoot()); err != nil {
			m.setStatus("Не удалось открыть папку ОСМ", 2.0)
		} else {
			m.setStatus("Открыта папка данных ОСМ", 2.0)
		}
		return true

	case rl.CheckCollisionPointRec(mouse, m.pickDirBtnRect(cx, cy)):
		m.OpenSaveDirPicker()
		return true

	case rl.CheckCollisionPointRec(mouse, m.clipToggleBtnRect(cx, cy)):
		m.WatchClipboard = !m.WatchClipboard
		if m.WatchClipboard {
			m.clipInitDone = false
			m.setStatus("Мониторинг буфера: ВКЛ", 1.8)
		} else {
			m.setStatus("Мониторинг буфера: ВЫКЛ", 1.8)
		}
		return true

	case rl.CheckCollisionPointRec(mouse, m.clipClearBtnRect(cx, cy)):
		m.rowMenu.Close()
		m.Clips = nil
		m.selectedClipIdx = -1
		m.ClearScreenshot()
		m.saveClips()
		m.Scroll.Offset = 0
		m.lastClipText = ""
		m.setStatus("История буфера очищена", 1.8)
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
				if m.lastClickIdx == i && now-m.lastClickAt <= 0.35 {
					m.openClip(i)
					m.lastClickIdx = -1
				} else {
					m.selectClip(i)
					m.lastClickIdx = i
					m.lastClickAt = now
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
		return true
	}

	if rl.CheckCollisionPointRec(mouse, m.recStartStopBtnRect(cx, cy)) {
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
			m.setStatus(fmt.Sprintf("Задержка: %d сек", rec.Config.DelaySec), 1.8)
		} else {
			m.setStatus("Задержка: ВЫКЛ", 1.8)
		}
		return true

	case rl.CheckCollisionPointRec(mouse, m.recFPS30BtnRect(cx, cy)):
		rec.Config.FPS = 30
		m.recFPSEditor.SetText("")
		return true

	case rl.CheckCollisionPointRec(mouse, m.recFPS60BtnRect(cx, cy)):
		rec.Config.FPS = 60
		m.recFPSEditor.SetText("")
		return true

	case rl.CheckCollisionPointRec(mouse, m.recQOrigBtnRect(cx, cy)):
		rec.Config.OutW, rec.Config.OutH = 0, 0
		m.recResEditor.SetText("")
		return true

	case rl.CheckCollisionPointRec(mouse, m.recQ1440BtnRect(cx, cy)):
		rec.Config.OutW, rec.Config.OutH = 0, 1440
		m.recResEditor.SetText("")
		return true

	case rl.CheckCollisionPointRec(mouse, m.recQ1080BtnRect(cx, cy)):
		rec.Config.OutW, rec.Config.OutH = 0, 1080
		m.recResEditor.SetText("")
		return true

	case rl.CheckCollisionPointRec(mouse, m.recQ720BtnRect(cx, cy)):
		rec.Config.OutW, rec.Config.OutH = 0, 720
		m.recResEditor.SetText("")
		return true

	case rl.CheckCollisionPointRec(mouse, m.recQ480BtnRect(cx, cy)):
		rec.Config.OutW, rec.Config.OutH = 0, 480
		m.recResEditor.SetText("")
		return true

	case rl.CheckCollisionPointRec(mouse, m.recQ360BtnRect(cx, cy)):
		rec.Config.OutW, rec.Config.OutH = 0, 360
		m.recResEditor.SetText("")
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

	// 3. Превью снимка + кнопки действий и Шредер
	pBox := m.previewBoxRect(cx, cy)
	bg := colInputBG
	bg.A = uint8(255 * alphaMul)
	pBrd := ColLine
	if m.HasAttachments() {
		pBrd = colBrightCyan
	}
	pBrd.A = uint8(210 * alphaMul)
	rl.DrawRectangleRounded(pBox, 0.14, 6, bg)
	rl.DrawRectangleRoundedLinesEx(pBox, 0.14, 6, 1, pBrd)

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

		badge := fmt.Sprintf("%dx%d • %s", m.ShotW, m.ShotH, m.ShotTime)
		bw := rl.MeasureTextEx(m.Font, badge, 8.5, 0.4).X
		bRect := rl.NewRectangle(pBox.X+4, pBox.Y+pBox.Height-15, bw+8, 12)
		rl.DrawRectangleRounded(bRect, 0.35, 4, color.RGBA{2, 6, 23, uint8(255 * alphaMul)})
		cB := colBrightCyan
		cB.A = uint8(240 * alphaMul)
		rl.DrawTextEx(m.Font, badge, rl.NewVector2(bRect.X+4, bRect.Y+2), 8.5, 0.4, cB)
	} else if len(m.previewLines) > 0 {
		m.drawTextPreview(pBox, alphaMul)
	} else {
		e1 := "Снимок / файлы"
		e2 := "Захват, + ФАЙЛ или Ctrl+C"
		w1 := rl.MeasureTextEx(m.Font, e1, 10.2, 0.5).X
		w2 := rl.MeasureTextEx(m.Font, e2, 8.8, 0.4).X
		cE := ColMuted
		cE.A = uint8(185 * alphaMul)
		rl.DrawTextEx(m.Font, e1, rl.NewVector2(pBox.X+(pBox.Width-w1)/2, pBox.Y+21), 10.2, 0.5, cE)
		rl.DrawTextEx(m.Font, e2, rl.NewVector2(pBox.X+(pBox.Width-w2)/2, pBox.Y+37), 8.8, 0.4, cE)
	}

	hasSel := m.selectedClipIdx >= 0 && m.selectedClipIdx < len(m.Clips)
	chatAlpha := alphaMul
	if !hasSel && !m.HasShot() && !m.HasAttachments() {
		chatAlpha = alphaMul * 0.4
	}
	shotAlpha := alphaMul
	if !hasSel && !m.HasShot() {
		shotAlpha = alphaMul * 0.4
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
	m.drawShredderWidget(cx, cy, mouse, alphaMul)

	// 4. Панель буфера обмена и файлов
	cSub := ColMuted
	cSub.A = uint8(220 * alphaMul)
	clipTitle := fmt.Sprintf("БУФЕР (%d)", len(m.Clips))
	rl.DrawTextEx(m.Font, clipTitle, rl.NewVector2(cx-118, cy-5), 10, 0.5, cSub)

	openDirR := m.openDirBtnRect(cx, cy)
	pickDirR := m.pickDirBtnRect(cx, cy)
	drawHubBtn(m.Font, openDirR, "ПАПКА", 8.5, false, false, mouse, alphaMul)
	drawHubBtn(m.Font, pickDirR, "ПУТЬ", 8.5, HasCustomMediaDir(), false, mouse, alphaMul)

	togLbl := "ВЫКЛ"
	if m.WatchClipboard {
		togLbl = "ВКЛ"
	}
	drawHubBtn(m.Font, m.clipToggleBtnRect(cx, cy), togLbl, 9.5, m.WatchClipboard, false, mouse, alphaMul)
	drawHubBtn(m.Font, m.clipClearBtnRect(cx, cy), "ОЧ.", 9.5, false, false, mouse, alphaMul)

	// 5. История буфера (текст, скриншоты, файлы)
	vp := m.listViewportRect(cx, cy)
	hoveredHint := ""
	if rl.CheckCollisionPointRec(mouse, openDirR) {
		if HasCustomMediaDir() {
			hoveredHint = "ЛКМ: папка ОСМ • ПКМ: папка сохранения"
		} else {
			hoveredHint = "Открыть корневую папку данных ОСМ"
		}
	} else if rl.CheckCollisionPointRec(mouse, pickDirR) {
		hoveredHint = "ЛКМ: папка сохранения • ПКМ: сброс (" + filepath.Base(OSMMediaRoot()) + ")"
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
				rl.DrawRectangleRounded(row, 0.28, 6, rBG)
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
	status := "> в чат • Д на доску • К копия"
	cSt := ColMuted
	if rl.GetTime() < m.statusUntil && m.statusText != "" {
		status = m.statusText
		cSt = colBrightCyan
	} else if hoveredHint != "" {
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

func (m *SensorModule) drawShredderWidget(cx, cy float32, mouse rl.Vector2, alphaMul float32) {
	r := m.shredderBoxRect(cx, cy)
	hasSel := m.selectedClipIdx >= 0 && m.selectedClipIdx < len(m.Clips)

	dt := rl.GetFrameTime()
	if dt > 0.05 {
		dt = 0.05
	}
	if !m.shredDragging {
		if m.shredEatAnim > 0 {
			m.shredEatAnim -= dt * 2.8
			if m.shredEatAnim < 0 {
				m.shredEatAnim = 0
				m.shredProgress = 0
			}
		} else if m.shredProgress > 0 {
			m.shredProgress -= m.shredProgress * dt * 14.0
			if m.shredProgress < 0.01 {
				m.shredProgress = 0
			}
		}
	}

	vibX := float32(0)
	if m.shredEatAnim > 0 {
		vibX = float32(math.Sin(rl.GetTime()*75.0)) * 2.2 * m.shredEatAnim
	} else if m.shredDragging && m.shredProgress >= 0.78 {
		vibX = float32(math.Sin(rl.GetTime()*55.0)) * 1.1
	}

	effAlpha := alphaMul
	if !hasSel && m.shredEatAnim <= 0 {
		effAlpha *= 0.35
	}

	bg := colInputBG
	bg.A = uint8(230 * effAlpha)
	brd := ColLine
	if m.shredEatAnim > 0 || (m.shredDragging && m.shredProgress >= 0.78) {
		brd = colCloseRed
	} else if hasSel && rl.CheckCollisionPointRec(mouse, r) {
		brd = ColBorder
	}
	brd.A = uint8(210 * effAlpha)
	rl.DrawRectangleRounded(r, 0.2, 6, bg)
	rl.DrawRectangleRoundedLinesEx(r, 0.2, 6, 1, brd)

	midX := r.X + r.Width*0.5
	topY := r.Y + 11
	botY := r.Y + r.Height - 11
	trackC := ColLine
	trackC.A = uint8(130 * effAlpha)
	rl.DrawLineEx(rl.NewVector2(midX, topY), rl.NewVector2(midX, botY), 1.2, trackC)

	if hasSel || m.shredEatAnim > 0 {
		iconY := topY + (botY-topY)*m.shredProgress
		scale := float32(1.0)
		if m.shredEatAnim > 0 {
			iconY = botY
			scale = m.shredEatAnim
		}
		iw := 12 * scale
		ih := 14 * scale
		ix := midX - iw*0.5 + vibX*0.4
		iy := iconY - ih*0.5

		icCol := colBrightCyan
		if m.shredProgress >= 0.78 || m.shredEatAnim > 0 {
			icCol = colCloseRed
		}
		icCol.A = uint8(235 * effAlpha)
		rl.DrawRectangleRounded(rl.NewRectangle(ix, iy, iw, ih), 0.2, 4, icCol)
		lineC := colInputBG
		lineC.A = uint8(220 * effAlpha)
		if ih > 6 {
			rl.DrawLineEx(rl.NewVector2(ix+2.5, iy+ih*0.38), rl.NewVector2(ix+iw-2.5, iy+ih*0.38), 1.0, lineC)
			rl.DrawLineEx(rl.NewVector2(ix+2.5, iy+ih*0.65), rl.NewVector2(ix+iw-3.5, iy+ih*0.65), 1.0, lineC)
		}
	}

	slotW := float32(34)
	slotX := midX - slotW*0.5 + vibX
	slotY := r.Y + r.Height - 10
	slotC := ColMuted
	if m.shredEatAnim > 0 || (m.shredDragging && m.shredProgress >= 0.78) {
		slotC = colCloseRed
	}
	slotC.A = uint8(230 * effAlpha)
	rl.DrawRectangleRounded(rl.NewRectangle(slotX, slotY, slotW, 6), 0.4, 4, slotC)
	cutC := colInputBG
	cutC.A = uint8(230 * effAlpha)
	for k := 1; k <= 4; k++ {
		kx := slotX + float32(k)*(slotW/5.0)
		rl.DrawLineEx(rl.NewVector2(kx, slotY+1.5), rl.NewVector2(kx, slotY+5), 1.0, cutC)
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