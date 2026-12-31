package ui

import (
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	rl "github.com/gen2brain/raylib-go/raylib"
)

const (
	boardDefaultW   = 820.0
	boardDefaultH   = 520.0
	boardMinWinW    = 760.0
	boardMinWinH    = 340.0
	boardCardSize   = 146.0
	boardMinCardW   = 115.0
	boardMinCardH   = 100.0
	boardMaxCardW   = 520.0
	boardMaxCardH   = 460.0
	boardRopeNodes  = 13
	boardEdgeLeft   = 1 << 0
	boardEdgeRight  = 1 << 1
	boardEdgeTop    = 1 << 2
	boardEdgeBottom = 1 << 3
)

var boardAccents = []color.RGBA{
	{14, 165, 233, 255},  // Циан ОСМ
	{203, 213, 225, 255}, // Серебро крыла
	{56, 189, 248, 255},  // Светлый неон
	{129, 140, 248, 255}, // Индиго
}

var colorWheelPalette = []color.RGBA{
	{14, 165, 233, 255},  // Циан ОСМ
	{56, 189, 248, 255},  // Неон голубой
	{99, 102, 241, 255},  // Индиго
	{168, 85, 247, 255},  // Фиолетовый
	{236, 72, 153, 255},  // Розовый
	{244, 63, 94, 255},   // Алый
	{249, 115, 22, 255},  // Оранжевый
	{234, 179, 8, 255},   // Янтарь
	{132, 204, 22, 255},  // Лайм
	{16, 185, 129, 255},  // Изумруд
	{20, 184, 166, 255},  // Бирюза
	{203, 213, 225, 255}, // Серебро крыла
}

var clusterStopWords = map[string]bool{
	"этот": true, "этого": true, "этой": true, "этом": true, "быть": true,
	"было": true, "будет": true, "чтобы": true, "когда": true, "если": true,
	"того": true, "тоже": true, "есть": true, "меня": true, "тебя": true,
	"себя": true, "очень": true, "после": true, "перед": true, "через": true,
	"здесь": true, "нужно": true, "можно": true, "только": true, "более": true,
	"this": true, "that": true, "with": true, "from": true, "have": true,
}

type BoardCard struct {
	ID        string  `json:"id"`
	X         float32 `json:"x"`
	Y         float32 `json:"y"`
	W         float32 `json:"w"`
	H         float32 `json:"h"`
	Text      string  `json:"text"`
	ImagePath string  `json:"image_path,omitempty"`
	FilePath  string  `json:"file_path,omitempty"`
	Accent    int     `json:"accent"`
	HasColor  bool    `json:"has_color,omitempty"`
	ColorR    uint8   `json:"color_r,omitempty"`
	ColorG    uint8   `json:"color_g,omitempty"`
	ColorB    uint8   `json:"color_b,omitempty"`

	ScrollY float32 `json:"-"`

	clusterHasColor bool       `json:"-"`
	clusterColor    color.RGBA `json:"-"`

	// Кеш нарезанных строк и хеша текста (чтобы большие тексты не лагали каждый кадр)
	wrapCache []wrappedCardLine `json:"-"`
	wrapText  string            `json:"-"`
	wrapMaxW  float32           `json:"-"`
	wrapReady bool              `json:"-"`

	sigHash  uint64 `json:"-"`
	sigText  string `json:"-"`
	sigReady bool   `json:"-"`
}

func (c BoardCard) accentColor() color.RGBA {
	if c.HasColor {
		return color.RGBA{c.ColorR, c.ColorG, c.ColorB, 255}
	}
	if c.clusterHasColor {
		return c.clusterColor
	}
	return boardAccents[c.Accent%len(boardAccents)]
}

func (c *BoardCard) setRGB(r, g, b uint8) {
	c.HasColor = true
	c.ColorR = r
	c.ColorG = g
	c.ColorB = b
}

type BoardLink struct {
	FromID string `json:"from_id"`
	ToID   string `json:"to_id"`
	Auto   bool   `json:"-"`
	Tag    string `json:"-"`
}

type boardSaveData struct {
	Cards []BoardCard `json:"cards"`
	Links []BoardLink `json:"links"`
}

type wrappedCardLine struct {
	text      string
	startRune int
	endRune   int
}

type cardScrollGeom struct {
	hasScroll bool
	barX      float32
	trackTop  float32
	trackH    float32
	thumbY    float32
	thumbH    float32
	hitRect   rl.Rectangle
	thumbRect rl.Rectangle
	maxScr    float32
}

// --- Физика нити на интеграции Верле ---

type verletPoint struct {
	x, y       float32
	oldX, oldY float32
}

type verletRope struct {
	pts   []verletPoint
	accum float32
}

func newVerletRope(ax, ay, bx, by float32) *verletRope {
	pts := make([]verletPoint, boardRopeNodes)
	for i := 0; i < boardRopeNodes; i++ {
		t := float32(i) / float32(boardRopeNodes-1)
		sag := float32(math.Sin(float64(t)*math.Pi)) * 20.0
		px := ax + (bx-ax)*t
		py := ay + (by-ay)*t + sag
		pts[i] = verletPoint{x: px, y: py, oldX: px, oldY: py}
	}
	return &verletRope{pts: pts}
}

func (r *verletRope) Step(dt, ax, ay, bx, by float32) {
	if dt <= 0 {
		return
	}
	if dt > 0.05 {
		dt = 0.05
	}

	n := len(r.pts)
	r.pts[0] = verletPoint{x: ax, y: ay, oldX: ax, oldY: ay}
	r.pts[n-1] = verletPoint{x: bx, y: by, oldX: bx, oldY: by}

	const (
		fixedDt = float32(1.0 / 60.0)
		gravity = float32(1150.0)
		damping = float32(0.90)
	)

	r.accum += dt
	steps := 0
	for r.accum >= fixedDt && steps < 3 {
		r.accum -= fixedDt
		steps++

		dt2 := fixedDt * fixedDt
		for i := 1; i < n-1; i++ {
			p := &r.pts[i]
			vx := (p.x - p.oldX) * damping
			vy := (p.y - p.oldY) * damping
			if math.Abs(float64(vx)) < 0.015 {
				vx = 0
			}
			if math.Abs(float64(vy)) < 0.015 {
				vy = 0
			}
			p.oldX, p.oldY = p.x, p.y
			p.x += vx
			p.y += vy + gravity*dt2
		}

		dist := float32(math.Hypot(float64(bx-ax), float64(by-ay)))
		totalLen := dist*1.06 + 18.0
		if totalLen < 24 {
			totalLen = 24
		}
		segLen := totalLen / float32(n-1)

		for iter := 0; iter < 10; iter++ {
			r.pts[0].x, r.pts[0].y = ax, ay
			r.pts[n-1].x, r.pts[n-1].y = bx, by

			for i := 0; i < n-1; i++ {
				p1 := &r.pts[i]
				p2 := &r.pts[i+1]
				dx := p2.x - p1.x
				dy := p2.y - p1.y
				d := float32(math.Hypot(float64(dx), float64(dy)))
				if d < 0.0001 {
					continue
				}
				diff := (d - segLen) / d
				if i == 0 {
					p2.x -= dx * diff
					p2.y -= dy * diff
				} else if i+1 == n-1 {
					p1.x += dx * diff
					p1.y += dy * diff
				} else {
					p1.x += dx * diff * 0.5
					p1.y += dy * diff * 0.5
					p2.x -= dx * diff * 0.5
					p2.y -= dy * diff * 0.5
				}
			}
		}
	}
	if r.accum > fixedDt*2 {
		r.accum = 0
	}
}

// --- Детективная доска ---

type boardTexLoadResult struct {
	path string
	img  *image.RGBA
	ok   bool
}

type boardThumbResult struct {
	cardID   string
	filePath string
	thumb    string
	w, h     int
	ok       bool
}

type boardTextLoadResult struct {
	path    string
	preview boardTextPreview
}

type DetectiveBoard struct {
	Font rl.Font

	Open          bool
	Fullscreen    bool
	TransparentBG bool
	LensEnabled   bool
	AutoLinksOn   bool
	ClusterActive bool

	WinRect rl.Rectangle
	winInit bool

	CamX float32
	CamY float32
	Zoom float32

	Cards       []BoardCard
	Version     int
	ManualLinks []BoardLink
	autoLinks   []BoardLink
	ropes       map[string]*verletRope

	pcbPaths       map[string][]rl.Vector2
	pcbUsedPins    map[string][pcbPinCount]bool
	pcbWorldHash   uint64
	pcbReady       bool
	hoveredCardID  string
	hoveredAutoKey string

	cardVel          map[string]rl.Vector2
	clusterTargets   map[string]rl.Vector2
	tagClusterHues   map[string]float64
	tagClusterColors map[string]color.RGBA
	clusterSig       string
	clusterWasActive bool
	clusterWasLocked bool
	layoutMoving     bool
	textures         map[string]rl.Texture2D
	failedTex        map[string]bool

	fileMetaCache    map[string]boardFileMeta
	textPreviewCache map[string]boardTextPreview
	videoThumbTried  map[string]bool
	Player           *VoicePlayer
	fileDialogOpen   bool
	pendingFilesCh   chan []string

	loadingTex      map[string]bool
	pendingTexCh    chan boardTexLoadResult
	pendingThumbCh  chan boardThumbResult
	loadingTextPrev map[string]bool
	pendingTextCh   chan boardTextLoadResult

	scrubAudioPath string
	scrubTrackX0   float32
	scrubTrackX1   float32
	scrubRatio     float32
	lastScrubSeek  float64

	draggingWin     bool
	dragWinOff      rl.Vector2
	resizingWinMask int
	resizeWinStart  rl.Rectangle
	panning         bool
	panStartM       rl.Vector2
	panStartCam     rl.Vector2
	dragCardID      string
	dragCardOff     rl.Vector2
	resizeCardID    string
	resizeTopLeftW  rl.Vector2
	scrollCardID    string
	scrollGrabOffY  float32
	linkFromID      string
	liveLinkRope    *verletRope

	editingCardID string
	editOrigText  string
	editInput     *TextInput
	lastClickID   string
	lastClickTime float64

	colorPickCardID   string
	rgbInputs         [3]*TextInput
	rgbFocus          int
	draggingColorRing bool
	hoveredRingIdx    int

	hoveredManualKey string
	statusText       string
	statusUntil      float64
	savePath         string

	OnBoardChanged   func()
	OnRequestCapture func()
	OnCardDeleted    func(card BoardCard)
	Actions          *ActionBus
}

func NewDetectiveBoard(font rl.Font) *DetectiveBoard {
	editIn := NewTextInput()
	editIn.Multiline = true

	b := &DetectiveBoard{
		Font:             font,
		LensEnabled:      true,
		AutoLinksOn:      true,
		Zoom:             1.0,
		ropes:            make(map[string]*verletRope),
		cardVel:          make(map[string]rl.Vector2),
		textures:         make(map[string]rl.Texture2D),
		failedTex:        make(map[string]bool),
		editInput:        editIn,
		rgbInputs:        [3]*TextInput{NewTextInput(), NewTextInput(), NewTextInput()},
		rgbFocus:         -1,
		hoveredRingIdx:   -1,
		savePath:         resolveOSMDataPath("board.json"),
		fileMetaCache:    make(map[string]boardFileMeta),
		textPreviewCache: make(map[string]boardTextPreview),
		videoThumbTried:  make(map[string]bool),
		pendingFilesCh:   make(chan []string, 2),
		loadingTex:       make(map[string]bool),
		pendingTexCh:     make(chan boardTexLoadResult, 32),
		pendingThumbCh:   make(chan boardThumbResult, 16),
		loadingTextPrev:  make(map[string]bool),
		pendingTextCh:    make(chan boardTextLoadResult, 16),
	}
	b.load()
	if len(b.Cards) == 0 {
		b.seedStarterBoard()
	}
	b.rebuildAutoLinks()
	return b
}

func (b *DetectiveBoard) CloseResources() {
	for path, tex := range b.textures {
		if tex.ID != 0 {
			rl.UnloadTexture(tex)
		}
		delete(b.textures, path)
	}
}

func (b *DetectiveBoard) seedStarterBoard() {
	b.Cards = []BoardCard{
		{ID: "c1", X: -185, Y: -55, W: boardCardSize, H: boardCardSize, Text: "Ядро ОСМ: характер и память #ядро #go", Accent: 0},
		{ID: "c2", X: 175, Y: -65, W: boardCardSize, H: boardCardSize, Text: "Детективная доска со стикерами #идея #ui", Accent: 1},
		{ID: "c3", X: 0, Y: 105, W: boardCardSize, H: boardCardSize, Text: "Подключить ИИ и Сенсор экрана #ядро #идея", Accent: 2},
	}
	b.ManualLinks = []BoardLink{
		{FromID: "c1", ToID: "c2"},
	}
	b.save()
}

func (b *DetectiveBoard) load() {
	raw, err := os.ReadFile(b.savePath)
	if err != nil {
		return
	}
	var data boardSaveData
	if err := json.Unmarshal(raw, &data); err == nil {
		for i := range data.Cards {
			data.Cards[i].ImagePath = resolveMigratedOSMPath(data.Cards[i].ImagePath)
			data.Cards[i].FilePath = resolveMigratedOSMPath(data.Cards[i].FilePath)
		}
		b.Cards = data.Cards
		b.ManualLinks = data.Links
		for i := range b.Cards {
			if b.Cards[i].W < boardMinCardW {
				b.Cards[i].W = boardCardSize
			}
			if b.Cards[i].H < boardMinCardH {
				b.Cards[i].H = boardCardSize
			}
		}
	}
}

func (b *DetectiveBoard) save() {
	if err := os.MkdirAll(filepath.Dir(b.savePath), 0755); err != nil {
		return
	}
	data := boardSaveData{
		Cards: b.Cards,
		Links: b.ManualLinks,
	}
	if raw, err := json.MarshalIndent(data, "", "  "); err == nil {
		_ = os.WriteFile(b.savePath, raw, 0644)
	}
	b.Version++
}

func (b *DetectiveBoard) setStatus(msg string, sec float64) {
	b.statusText = msg
	b.statusUntil = rl.GetTime() + sec
}

func (b *DetectiveBoard) ToggleOpen(screenW, screenH float32) {
	if b.Open {
		b.Close()
		return
	}
	b.OpenBoard(screenW, screenH)
}

func (b *DetectiveBoard) OpenBoard(screenW, screenH float32) {
	b.ensureWindowRect(screenW, screenH)
	b.Open = true
}

func (b *DetectiveBoard) Close() {
	b.Unfocus()
	b.Open = false
	b.draggingWin = false
	b.resizingWinMask = 0
	b.panning = false
	b.dragCardID = ""
	b.resizeCardID = ""
	b.scrollCardID = ""
	b.scrubAudioPath = ""
	b.linkFromID = ""
	b.liveLinkRope = nil
}

func (b *DetectiveBoard) Unfocus() {
	if b.editingCardID != "" {
		b.commitEdit()
	}
	if b.colorPickCardID != "" {
		b.closeColorPicker()
	}
	b.scrollCardID = ""
}

func (b *DetectiveBoard) IsEditing() bool {
	return b.Open && (b.editingCardID != "" || b.colorPickCardID != "")
}

func (b *DetectiveBoard) IsInteracting() bool {
	if !b.Open {
		return false
	}
	if b.scrubAudioPath != "" ||
		b.draggingWin ||
		b.resizingWinMask != 0 ||
		b.panning ||
		b.dragCardID != "" ||
		b.resizeCardID != "" ||
		b.scrollCardID != "" ||
		b.linkFromID != "" ||
		b.draggingColorRing ||
		b.editInput.IsDragging() {
		return true
	}
	for i := 0; i < 3; i++ {
		if b.rgbInputs[i].IsDragging() {
			return true
		}
	}
	return false
}

func (b *DetectiveBoard) AddNoteCard(text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		text = "Новая заметка #идея"
	}
	idx := len(b.Cards)
	ang := float64(idx) * 1.15
	rad := float64((idx % 5) * 26)
	cx := -b.CamX + float32(math.Cos(ang)*rad)
	cy := -b.CamY + float32(math.Sin(ang)*rad)

	id := fmt.Sprintf("n%d", time.Now().UnixNano())
	b.Cards = append(b.Cards, BoardCard{
		ID:     id,
		X:      cx,
		Y:      cy,
		W:      boardCardSize,
		H:      boardCardSize,
		Text:   text,
		Accent: idx % len(boardAccents),
	})
	b.rebuildAutoLinks()
	b.save()
	b.setStatus("Стикер добавлен", 2.0)
	if b.OnBoardChanged != nil {
		b.OnBoardChanged()
	}
}

func (b *DetectiveBoard) FindNoteCardByText(text string) *BoardCard {
	clean := strings.TrimSpace(text)
	if clean == "" {
		return nil
	}
	for i := range b.Cards {
		c := &b.Cards[i]
		if c.ImagePath == "" && c.FilePath == "" && strings.EqualFold(strings.TrimSpace(c.Text), clean) {
			return c
		}
	}
	return nil
}

func (b *DetectiveBoard) RemoveNoteCardByText(text string) bool {
	clean := strings.TrimSpace(text)
	if clean == "" {
		return false
	}
	removed := false
	for i := len(b.Cards) - 1; i >= 0; i-- {
		c := b.Cards[i]
		if c.ImagePath == "" && c.FilePath == "" && strings.EqualFold(strings.TrimSpace(c.Text), clean) {
			b.deleteCardInternal(c.ID, false)
			removed = true
		}
	}
	return removed
}

func sameBoardPath(a, b string) bool {
	a = strings.TrimSpace(a)
	b = strings.TrimSpace(b)
	if a == "" || b == "" {
		return false
	}
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

func (b *DetectiveBoard) HasFileCard(path string) bool {
	for _, c := range b.Cards {
		if sameBoardPath(c.FilePath, path) || (c.FilePath == "" && sameBoardPath(c.ImagePath, path)) {
			return true
		}
	}
	return false
}

func (b *DetectiveBoard) FindFileCard(path string) *BoardCard {
	for i := range b.Cards {
		c := &b.Cards[i]
		if sameBoardPath(c.FilePath, path) || (c.FilePath == "" && sameBoardPath(c.ImagePath, path)) {
			return c
		}
	}
	return nil
}

// AddOrFocusFileCard добавляет файловую карточку, если такого файла ещё нет на доске.
// Если файл уже есть и focusIfExists == true — поднимает его наверх и центрирует камеру.
func (b *DetectiveBoard) AddOrFocusFileCard(filePath string, focusIfExists bool) bool {
	if existing := b.FindFileCard(filePath); existing != nil {
		if focusIfExists {
			b.bringCardToFront(existing.ID)
			b.CamX = -existing.X
			b.CamY = -existing.Y
			b.setStatus("Уже на доске — показан файл", 2.0)
		}
		return false
	}
	b.AddFileCard(filePath)
	return true
}

func (b *DetectiveBoard) RemoveFileCard(path string) bool {
	removed := false
	for i := len(b.Cards) - 1; i >= 0; i-- {
		c := b.Cards[i]
		if sameBoardPath(c.FilePath, path) || (c.FilePath == "" && sameBoardPath(c.ImagePath, path)) {
			b.deleteCard(c.ID)
			removed = true
		}
	}
	return removed
}

// AddOrFocusNoteCard добавляет стикер, если такого текста ещё нет на доске.
// Если стикер уже есть и focusIfExists == true — поднимает его наверх и центрирует камеру.
func (b *DetectiveBoard) AddOrFocusNoteCard(text string, focusIfExists bool) bool {
	if existing := b.FindNoteCardByText(text); existing != nil {
		if focusIfExists {
			b.bringCardToFront(existing.ID)
			b.CamX = -existing.X
			b.CamY = -existing.Y
			b.setStatus("Уже на доске — показан стикер", 2.0)
		}
		return false
	}
	b.AddNoteCard(text)
	return true
}

func (b *DetectiveBoard) NoteTexts() []string {
	out := make([]string, 0, len(b.Cards))
	for _, c := range b.Cards {
		if c.ImagePath == "" && c.FilePath == "" && strings.TrimSpace(c.Text) != "" {
			out = append(out, c.Text)
		}
	}
	return out
}

// AddScreenshotCard создаёт карточку со скриншотом, подбирая пропорции под вырезанный фрагмент
func (b *DetectiveBoard) AddScreenshotCard(imgPath string, imgW, imgH int) {
	if imgPath == "" || imgW <= 0 || imgH <= 0 {
		return
	}
	aspect := float32(imgW) / float32(imgH)
	bodyW := float32(230)
	bodyH := bodyW / aspect
	if bodyH > 195 {
		bodyH = 195
		bodyW = bodyH * aspect
	}
	cardW := clampValFloat(bodyW+16, 145, 320)
	cardH := clampValFloat(bodyH+48, 125, 260)

	idx := len(b.Cards)
	ang := float64(idx) * 1.25
	rad := float64((idx % 4) * 24)
	cx := -b.CamX + float32(math.Cos(ang)*rad)
	cy := -b.CamY + float32(math.Sin(ang)*rad)

	id := fmt.Sprintf("s%d", time.Now().UnixNano())
	b.Cards = append(b.Cards, BoardCard{
		ID:        id,
		X:         cx,
		Y:         cy,
		W:         cardW,
		H:         cardH,
		Text:      "#скрин",
		ImagePath: imgPath,
		Accent:    0,
	})
	b.rebuildAutoLinks()
	b.save()
	b.setStatus(fmt.Sprintf("Скриншот %dx%d прикреплён", imgW, imgH), 2.4)
	if b.OnBoardChanged != nil {
		b.OnBoardChanged()
	}
}

// AddFileCard создаёт на доске карточку-ссылку на файл (для видео автоматически вытаскивает превью первого кадра)
func (b *DetectiveBoard) AddFileCard(filePath string) {
	if filePath == "" {
		return
	}
	info, err := os.Stat(filePath)
	if err != nil || info.IsDir() {
		b.setStatus("Файл недоступен", 2.0)
		return
	}

	kind := detectBoardFileKind(filePath)
	tag := "#файл"
	switch kind {
	case boardFileKindImage:
		tag = "#фото"
	case boardFileKindVideo:
		tag = "#видео"
	case boardFileKindAudio:
		tag = "#аудио"
	case boardFileKindText:
		tag = "#текст"
	}

	idx := len(b.Cards)
	ang := float64(idx) * 1.15
	rad := float64((idx % 5) * 26)
	cx := -b.CamX + float32(math.Cos(ang)*rad)
	cy := -b.CamY + float32(math.Sin(ang)*rad)

	cardW := float32(176)
	cardH := float32(124)
	imgPath := ""
	cardText := tag

	switch kind {
	case boardFileKindImage:
		imgPath = filePath
		if f, err := os.Open(filePath); err == nil {
			if cfg, _, err := image.DecodeConfig(f); err == nil && cfg.Width > 0 && cfg.Height > 0 {
				aspect := float32(cfg.Width) / float32(cfg.Height)
				bodyW := float32(230)
				bodyH := bodyW / aspect
				if bodyH > 195 {
					bodyH = 195
					bodyW = bodyH * aspect
				}
				cardW = clampValFloat(bodyW+16, 145, 320)
				cardH = clampValFloat(bodyH+48, 125, 260)
			}
			_ = f.Close()
		}

	case boardFileKindText:
		cardW = 210
		cardH = 156

	case boardFileKindVideo:
		cardW = 246
		cardH = 180
		cardText = fmt.Sprintf("%s %s", filepath.Base(filePath), tag)
	}

	id := fmt.Sprintf("f%d", time.Now().UnixNano())

	b.Cards = append(b.Cards, BoardCard{
		ID:        id,
		X:         cx,
		Y:         cy,
		W:         cardW,
		H:         cardH,
		Text:      cardText,
		ImagePath: imgPath,
		FilePath:  filePath,
		Accent:    idx % len(boardAccents),
	})
	b.rebuildAutoLinks()
	if kind == boardFileKindVideo {
		b.requestVideoThumb(id, filePath)
	}
	b.save()
	b.setStatus("Файл добавлен на доску", 2.0)
	if b.OnBoardChanged != nil {
		b.OnBoardChanged()
	}
}

func (b *DetectiveBoard) openAddFileDialog() {
	if b.fileDialogOpen {
		return
	}
	b.fileDialogOpen = true
	b.setStatus("Выберите файл(ы)...", 2.5)
	go func() {
		paths := openBoardFilesDialogWin()
		b.pendingFilesCh <- paths
	}()
}

func (b *DetectiveBoard) flushPendingFiles() {
	if b.pendingFilesCh == nil {
		return
	}
	for {
		select {
		case paths := <-b.pendingFilesCh:
			b.fileDialogOpen = false
			added := 0
			skipped := 0
			for _, p := range paths {
				if p == "" {
					continue
				}
				if b.HasFileCard(p) {
					skipped++
					continue
				}
				b.AddFileCard(p)
				added++
			}
			switch {
			case added > 1:
				b.setStatus(fmt.Sprintf("Добавлено файлов: %d", added), 2.2)
			case added == 0 && skipped > 0:
				b.setStatus("Выбранные файлы уже на доске", 2.0)
			}
		default:
			return
		}
	}
}

func (b *DetectiveBoard) getCardTexture(path string) (rl.Texture2D, bool) {
	if path == "" || b.failedTex[path] {
		return rl.Texture2D{}, false
	}
	if tex, ok := b.textures[path]; ok {
		return tex, true
	}
	if !b.loadingTex[path] {
		b.loadingTex[path] = true
		go func(p string) {
			img, ok := decodeImageForBoard(p, 1024)
			b.pendingTexCh <- boardTexLoadResult{path: p, img: img, ok: ok}
		}(path)
	}
	return rl.Texture2D{}, false
}

func decodeImageForBoard(path string, maxSide int) (*image.RGBA, bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()

	src, _, err := image.Decode(f)
	if err != nil {
		return nil, false
	}

	bounds := src.Bounds()
	sw, sh := bounds.Dx(), bounds.Dy()
	if sw <= 0 || sh <= 0 {
		return nil, false
	}

	dw, dh := sw, sh
	if maxSide > 0 && (sw > maxSide || sh > maxSide) {
		if sw >= sh {
			dw = maxSide
			dh = int(math.Round(float64(sh) * float64(maxSide) / float64(sw)))
		} else {
			dh = maxSide
			dw = int(math.Round(float64(sw) * float64(maxSide) / float64(sh)))
		}
		if dw < 1 {
			dw = 1
		}
		if dh < 1 {
			dh = 1
		}
	}

	if dw == sw && dh == sh {
		if rgba, ok := src.(*image.RGBA); ok && bounds.Min.X == 0 && bounds.Min.Y == 0 {
			return rgba, true
		}
	}

	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < dh; y++ {
		sy := bounds.Min.Y + y*sh/dh
		for x := 0; x < dw; x++ {
			sx := bounds.Min.X + x*sw/dw
			dst.Set(x, y, src.At(sx, sy))
		}
	}
	return dst, true
}

func (b *DetectiveBoard) requestVideoThumb(cardID, filePath string) {
	if filePath == "" || b.videoThumbTried[filePath] {
		return
	}
	b.videoThumbTried[filePath] = true
	go func(id, fp string) {
		thumb, w, h, err := ExtractVideoThumbnail(fp)
		b.pendingThumbCh <- boardThumbResult{
			cardID:   id,
			filePath: fp,
			thumb:    thumb,
			w:        w,
			h:        h,
			ok:       err == nil && thumb != "",
		}
	}(cardID, filePath)
}

func (b *DetectiveBoard) flushAsyncLoads() {
	// Не больше 1 текстуры в GPU за кадр — так даже пачка скриншотов не даёт рывка
	select {
	case res := <-b.pendingTexCh:
		delete(b.loadingTex, res.path)
		if !res.ok || res.img == nil {
			b.failedTex[res.path] = true
		} else if _, exists := b.textures[res.path]; !exists {
			rlImg := rl.NewImageFromImage(res.img)
			tex := rl.LoadTextureFromImage(rlImg)
			rl.UnloadImage(rlImg)
			if tex.ID != 0 {
				rl.SetTextureFilter(tex, rl.FilterBilinear)
				b.textures[res.path] = tex
			} else {
				b.failedTex[res.path] = true
			}
		}
	default:
	}

	for more := true; more; {
		select {
		case res := <-b.pendingThumbCh:
			if !res.ok {
				continue
			}
			c := b.findCard(res.cardID)
			if c == nil {
				c = b.FindFileCard(res.filePath)
			}
			if c != nil && c.ImagePath == "" {
				c.ImagePath = res.thumb
				if res.w > 0 && res.h > 0 {
					aspect := float32(res.w) / float32(res.h)
					bodyW := float32(230)
					bodyH := bodyW / aspect
					if bodyH > 190 {
						bodyH = 190
						bodyW = bodyH * aspect
					}
					c.W = clampValFloat(bodyW+16, 155, 320)
					c.H = clampValFloat(bodyH+48, 128, 260)
				}
				b.save()
			}
		default:
			more = false
		}
	}

	for more := true; more; {
		select {
		case res := <-b.pendingTextCh:
			delete(b.loadingTextPrev, res.path)
			b.textPreviewCache[res.path] = res.preview
		default:
			more = false
		}
	}
}

func loadTextureUnicode(path string) (rl.Texture2D, bool) {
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

func (b *DetectiveBoard) ensureWindowRect(screenW, screenH float32) {
	if b.winInit {
		return
	}
	w := float32(boardDefaultW)
	h := float32(boardDefaultH)
	if screenW > 0 && w > screenW-40 {
		w = screenW - 40
	}
	if screenH > 0 && h > screenH-40 {
		h = screenH - 40
	}
	b.WinRect = rl.NewRectangle((screenW-w)*0.5, (screenH-h)*0.5, w, h)
	b.winInit = true
}

func (b *DetectiveBoard) activeViewport(screenW, screenH float32) rl.Rectangle {
	b.ensureWindowRect(screenW, screenH)
	if b.Fullscreen || b.TransparentBG {
		return rl.NewRectangle(0, 0, screenW, screenH)
	}
	return b.WinRect
}

func (b *DetectiveBoard) toolbarRect(vp rl.Rectangle) rl.Rectangle {
	if b.TransparentBG {
		w := float32(600)
		return rl.NewRectangle(vp.X+(vp.Width-w)*0.5, vp.Y+12, w, 42)
	}
	return rl.NewRectangle(vp.X, vp.Y, vp.Width, 44)
}

func (b *DetectiveBoard) detectWinResizeMask(mouse rl.Vector2) int {
	if b.Fullscreen || b.TransparentBG {
		return 0
	}
	const (
		outPad   = float32(10)
		edgeIn   = float32(7)
		cornerIn = float32(20)
	)
	r := b.WinRect
	if mouse.X < r.X-outPad || mouse.X > r.X+r.Width+outPad ||
		mouse.Y < r.Y-outPad || mouse.Y > r.Y+r.Height+outPad {
		return 0
	}

	// Не перехватываем клик, если курсор прямо на кнопке закрытия X
	btns := b.toolbarButtons(b.toolbarRect(r))
	if rl.CheckCollisionPointRec(mouse, btns.closeBtn) {
		return 0
	}

	// 1. Сначала проверяем все 4 угла (с учётом скругления)
	nearLeft := mouse.X <= r.X+cornerIn
	nearRight := mouse.X >= r.X+r.Width-cornerIn
	nearTop := mouse.Y <= r.Y+cornerIn
	nearBottom := mouse.Y >= r.Y+r.Height-cornerIn

	if nearLeft && nearTop {
		return boardEdgeLeft | boardEdgeTop
	}
	if nearRight && nearTop {
		return boardEdgeRight | boardEdgeTop
	}
	if nearLeft && nearBottom {
		return boardEdgeLeft | boardEdgeBottom
	}
	if nearRight && nearBottom {
		return boardEdgeRight | boardEdgeBottom
	}

	// 2. Прямые грани
	mask := 0
	if mouse.X <= r.X+edgeIn {
		mask |= boardEdgeLeft
	} else if mouse.X >= r.X+r.Width-edgeIn {
		mask |= boardEdgeRight
	}
	if mouse.Y <= r.Y+edgeIn {
		mask |= boardEdgeTop
	} else if mouse.Y >= r.Y+r.Height-edgeIn {
		mask |= boardEdgeBottom
	}
	return mask
}

func (b *DetectiveBoard) contentViewport(vp rl.Rectangle) rl.Rectangle {
	if b.TransparentBG {
		return vp
	}
	return rl.NewRectangle(vp.X+2, vp.Y+45, vp.Width-4, vp.Height-47)
}

// --- Координаты, линза и геометрия ---

func (b *DetectiveBoard) worldToScreenRaw(wx, wy float32, vp rl.Rectangle) (float32, float32) {
	vcx := vp.X + vp.Width*0.5
	vcy := vp.Y + vp.Height*0.5
	return vcx + (wx+b.CamX)*b.Zoom, vcy + (wy+b.CamY)*b.Zoom
}

func (b *DetectiveBoard) screenToWorld(sx, sy float32, vp rl.Rectangle) (float32, float32) {
	vcx := vp.X + vp.Width*0.5
	vcy := vp.Y + vp.Height*0.5
	return (sx-vcx)/b.Zoom - b.CamX, (sy-vcy)/b.Zoom - b.CamY
}

func (b *DetectiveBoard) lensFactor(sx, sy float32, vp rl.Rectangle) (scale float32, alpha float32) {
	if !b.LensEnabled || vp.Width < 10 || vp.Height < 10 {
		return 1.0, 1.0
	}
	vcx := vp.X + vp.Width*0.5
	vcy := vp.Y + vp.Height*0.5
	nx := (sx - vcx) / (vp.Width * 0.5)
	ny := (sy - vcy) / (vp.Height * 0.5)
	r := float32(math.Hypot(float64(nx), float64(ny)))

	const deadZone = float32(0.25)
	if r <= deadZone {
		return 1.0, 1.0
	}
	t := clamp01f((r - deadZone) / 0.85)
	curve := float32(math.Pow(float64(t), 1.45))

	scale = 1.0 - 0.64*curve
	if scale < 0.34 {
		scale = 0.34
	}
	alpha = 1.0 - 0.52*curve
	return scale, alpha
}

func (b *DetectiveBoard) cardScreenRect(c BoardCard, vp rl.Rectangle) (rect rl.Rectangle, scale, alpha float32) {
	sx, sy := b.worldToScreenRaw(c.X, c.Y, vp)
	scale, alpha = b.lensFactor(sx, sy, vp)
	if c.ID == b.editingCardID || c.ID == b.colorPickCardID || c.ID == b.resizeCardID {
		scale, alpha = 1.0, 1.0
	}
	w := c.W * b.Zoom * scale
	h := c.H * b.Zoom * scale
	return rl.NewRectangle(sx-w*0.5, sy-h*0.5, w, h), scale, alpha
}

func (b *DetectiveBoard) cardPinWorldPos(c BoardCard) (float32, float32) {
	return c.X, c.Y - c.H*0.5 + 12.0
}

func (b *DetectiveBoard) cardPinScreenPos(c BoardCard, vp rl.Rectangle) rl.Vector2 {
	rect, scale, _ := b.cardScreenRect(c, vp)
	return rl.NewVector2(rect.X+rect.Width*0.5, rect.Y+12.0*b.Zoom*scale)
}

func (b *DetectiveBoard) cardMiniBtnRects(rect rl.Rectangle, scale float32) (delRect, colRect, resizeRect rl.Rectangle) {
	sz := clampValFloat(16.0*b.Zoom*scale, 11, 20)
	delRect = rl.NewRectangle(rect.X+rect.Width-sz-5, rect.Y+5, sz, sz)
	colRect = rl.NewRectangle(rect.X+5, rect.Y+5, sz*0.9, sz*0.9)
	rsz := clampValFloat(15.0*b.Zoom*scale, 10, 18)
	resizeRect = rl.NewRectangle(rect.X+rect.Width-rsz-2, rect.Y+rect.Height-rsz-2, rsz, rsz)
	return delRect, colRect, resizeRect
}

func (b *DetectiveBoard) editBarRect(vp rl.Rectangle) rl.Rectangle {
	w := minFloat(480, vp.Width-36)
	textW := maxFloat(w-76, 80)
	textH := b.editInput.DesiredHeight(b.Font, textW, 12.5, 26, 118)
	h := textH + 12
	if h < 38 {
		h = 38
	}
	return rl.NewRectangle(vp.X+(vp.Width-w)*0.5, vp.Y+vp.Height-h-14, w, h)
}

// --- Радиальный выбор цвета ---

type colorPickerGeom struct {
	center  rl.Vector2
	innerR  float32
	outerR  float32
	panel   rl.Rectangle
	swatch  rl.Rectangle
	boxes   [3]rl.Rectangle
	autoBtn rl.Rectangle
	okBtn   rl.Rectangle
}

func (b *DetectiveBoard) colorPickerGeometry(c BoardCard, vp rl.Rectangle, screenW, screenH float32) colorPickerGeom {
	rect, _, _ := b.cardScreenRect(c, vp)
	cx := rect.X + rect.Width*0.5
	cy := rect.Y + rect.Height*0.5

	diagHalf := float32(math.Hypot(float64(rect.Width*0.5), float64(rect.Height*0.5)))
	innerR := diagHalf + 10.0
	if innerR < 78 {
		innerR = 78
	}
	if innerR > 215 {
		innerR = 215
	}
	outerR := innerR + 26.0

	panelW := float32(296)
	panelH := float32(34)
	px := cx - panelW*0.5
	py := cy + outerR + 10.0

	if py+panelH > screenH-10 {
		py = cy - outerR - panelH - 10.0
	}
	px = clampValFloat(px, 10, screenW-panelW-10)
	py = clampValFloat(py, 10, screenH-panelH-10)

	panel := rl.NewRectangle(px, py, panelW, panelH)
	swatch := rl.NewRectangle(px+8, py+8, 18, 18)

	var boxes [3]rl.Rectangle
	x := px + 34
	for i := 0; i < 3; i++ {
		boxes[i] = rl.NewRectangle(x+13, py+5, 40, 24)
		x += 58
	}
	autoBtn := rl.NewRectangle(px+210, py+5, 44, 24)
	okBtn := rl.NewRectangle(px+258, py+5, 30, 24)

	return colorPickerGeom{
		center:  rl.NewVector2(cx, cy),
		innerR:  innerR,
		outerR:  outerR,
		panel:   panel,
		swatch:  swatch,
		boxes:   boxes,
		autoBtn: autoBtn,
		okBtn:   okBtn,
	}
}

func (b *DetectiveBoard) openColorPicker(c BoardCard) {
	if b.editingCardID != "" {
		b.commitEdit()
	}
	b.bringCardToFront(c.ID)
	b.colorPickCardID = c.ID
	b.rgbFocus = -1
	b.draggingColorRing = false
	b.syncRGBInputsFromColor(c.accentColor())
}

func (b *DetectiveBoard) closeColorPicker() {
	if b.colorPickCardID == "" {
		return
	}
	b.colorPickCardID = ""
	b.rgbFocus = -1
	b.draggingColorRing = false
	b.hoveredRingIdx = -1
	b.save()
}

func (b *DetectiveBoard) syncRGBInputsFromColor(col color.RGBA) {
	b.rgbInputs[0].SetText(strconv.Itoa(int(col.R)))
	b.rgbInputs[1].SetText(strconv.Itoa(int(col.G)))
	b.rgbInputs[2].SetText(strconv.Itoa(int(col.B)))
}

func (b *DetectiveBoard) ringSegmentAt(mouse rl.Vector2, g colorPickerGeom, pad float32) int {
	dx := float64(mouse.X - g.center.X)
	dy := float64(mouse.Y - g.center.Y)
	dist := float32(math.Hypot(dx, dy))
	if dist < g.innerR-pad || dist > g.outerR+pad {
		return -1
	}
	ang := math.Atan2(dy, dx) + math.Pi*0.5
	for ang < 0 {
		ang += math.Pi * 2.0
	}
	for ang >= math.Pi*2.0 {
		ang -= math.Pi * 2.0
	}
	n := len(colorWheelPalette)
	idx := int(ang / (math.Pi * 2.0) * float64(n))
	if idx < 0 {
		idx = 0
	}
	if idx >= n {
		idx = n - 1
	}
	return idx
}

func parseFullColorString(raw string) (r, g, b uint8, ok bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, 0, 0, false
	}

	hexStr := strings.TrimPrefix(s, "#")
	if len(hexStr) == 6 && (strings.HasPrefix(s, "#") || strings.ContainsAny(strings.ToUpper(hexStr), "ABCDEF")) {
		v, err := strconv.ParseUint(hexStr, 16, 32)
		if err == nil {
			return uint8((v >> 16) & 0xFF), uint8((v >> 8) & 0xFF), uint8(v & 0xFF), true
		}
	}

	clean := strings.TrimPrefix(strings.ToLower(s), "rgb")
	clean = strings.Trim(clean, "()[] ")
	parts := strings.FieldsFunc(clean, func(ch rune) bool {
		return ch == ',' || ch == ';' || ch == ' ' || ch == '\t'
	})
	if len(parts) == 3 {
		v0, e0 := strconv.Atoi(parts[0])
		v1, e1 := strconv.Atoi(parts[1])
		v2, e2 := strconv.Atoi(parts[2])
		if e0 == nil && e1 == nil && e2 == nil {
			return uint8(clampInt(v0, 0, 255)), uint8(clampInt(v1, 0, 255)), uint8(clampInt(v2, 0, 255)), true
		}
	}
	return 0, 0, 0, false
}

func (b *DetectiveBoard) applyRGBInputChange(card *BoardCard, ch int) {
	raw := b.rgbInputs[ch].String()
	if r, g, bl, ok := parseFullColorString(raw); ok {
		card.setRGB(r, g, bl)
		b.syncRGBInputsFromColor(card.accentColor())
		b.save()
		b.setStatus(fmt.Sprintf("Цвет RGB(%d, %d, %d)", r, g, bl), 1.8)
		return
	}

	var digits []rune
	for _, r := range []rune(raw) {
		if r >= '0' && r <= '9' {
			digits = append(digits, r)
		}
	}
	val := 0
	cleanStr := string(digits)
	if cleanStr != "" {
		n, err := strconv.Atoi(cleanStr)
		if err == nil {
			if n > 255 {
				n = 255
				cleanStr = "255"
			}
			val = n
		}
	}
	if cleanStr != raw {
		b.rgbInputs[ch].SetText(cleanStr)
	}

	cur := card.accentColor()
	switch ch {
	case 0:
		cur.R = uint8(val)
	case 1:
		cur.G = uint8(val)
	case 2:
		cur.B = uint8(val)
	}
	card.setRGB(cur.R, cur.G, cur.B)
	b.save()
}

// ContainsPoint для click-through и Z-порядка окон
func (b *DetectiveBoard) ContainsPoint(x, y, screenW, screenH float32) bool {
	if !b.Open {
		return false
	}
	if b.IsInteracting() {
		return true
	}
	vp := b.activeViewport(screenW, screenH)
	pt := rl.NewVector2(x, y)

	if b.colorPickCardID != "" {
		if c := b.findCard(b.colorPickCardID); c != nil {
			g := b.colorPickerGeometry(*c, vp, screenW, screenH)
			if rl.CheckCollisionPointRec(pt, g.panel) {
				return true
			}
			dist := float32(math.Hypot(float64(pt.X-g.center.X), float64(pt.Y-g.center.Y)))
			if dist <= g.outerR+8 {
				return true
			}
		}
	}
	if b.editingCardID != "" {
		if rl.CheckCollisionPointRec(pt, b.editBarRect(vp)) {
			return true
		}
	}

	if !b.TransparentBG {
		if b.Fullscreen {
			return rl.CheckCollisionPointRec(pt, vp)
		}
		const pad = float32(10)
		outer := rl.NewRectangle(vp.X-pad, vp.Y-pad, vp.Width+pad*2, vp.Height+pad*2)
		return rl.CheckCollisionPointRec(pt, outer)
	}

	if rl.CheckCollisionPointRec(pt, b.toolbarRect(vp)) {
		return true
	}
	for _, c := range b.Cards {
		r, _, _ := b.cardScreenRect(c, vp)
		pad := rl.NewRectangle(r.X-8, r.Y-8, r.Width+16, r.Height+16)
		if rl.CheckCollisionPointRec(pt, pad) {
			return true
		}
	}
	return false
}

// --- Связи, теги и семантическая кластеризация ---

func hashStringFNV64(s string) uint64 {
	const (
		offset64 = 14695981039346656037
		prime64  = 1099511628211
	)
	var h uint64 = offset64
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= prime64
	}
	return h
}

func linkPairKey(a, b string) string {
	if a < b {
		return a + "|" + b
	}
	return b + "|" + a
}

func extractTags(text string) []string {
	var tags []string
	seen := make(map[string]bool)
	for _, word := range strings.Fields(text) {
		if !strings.HasPrefix(word, "#") {
			continue
		}
		clean := strings.TrimLeft(word, "#")
		clean = strings.TrimFunc(clean, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_'
		})
		clean = strings.ToLower(clean)
		if len([]rune(clean)) >= 2 && !seen[clean] {
			seen[clean] = true
			tags = append(tags, clean)
		}
	}
	return tags
}

func extractKeywords(text string) map[string]bool {
	words := make(map[string]bool)
	for _, raw := range strings.Fields(text) {
		if strings.HasPrefix(raw, "#") {
			continue
		}
		clean := strings.TrimFunc(strings.ToLower(raw), func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r)
		})
		rs := []rune(clean)
		if len(rs) < 4 || clusterStopWords[clean] {
			continue
		}
		if len(rs) > 5 {
			clean = string(rs[:5])
		}
		words[clean] = true
	}
	return words
}

func (b *DetectiveBoard) isCardPhysicsLocked(id string) bool {
	return id == b.dragCardID || id == b.resizeCardID || id == b.editingCardID || id == b.colorPickCardID || id == b.scrollCardID
}

func (b *DetectiveBoard) buildClusterSignature() string {
	cardParts := make([]string, len(b.Cards))
	for i := range b.Cards {
		c := &b.Cards[i]
		if !c.sigReady || c.sigText != c.Text {
			c.sigHash = hashStringFNV64(c.Text)
			c.sigText = c.Text
			c.sigReady = true
		}
		cardParts[i] = fmt.Sprintf("%s:%d:%d:%x",
			c.ID,
			int(math.Round(float64(c.W))),
			int(math.Round(float64(c.H))),
			c.sigHash,
		)
	}
	for i := 1; i < len(cardParts); i++ {
		for j := i; j > 0 && cardParts[j] < cardParts[j-1]; j-- {
			cardParts[j], cardParts[j-1] = cardParts[j-1], cardParts[j]
		}
	}

	linkParts := make([]string, len(b.ManualLinks))
	for i, l := range b.ManualLinks {
		linkParts[i] = linkPairKey(l.FromID, l.ToID)
	}
	for i := 1; i < len(linkParts); i++ {
		for j := i; j > 0 && linkParts[j] < linkParts[j-1]; j-- {
			linkParts[j], linkParts[j-1] = linkParts[j-1], linkParts[j]
		}
	}

	return strings.Join(cardParts, "|") + "||" + strings.Join(linkParts, ";")
}

type packedMember struct {
	idx int
	lx  float32
	ly  float32
}

type layoutBox struct {
	cx        float32
	cy        float32
	w         float32
	h         float32
	isCluster bool
	members   []packedMember
}

func (b *DetectiveBoard) packClusterBox(members []int, innerGap float32) layoutBox {
	sorted := make([]int, len(members))
	copy(sorted, members)
	for i := 1; i < len(sorted); i++ {
		for j := i; j > 0; j-- {
			ca, cb := b.Cards[sorted[j-1]], b.Cards[sorted[j]]
			less := false
			if cb.H != ca.H {
				less = cb.H > ca.H
			} else if cb.W != ca.W {
				less = cb.W > ca.W
			} else {
				less = cb.ID < ca.ID
			}
			if !less {
				break
			}
			sorted[j-1], sorted[j] = sorted[j], sorted[j-1]
		}
	}

	totalArea := float32(0)
	maxW := float32(0)
	minX, minY := float32(math.MaxFloat32), float32(math.MaxFloat32)
	maxX, maxY := float32(-math.MaxFloat32), float32(-math.MaxFloat32)

	for _, idx := range sorted {
		c := b.Cards[idx]
		totalArea += (c.W + innerGap) * (c.H + innerGap)
		if c.W > maxW {
			maxW = c.W
		}
		if l := c.X - c.W*0.5; l < minX {
			minX = l
		}
		if r := c.X + c.W*0.5; r > maxX {
			maxX = r
		}
		if t := c.Y - c.H*0.5; t < minY {
			minY = t
		}
		if bt := c.Y + c.H*0.5; bt > maxY {
			maxY = bt
		}
	}

	targetRowW := maxFloat(maxW, float32(math.Sqrt(float64(totalArea)))*1.38)

	type rowItem struct {
		idx int
		x   float32
	}
	type packRow struct {
		items []rowItem
		w     float32
		h     float32
	}

	var rows []packRow
	var cur packRow
	for _, idx := range sorted {
		c := b.Cards[idx]
		nextW := c.W
		if len(cur.items) > 0 {
			nextW = cur.w + innerGap + c.W
		}
		if len(cur.items) > 0 && nextW > targetRowW {
			rows = append(rows, cur)
			cur = packRow{}
		}
		x := float32(0)
		if len(cur.items) > 0 {
			x = cur.w + innerGap
		}
		cur.items = append(cur.items, rowItem{idx: idx, x: x})
		cur.w = x + c.W
		if c.H > cur.h {
			cur.h = c.H
		}
	}
	if len(cur.items) > 0 {
		rows = append(rows, cur)
	}

	boxW := float32(0)
	boxH := float32(0)
	for i, rw := range rows {
		if rw.w > boxW {
			boxW = rw.w
		}
		if i > 0 {
			boxH += innerGap
		}
		boxH += rw.h
	}

	packed := make([]packedMember, 0, len(sorted))
	curY := -boxH * 0.5
	for _, rw := range rows {
		rowLeft := -rw.w * 0.5
		for _, it := range rw.items {
			c := b.Cards[it.idx]
			packed = append(packed, packedMember{
				idx: it.idx,
				lx:  rowLeft + it.x + c.W*0.5,
				ly:  curY + rw.h*0.5,
			})
		}
		curY += rw.h + innerGap
	}

	return layoutBox{
		cx:        (minX + maxX) * 0.5,
		cy:        (minY + maxY) * 0.5,
		w:         boxW,
		h:         boxH,
		isCluster: true,
		members:   packed,
	}
}

func isSpotFreeForSolo(x, y, w, h float32, placed []layoutBox, soloGap, clusterGap float32) bool {
	for _, pb := range placed {
		reqGap := soloGap
		if pb.isCluster {
			reqGap = clusterGap
		}
		if float32(math.Abs(float64(x-pb.cx))) < (w+pb.w)*0.5+reqGap &&
			float32(math.Abs(float64(y-pb.cy))) < (h+pb.h)*0.5+reqGap {
			return false
		}
	}
	return true
}

func (b *DetectiveBoard) recomputeClusterTargets() {
	n := len(b.Cards)
	if b.clusterTargets == nil {
		b.clusterTargets = make(map[string]rl.Vector2, n)
	} else {
		for k := range b.clusterTargets {
			delete(b.clusterTargets, k)
		}
	}
	if n == 0 {
		return
	}

	manualSet := make(map[string]bool, len(b.ManualLinks))
	for _, l := range b.ManualLinks {
		manualSet[linkPairKey(l.FromID, l.ToID)] = true
	}

	tags := make([]map[string]bool, n)
	kws := make([]map[string]bool, n)
	for i, c := range b.Cards {
		tset := make(map[string]bool)
		for _, tg := range extractTags(c.Text) {
			tset[tg] = true
		}
		tags[i] = tset
		kws[i] = extractKeywords(c.Text)
	}

	connected := make([]bool, n*n)
	for i := 0; i < n; i++ {
		for j := i + 1; j < n; j++ {
			ok := manualSet[linkPairKey(b.Cards[i].ID, b.Cards[j].ID)]
			if !ok {
				for tg := range tags[i] {
					if tags[j][tg] {
						ok = true
						break
					}
				}
			}
			if !ok {
				for kw := range kws[i] {
					if kws[j][kw] {
						ok = true
						break
					}
				}
			}
			if ok {
				connected[i*n+j] = true
				connected[j*n+i] = true
			}
		}
	}

	visited := make([]bool, n)
	var clusterBoxes []layoutBox
	var soloIndices []int

	const (
		innerGap   = float32(58.0)
		soloGap    = float32(64.0)
		clusterGap = float32(155.0)
	)

	for i := 0; i < n; i++ {
		if visited[i] {
			continue
		}
		queue := []int{i}
		visited[i] = true
		var members []int
		for len(queue) > 0 {
			u := queue[0]
			queue = queue[1:]
			members = append(members, u)
			for v := 0; v < n; v++ {
				if !visited[v] && connected[u*n+v] {
					visited[v] = true
					queue = append(queue, v)
				}
			}
		}
		if len(members) >= 2 {
			clusterBoxes = append(clusterBoxes, b.packClusterBox(members, innerGap))
		} else {
			soloIndices = append(soloIndices, members[0])
		}
	}

	if len(clusterBoxes) > 1 {
		origX, origY := float32(0), float32(0)
		for _, cb := range clusterBoxes {
			origX += cb.cx
			origY += cb.cy
		}
		origX /= float32(len(clusterBoxes))
		origY /= float32(len(clusterBoxes))

		for iter := 0; iter < 80; iter++ {
			anyHit := false
			for i := 0; i < len(clusterBoxes); i++ {
				for j := i + 1; j < len(clusterBoxes); j++ {
					a := &clusterBoxes[i]
					c := &clusterBoxes[j]
					dx := c.cx - a.cx
					dy := c.cy - a.cy
					ovX := (a.w+c.w)*0.5 + clusterGap - float32(math.Abs(float64(dx)))
					ovY := (a.h+c.h)*0.5 + clusterGap - float32(math.Abs(float64(dy)))
					if ovX <= 0.1 || ovY <= 0.1 {
						continue
					}
					anyHit = true
					if ovX < ovY {
						sign := float32(1)
						if dx < 0 || (dx == 0 && i > j) {
							sign = -1
						}
						shift := (ovX*0.5 + 0.5) * sign
						a.cx -= shift
						c.cx += shift
					} else {
						sign := float32(1)
						if dy < 0 || (dy == 0 && i > j) {
							sign = -1
						}
						shift := (ovY*0.5 + 0.5) * sign
						a.cy -= shift
						c.cy += shift
					}
				}
			}
			if !anyHit {
				break
			}
		}

		newX, newY := float32(0), float32(0)
		for _, cb := range clusterBoxes {
			newX += cb.cx
			newY += cb.cy
		}
		newX /= float32(len(clusterBoxes))
		newY /= float32(len(clusterBoxes))
		shiftX := origX - newX
		shiftY := origY - newY
		for i := range clusterBoxes {
			clusterBoxes[i].cx += shiftX
			clusterBoxes[i].cy += shiftY
		}
	}

	placed := make([]layoutBox, 0, len(clusterBoxes)+len(soloIndices))
	for _, cb := range clusterBoxes {
		placed = append(placed, cb)
		for _, m := range cb.members {
			card := b.Cards[m.idx]
			b.clusterTargets[card.ID] = rl.NewVector2(cb.cx+m.lx, cb.cy+m.ly)
		}
	}

	for _, idx := range soloIndices {
		c := b.Cards[idx]
		tx, ty := c.X, c.Y
		if !isSpotFreeForSolo(tx, ty, c.W, c.H, placed, soloGap, clusterGap) {
			found := false
			const angleSteps = 24
			for r := float32(18); r <= 2600 && !found; r += 18 {
				for s := 0; s < angleSteps; s++ {
					ang := float64(s) * (math.Pi * 2.0 / angleSteps)
					cx := c.X + r*float32(math.Cos(ang))
					cy := c.Y + r*float32(math.Sin(ang))
					if isSpotFreeForSolo(cx, cy, c.W, c.H, placed, soloGap, clusterGap) {
						tx, ty = cx, cy
						found = true
						break
					}
				}
			}
		}
		b.clusterTargets[c.ID] = rl.NewVector2(tx, ty)
		placed = append(placed, layoutBox{
			cx:        tx,
			cy:        ty,
			w:         c.W,
			h:         c.H,
			isCluster: false,
		})
	}

	b.layoutMoving = true
}

func (b *DetectiveBoard) stepClustering(dt float32) {
	if len(b.Cards) < 2 {
		return
	}
	if dt > 0.033 {
		dt = 0.033
	}

	anyLocked := false
	for _, c := range b.Cards {
		if b.isCardPhysicsLocked(c.ID) {
			anyLocked = true
			break
		}
	}

	sig := b.buildClusterSignature()
	needRecompute := !b.clusterWasActive ||
		(!anyLocked && sig != b.clusterSig) ||
		(b.clusterWasLocked && !anyLocked)

	if needRecompute {
		b.recomputeClusterTargets()
		b.clusterSig = sig
	}

	b.clusterWasActive = true
	b.clusterWasLocked = anyLocked

	lerpT := float32(1.0 - math.Exp(float64(-11.0*dt)))
	stillMoving := false

	for i := range b.Cards {
		c := &b.Cards[i]
		if b.isCardPhysicsLocked(c.ID) {
			continue
		}
		target, ok := b.clusterTargets[c.ID]
		if !ok {
			continue
		}
		dx := target.X - c.X
		dy := target.Y - c.Y
		dist := float32(math.Hypot(float64(dx), float64(dy)))
		if dist <= 0.6 {
			c.X = target.X
			c.Y = target.Y
		} else {
			c.X += dx * lerpT
			c.Y += dy * lerpT
			stillMoving = true
		}
	}

	if b.layoutMoving && !stillMoving {
		b.layoutMoving = false
		b.save()
	}
}

func (b *DetectiveBoard) rebuildAutoLinks() {
	manualSet := make(map[string]bool, len(b.ManualLinks))
	for _, l := range b.ManualLinks {
		manualSet[linkPairKey(l.FromID, l.ToID)] = true
	}

	tagMap := make(map[string][]int)
	for i, c := range b.Cards {
		for _, tag := range extractTags(c.Text) {
			tagMap[tag] = append(tagMap[tag], i)
		}
	}

	tagNames := make([]string, 0, len(tagMap))
	for tag := range tagMap {
		tagNames = append(tagNames, tag)
	}
	for i := 1; i < len(tagNames); i++ {
		for j := i; j > 0 && tagNames[j] < tagNames[j-1]; j-- {
			tagNames[j], tagNames[j-1] = tagNames[j-1], tagNames[j]
		}
	}

	var autos []BoardLink
	added := make(map[string]bool)
	for _, tag := range tagNames {
		idxs := tagMap[tag]
		m := len(idxs)
		if m < 2 {
			continue
		}
		inTree := make([]bool, m)
		inTree[0] = true
		for step := 1; step < m; step++ {
			bestU, bestV := -1, -1
			bestD := float64(math.MaxFloat64)
			for u := 0; u < m; u++ {
				if !inTree[u] {
					continue
				}
				cu := b.Cards[idxs[u]]
				for v := 0; v < m; v++ {
					if inTree[v] {
						continue
					}
					cv := b.Cards[idxs[v]]
					d := math.Hypot(float64(cv.X-cu.X), float64(cv.Y-cu.Y))
					if d < bestD {
						bestD = d
						bestU = u
						bestV = v
					}
				}
			}
			if bestV < 0 {
				break
			}
			inTree[bestV] = true
			idA := b.Cards[idxs[bestU]].ID
			idB := b.Cards[idxs[bestV]].ID
			key := linkPairKey(idA, idB)
			if manualSet[key] || added[key] {
				continue
			}
			added[key] = true
			autos = append(autos, BoardLink{FromID: idA, ToID: idB, Auto: true, Tag: tag})
		}
	}
	b.autoLinks = autos
	b.rebuildTagClusterColors()
}

func (b *DetectiveBoard) toggleManualLink(idA, idB string) {
	if idA == "" || idB == "" || idA == idB {
		return
	}
	targetKey := linkPairKey(idA, idB)
	for i, l := range b.ManualLinks {
		if linkPairKey(l.FromID, l.ToID) == targetKey {
			b.ManualLinks = append(b.ManualLinks[:i], b.ManualLinks[i+1:]...)
			b.rebuildAutoLinks()
			b.save()
			b.setStatus("Нить снята", 1.8)
			return
		}
	}
	b.ManualLinks = append(b.ManualLinks, BoardLink{FromID: idA, ToID: idB})
	b.rebuildAutoLinks()
	b.bringCardToFront(idB)
	b.save()
	b.setStatus("Связь установлена", 1.8)
	if b.OnBoardChanged != nil {
		b.OnBoardChanged()
	}
}

func (b *DetectiveBoard) deleteCard(id string) {
	b.deleteCardInternal(id, true)
}

func (b *DetectiveBoard) deleteCardInternal(id string, notify bool) {
	var deleted BoardCard
	found := false
	for i, c := range b.Cards {
		if c.ID == id {
			deleted = c
			found = true
			if c.ImagePath != "" {
				if tex, ok := b.textures[c.ImagePath]; ok {
					rl.UnloadTexture(tex)
					delete(b.textures, c.ImagePath)
				}
				if c.FilePath == "" {
					_ = os.Remove(c.ImagePath)
				}
			}
			b.Cards = append(b.Cards[:i], b.Cards[i+1:]...)
			break
		}
	}
	if !found {
		return
	}
	delete(b.cardVel, id)
	filtered := b.ManualLinks[:0]
	for _, l := range b.ManualLinks {
		if l.FromID != id && l.ToID != id {
			filtered = append(filtered, l)
		}
	}
	b.ManualLinks = filtered
	if b.editingCardID == id {
		b.editingCardID = ""
	}
	if b.colorPickCardID == id {
		b.colorPickCardID = ""
	}
	if b.scrollCardID == id {
		b.scrollCardID = ""
	}
	b.rebuildAutoLinks()
	b.save()
	b.setStatus("Карточка удалена", 1.8)
	if notify && b.OnCardDeleted != nil {
		b.OnCardDeleted(deleted)
	}
}

func (b *DetectiveBoard) findCard(id string) *BoardCard {
	for i := range b.Cards {
		if b.Cards[i].ID == id {
			return &b.Cards[i]
		}
	}
	return nil
}

func (b *DetectiveBoard) collectConnectedIDs(startID string) map[string]bool {
	adj := make(map[string][]string, len(b.Cards))
	addEdge := func(a, c string) {
		adj[a] = append(adj[a], c)
		adj[c] = append(adj[c], a)
	}
	for _, l := range b.ManualLinks {
		addEdge(l.FromID, l.ToID)
	}
	if b.AutoLinksOn {
		for _, l := range b.autoLinks {
			addEdge(l.FromID, l.ToID)
		}
	}

	visited := map[string]bool{startID: true}
	queue := []string{startID}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, nxt := range adj[cur] {
			if !visited[nxt] {
				visited[nxt] = true
				queue = append(queue, nxt)
			}
		}
	}
	return visited
}

// bringCardToFront поднимает наверх всю связанную группу карточек, а саму нажатую ставит самой верхней
func (b *DetectiveBoard) bringCardToFront(id string) {
	if b.findCard(id) == nil {
		return
	}
	connected := b.collectConnectedIDs(id)

	others := make([]BoardCard, 0, len(b.Cards))
	group := make([]BoardCard, 0, len(connected))
	var clicked BoardCard
	foundClicked := false

	for _, c := range b.Cards {
		if c.ID == id {
			clicked = c
			foundClicked = true
		} else if connected[c.ID] {
			group = append(group, c)
		} else {
			others = append(others, c)
		}
	}
	if !foundClicked {
		return
	}

	reordered := make([]BoardCard, 0, len(b.Cards))
	reordered = append(reordered, others...)
	reordered = append(reordered, group...)
	reordered = append(reordered, clicked)
	b.Cards = reordered
}

func (b *DetectiveBoard) startEditCard(c BoardCard, selectAll bool) {
	if b.colorPickCardID != "" {
		b.closeColorPicker()
	}
	b.editingCardID = c.ID
	b.editOrigText = c.Text
	b.editInput.SetText(c.Text)
	if selectAll && len(b.editInput.Text) > 0 {
		b.editInput.SelAnchor = 0
		b.editInput.Cursor = len(b.editInput.Text)
	}
}

func (b *DetectiveBoard) cancelEdit() {
	if b.editingCardID == "" {
		return
	}
	if c := b.findCard(b.editingCardID); c != nil {
		c.Text = b.editOrigText
	}
	b.editingCardID = ""
	b.rebuildAutoLinks()
}

func (b *DetectiveBoard) commitEdit() {
	if b.editingCardID == "" {
		return
	}
	if c := b.findCard(b.editingCardID); c != nil {
		txt := strings.TrimSpace(b.editInput.String())
		if txt != "" || c.ImagePath != "" || c.FilePath != "" {
			c.Text = txt
		} else {
			c.Text = b.editOrigText
		}
		b.rebuildAutoLinks()
		b.save()
		b.setStatus("Запись сохранена", 1.8)
	}
	b.editingCardID = ""
}

// --- Физика каждого кадра ---

func (b *DetectiveBoard) StepPhysics(dt, screenW, screenH float32) {
	if !b.Open {
		return
	}

	if b.ClusterActive {
		b.stepClustering(dt)
	} else {
		b.clusterWasActive = false
		b.layoutMoving = false
	}

	vp := b.activeViewport(screenW, screenH)
	b.ensurePCBRoutes()

	if b.linkFromID != "" && b.liveLinkRope != nil {
		if c := b.findCard(b.linkFromID); c != nil {
			ax, ay := b.cardPinWorldPos(*c)
			mouse := uiMousePos()
			mx, my := b.screenToWorld(mouse.X, mouse.Y, vp)
			b.liveLinkRope.Step(dt, ax, ay, mx, my)
		}
	}
}

// --- Панель управления ---

type boardToolbarButtons struct {
	addBtn     rl.Rectangle
	shotBtn    rl.Rectangle
	fileBtn    rl.Rectangle
	clusterBtn rl.Rectangle
	autoBtn    rl.Rectangle
	lensBtn    rl.Rectangle
	bgBtn      rl.Rectangle
	fullBtn    rl.Rectangle
	closeBtn   rl.Rectangle
}

func (b *DetectiveBoard) toolbarButtons(tb rl.Rectangle) boardToolbarButtons {
	y := tb.Y + (tb.Height-28)*0.5
	const gap = float32(6)
	if b.TransparentBG {
		x := tb.X + 8
		addBtn := rl.NewRectangle(x, y, 86, 28)
		x += addBtn.Width + gap
		shotBtn := rl.NewRectangle(x, y, 80, 28)
		x += shotBtn.Width + gap
		fileBtn := rl.NewRectangle(x, y, 74, 28)
		x += fileBtn.Width + gap
		clusterBtn := rl.NewRectangle(x, y, 76, 28)
		x += clusterBtn.Width + gap
		autoBtn := rl.NewRectangle(x, y, 54, 28)
		x += autoBtn.Width + gap
		lensBtn := rl.NewRectangle(x, y, 60, 28)
		x += lensBtn.Width + gap
		bgBtn := rl.NewRectangle(x, y, 48, 28)
		x += bgBtn.Width + gap
		fullBtn := rl.NewRectangle(x, y, 30, 28)
		closeBtn := rl.NewRectangle(tb.X+tb.Width-36, y, 28, 28)
		return boardToolbarButtons{
			addBtn: addBtn, shotBtn: shotBtn, fileBtn: fileBtn, clusterBtn: clusterBtn,
			autoBtn: autoBtn, lensBtn: lensBtn, bgBtn: bgBtn,
			fullBtn: fullBtn, closeBtn: closeBtn,
		}
	}

	r := tb.X + tb.Width - 8
	closeBtn := rl.NewRectangle(r-28, y, 28, 28)
	r = closeBtn.X - gap
	fullBtn := rl.NewRectangle(r-30, y, 30, 28)
	r = fullBtn.X - gap
	bgBtn := rl.NewRectangle(r-48, y, 48, 28)
	r = bgBtn.X - gap
	lensBtn := rl.NewRectangle(r-60, y, 60, 28)
	r = lensBtn.X - gap
	autoBtn := rl.NewRectangle(r-54, y, 54, 28)
	r = autoBtn.X - gap
	clusterBtn := rl.NewRectangle(r-76, y, 76, 28)
	r = clusterBtn.X - gap
	fileBtn := rl.NewRectangle(r-74, y, 74, 28)
	r = fileBtn.X - gap
	shotBtn := rl.NewRectangle(r-80, y, 80, 28)
	r = shotBtn.X - gap
	addBtn := rl.NewRectangle(r-86, y, 86, 28)

	return boardToolbarButtons{
		addBtn: addBtn, shotBtn: shotBtn, fileBtn: fileBtn, clusterBtn: clusterBtn,
		autoBtn: autoBtn, lensBtn: lensBtn, bgBtn: bgBtn,
		fullBtn: fullBtn, closeBtn: closeBtn,
	}
}

// --- Расчёт переполнения текста и геометрии ползунка с кешированием ---

func (b *DetectiveBoard) cardTextMetrics(c *BoardCard, rect rl.Rectangle, scale float32) (lines []wrappedCardLine, lineStep, bodyTop, bodyH, contentH float32) {
	effScale := b.Zoom * scale
	headH := 23.0 * effScale
	bodyTop = rect.Y + headH + 5.0*effScale
	bodyH = rect.Height - headH - 12.0*effScale
	maxTextW := c.W - 22.0
	if maxTextW < 40 {
		maxTextW = 40
	}
	if !c.wrapReady || c.wrapText != c.Text || math.Abs(float64(c.wrapMaxW-maxTextW)) > 0.5 {
		c.wrapCache = b.wrapCardTextWithOffsets(c.Text, maxTextW, 11.5)
		c.wrapText = c.Text
		c.wrapMaxW = maxTextW
		c.wrapReady = true
	}
	lines = c.wrapCache
	lineStep = 14.5 * effScale
	contentH = float32(len(lines)) * lineStep
	return
}

func (b *DetectiveBoard) cardScrollbarGeom(c *BoardCard, rect rl.Rectangle, scale float32) cardScrollGeom {
	if c.ImagePath != "" {
		return cardScrollGeom{}
	}
	_, _, bodyTop, bodyH, contentH := b.cardTextMetrics(c, rect, scale)
	maxScr := contentH - bodyH
	if maxScr <= 2 || bodyH <= 18 {
		return cardScrollGeom{}
	}
	trackTop := bodyTop + 2
	_, _, resizeRect := b.cardMiniBtnRects(rect, scale)
	trackBot := resizeRect.Y - 3
	if trackBot > bodyTop+bodyH-2 {
		trackBot = bodyTop + bodyH - 2
	}
	trackH := trackBot - trackTop
	if trackH <= 10 {
		return cardScrollGeom{}
	}
	thumbH := trackH * (bodyH / contentH)
	if thumbH < 14 {
		thumbH = 14
	}
	if thumbH > trackH {
		thumbH = trackH
	}
	ratio := clamp01f(c.ScrollY / maxScr)
	thumbY := trackTop + (trackH-thumbH)*ratio
	barX := rect.X + rect.Width - 6

	return cardScrollGeom{
		hasScroll: true,
		barX:      barX,
		trackTop:  trackTop,
		trackH:    trackH,
		thumbY:    thumbY,
		thumbH:    thumbH,
		hitRect:   rl.NewRectangle(barX-8, trackTop-2, 15, trackH+4),
		thumbRect: rl.NewRectangle(barX-8, thumbY-2, 15, thumbH+4),
		maxScr:    maxScr,
	}
}

// --- Обновление ввода ---

func (b *DetectiveBoard) Update(dt, screenW, screenH float32, blockedByOverlay bool) (consumed bool) {
	b.flushPendingFiles()
	b.flushAsyncLoads()
	if !b.Open {
		return false
	}

	b.StepPhysics(dt, screenW, screenH)

	if blockedByOverlay && !b.IsInteracting() && !b.IsEditing() {
		b.hoveredCardID = ""
		b.hoveredManualKey = ""
		b.hoveredAutoKey = ""
		return false
	}

	vp := b.activeViewport(screenW, screenH)
	tb := b.toolbarRect(vp)
	btns := b.toolbarButtons(tb)
	mouse := uiMousePos()

	// 1. Радиальное кольцо выбора цвета + 3 поля R, G, B
	if b.colorPickCardID != "" {
		card := b.findCard(b.colorPickCardID)
		if card == nil {
			b.closeColorPicker()
			return true
		}

		if rl.IsKeyPressed(rl.KeyEscape) {
			b.closeColorPicker()
			return true
		}

		g := b.colorPickerGeometry(*card, vp, screenW, screenH)
		b.hoveredRingIdx = b.ringSegmentAt(mouse, g, 4)

		if b.draggingColorRing {
			if rl.IsMouseButtonDown(rl.MouseButtonLeft) {
				if idx := b.ringSegmentAt(mouse, g, 28); idx >= 0 {
					col := colorWheelPalette[idx]
					card.setRGB(col.R, col.G, col.B)
					b.syncRGBInputsFromColor(col)
				}
				return true
			}
			b.draggingColorRing = false
			b.save()
			return true
		}

		for i := 0; i < 3; i++ {
			if b.rgbInputs[i].HandleMouse(g.boxes[i], b.Font, 11) {
				b.rgbFocus = i
				return true
			}
		}

		if rl.IsKeyPressed(rl.KeyTab) {
			if b.rgbFocus < 0 {
				b.rgbFocus = 0
			} else {
				b.rgbFocus = (b.rgbFocus + 1) % 3
			}
			inp := b.rgbInputs[b.rgbFocus]
			if len(inp.Text) > 0 {
				inp.SelAnchor = 0
				inp.Cursor = len(inp.Text)
			}
			return true
		}

		if rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
			if rl.CheckCollisionPointRec(mouse, g.autoBtn) {
				card.HasColor = false
				b.rgbFocus = -1
				b.syncRGBInputsFromColor(card.accentColor())
				b.save()
				b.setStatus("Автоцвет кластера", 1.8)
				return true
			}
			if rl.CheckCollisionPointRec(mouse, g.okBtn) {
				b.closeColorPicker()
				return true
			}
			if idx := b.ringSegmentAt(mouse, g, 4); idx >= 0 {
				b.rgbFocus = -1
				b.draggingColorRing = true
				col := colorWheelPalette[idx]
				card.setRGB(col.R, col.G, col.B)
				b.syncRGBInputsFromColor(col)
				b.save()
				return true
			}
			if rl.CheckCollisionPointRec(mouse, g.panel) {
				return true
			}
			b.closeColorPicker()
			return true
		}

		if b.rgbFocus >= 0 && b.rgbFocus < 3 {
			prev := b.rgbInputs[b.rgbFocus].String()
			submitted := b.rgbInputs[b.rgbFocus].UpdateKeyboard(true)
			if b.rgbInputs[b.rgbFocus].String() != prev {
				b.applyRGBInputChange(card, b.rgbFocus)
			}
			if submitted {
				b.syncRGBInputsFromColor(card.accentColor())
				b.closeColorPicker()
			}
		}
		return true
	}

	// 2. Живое редактирование текста стикера / подписи скриншота
	if b.editingCardID != "" {
		if rl.IsKeyPressed(rl.KeyEscape) {
			b.cancelEdit()
			return true
		}

		card := b.findCard(b.editingCardID)
		if card == nil {
			b.editingCardID = ""
			return true
		}

		bar := b.editBarRect(vp)
		saveRect := rl.NewRectangle(bar.X+bar.Width-54, bar.Y+bar.Height-30, 48, 26)
		inArea := rl.NewRectangle(bar.X+8, bar.Y+5, bar.Width-68, bar.Height-10)
		cardRect, cardScale, _ := b.cardScreenRect(*card, vp)
		isNote := boardCardKind(*card) == boardFileKindNote

		if b.scrollCardID == card.ID {
			if rl.IsMouseButtonDown(rl.MouseButtonLeft) {
				sg := b.cardScrollbarGeom(card, cardRect, cardScale)
				if sg.hasScroll && sg.trackH > sg.thumbH {
					t := (mouse.Y - b.scrollGrabOffY - sg.trackTop) / (sg.trackH - sg.thumbH)
					card.ScrollY = clamp01f(t) * sg.maxScr
				}
				return true
			}
			b.scrollCardID = ""
			return true
		}

		if isNote && rl.CheckCollisionPointRec(mouse, cardRect) {
			if wheel := rl.GetMouseWheelMove(); wheel != 0 {
				_, _, _, bodyH, contentH := b.cardTextMetrics(card, cardRect, cardScale)
				maxScr := contentH - bodyH
				if maxScr > 0 {
					card.ScrollY = clampValFloat(card.ScrollY-wheel*22, 0, maxScr)
				}
			}
		}

		if b.editInput.HandleMouseMultiline(inArea, b.Font, 12.5) {
			return true
		}
		if rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
			if isNote {
				sg := b.cardScrollbarGeom(card, cardRect, cardScale)
				if sg.hasScroll && rl.CheckCollisionPointRec(mouse, sg.hitRect) {
					b.scrollCardID = card.ID
					if rl.CheckCollisionPointRec(mouse, sg.thumbRect) {
						b.scrollGrabOffY = mouse.Y - sg.thumbY
					} else {
						b.scrollGrabOffY = sg.thumbH * 0.5
						if sg.trackH > sg.thumbH {
							t := (mouse.Y - b.scrollGrabOffY - sg.trackTop) / (sg.trackH - sg.thumbH)
							card.ScrollY = clamp01f(t) * sg.maxScr
						}
					}
					return true
				}
			}
			if rl.CheckCollisionPointRec(mouse, saveRect) {
				b.commitEdit()
				return true
			}
			if !rl.CheckCollisionPointRec(mouse, bar) && !rl.CheckCollisionPointRec(mouse, cardRect) {
				b.commitEdit()
			} else {
				return true
			}
		}

		prev := b.editInput.String()
		submitted := b.editInput.UpdateKeyboard(true)
		if curTxt := b.editInput.String(); curTxt != prev {
			card.Text = curTxt
			b.rebuildTagClusterColors()
			if isNote {
				b.ensureEditCursorVisible(card, vp)
			}
		}
		if submitted {
			b.commitEdit()
			return true
		}
		return true
	}

	if !blockedByOverlay && rl.IsKeyPressed(rl.KeyEscape) {
		b.Close()
		return true
	}

	if b.scrubAudioPath != "" {
		if rl.IsMouseButtonDown(rl.MouseButtonLeft) && b.Player != nil {
			span := maxFloat(b.scrubTrackX1-b.scrubTrackX0, 1)
			ratio := clamp01f((mouse.X - b.scrubTrackX0) / span)
			b.scrubRatio = ratio
			now := rl.GetTime()
			if now-b.lastScrubSeek >= 0.045 {
				b.Player.Seek(b.scrubAudioPath, ratio)
				b.lastScrubSeek = now
			}
			return true
		}
		if b.Player != nil {
			b.Player.Seek(b.scrubAudioPath, b.scrubRatio)
		}
		b.scrubAudioPath = ""
		return true
	}

	// 3. Активные перетаскивания, растягивание и прокрутка ползунка карточки
	if b.scrollCardID != "" {
		if rl.IsMouseButtonDown(rl.MouseButtonLeft) {
			if c := b.findCard(b.scrollCardID); c != nil {
				rect, scale, _ := b.cardScreenRect(*c, vp)
				sg := b.cardScrollbarGeom(c, rect, scale)
				if sg.hasScroll && sg.trackH > sg.thumbH {
					t := (mouse.Y - b.scrollGrabOffY - sg.trackTop) / (sg.trackH - sg.thumbH)
					c.ScrollY = clamp01f(t) * sg.maxScr
				}
			}
			return true
		}
		b.scrollCardID = ""
		return true
	}

	if b.draggingWin {
		if rl.IsMouseButtonDown(rl.MouseButtonLeft) {
			b.WinRect.X = clampValFloat(mouse.X-b.dragWinOff.X, 6, screenW-b.WinRect.Width-6)
			b.WinRect.Y = clampValFloat(mouse.Y-b.dragWinOff.Y, 6, screenH-b.WinRect.Height-6)
			return true
		}
		b.draggingWin = false
	}

	if b.resizingWinMask != 0 {
		if rl.IsMouseButtonDown(rl.MouseButtonLeft) {
			left := b.resizeWinStart.X
			top := b.resizeWinStart.Y
			right := b.resizeWinStart.X + b.resizeWinStart.Width
			bottom := b.resizeWinStart.Y + b.resizeWinStart.Height

			if b.resizingWinMask&boardEdgeLeft != 0 {
				left = clampValFloat(mouse.X, 6, right-boardMinWinW)
			}
			if b.resizingWinMask&boardEdgeRight != 0 {
				right = clampValFloat(mouse.X, left+boardMinWinW, screenW-6)
			}
			if b.resizingWinMask&boardEdgeTop != 0 {
				top = clampValFloat(mouse.Y, 6, bottom-boardMinWinH)
			}
			if b.resizingWinMask&boardEdgeBottom != 0 {
				bottom = clampValFloat(mouse.Y, top+boardMinWinH, screenH-6)
			}
			b.WinRect = rl.NewRectangle(left, top, right-left, bottom-top)
			return true
		}
		b.resizingWinMask = 0
		return true
	}

	if b.panning {
		if rl.IsMouseButtonDown(rl.MouseButtonMiddle) || rl.IsMouseButtonDown(rl.MouseButtonRight) || rl.IsMouseButtonDown(rl.MouseButtonLeft) {
			b.CamX = b.panStartCam.X + (mouse.X-b.panStartM.X)/b.Zoom
			b.CamY = b.panStartCam.Y + (mouse.Y-b.panStartM.Y)/b.Zoom
			return true
		}
		b.panning = false
	}

	if b.resizeCardID != "" {
		if rl.IsMouseButtonDown(rl.MouseButtonLeft) {
			if c := b.findCard(b.resizeCardID); c != nil {
				wx, wy := b.screenToWorld(mouse.X, mouse.Y, vp)
				newW := clampValFloat(wx-b.resizeTopLeftW.X, boardMinCardW, boardMaxCardW)
				newH := clampValFloat(wy-b.resizeTopLeftW.Y, boardMinCardH, boardMaxCardH)
				c.W = newW
				c.H = newH
				c.X = b.resizeTopLeftW.X + newW*0.5
				c.Y = b.resizeTopLeftW.Y + newH*0.5
			}
			return true
		}
		b.resizeCardID = ""
		b.save()
		return true
	}

	if b.dragCardID != "" {
		if rl.IsMouseButtonDown(rl.MouseButtonLeft) {
			if c := b.findCard(b.dragCardID); c != nil {
				wx, wy := b.screenToWorld(mouse.X, mouse.Y, vp)
				c.X = wx - b.dragCardOff.X
				c.Y = wy - b.dragCardOff.Y
			}
			return true
		}
		b.dragCardID = ""
		b.rebuildAutoLinks()
		b.save()
		return true
	}

	if b.linkFromID != "" {
		if rl.IsMouseButtonDown(rl.MouseButtonLeft) {
			return true
		}
		for i := len(b.Cards) - 1; i >= 0; i-- {
			c := b.Cards[i]
			if c.ID == b.linkFromID {
				continue
			}
			r, _, _ := b.cardScreenRect(c, vp)
			if rl.CheckCollisionPointRec(mouse, r) {
				b.toggleManualLink(b.linkFromID, c.ID)
				break
			}
		}
		b.linkFromID = ""
		b.liveLinkRope = nil
		return true
	}

	inViewport := rl.CheckCollisionPointRec(mouse, vp)
	inToolbar := rl.CheckCollisionPointRec(mouse, tb)

	// 4. Колесо мыши: прокрутка длинного стикера или зум доски
	if inViewport && !inToolbar && (!b.TransparentBG || b.ContainsPoint(mouse.X, mouse.Y, screenW, screenH)) {
		if wheel := rl.GetMouseWheelMove(); wheel != 0 {
			ctrl := rl.IsKeyDown(rl.KeyLeftControl) || rl.IsKeyDown(rl.KeyRightControl)
			scrolledCard := false
			if !ctrl {
				for i := len(b.Cards) - 1; i >= 0; i-- {
					kind := boardCardKind(b.Cards[i])
					if kind != boardFileKindNote && kind != boardFileKindText {
						continue
					}
					rect, scale, _ := b.cardScreenRect(b.Cards[i], vp)
					if rl.CheckCollisionPointRec(mouse, rect) {
						if kind == boardFileKindText {
							tp := b.getTextPreview(b.Cards[i].FilePath)
							if tp.errMsg == "" {
								effScale := b.Zoom * scale
								headH := 23.0 * effScale
								nameFS := clampValFloat(9.8*effScale, 5.2, 12.0)
								bodyTop := rect.Y + headH + 4*effScale + nameFS + 4*effScale
								bodyH := rect.Y + rect.Height - bodyTop - 6*effScale
								lineStep := 11.8 * effScale
								contentH := float32(len(tp.lines)) * lineStep
								if maxScr := contentH - bodyH; maxScr > 2 {
									b.Cards[i].ScrollY = clampValFloat(b.Cards[i].ScrollY-wheel*22, 0, maxScr)
									scrolledCard = true
								}
							}
						} else {
							_, _, _, bodyH, contentH := b.cardTextMetrics(&b.Cards[i], rect, scale)
							if maxScr := contentH - bodyH; maxScr > 2 {
								b.Cards[i].ScrollY = clampValFloat(b.Cards[i].ScrollY-wheel*22, 0, maxScr)
								scrolledCard = true
							}
						}
						break
					}
				}
			}
			if !scrolledCard {
				b.Zoom = clampValFloat(b.Zoom+wheel*0.09, 0.55, 1.55)
			}
		}
	}

	// 5. Наведение на карточку и перерезание ручной дорожки по ПКМ
	b.hoveredCardID = ""
	b.hoveredManualKey = ""
	b.hoveredAutoKey = ""
	if inViewport && !inToolbar {
		for i := len(b.Cards) - 1; i >= 0; i-- {
			r, _, _ := b.cardScreenRect(b.Cards[i], vp)
			if rl.CheckCollisionPointRec(mouse, r) {
				b.hoveredCardID = b.Cards[i].ID
				break
			}
		}
		if b.hoveredCardID == "" {
			b.hoveredManualKey, b.hoveredAutoKey = b.findHoveredPCBLink(mouse, vp)
			if b.hoveredManualKey != "" && rl.IsMouseButtonPressed(rl.MouseButtonRight) {
				b.removeManualLinkByKey(b.hoveredManualKey)
				b.hoveredManualKey = ""
				return true
			}
		}
	}

	// Ресайз окна за 4 грани и 4 угла
	if mask := b.detectWinResizeMask(mouse); mask != 0 && rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
		b.resizingWinMask = mask
		b.resizeWinStart = b.WinRect
		return true
	}

	// 6. Клики по панели управления
	if inToolbar && rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
		switch {
		case rl.CheckCollisionPointRec(mouse, btns.closeBtn):
			b.Close()
			return true

		case rl.CheckCollisionPointRec(mouse, btns.fullBtn):
			b.Fullscreen = !b.Fullscreen
			if b.Fullscreen {
				b.setStatus("Полноэкранный режим", 1.8)
			} else {
				b.setStatus("Оконный режим", 1.8)
			}
			return true

		case rl.CheckCollisionPointRec(mouse, btns.bgBtn):
			b.TransparentBG = !b.TransparentBG
			b.Actions.Record("board.toggle_bg", "", "Доска: фон вкл/выкл", false)
			if b.TransparentBG {
				b.setStatus("Безоконный режим: поверх стола", 2.2)
			} else {
				b.setStatus("Фон доски включён", 1.8)
			}
			return true

		case rl.CheckCollisionPointRec(mouse, btns.lensBtn):
			b.LensEnabled = !b.LensEnabled
			b.Actions.Record("board.toggle_lens", "", "Доска: линза вкл/выкл", false)
			if b.LensEnabled {
				b.setStatus("Эффект линзы: ВКЛ", 1.8)
			} else {
				b.setStatus("Эффект линзы: ВЫКЛ", 1.8)
			}
			return true

		case rl.CheckCollisionPointRec(mouse, btns.autoBtn):
			b.AutoLinksOn = !b.AutoLinksOn
			b.Actions.Record("board.toggle_auto", "", "Доска: автосвязи вкл/выкл", false)
			if b.AutoLinksOn {
				b.setStatus("Автосвязи по #тегам: ВКЛ", 1.8)
			} else {
				b.setStatus("Автосвязи по #тегам: ВЫКЛ", 1.8)
			}
			return true

		case rl.CheckCollisionPointRec(mouse, btns.clusterBtn):
			b.ClusterActive = !b.ClusterActive
			b.Actions.Record("board.toggle_cluster", "", "Доска: кластеризация вкл/выкл", false)
			if b.ClusterActive {
				b.setStatus("Автокластеризация: ВКЛ", 2.0)
			} else {
				b.save()
				b.setStatus("Кластеры зафиксированы", 1.8)
			}
			return true

		case rl.CheckCollisionPointRec(mouse, btns.shotBtn):
			if b.OnRequestCapture != nil {
				b.OnRequestCapture()
			}
			return true

		case rl.CheckCollisionPointRec(mouse, btns.fileBtn):
			b.openAddFileDialog()
			return true

		case rl.CheckCollisionPointRec(mouse, btns.addBtn):
			b.AddNoteCard("Новая заметка #идея")
			if len(b.Cards) > 0 {
				b.startEditCard(b.Cards[len(b.Cards)-1], true)
			}
			return true

		default:
			if !b.Fullscreen && !b.TransparentBG {
				b.draggingWin = true
				b.dragWinOff = rl.NewVector2(mouse.X-b.WinRect.X, mouse.Y-b.WinRect.Y)
			}
			return true
		}
	}

	// 7. Взаимодействие с карточками
	if inViewport && !inToolbar && rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
		for i := len(b.Cards) - 1; i >= 0; i-- {
			c := b.Cards[i]
			rect, scale, _ := b.cardScreenRect(c, vp)
			pinPos := b.cardPinScreenPos(c, vp)

			if math.Hypot(float64(mouse.X-pinPos.X), float64(mouse.Y-pinPos.Y)) <= float64(11.0*b.Zoom*scale+4) {
				b.linkFromID = c.ID
				ax, ay := b.cardPinWorldPos(c)
				mx, my := b.screenToWorld(mouse.X, mouse.Y, vp)
				b.liveLinkRope = newVerletRope(ax, ay, mx, my)
				return true
			}

			if rl.CheckCollisionPointRec(mouse, rect) {
				delRect, colRect, resizeRect := b.cardMiniBtnRects(rect, scale)

				if rl.CheckCollisionPointRec(mouse, delRect) {
					b.deleteCard(c.ID)
					return true
				}
				if rl.CheckCollisionPointRec(mouse, colRect) {
					b.openColorPicker(c)
					return true
				}
				if rl.CheckCollisionPointRec(mouse, resizeRect) {
					b.bringCardToFront(c.ID)
					b.resizeCardID = c.ID
					b.resizeTopLeftW = rl.NewVector2(c.X-c.W*0.5, c.Y-c.H*0.5)
					return true
				}

				// Одиночный клик по центру видео-карточки (Play) сразу открывает видео
				if c.FilePath != "" && IsVideoFile(c.FilePath) {
					pcx := rect.X + rect.Width*0.5
					pcy := rect.Y + rect.Height*0.5
					if math.Hypot(float64(mouse.X-pcx), float64(mouse.Y-pcy)) <= float64(18.0*b.Zoom*scale+4) {
						b.bringCardToFront(c.ID)
						if err := OpenFileWithSystem(c.FilePath); err != nil {
							b.setStatus("Не удалось открыть видео", 2.2)
						} else {
							b.setStatus("Видео: "+filepath.Base(c.FilePath), 2.0)
						}
						return true
					}
				}

				// Аудио-карточка: Play/Pause и перемотка по полосе прогресса
				if boardCardKind(c) == boardFileKindAudio && b.Player != nil {
					playRect, trackHit, trX0, trX1, _ := b.audioCardControlRects(rect, b.Zoom*scale)
					if rl.CheckCollisionPointRec(mouse, playRect) {
						b.bringCardToFront(c.ID)
						b.Player.Toggle(c.FilePath)
						return true
					}
					if trX1 > trX0+12 && rl.CheckCollisionPointRec(mouse, trackHit) {
						b.bringCardToFront(c.ID)
						span := maxFloat(trX1-trX0, 1)
						ratio := clamp01f((mouse.X - trX0) / span)
						if !strings.EqualFold(b.Player.PlayingPath, c.FilePath) {
							b.Player.Toggle(c.FilePath)
						}
						b.scrubAudioPath = c.FilePath
						b.scrubTrackX0 = trX0
						b.scrubTrackX1 = trX1
						b.scrubRatio = ratio
						b.lastScrubSeek = rl.GetTime()
						b.Player.Seek(c.FilePath, ratio)
						return true
					}
				}

				// Захват ползунка прокрутки (до перетаскивания самой карточки)
				if boardCardKind(c) == boardFileKindNote {
					sg := b.cardScrollbarGeom(&b.Cards[i], rect, scale)
					if sg.hasScroll && rl.CheckCollisionPointRec(mouse, sg.hitRect) {
						b.bringCardToFront(c.ID)
						b.scrollCardID = c.ID
						if rl.CheckCollisionPointRec(mouse, sg.thumbRect) {
							b.scrollGrabOffY = mouse.Y - sg.thumbY
						} else {
							b.scrollGrabOffY = sg.thumbH * 0.5
							if sg.trackH > sg.thumbH {
								t := (mouse.Y - b.scrollGrabOffY - sg.trackTop) / (sg.trackH - sg.thumbH)
								if fc := b.findCard(c.ID); fc != nil {
									fc.ScrollY = clamp01f(t) * sg.maxScr
								}
							}
						}
						return true
					}
				}

				now := rl.GetTime()
				if b.lastClickID == c.ID && now-b.lastClickTime < 0.35 {
					b.lastClickID = ""
					b.bringCardToFront(c.ID)
					switch {
					case c.FilePath != "":
						if err := OpenFileWithSystem(c.FilePath); err != nil {
							b.setStatus("Не удалось открыть файл", 2.2)
						} else {
							b.setStatus("Открыто: "+filepath.Base(c.FilePath), 2.0)
						}
					case c.ImagePath != "":
						if err := OpenFileWithSystem(c.ImagePath); err != nil {
							b.setStatus("Не удалось открыть скриншот", 2.2)
						} else {
							b.setStatus("Открыт скриншот", 2.0)
						}
					default:
						b.setStatus("ПКМ по карточке — редактировать текст и #теги", 2.0)
					}
					return true
				}
				b.lastClickID = c.ID
				b.lastClickTime = now

				b.bringCardToFront(c.ID)
				b.dragCardID = c.ID
				wx, wy := b.screenToWorld(mouse.X, mouse.Y, vp)
				b.dragCardOff = rl.NewVector2(wx-c.X, wy-c.Y)
				return true
			}
		}

		if !b.TransparentBG {
			b.panning = true
			b.panStartM = mouse
			b.panStartCam = rl.NewVector2(b.CamX, b.CamY)
			return true
		}
	}

	// ПКМ по любой карточке — редактирование текста/подписи и #тегов
	if inViewport && !inToolbar && rl.IsMouseButtonPressed(rl.MouseButtonRight) {
		for i := len(b.Cards) - 1; i >= 0; i-- {
			c := b.Cards[i]
			rect, _, _ := b.cardScreenRect(c, vp)
			if rl.CheckCollisionPointRec(mouse, rect) {
				b.bringCardToFront(c.ID)
				b.startEditCard(c, false)
				return true
			}
		}
	}

	if inViewport && !inToolbar && (rl.IsMouseButtonPressed(rl.MouseButtonMiddle) || (!b.TransparentBG && rl.IsMouseButtonPressed(rl.MouseButtonRight))) {
		b.panning = true
		b.panStartM = mouse
		b.panStartCam = rl.NewVector2(b.CamX, b.CamY)
		return true
	}

	return !b.TransparentBG && inViewport
}

func (b *DetectiveBoard) ensureEditCursorVisible(card *BoardCard, vp rl.Rectangle) {
	rect, scale, _ := b.cardScreenRect(*card, vp)
	lines, lineStep, _, bodyH, contentH := b.cardTextMetrics(card, rect, scale)
	maxScr := contentH - bodyH
	if maxScr <= 0 {
		card.ScrollY = 0
		return
	}
	cur := b.editInput.Cursor
	lineIdx := len(lines) - 1
	for i, ln := range lines {
		if cur >= ln.startRune && cur <= ln.endRune {
			lineIdx = i
			break
		}
	}
	cursorY := float32(lineIdx) * lineStep
	if cursorY < card.ScrollY {
		card.ScrollY = cursorY
	} else if cursorY+lineStep > card.ScrollY+bodyH {
		card.ScrollY = cursorY + lineStep - bodyH
	}
	card.ScrollY = clampValFloat(card.ScrollY, 0, maxScr)
}

func (b *DetectiveBoard) findHoveredManualLink(mouse rl.Vector2, vp rl.Rectangle) string {
	cardIdx := make(map[string]int, len(b.Cards))
	topCardUnderMouse := -1
	for i, c := range b.Cards {
		cardIdx[c.ID] = i
		r, _, _ := b.cardScreenRect(c, vp)
		if rl.CheckCollisionPointRec(mouse, r) {
			topCardUnderMouse = i
		}
	}

	bestKey := ""
	bestLayer := -1
	for _, l := range b.ManualLinks {
		idxA, okA := cardIdx[l.FromID]
		idxB, okB := cardIdx[l.ToID]
		if !okA || !okB {
			continue
		}
		layer := idxA
		if idxB > layer {
			layer = idxB
		}
		// Если над курсором лежит карточка выше этой нити — нить перекрыта
		if topCardUnderMouse > layer || layer < bestLayer {
			continue
		}

		key := linkPairKey(l.FromID, l.ToID)
		rp, ok := b.ropes[key]
		if !ok || len(rp.pts) < 2 {
			continue
		}
		ca := b.Cards[idxA]
		cb := b.Cards[idxB]
		pts := b.ropeScreenPoints(rp, vp, b.cardPinScreenPos(ca, vp), b.cardPinScreenPos(cb, vp))
		for i := 0; i < len(pts)-1; i++ {
			if pointSegDist(mouse, pts[i], pts[i+1]) <= 7.0 {
				bestKey = key
				bestLayer = layer
				break
			}
		}
	}
	return bestKey
}

func (b *DetectiveBoard) ropeScreenPoints(rp *verletRope, vp rl.Rectangle, pinA, pinB rl.Vector2) []rl.Vector2 {
	n := len(rp.pts)
	if n < 2 {
		return nil
	}
	rawA := b.ropePointToScreen(rp.pts[0], vp)
	rawB := b.ropePointToScreen(rp.pts[n-1], vp)
	offAX, offAY := pinA.X-rawA.X, pinA.Y-rawA.Y
	offBX, offBY := pinB.X-rawB.X, pinB.Y-rawB.Y

	out := make([]rl.Vector2, n)
	for i := 0; i < n; i++ {
		t := float32(i) / float32(n-1)
		p := b.ropePointToScreen(rp.pts[i], vp)
		p.X += offAX*(1.0-t) + offBX*t
		p.Y += offAY*(1.0-t) + offBY*t
		out[i] = p
	}
	return out
}

func (b *DetectiveBoard) removeManualLinkByKey(key string) {
	for i, l := range b.ManualLinks {
		if linkPairKey(l.FromID, l.ToID) == key {
			b.ManualLinks = append(b.ManualLinks[:i], b.ManualLinks[i+1:]...)
			b.rebuildAutoLinks()
			b.save()
			b.setStatus("Нить перерезана", 1.8)
			return
		}
	}
}

func (b *DetectiveBoard) ropePointToScreen(p verletPoint, vp rl.Rectangle) rl.Vector2 {
	sx, sy := b.worldToScreenRaw(p.x, p.y, vp)
	return rl.NewVector2(sx, sy)
}

// --- Отрисовка ---

func (b *DetectiveBoard) Draw(screenW, screenH float32) {
	if !b.Open {
		return
	}

	vp := b.activeViewport(screenW, screenH)
	tb := b.toolbarRect(vp)
	cvp := b.contentViewport(vp)
	mouse := uiMousePos()

	if !b.TransparentBG {
		bg := mixColor(colInputBG, ColBG, 0.35)
		bg.A = ColBG.A
		if b.Fullscreen {
			rl.DrawRectangleRec(vp, bg)
		} else {
			rl.DrawRectangleRounded(vp, 0.04, 12, bg)
		}
		b.drawBoardGrid(cvp)
	}

	hasOuterClip := !b.TransparentBG && cvp.Width > 4 && cvp.Height > 4
	if hasOuterClip {
		uiBeginScissor(int32(cvp.X), int32(cvp.Y), int32(cvp.Width), int32(cvp.Height))
	}

	b.ensurePCBRoutes()

	cardMap := make(map[string]BoardCard, len(b.Cards))
	for _, c := range b.Cards {
		cardMap[c.ID] = c
	}

	highlightIDs := make(map[string]bool)
	hasHighlight := false
	isLinkActive := func(l BoardLink, key string) bool {
		if b.hoveredCardID != "" {
			return highlightIDs[l.FromID] && highlightIDs[l.ToID]
		}
		if b.hoveredManualKey != "" {
			return !l.Auto && key == b.hoveredManualKey
		}
		if b.hoveredAutoKey != "" {
			return l.Auto && key == b.hoveredAutoKey
		}
		return false
	}

	if b.hoveredCardID != "" {
		highlightIDs = b.collectConnectedIDs(b.hoveredCardID)
		hasHighlight = true
	} else if b.hoveredManualKey != "" || b.hoveredAutoKey != "" {
		hasHighlight = true
		targetKey := b.hoveredManualKey
		if targetKey == "" {
			targetKey = b.hoveredAutoKey
		}
		if parts := strings.Split(targetKey, "|"); len(parts) == 2 {
			highlightIDs[parts[0]] = true
			highlightIDs[parts[1]] = true
		}
	}

	type activeTrace struct {
		link BoardLink
		key  string
		pts  []rl.Vector2
		cut  bool
	}
	var activeTraces []activeTrace

	// Проход 1: спокойные дорожки строго ПОД карточками
	drawBaseList := func(list []BoardLink) {
		for _, l := range list {
			ca, okA := cardMap[l.FromID]
			cb, okB := cardMap[l.ToID]
			if !okA || !okB {
				continue
			}
			key := linkPairKey(l.FromID, l.ToID)
			rawPts, ok := b.pcbPaths[key]
			if !ok || len(rawPts) < 2 {
				continue
			}
			pts := b.pcbPathToScreen(rawPts, ca, cb, vp)
			if isLinkActive(l, key) {
				activeTraces = append(activeTraces, activeTrace{
					link: l,
					key:  key,
					pts:  pts,
					cut:  !l.Auto && key == b.hoveredManualKey,
				})
				continue
			}
			var autoCol color.RGBA
			if l.Auto && l.Tag != "" {
				autoCol = b.tagClusterColors[l.Tag]
			}
			b.drawPCBTrace(pts, vp, l.Auto, autoCol, false, false, hasHighlight, 0)
		}
	}

	if b.AutoLinksOn {
		drawBaseList(b.autoLinks)
	}
	drawBaseList(b.ManualLinks)

	// Проход 2: карточки-«микросхемы» и 8 контактных площадок по периметру
	for i := range b.Cards {
		b.drawCard(&b.Cards[i], vp, cvp, hasOuterClip, mouse)
		b.drawCardPCBPads(b.Cards[i], vp, highlightIDs)
	}

	// Проход 3 (гибрид): активная цепочка / дорожка полупрозрачно ПОВЕРХ с импульсом
	for _, at := range activeTraces {
		phaseOff := float64(hashStringFNV64(at.key)%1000) / 1000.0
		var autoCol color.RGBA
		if at.link.Auto && at.link.Tag != "" {
			autoCol = b.tagClusterColors[at.link.Tag]
		}
		b.drawPCBTrace(at.pts, vp, at.link.Auto, autoCol, at.cut, true, false, phaseOff)
	}

	// Нить, которую тянем прямо сейчас от гвоздика, всегда поверх всех
	if b.linkFromID != "" && b.liveLinkRope != nil {
		if ca, ok := cardMap[b.linkFromID]; ok {
			b.drawRope(b.liveLinkRope, vp, b.cardPinScreenPos(ca, vp), mouse, false, false)
		}
	}

	if hasOuterClip {
		rl.EndScissorMode()
	}

	b.drawToolbar(tb, mouse)
	if !b.TransparentBG && !b.Fullscreen {
		brdCol := ColBorder
		brdThick := float32(2.0)
		if b.resizingWinMask != 0 || b.detectWinResizeMask(mouse) != 0 {
			brdCol = colBrightCyan
			brdThick = 2.6
		}
		rl.DrawRectangleRoundedLinesEx(vp, 0.04, 12, brdThick, brdCol)
	}

	if b.colorPickCardID != "" {
		if c := b.findCard(b.colorPickCardID); c != nil {
			b.drawColorPicker(*c, vp, screenW, screenH, mouse)
		}
	}

	if b.editingCardID != "" {
		b.drawEditBar(vp, mouse)
	} else {
		b.drawStatusFooter(vp)
	}
}

func (b *DetectiveBoard) drawBoardGrid(cvp rl.Rectangle) {
	step := 38.0 * b.Zoom
	for step < 26 {
		step *= 2
	}
	vcx := cvp.X + cvp.Width*0.5
	vcy := cvp.Y + cvp.Height*0.5
	offX := float32(math.Mod(float64(vcx+b.CamX*b.Zoom), float64(step)))
	offY := float32(math.Mod(float64(vcy+b.CamY*b.Zoom), float64(step)))

	dotCol := ColLine
	dotCol.A = 105
	for x := cvp.X + offX - step; x < cvp.X+cvp.Width; x += step {
		if x < cvp.X {
			continue
		}
		for y := cvp.Y + offY - step; y < cvp.Y+cvp.Height; y += step {
			if y < cvp.Y {
				continue
			}
			rl.DrawPixel(int32(x), int32(y), dotCol)
		}
	}
}

func (b *DetectiveBoard) drawRope(rp *verletRope, vp rl.Rectangle, pinA, pinB rl.Vector2, isAuto, isHotCut bool) {
	pts := b.ropeScreenPoints(rp, vp, pinA, pinB)
	if len(pts) < 2 {
		return
	}
	for i := 0; i < len(pts)-1; i++ {
		p1 := pts[i]
		p2 := pts[i+1]

		midX := (p1.X + p2.X) * 0.5
		midY := (p1.Y + p2.Y) * 0.5
		scale, alpha := b.lensFactor(midX, midY, vp)
		thickMul := 0.55 + 0.45*scale

		switch {
		case isHotCut:
			glow := color.RGBA{244, 63, 94, uint8(95 * alpha)}
			core := color.RGBA{244, 63, 94, uint8(245 * alpha)}
			rl.DrawLineEx(p1, p2, 4.5*thickMul, glow)
			rl.DrawLineEx(p1, p2, 2.0*thickMul, core)

		case isAuto:
			glow := color.RGBA{203, 213, 225, uint8(42 * alpha)}
			core := color.RGBA{226, 232, 240, uint8(165 * alpha)}
			rl.DrawLineEx(p1, p2, 2.8*thickMul, glow)
			rl.DrawLineEx(p1, p2, 1.25*thickMul, core)

		default:
			glow := color.RGBA{14, 165, 233, uint8(75 * alpha)}
			core := color.RGBA{56, 189, 248, uint8(240 * alpha)}
			rl.DrawLineEx(p1, p2, 4.0*thickMul, glow)
			rl.DrawLineEx(p1, p2, 1.85*thickMul, core)
		}
	}
}

func (b *DetectiveBoard) drawCard(c *BoardCard, vp, cvp rl.Rectangle, hasOuterClip bool, mouse rl.Vector2) {
	rect, scale, alpha := b.cardScreenRect(*c, vp)
	if rect.X+rect.Width < vp.X-20 || rect.X > vp.X+vp.Width+20 ||
		rect.Y+rect.Height < vp.Y-20 || rect.Y > vp.Y+vp.Height+20 {
		return
	}

	accent := c.accentColor()
	isEditing := c.ID == b.editingCardID
	isColorPicking := c.ID == b.colorPickCardID
	isScrolling := c.ID == b.scrollCardID
	isSelected := c.ID == b.dragCardID || c.ID == b.resizeCardID || isEditing || isColorPicking || isScrolling
	isHover := rl.CheckCollisionPointRec(mouse, rect)

	shadow := mixColor(colInputBG, color.RGBA{0, 0, 0, 255}, 0.65)
	shadow.A = 235
	if b.TransparentBG {
		shadow.A = uint8(115 * alpha)
	}
	rl.DrawRectangleRounded(rl.NewRectangle(rect.X+3, rect.Y+4, rect.Width, rect.Height), 0.09, 6, shadow)

	bg := ColBG
	bg.A = 255
	if c.clusterHasColor || c.HasColor {
		bg = mixBoardBGWithAccent(bg, accent, 0.14)
	}
	if b.TransparentBG {
		bg.A = uint8(float32(ColBG.A) * alpha)
	}
	border := accent
	if isEditing {
		border = rl.White
	} else if !isHover && !isSelected {
		border.A = uint8(195 * alpha)
	} else {
		border.A = uint8(255 * alpha)
	}

	rl.DrawRectangleRounded(rect, 0.09, 6, bg)
	rl.DrawRectangleRoundedLinesEx(rect, 0.09, 6, 1.3, border)

	effScale := b.Zoom * scale
	headH := 23.0 * effScale
	sepCol := ColLine
	sepCol.A = uint8(180 * alpha)
	rl.DrawLine(int32(rect.X+6), int32(rect.Y+headH), int32(rect.X+rect.Width-6), int32(rect.Y+headH), sepCol)

	pinPos := b.cardPinScreenPos(*c, vp)
	pinHover := math.Hypot(float64(mouse.X-pinPos.X), float64(mouse.Y-pinPos.Y)) <= float64(11.0*effScale+4)
	pinR := clampValFloat(4.5*effScale, 3.0, 6.5)
	if pinHover || b.linkFromID == c.ID {
		pinR += 1.6
		rl.DrawCircleV(pinPos, pinR+4, color.RGBA{accent.R, accent.G, accent.B, uint8(80 * alpha)})
	}
	pinFill := accent
	pinFill.A = uint8(255 * alpha)
	rl.DrawCircleV(pinPos, pinR, pinFill)
	rl.DrawCircleV(pinPos, pinR*0.42, color.RGBA{248, 250, 252, uint8(245 * alpha)})

	delRect, colRect, resizeRect := b.cardMiniBtnRects(rect, scale)
	colCenter := rl.NewVector2(colRect.X+colRect.Width*0.5, colRect.Y+colRect.Height*0.5)
	colR := colRect.Width * 0.38
	if isHover || isSelected {
		colHot := rl.CheckCollisionPointRec(mouse, colRect) || isColorPicking
		if colHot {
			rl.DrawCircleV(colCenter, colR+2.5, color.RGBA{255, 255, 255, uint8(140 * alpha)})
		}
		cDot := accent
		cDot.A = uint8(245 * alpha)
		rl.DrawCircleV(colCenter, colR, cDot)

		dCol := ColMuted
		if rl.CheckCollisionPointRec(mouse, delRect) {
			dCol = colCloseRed
		}
		dCol.A = uint8(240 * alpha)
		dx, dy := delRect.X+delRect.Width*0.5, delRect.Y+delRect.Height*0.5
		r := delRect.Width * 0.25
		rl.DrawLineEx(rl.NewVector2(dx-r, dy-r), rl.NewVector2(dx+r, dy+r), 1.4, dCol)
		rl.DrawLineEx(rl.NewVector2(dx+r, dy-r), rl.NewVector2(dx-r, dy+r), 1.4, dCol)

		gCol := ColMuted
		if rl.CheckCollisionPointRec(mouse, resizeRect) || c.ID == b.resizeCardID {
			gCol = accent
		}
		gCol.A = uint8(220 * alpha)
		rx2, ry2 := rect.X+rect.Width-5, rect.Y+rect.Height-5
		rl.DrawLineEx(rl.NewVector2(rx2-8*effScale, ry2), rl.NewVector2(rx2, ry2-8*effScale), 1.3, gCol)
		rl.DrawLineEx(rl.NewVector2(rx2-4*effScale, ry2), rl.NewVector2(rx2, ry2-4*effScale), 1.3, gCol)
	} else {
		cDot := accent
		cDot.A = uint8(150 * alpha)
		rl.DrawCircleV(colCenter, colR*0.75, cDot)
	}

	b.ensureCardVisuals(c)
	kind := boardCardKind(*c)

	if kind == boardFileKindImage || (kind == boardFileKindVideo && c.ImagePath != "") {
		b.drawScreenshotCardBody(c, rect, headH, effScale, alpha, accent, isEditing, cvp, hasOuterClip)
		return
	}

	if kind == boardFileKindAudio {
		b.drawAudioCardBody(c, rect, headH, effScale, alpha, accent, mouse)
		return
	}

	if kind == boardFileKindText {
		b.drawTextFileCardBody(c, rect, headH, effScale, alpha, accent, cvp, hasOuterClip)
		return
	}

	if kind == boardFileKindOther || kind == boardFileKindVideo {
		b.drawGenericFileCardBody(c, rect, headH, effScale, alpha, accent)
		return
	}

	fontSize := 11.5 * effScale
	if fontSize < 4.5 {
		return
	}

	lines, lineStep, bodyTop, bodyH, contentH := b.cardTextMetrics(c, rect, scale)
	if bodyH < 6 {
		return
	}

	maxScr := contentH - bodyH
	if maxScr < 0 {
		maxScr = 0
	}
	if c.ScrollY > maxScr {
		c.ScrollY = maxScr
	}
	if c.ScrollY < 0 {
		c.ScrollY = 0
	}

	padX := 8.0 * effScale
	bodyClip := rl.NewRectangle(rect.X+3, bodyTop-1, rect.Width-12, bodyH+2)
	if hasOuterClip {
		bodyClip = intersectRects(bodyClip, cvp)
	}

	if bodyClip.Width > 2 && bodyClip.Height > 2 {
		uiBeginScissor(int32(bodyClip.X), int32(bodyClip.Y), int32(bodyClip.Width), int32(bodyClip.Height))

		// Переходим сразу к первой видимой строке (не перебираем тысячи скрытых строк)
		firstIdx := 0
		if lineStep > 0 {
			firstIdx = int(c.ScrollY/lineStep) - 1
			if firstIdx < 0 {
				firstIdx = 0
			}
		}

		for i := firstIdx; i < len(lines); i++ {
			ln := lines[i]
			ly := bodyTop + float32(i)*lineStep - c.ScrollY
			if ly > bodyTop+bodyH+2 {
				break
			}
			if ly+lineStep < bodyTop-2 {
				continue
			}
			b.drawCardLine(ln.text, rect.X+padX, ly, fontSize, alpha, accent)

			if isEditing {
				cur := b.editInput.Cursor
				if cur >= ln.startRune && cur <= ln.endRune {
					elapsed := rl.GetTime() - b.editInput.blinkReset
					if elapsed < 0.45 || int(elapsed*2)%2 == 0 {
						lineRunes := []rune(ln.text)
						localIdx := cur - ln.startRune
						if localIdx > len(lineRunes) {
							localIdx = len(lineRunes)
						}
						prefixW := float32(0)
						if localIdx > 0 {
							prefixW = rl.MeasureTextEx(b.Font, string(lineRunes[:localIdx]), fontSize, 0.4).X
						}
						cx := rect.X + padX + prefixW
						rl.DrawLineEx(
							rl.NewVector2(cx, ly-1),
							rl.NewVector2(cx, ly+fontSize+1),
							1.5,
							rl.White,
						)
					}
				}
			}
		}

		rl.EndScissorMode()
		if hasOuterClip {
			uiBeginScissor(int32(cvp.X), int32(cvp.Y), int32(cvp.Width), int32(cvp.Height))
		}
	}

	// Интерактивный ползунок скролла
	sg := b.cardScrollbarGeom(c, rect, scale)
	if sg.hasScroll {
		scrollHot := isScrolling || rl.CheckCollisionPointRec(mouse, sg.hitRect)

		tCol := ColLine
		if scrollHot {
			tCol.A = uint8(170 * alpha)
		} else {
			tCol.A = uint8(110 * alpha)
		}
		rl.DrawLineEx(rl.NewVector2(sg.barX, sg.trackTop), rl.NewVector2(sg.barX, sg.trackTop+sg.trackH), 2.0, tCol)

		thumbW := float32(2.6)
		bCol := accent
		if isScrolling {
			thumbW = 4.0
			bCol = rl.White
			bCol.A = uint8(245 * alpha)
		} else if scrollHot {
			thumbW = 3.6
			bCol.A = uint8(245 * alpha)
		} else {
			bCol.A = uint8(210 * alpha)
		}
		rl.DrawRectangleRounded(
			rl.NewRectangle(sg.barX-thumbW*0.5, sg.thumbY, thumbW, sg.thumbH),
			0.5, 4, bCol,
		)

		if c.ScrollY < sg.maxScr-2 {
			ax := rect.X + rect.Width*0.5
			ay := rect.Y + rect.Height - 5
			mCol := accent
			mCol.A = uint8(170 * alpha)
			rl.DrawTriangle(
				rl.NewVector2(ax-3.5, ay-2.5),
				rl.NewVector2(ax, ay+1.5),
				rl.NewVector2(ax+3.5, ay-2.5),
				mCol,
			)
		}
	}
}

func (b *DetectiveBoard) drawScreenshotCardBody(c *BoardCard, rect rl.Rectangle, headH, effScale, alpha float32, accent color.RGBA, isEditing bool, cvp rl.Rectangle, hasOuterClip bool) {
	pad := 6.0 * effScale
	showCaption := c.Text != "" || isEditing
	capH := float32(0)
	if showCaption {
		capH = 18.0 * effScale
	}

	imgBox := rl.NewRectangle(
		rect.X+pad,
		rect.Y+headH+pad*0.7,
		rect.Width-pad*2,
		rect.Height-headH-pad*1.5-capH,
	)

	if imgBox.Width > 8 && imgBox.Height > 8 {
		if tex, ok := b.getCardTexture(c.ImagePath); ok {
			src := rl.NewRectangle(0, 0, float32(tex.Width), float32(tex.Height))
			texAspect := float32(tex.Width) / float32(tex.Height)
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
			tint := color.RGBA{255, 255, 255, 255}
			if b.TransparentBG {
				tint.A = uint8(245 * alpha)
			}
			rl.DrawTexturePro(tex, src, dst, rl.Vector2{}, 0, tint)

			frameCol := ColLine
			frameCol.A = uint8(150 * alpha)
			rl.DrawRectangleLinesEx(dst, 1, frameCol)

			// Значок воспроизведения для видео-карточек (чистый треугольник без лишнего круга)
			if c.FilePath != "" && IsVideoFile(c.FilePath) && dst.Width >= 32 && dst.Height >= 24 {
				pcx := dst.X + dst.Width*0.5
				pcy := dst.Y + dst.Height*0.5
				tr := clampValFloat(7.5*effScale, 5, 11)
				triC := color.RGBA{248, 250, 252, uint8(245 * alpha)}
				// Лёгкая тень под треугольником, чтобы читался на светлых кадрах
				shC := color.RGBA{2, 6, 23, uint8(160 * alpha)}
				rl.DrawTriangle(
					rl.NewVector2(pcx-tr*0.65+1, pcy-tr+1),
					rl.NewVector2(pcx-tr*0.65+1, pcy+tr+1),
					rl.NewVector2(pcx+tr*1.15+1, pcy+1),
					shC,
				)
				rl.DrawTriangle(
					rl.NewVector2(pcx-tr*0.65, pcy-tr),
					rl.NewVector2(pcx-tr*0.65, pcy+tr),
					rl.NewVector2(pcx+tr*1.15, pcy),
					triC,
				)
			}
		} else {
			msg := "Файл не найден"
			if b.loadingTex[c.ImagePath] {
				msg = "Загрузка..."
			}
			cMiss := ColMuted
			cMiss.A = uint8(180 * alpha)
			rl.DrawTextEx(b.Font, msg, rl.NewVector2(imgBox.X+4, imgBox.Y+4), 10*effScale, 0.4, cMiss)
		}
	}

	if showCaption {
		fontSize := 10.2 * effScale
		if fontSize >= 4.5 {
			capY := rect.Y + rect.Height - capH + 2*effScale
			capClip := rl.NewRectangle(rect.X+4, capY-2, rect.Width-14, capH+2)
			if hasOuterClip {
				capClip = intersectRects(capClip, cvp)
			}
			if capClip.Width > 4 && capClip.Height > 4 {
				uiBeginScissor(int32(capClip.X), int32(capClip.Y), int32(capClip.Width), int32(capClip.Height))
				b.drawCardLine(c.Text, rect.X+pad, capY, fontSize, alpha, accent)
				if isEditing {
					elapsed := rl.GetTime() - b.editInput.blinkReset
					if elapsed < 0.45 || int(elapsed*2)%2 == 0 {
						runes := []rune(c.Text)
						cur := b.editInput.Cursor
						if cur > len(runes) {
							cur = len(runes)
						}
						pw := rl.MeasureTextEx(b.Font, string(runes[:cur]), fontSize, 0.4).X
						cx := rect.X + pad + pw
						rl.DrawLineEx(rl.NewVector2(cx, capY-1), rl.NewVector2(cx, capY+fontSize+1), 1.4, rl.White)
					}
				}
				rl.EndScissorMode()
				if hasOuterClip {
					uiBeginScissor(int32(cvp.X), int32(cvp.Y), int32(cvp.Width), int32(cvp.Height))
				}
			}
		}
	}
}

func (b *DetectiveBoard) drawColorPicker(c BoardCard, vp rl.Rectangle, screenW, screenH float32, mouse rl.Vector2) {
	g := b.colorPickerGeometry(c, vp, screenW, screenH)
	curCol := c.accentColor()

	ringBG := mixColor(colInputBG, ColBG, 0.35)
	ringBG.A = 255
	drawArcSector(g.center.X, g.center.Y, g.innerR-4, g.outerR+4, 0, math.Pi*2, 48, ringBG)
	drawCircleOutline(g.center.X, g.center.Y, g.innerR-4, 48, 1.0, ColLine)
	drawCircleOutline(g.center.X, g.center.Y, g.outerR+4, 48, 1.2, ColBorder)

	n := len(colorWheelPalette)
	stepA := (math.Pi * 2.0) / float64(n)
	const gapA = 0.025

	for i, segCol := range colorWheelPalette {
		startA := -math.Pi*0.5 + float64(i)*stepA + gapA
		endA := -math.Pi*0.5 + float64(i+1)*stepA - gapA

		rIn := g.innerR
		rOut := g.outerR
		isMatch := segCol.R == curCol.R && segCol.G == curCol.G && segCol.B == curCol.B
		isHot := i == b.hoveredRingIdx

		if isHot || isMatch {
			rOut += 4.5
		}
		drawArcSector(g.center.X, g.center.Y, rIn, rOut, startA, endA, 8, segCol)

		if isHot || isMatch {
			drawArcOutline(g.center.X, g.center.Y, rOut, startA, endA, 8, 1.6, rl.White)
		}
	}

	rl.DrawRectangleRounded(g.panel, 0.3, 8, ColBG)
	rl.DrawRectangleRoundedLinesEx(g.panel, 0.3, 8, 1.2, curCol)

	rl.DrawRectangleRounded(g.swatch, 0.35, 6, curCol)
	rl.DrawRectangleRoundedLinesEx(g.swatch, 0.35, 6, 1, rl.White)

	labels := [3]string{"R", "G", "B"}
	lblCols := [3]color.RGBA{
		{248, 113, 113, 255},
		{74, 222, 128, 255},
		{56, 189, 248, 255},
	}

	for i := 0; i < 3; i++ {
		box := g.boxes[i]
		rl.DrawTextEx(b.Font, labels[i], rl.NewVector2(box.X-12, box.Y+6), 11, 0.5, lblCols[i])

		boxBorder := ColLine
		if b.rgbFocus == i {
			boxBorder = lblCols[i]
		}
		rl.DrawRectangleRounded(box, 0.3, 6, colInputBG)
		rl.DrawRectangleRoundedLinesEx(box, 0.3, 6, 1, boxBorder)

		b.rgbInputs[i].Draw(box, b.Font, 11, "0", b.rgbFocus == i, 1.0)
	}

	drawHubBtn(b.Font, g.autoBtn, "АВТО", 9.4, !c.HasColor, false, mouse, 1.0)
	drawHubBtn(b.Font, g.okBtn, "ОК", 10, true, false, mouse, 1.0)
}

func (b *DetectiveBoard) drawCardLine(line string, x, y, fontSize, alpha float32, accent color.RGBA) {
	if line == "" {
		return
	}
	if strings.ContainsRune(line, '\r') {
		line = strings.ReplaceAll(line, "\r", "")
	}
	if !strings.ContainsRune(line, '#') {
		col := ColText
		col.A = uint8(240 * alpha)
		rl.DrawTextEx(b.Font, line, rl.NewVector2(x, y), fontSize, 0.4, col)
		return
	}

	runes := []rune(line)
	curX := x
	i := 0
	for i < len(runes) {
		isSp := runes[i] == ' '
		j := i + 1
		for j < len(runes) && (runes[j] == ' ') == isSp {
			j++
		}
		tok := string(runes[i:j])
		if strings.ContainsRune(tok, '\r') {
			tok = strings.ReplaceAll(tok, "\r", "")
		}
		if tok != "" {
			col := ColText
			if !isSp && strings.HasPrefix(tok, "#") && len(runes[i:j]) > 1 {
				col = accent
				if tc, ok := b.tagClusterColors[cleanTagToken(tok)]; ok {
					col = tc
				}
			}
			col.A = uint8(240 * alpha)
			rl.DrawTextEx(b.Font, tok, rl.NewVector2(curX, y), fontSize, 0.4, col)
			curX += rl.MeasureTextEx(b.Font, tok, fontSize, 0.4).X
		}
		i = j
	}
}

func (b *DetectiveBoard) wrapCardTextWithOffsets(text string, baseMaxW, baseFontSize float32) []wrappedCardLine {
	runes := []rune(text)
	n := len(runes)
	if n == 0 {
		return []wrappedCardLine{{text: "", startRune: 0, endRune: 0}}
	}

	var out []wrappedCardLine
	lineStart := 0
	estChars := 24

	for lineStart < n {
		// Находим конец текущего абзаца (до \n)
		paraEnd := lineStart
		for paraEnd < n && runes[paraEnd] != '\n' {
			paraEnd++
		}

		// Пустая строка между двумя \n
		if paraEnd == lineStart {
			out = append(out, wrappedCardLine{
				text:      "",
				startRune: lineStart,
				endRune:   lineStart,
			})
			lineStart = paraEnd + 1
			continue
		}

		// Нарезаем абзац на строки с помощью быстрого экспоненциального + бинарного поиска
		for lineStart < paraEnd {
			rem := paraEnd - lineStart
			// Быстрая проверка, если остаток короткий и помещается целиком
			if rem <= estChars+16 && rl.MeasureTextEx(b.Font, string(runes[lineStart:paraEnd]), baseFontSize, 0.4).X <= baseMaxW {
				out = append(out, wrappedCardLine{
					text:      string(runes[lineStart:paraEnd]),
					startRune: lineStart,
					endRune:   paraEnd,
				})
				lineStart = paraEnd
				break
			}

			// Экспоненциальный поиск верхней границы
			lo := 1
			hi := estChars
			if hi < 1 {
				hi = 1
			}
			if hi > rem {
				hi = rem
			}
			for hi < rem && rl.MeasureTextEx(b.Font, string(runes[lineStart:lineStart+hi]), baseFontSize, 0.4).X <= baseMaxW {
				lo = hi
				hi *= 2
				if hi > rem {
					hi = rem
				}
			}

			// Если даже hi поместилось (дошли до конца абзаца)
			if hi == rem && rl.MeasureTextEx(b.Font, string(runes[lineStart:paraEnd]), baseFontSize, 0.4).X <= baseMaxW {
				out = append(out, wrappedCardLine{
					text:      string(runes[lineStart:paraEnd]),
					startRune: lineStart,
					endRune:   paraEnd,
				})
				lineStart = paraEnd
				break
			}

			// Бинарный поиск точного максимума символов в строке [lo .. hi]
			for lo < hi {
				mid := (lo + hi + 1) / 2
				if rl.MeasureTextEx(b.Font, string(runes[lineStart:lineStart+mid]), baseFontSize, 0.4).X <= baseMaxW {
					lo = mid
				} else {
					hi = mid - 1
				}
			}

			fitEnd := lineStart + lo
			if fitEnd <= lineStart {
				fitEnd = lineStart + 1
			}
			estChars = fitEnd - lineStart

			// Ищем ближайший пробел слева, чтобы не рвать слова посередине
			if fitEnd < paraEnd {
				if runes[fitEnd] == ' ' {
					out = append(out, wrappedCardLine{
						text:      string(runes[lineStart:fitEnd]),
						startRune: lineStart,
						endRune:   fitEnd,
					})
					lineStart = fitEnd + 1
					continue
				}
				sp := -1
				for k := fitEnd - 1; k >= lineStart; k-- {
					if runes[k] == ' ' {
						sp = k
						break
					}
				}
				if sp >= lineStart {
					out = append(out, wrappedCardLine{
						text:      string(runes[lineStart:sp]),
						startRune: lineStart,
						endRune:   sp,
					})
					lineStart = sp + 1
					continue
				}
			}

			out = append(out, wrappedCardLine{
				text:      string(runes[lineStart:fitEnd]),
				startRune: lineStart,
				endRune:   fitEnd,
			})
			lineStart = fitEnd
		}

		if paraEnd < n && runes[paraEnd] == '\n' {
			lineStart = paraEnd + 1
		}
	}

	if runes[n-1] == '\n' {
		out = append(out, wrappedCardLine{
			text:      "",
			startRune: n,
			endRune:   n,
		})
	}
	return out
}

func (b *DetectiveBoard) drawToolbar(tb rl.Rectangle, mouse rl.Vector2) {
	btns := b.toolbarButtons(tb)

	if b.TransparentBG {
		rl.DrawRectangleRounded(tb, 0.35, 8, ColBG)
		rl.DrawRectangleRoundedLinesEx(tb, 0.35, 8, 1.4, ColBorder)
	} else {
		rl.DrawLine(int32(tb.X+4), int32(tb.Y+tb.Height), int32(tb.X+tb.Width-4), int32(tb.Y+tb.Height), ColBorder)
		title := fmt.Sprintf("ДОСКА СВЯЗЕЙ • %d", len(b.Cards))
		rl.DrawTextEx(b.Font, title, rl.NewVector2(tb.X+14, tb.Y+15), 13.5, 0.5, colBrightCyan)
	}

	drawHubBtn(b.Font, btns.addBtn, "+ СТИКЕР", 11.0, false, false, mouse, 1.0)
	drawHubBtn(b.Font, btns.shotBtn, "+ СКРИН", 11.0, false, false, mouse, 1.0)
	drawHubBtn(b.Font, btns.fileBtn, "+ ФАЙЛ", 11.0, false, false, mouse, 1.0)
	drawHubBtn(b.Font, btns.clusterBtn, "КЛАСТЕР", 11.0, b.ClusterActive, false, mouse, 1.0)
	drawHubBtn(b.Font, btns.autoBtn, "АВТО", 11.0, b.AutoLinksOn, false, mouse, 1.0)
	drawHubBtn(b.Font, btns.lensBtn, "ЛИНЗА", 11.0, b.LensEnabled, false, mouse, 1.0)
	drawHubBtn(b.Font, btns.bgBtn, "ФОН", 11.0, !b.TransparentBG, false, mouse, 1.0)

	b.drawFullscreenBtn(btns.fullBtn, mouse)
	drawHubBtn(b.Font, btns.closeBtn, "X", 12.0, false, rl.CheckCollisionPointRec(mouse, btns.closeBtn), mouse, 1.0)
}

func (b *DetectiveBoard) drawFullscreenBtn(rect rl.Rectangle, mouse rl.Vector2) {
	hot := rl.CheckCollisionPointRec(mouse, rect)
	bg := colInputBG
	border := ColBorder
	col := ColText
	if b.Fullscreen {
		bg = colSatActive
		border = colBrightCyan
		col = rl.White
	} else if hot {
		bg = colSatHover
		border = colBrightCyan
		col = rl.White
	}
	rl.DrawRectangleRounded(rect, 0.3, 6, bg)
	rl.DrawRectangleRoundedLinesEx(rect, 0.3, 6, 1, border)

	cx, cy := rect.X+rect.Width*0.5, rect.Y+rect.Height*0.5
	s := float32(4.5)
	if b.Fullscreen {
		rl.DrawRectangleLinesEx(rl.NewRectangle(cx-3.5, cy-3.5, 7, 7), 1.3, col)
	} else {
		rl.DrawLineEx(rl.NewVector2(cx-s, cy-s), rl.NewVector2(cx-s+3.5, cy-s), 1.4, col)
		rl.DrawLineEx(rl.NewVector2(cx-s, cy-s), rl.NewVector2(cx-s, cy-s+3.5), 1.4, col)
		rl.DrawLineEx(rl.NewVector2(cx+s, cy-s), rl.NewVector2(cx+s-3.5, cy-s), 1.4, col)
		rl.DrawLineEx(rl.NewVector2(cx+s, cy-s), rl.NewVector2(cx+s, cy-s+3.5), 1.4, col)
		rl.DrawLineEx(rl.NewVector2(cx-s, cy+s), rl.NewVector2(cx-s+3.5, cy+s), 1.4, col)
		rl.DrawLineEx(rl.NewVector2(cx-s, cy+s), rl.NewVector2(cx-s, cy+s-3.5), 1.4, col)
		rl.DrawLineEx(rl.NewVector2(cx+s, cy+s), rl.NewVector2(cx+s-3.5, cy+s), 1.4, col)
		rl.DrawLineEx(rl.NewVector2(cx+s, cy+s), rl.NewVector2(cx+s, cy+s-3.5), 1.4, col)
	}
}

func (b *DetectiveBoard) drawEditBar(vp rl.Rectangle, mouse rl.Vector2) {
	bar := b.editBarRect(vp)
	round := clampValFloat(12.0/minFloat(bar.Width, bar.Height), 0.08, 0.35)
	rl.DrawRectangleRounded(bar, round, 8, ColBG)
	rl.DrawRectangleRoundedLinesEx(bar, round, 8, 1.3, colBrightCyan)

	saveRect := rl.NewRectangle(bar.X+bar.Width-54, bar.Y+bar.Height-30, 48, 26)
	inArea := rl.NewRectangle(bar.X+8, bar.Y+5, bar.Width-68, bar.Height-10)

	b.editInput.DrawMultiline(inArea, b.Font, 12.5, "Текст / подпись и #теги... (Shift+Enter — перенос)", true, 1.0)
	drawHubBtn(b.Font, saveRect, "ОК", 11, true, false, mouse, 1.0)
}

func (b *DetectiveBoard) drawStatusFooter(vp rl.Rectangle) {
	msg := ""
	col := ColMuted

	switch {
	case rl.GetTime() < b.statusUntil && b.statusText != "":
		msg = b.statusText
		col = colBrightCyan
	case b.colorPickCardID != "":
		msg = "Сектор кольца или R / G / B (Tab — след. поле)"
		col = colBrightCyan
	case b.hoveredManualKey != "":
		msg = "ПКМ — перерезать нить"
		col = colCloseRed
	case b.hoveredAutoKey != "":
		msg = "Автосвязь по #тегу (отключается кнопкой АВТО)"
		col = colBrightCyan
	case b.linkFromID != "":
		msg = "Отпустите на другой карточке для связи"
		col = colBrightCyan
	case b.ClusterActive:
		msg = "Кластеризация активна: карточки группируются по смыслу"
		col = colBrightCyan
	case !b.TransparentBG:
		msg = "Гвоздик: нить • ПКМ по карточке: текст и #теги • 2x ЛКМ: открыть файл"
	}

	if msg == "" {
		return
	}
	const (
		fontSize = float32(14.5)
		spacing  = float32(0.5)
		pillH    = float32(30.0)
	)
	if col == ColMuted {
		col = ColText
	}

	maxW := maxFloat(120, vp.Width-56)
	fitMsg := truncateToWidth(b.Font, msg, fontSize, spacing, maxW)
	tw := rl.MeasureTextEx(b.Font, fitMsg, fontSize, spacing).X

	pillW := tw + 28
	pillX := vp.X + (vp.Width-pillW)*0.5
	pillY := vp.Y + vp.Height - pillH - 10
	pill := rl.NewRectangle(pillX, pillY, pillW, pillH)

	bg := ColBG
	bg.A = 240
	brd := ColBorder
	if col == colCloseRed {
		brd = colCloseRed
	}
	brd.A = 205
	rl.DrawRectangleRounded(pill, 0.42, 8, bg)
	rl.DrawRectangleRoundedLinesEx(pill, 0.42, 8, 1.2, brd)

	tx := pill.X + (pill.Width-tw)*0.5
	ty := pill.Y + (pill.Height-fontSize)*0.5
	rl.DrawTextEx(b.Font, fitMsg, rl.NewVector2(tx, ty), fontSize, spacing, col)
}

// --- Геометрические примитивы ---

func drawArcSector(cx, cy, rIn, rOut float32, startA, endA float64, segs int, col color.RGBA) {
	if segs < 1 {
		segs = 1
	}
	for i := 0; i < segs; i++ {
		a0 := startA + (endA-startA)*float64(i)/float64(segs)
		a1 := startA + (endA-startA)*float64(i+1)/float64(segs)

		c0, s0 := float32(math.Cos(a0)), float32(math.Sin(a0))
		c1, s1 := float32(math.Cos(a1)), float32(math.Sin(a1))

		in0 := rl.NewVector2(cx+rIn*c0, cy+rIn*s0)
		in1 := rl.NewVector2(cx+rIn*c1, cy+rIn*s1)
		out0 := rl.NewVector2(cx+rOut*c0, cy+rOut*s0)
		out1 := rl.NewVector2(cx+rOut*c1, cy+rOut*s1)

		rl.DrawTriangle(in0, in1, out1, col)
		rl.DrawTriangle(in0, out1, out0, col)
	}
}

func drawArcOutline(cx, cy, r float32, startA, endA float64, segs int, thick float32, col color.RGBA) {
	prev := rl.NewVector2(cx+r*float32(math.Cos(startA)), cy+r*float32(math.Sin(startA)))
	for i := 1; i <= segs; i++ {
		a := startA + (endA-startA)*float64(i)/float64(segs)
		cur := rl.NewVector2(cx+r*float32(math.Cos(a)), cy+r*float32(math.Sin(a)))
		rl.DrawLineEx(prev, cur, thick, col)
		prev = cur
	}
}

func drawCircleOutline(cx, cy, r float32, segs int, thick float32, col color.RGBA) {
	drawArcOutline(cx, cy, r, 0, math.Pi*2.0, segs, thick, col)
}

func intersectRects(a, b rl.Rectangle) rl.Rectangle {
	x1 := maxFloat(a.X, b.X)
	y1 := maxFloat(a.Y, b.Y)
	x2 := minFloat(a.X+a.Width, b.X+b.Width)
	y2 := minFloat(a.Y+a.Height, b.Y+b.Height)
	if x2 <= x1 || y2 <= y1 {
		return rl.Rectangle{}
	}
	return rl.NewRectangle(x1, y1, x2-x1, y2-y1)
}

func pointSegDist(p, a, b rl.Vector2) float32 {
	dx, dy := b.X-a.X, b.Y-a.Y
	l2 := dx*dx + dy*dy
	if l2 < 0.0001 {
		return float32(math.Hypot(float64(p.X-a.X), float64(p.Y-a.Y)))
	}
	t := ((p.X-a.X)*dx + (p.Y-a.Y)*dy) / l2
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	projX := a.X + t*dx
	projY := a.Y + t*dy
	return float32(math.Hypot(float64(p.X-projX), float64(p.Y-projY)))
}

func clampValFloat(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// --- Кеширование, привязка к линзе и отрисовка PCB-дорожек ---

// --- Кеширование в экранных координатах и отрисовка PCB-дорожек ---

func (b *DetectiveBoard) cardToScreenBoardCard(c BoardCard, vp rl.Rectangle) BoardCard {
	rect, _, _ := b.cardScreenRect(c, vp)
	sc := c
	sc.X = pcbSnap(rect.X + rect.Width*0.5)
	sc.Y = pcbSnap(rect.Y + rect.Height*0.5)
	sc.W = pcbSnap(rect.Width)
	sc.H = pcbSnap(rect.Height)
	return sc
}

func (b *DetectiveBoard) computePCBWorldHash() uint64 {
	var h uint64 = 14695981039346656037
	mix := func(v uint64) {
		h ^= v
		h *= 1099511628211
	}
	if b.AutoLinksOn {
		mix(1)
	} else {
		mix(2)
	}
	mix(uint64(len(b.Cards)))
	var cardsAcc uint64
	for _, c := range b.Cards {
		ch := hashStringFNV64(c.ID)
		ch = (ch ^ uint64(int64(math.Round(float64(c.X))))) * 1099511628211
		ch = (ch ^ uint64(int64(math.Round(float64(c.Y))))) * 1099511628211
		ch = (ch ^ uint64(int64(math.Round(float64(c.W))))) * 1099511628211
		ch = (ch ^ uint64(int64(math.Round(float64(c.H))))) * 1099511628211
		cardsAcc ^= ch
	}
	mix(cardsAcc)

	mix(uint64(len(b.ManualLinks)))
	for _, l := range b.ManualLinks {
		mix(hashStringFNV64(l.FromID))
		mix(hashStringFNV64(l.ToID))
	}
	if b.AutoLinksOn {
		mix(uint64(len(b.autoLinks)))
		for _, l := range b.autoLinks {
			mix(hashStringFNV64(l.FromID))
			mix(hashStringFNV64(l.ToID))
		}
	}
	return h
}

func (b *DetectiveBoard) ensurePCBRoutes() {
	h := b.computePCBWorldHash()
	if b.pcbReady && h == b.pcbWorldHash && b.pcbPaths != nil {
		return
	}
	var autos []BoardLink
	if b.AutoLinksOn {
		autos = b.autoLinks
	}
	b.pcbPaths, b.pcbUsedPins = buildWorldPCBRoutes(b.Cards, b.ManualLinks, autos)
	b.pcbWorldHash = h
	b.pcbReady = true
}

func (b *DetectiveBoard) pcbPathToScreen(rawPts []rl.Vector2, ca, cb BoardCard, vp rl.Rectangle) []rl.Vector2 {
	n := len(rawPts)
	if n < 2 {
		return nil
	}
	out := make([]rl.Vector2, 0, n+2)
	rectA, scaleA, _ := b.cardScreenRect(ca, vp)
	rectB, scaleB, _ := b.cardScreenRect(cb, vp)

	if scaleA < 0.995 {
		p0x := rectA.X + rectA.Width*0.5 + (rawPts[0].X-ca.X)*b.Zoom*scaleA
		p0y := rectA.Y + rectA.Height*0.5 + (rawPts[0].Y-ca.Y)*b.Zoom*scaleA
		out = append(out, rl.NewVector2(p0x, p0y))
	}
	for _, wp := range rawPts {
		sx, sy := b.worldToScreenRaw(wp.X, wp.Y, vp)
		out = append(out, rl.NewVector2(sx, sy))
	}
	if scaleB < 0.995 {
		last := rawPts[n-1]
		p1x := rectB.X + rectB.Width*0.5 + (last.X-cb.X)*b.Zoom*scaleB
		p1y := rectB.Y + rectB.Height*0.5 + (last.Y-cb.Y)*b.Zoom*scaleB
		out = append(out, rl.NewVector2(p1x, p1y))
	}
	return out
}

func (b *DetectiveBoard) findHoveredPCBLink(mouse rl.Vector2, vp rl.Rectangle) (manualKey, autoKey string) {
	b.ensurePCBRoutes()
	mx, my := b.screenToWorld(mouse.X, mouse.Y, vp)
	wMouse := rl.NewVector2(mx, my)
	hitDist := 6.5 / maxFloat(b.Zoom, 0.35)

	checkList := func(list []BoardLink) string {
		for _, l := range list {
			key := linkPairKey(l.FromID, l.ToID)
			pts, ok := b.pcbPaths[key]
			if !ok || len(pts) < 2 {
				continue
			}
			for i := 0; i < len(pts)-1; i++ {
				if pointSegDist(wMouse, pts[i], pts[i+1]) <= hitDist {
					return key
				}
			}
		}
		return ""
	}

	if mk := checkList(b.ManualLinks); mk != "" {
		return mk, ""
	}
	if b.AutoLinksOn {
		if ak := checkList(b.autoLinks); ak != "" {
			return "", ak
		}
	}
	return "", ""
}

func (b *DetectiveBoard) drawPCBTrace(pts []rl.Vector2, vp rl.Rectangle, isAuto bool, autoCol color.RGBA, isHotCut, isActive, isDimmed bool, phaseOffset float64) {
	n := len(pts)
	if n < 2 {
		return
	}

	dimMul := float32(1.0)
	if isDimmed {
		dimMul = 0.36
	}
	hasAutoCol := isAuto && autoCol.A > 0

	for i := 0; i < n-1; i++ {
		p1, p2 := pts[i], pts[i+1]
		midX := (p1.X + p2.X) * 0.5
		midY := (p1.Y + p2.Y) * 0.5
		scale, alpha := b.lensFactor(midX, midY, vp)
		thickMul := 0.65 + 0.35*scale
		a := alpha * dimMul

		var glow, core color.RGBA
		var glowW, coreW float32

		switch {
		case isHotCut:
			glow = color.RGBA{244, 63, 94, uint8(95 * alpha)}
			core = color.RGBA{251, 113, 133, uint8(225 * alpha)}
			glowW, coreW = 5.4*thickMul, 2.2*thickMul
		case isActive && hasAutoCol:
			glow = color.RGBA{autoCol.R, autoCol.G, autoCol.B, uint8(95 * alpha)}
			core = mixBoardBGWithAccent(autoCol, rl.White, 0.3)
			core.A = uint8(225 * alpha)
			glowW, coreW = 4.8*thickMul, 2.0*thickMul
		case isActive && isAuto:
			glow = color.RGBA{148, 163, 184, uint8(82 * alpha)}
			core = color.RGBA{226, 232, 240, uint8(205 * alpha)}
			glowW, coreW = 4.6*thickMul, 1.9*thickMul
		case isActive:
			glow = color.RGBA{ColBorder.R, ColBorder.G, ColBorder.B, uint8(98 * alpha)}
			core = mixBoardBGWithAccent(colBrightCyan, rl.White, 0.3)
			core.A = uint8(215 * alpha)
			glowW, coreW = 5.2*thickMul, 2.1*thickMul
		case hasAutoCol:
			glow = color.RGBA{autoCol.R, autoCol.G, autoCol.B, uint8(42 * a)}
			core = color.RGBA{autoCol.R, autoCol.G, autoCol.B, uint8(170 * a)}
			glowW, coreW = 3.1*thickMul, 1.35*thickMul
		case isAuto:
			glow = color.RGBA{148, 163, 184, uint8(28 * a)}
			core = color.RGBA{203, 213, 225, uint8(135 * a)}
			glowW, coreW = 2.8*thickMul, 1.25*thickMul
		default:
			glow = color.RGBA{ColBorder.R, ColBorder.G, ColBorder.B, uint8(58 * a)}
			core = color.RGBA{colBrightCyan.R, colBrightCyan.G, colBrightCyan.B, uint8(215 * a)}
			glowW, coreW = 3.8*thickMul, 1.65*thickMul
		}

		rl.DrawLineEx(p1, p2, glowW, glow)
		rl.DrawLineEx(p1, p2, coreW, core)
		if i > 0 {
			rl.DrawCircleV(p1, coreW*0.5, core)
		}
	}

	if !isActive && !isHotCut {
		return
	}

	cum := make([]float32, n)
	total := float32(0)
	for i := 1; i < n; i++ {
		total += float32(math.Hypot(float64(pts[i].X-pts[i-1].X), float64(pts[i].Y-pts[i-1].Y)))
		cum[i] = total
	}
	if total <= 24 {
		return
	}

	speed := float64(110.0 * b.Zoom)
	dist := float32(math.Mod(rl.GetTime()*speed+phaseOffset*float64(total), float64(total)))
	for i := 0; i < n-1; i++ {
		if dist <= cum[i+1] || i == n-2 {
			segLen := cum[i+1] - cum[i]
			t := float32(0)
			if segLen > 0.01 {
				t = clamp01f((dist - cum[i]) / segLen)
			}
			px := pts[i].X + (pts[i+1].X-pts[i].X)*t
			py := pts[i].Y + (pts[i+1].Y-pts[i].Y)*t

			pGlow := color.RGBA{colBrightCyan.R, colBrightCyan.G, colBrightCyan.B, 120}
			pCore := mixBoardBGWithAccent(colBrightCyan, rl.White, 0.72)
			pCore.A = 245
			if isHotCut {
				pGlow = color.RGBA{244, 63, 94, 135}
				pCore = color.RGBA{255, 228, 230, 245}
			} else if hasAutoCol {
				pGlow = color.RGBA{autoCol.R, autoCol.G, autoCol.B, 135}
				pCore = color.RGBA{248, 250, 252, 245}
			} else if isAuto {
				pGlow = color.RGBA{203, 213, 225, 110}
				pCore = color.RGBA{248, 250, 252, 240}
			}
			rl.DrawCircleV(rl.NewVector2(px, py), 5.4, pGlow)
			rl.DrawCircleV(rl.NewVector2(px, py), 2.2, pCore)
			break
		}
	}
}

func (b *DetectiveBoard) drawCardPCBPads(c BoardCard, vp rl.Rectangle, highlightIDs map[string]bool) {
	rect, scale, alpha := b.cardScreenRect(c, vp)
	if rect.X+rect.Width < vp.X-20 || rect.X > vp.X+vp.Width+20 ||
		rect.Y+rect.Height < vp.Y-20 || rect.Y > vp.Y+vp.Height+20 {
		return
	}

	effScale := b.Zoom * scale
	sc := b.cardToScreenBoardCard(c, vp)
	pins := pcbCardPins(sc, 0)
	used := b.pcbUsedPins[c.ID]
	accent := c.accentColor()
	cardActive := highlightIDs[c.ID]

	for i := 0; i < pcbPinCount; i++ {
		pt := rl.NewVector2(pins[i].x, pins[i].y)

		if !used[i] {
			r := clampValFloat(2.2*effScale, 1.5, 3.0)
			padBG := ColBG
			padBG.A = uint8(230 * alpha)
			padRing := ColLine
			padRing.A = uint8(155 * alpha)
			rl.DrawCircleV(pt, r, padBG)
			rl.DrawRing(pt, r-0.9, r+0.2, 0, 360, 14, padRing)
			continue
		}

		r := clampValFloat(3.1*effScale, 2.1, 4.2)
		padCol := accent
		if cardActive {
			rl.DrawCircleV(pt, r+3.2, color.RGBA{accent.R, accent.G, accent.B, uint8(95 * alpha)})
			padCol = rl.White
		}
		padCol.A = uint8(240 * alpha)
		rl.DrawCircleV(pt, r, padCol)
		holeBG := colInputBG
		holeBG.A = uint8(245 * alpha)
		rl.DrawCircleV(pt, r*0.42, holeBG)
	}
}

// --- Кеш метаданных, превью текста/кода и ленивые обложки видео ---

func (b *DetectiveBoard) getFileMeta(path string) boardFileMeta {
	if path == "" {
		return boardFileMeta{}
	}
	if m, ok := b.fileMetaCache[path]; ok {
		return m
	}
	m := loadBoardFileMeta(path)
	b.fileMetaCache[path] = m
	return m
}

func (b *DetectiveBoard) getTextPreview(path string) boardTextPreview {
	if path == "" {
		return boardTextPreview{errMsg: "Путь пуст"}
	}
	if tp, ok := b.textPreviewCache[path]; ok {
		return tp
	}
	if !b.loadingTextPrev[path] {
		b.loadingTextPrev[path] = true
		go func(p string) {
			tp := readBoardTextPreview(p)
			b.pendingTextCh <- boardTextLoadResult{path: p, preview: tp}
		}(path)
	}
	return boardTextPreview{errMsg: "Загрузка..."}
}

// ensureCardVisuals лениво подтягивает обложку для старых видео-карточек (и путь картинки для фото).
func (b *DetectiveBoard) ensureCardVisuals(c *BoardCard) {
	if c.FilePath == "" || c.ImagePath != "" {
		return
	}
	kind := detectBoardFileKind(c.FilePath)
	switch kind {
	case boardFileKindImage:
		c.ImagePath = c.FilePath
	case boardFileKindVideo:
		b.requestVideoThumb(c.ID, c.FilePath)
	}
}

func (b *DetectiveBoard) audioCardControlRects(rect rl.Rectangle, effScale float32) (playRect, trackHit rl.Rectangle, trX0, trX1, trY float32) {
	headH := 23.0 * effScale
	pad := 8.0 * effScale
	nameFS := clampValFloat(10.5*effScale, 5.5, 13.0)
	subFS := clampValFloat(8.8*effScale, 4.8, 11.0)
	y := rect.Y + headH + pad + nameFS + 4*effScale + subFS + 8*effScale

	btnSz := clampValFloat(22.0*effScale, 14, 28)
	playRect = rl.NewRectangle(rect.X+pad, y, btnSz, btnSz)
	trX0 = playRect.X + playRect.Width + 7*effScale
	trX1 = rect.X + rect.Width - pad
	trY = playRect.Y + playRect.Height*0.5
	trackHit = rl.NewRectangle(trX0-4, playRect.Y, maxFloat(0, trX1-trX0+8), playRect.Height)
	return
}

func (b *DetectiveBoard) drawAudioCardBody(c *BoardCard, rect rl.Rectangle, headH, effScale, alpha float32, accent color.RGBA, mouse rl.Vector2) {
	meta := b.getFileMeta(c.FilePath)
	pad := 8.0 * effScale
	y := rect.Y + headH + pad

	nameFS := clampValFloat(10.5*effScale, 5.5, 13.0)
	cName := ColText
	cName.A = uint8(240 * alpha)
	name := truncateToWidth(b.Font, filepath.Base(c.FilePath), nameFS, 0.3, rect.Width-pad*2)
	rl.DrawTextEx(b.Font, name, rl.NewVector2(rect.X+pad, y), nameFS, 0.3, cName)
	y += nameFS + 4*effScale

	subFS := clampValFloat(8.8*effScale, 4.8, 11.0)
	subTxt := fmt.Sprintf("%s • %s", meta.ext, formatFileSize(meta.size))
	if !meta.ok {
		subTxt = "Файл недоступен"
	}
	cSub := ColMuted
	cSub.A = uint8(210 * alpha)
	rl.DrawTextEx(b.Font, subTxt, rl.NewVector2(rect.X+pad, y), subFS, 0.3, cSub)

	playRect, trackHit, trX0, trX1, trY := b.audioCardControlRects(rect, effScale)
	isPlaying := false
	isPaused := false
	prog := float32(0)
	durSec := 0
	if b.Player != nil {
		prog, durSec, isPlaying, isPaused = b.Player.Progress(c.FilePath)
	}
	if durSec <= 0 {
		durSec = cachedAudioDurationSec(c.FilePath)
	}
	scrubbing := b.scrubAudioPath == c.FilePath
	dispProg := prog
	if scrubbing {
		dispProg = b.scrubRatio
	}

	hot := rl.CheckCollisionPointRec(mouse, playRect)
	pBG := colInputBG
	pBG.A = uint8(235 * alpha)
	if hot {
		pBG = colSatHover
		pBG.A = uint8(255 * alpha)
	}
	pBrd := accent
	if (isPlaying && !isPaused) || scrubbing {
		pBrd = colBrightCyan
	}
	pBrd.A = uint8(235 * alpha)
	rl.DrawRectangleRounded(playRect, 0.35, 6, pBG)
	rl.DrawRectangleRoundedLinesEx(playRect, 0.35, 6, 1, pBrd)

	icX, icY := playRect.X+playRect.Width*0.5, playRect.Y+playRect.Height*0.5
	rSz := playRect.Width * 0.24
	icCol := pBrd
	if hot {
		icCol = rl.White
	}
	icCol.A = uint8(250 * alpha)
	if isPlaying && !isPaused {
		rl.DrawRectangleV(rl.NewVector2(icX-rSz*0.7, icY-rSz*0.85), rl.NewVector2(rSz*0.48, rSz*1.7), icCol)
		rl.DrawRectangleV(rl.NewVector2(icX+rSz*0.22, icY-rSz*0.85), rl.NewVector2(rSz*0.48, rSz*1.7), icCol)
	} else {
		rl.DrawTriangle(
			rl.NewVector2(icX-rSz*0.55, icY-rSz*0.85),
			rl.NewVector2(icX-rSz*0.55, icY+rSz*0.85),
			rl.NewVector2(icX+rSz*0.85, icY),
			icCol,
		)
	}

	trW := trX1 - trX0
	if trW > 12 {
		trCol := ColLine
		trCol.A = uint8(190 * alpha)
		rl.DrawLineEx(rl.NewVector2(trX0, trY), rl.NewVector2(trX1, trY), 2.4*effScale, trCol)

		knobX := trX0 + trW*clamp01f(dispProg)
		if dispProg > 0 {
			fCol := accent
			fCol.A = uint8(245 * alpha)
			rl.DrawLineEx(rl.NewVector2(trX0, trY), rl.NewVector2(knobX, trY), 2.6*effScale, fCol)
		}

		trackHot := scrubbing || rl.CheckCollisionPointRec(mouse, trackHit)
		knobR := clampValFloat(3.4*effScale, 2.2, 4.4)
		knobCol := accent
		if trackHot {
			knobR = clampValFloat(4.5*effScale, 3.0, 5.6)
			knobCol = rl.White
		}
		knobCol.A = uint8(245 * alpha)
		rl.DrawCircleV(rl.NewVector2(knobX, trY), knobR, knobCol)

		curSec := int(float32(durSec)*dispProg + 0.5)
		if curSec > durSec {
			curSec = durSec
		}
		tTxt := "0:00"
		if durSec > 0 {
			if isPlaying || isPaused || scrubbing || dispProg > 0 {
				tTxt = fmt.Sprintf("%d:%02d / %d:%02d", curSec/60, curSec%60, durSec/60, durSec%60)
			} else {
				tTxt = fmt.Sprintf("%d:%02d", durSec/60, durSec%60)
			}
		}
		tFS := clampValFloat(7.8*effScale, 4.5, 9.5)
		cT := ColMuted
		if isPlaying || scrubbing {
			cT = colBrightCyan
		}
		cT.A = uint8(215 * alpha)
		rl.DrawTextEx(b.Font, tTxt, rl.NewVector2(trX0, trY+5*effScale), tFS, 0.25, cT)
	}
	if capTxt := strings.TrimSpace(c.Text); capTxt != "" {
		capFS := clampValFloat(8.8*effScale, 4.8, 10.5)
		capY := rect.Y + rect.Height - capFS - 5*effScale
		if capY > trY+16*effScale {
			fitCap := truncateToWidth(b.Font, capTxt, capFS, 0.3, rect.Width-pad*2-10)
			b.drawCardLine(fitCap, rect.X+pad, capY, capFS, alpha, accent)
		}
	}
}

func (b *DetectiveBoard) drawTextFileCardBody(c *BoardCard, rect rl.Rectangle, headH, effScale, alpha float32, accent color.RGBA, cvp rl.Rectangle, hasOuterClip bool) {
	meta := b.getFileMeta(c.FilePath)
	tp := b.getTextPreview(c.FilePath)
	pad := 7.0 * effScale

	nameFS := clampValFloat(9.8*effScale, 5.2, 12.0)
	hdrY := rect.Y + headH + 4*effScale
	tag := "[" + meta.ext + "]"
	tagW := rl.MeasureTextEx(b.Font, tag+" ", nameFS, 0.25).X
	cTag := accent
	cTag.A = uint8(240 * alpha)
	rl.DrawTextEx(b.Font, tag, rl.NewVector2(rect.X+pad, hdrY), nameFS, 0.25, cTag)

	cNm := ColText
	cNm.A = uint8(240 * alpha)
	nm := truncateToWidth(b.Font, filepath.Base(c.FilePath), nameFS, 0.25, rect.Width-pad*2-tagW)
	rl.DrawTextEx(b.Font, nm, rl.NewVector2(rect.X+pad+tagW, hdrY), nameFS, 0.25, cNm)

	bodyTop := hdrY + nameFS + 4*effScale
	bodyH := rect.Y + rect.Height - bodyTop - 6*effScale
	if bodyH < 10 {
		return
	}

	if tp.errMsg != "" {
		cErr := ColMuted
		cErr.A = uint8(200 * alpha)
		rl.DrawTextEx(b.Font, tp.errMsg, rl.NewVector2(rect.X+pad, bodyTop), 9.0*effScale, 0.3, cErr)
		return
	}

	fontSize := clampValFloat(9.2*effScale, 4.8, 11.0)
	lineStep := 11.8 * effScale
	lines := tp.lines
	contentH := float32(len(lines)) * lineStep
	maxScr := contentH - bodyH
	if maxScr < 0 {
		maxScr = 0
	}
	c.ScrollY = clampValFloat(c.ScrollY, 0, maxScr)

	clip := rl.NewRectangle(rect.X+3, bodyTop-1, rect.Width-11, bodyH+2)
	if hasOuterClip {
		clip = intersectRects(clip, cvp)
	}
	if clip.Width <= 2 || clip.Height <= 2 {
		return
	}

	uiBeginScissor(int32(clip.X), int32(clip.Y), int32(clip.Width), int32(clip.Height))
	firstIdx := 0
	if lineStep > 0 {
		firstIdx = int(c.ScrollY/lineStep) - 1
		if firstIdx < 0 {
			firstIdx = 0
		}
	}
	cCode := color.RGBA{203, 213, 225, uint8(225 * alpha)}
	for i := firstIdx; i < len(lines); i++ {
		ly := bodyTop + float32(i)*lineStep - c.ScrollY
		if ly > bodyTop+bodyH+2 {
			break
		}
		if ly+lineStep < bodyTop-2 {
			continue
		}
		rawLine := lines[i]
		if len(rawLine) > 400 {
			rs := []rune(rawLine)
			if len(rs) > 160 {
				rawLine = string(rs[:160])
			}
		}
		fit := truncateToWidth(b.Font, rawLine, fontSize, 0.2, rect.Width-pad*2-6)
		rl.DrawTextEx(b.Font, fit, rl.NewVector2(rect.X+pad, ly), fontSize, 0.2, cCode)
	}
	rl.EndScissorMode()
	if hasOuterClip {
		uiBeginScissor(int32(cvp.X), int32(cvp.Y), int32(cvp.Width), int32(cvp.Height))
	}

	// Индикатор прокрутки для длинного текстового файла
	if maxScr > 2 && bodyH > 18 {
		barX := rect.X + rect.Width - 5
		trackH := bodyH - 8
		thumbH := clampValFloat(trackH*(bodyH/contentH), 12, trackH)
		thumbY := bodyTop + (trackH-thumbH)*clamp01f(c.ScrollY/maxScr)
		tCol := ColLine
		tCol.A = uint8(110 * alpha)
		rl.DrawLineEx(rl.NewVector2(barX, bodyTop), rl.NewVector2(barX, bodyTop+trackH), 1.8, tCol)
		bCol := accent
		bCol.A = uint8(210 * alpha)
		rl.DrawRectangleRounded(rl.NewRectangle(barX-1.3, thumbY, 2.6, thumbH), 0.5, 4, bCol)
	}
}

func (b *DetectiveBoard) drawGenericFileCardBody(c *BoardCard, rect rl.Rectangle, headH, effScale, alpha float32, accent color.RGBA) {
	meta := b.getFileMeta(c.FilePath)
	pad := 8.0 * effScale
	y := rect.Y + headH + pad

	badgeH := clampValFloat(18.0*effScale, 12, 22)
	badgeFS := clampValFloat(9.5*effScale, 5.2, 11.5)
	badgeTxt := meta.ext
	bw := rl.MeasureTextEx(b.Font, badgeTxt, badgeFS, 0.35).X + 10*effScale
	badge := rl.NewRectangle(rect.X+pad, y, bw, badgeH)
	bBG := color.RGBA{accent.R, accent.G, accent.B, uint8(45 * alpha)}
	bBrd := accent
	bBrd.A = uint8(215 * alpha)
	rl.DrawRectangleRounded(badge, 0.3, 6, bBG)
	rl.DrawRectangleRoundedLinesEx(badge, 0.3, 6, 1, bBrd)
	rl.DrawTextEx(b.Font, badgeTxt, rl.NewVector2(badge.X+(badge.Width-bw+10*effScale)*0.5, badge.Y+(badge.Height-badgeFS)*0.5), badgeFS, 0.35, bBrd)

	szFS := clampValFloat(9.0*effScale, 4.8, 11.0)
	szTxt := formatFileSize(meta.size)
	if !meta.ok {
		szTxt = "недоступен"
	}
	cSz := ColMuted
	cSz.A = uint8(210 * alpha)
	rl.DrawTextEx(b.Font, szTxt, rl.NewVector2(badge.X+badge.Width+6*effScale, badge.Y+(badge.Height-szFS)*0.5), szFS, 0.3, cSz)

	y += badgeH + 8*effScale
	nameFS := clampValFloat(10.5*effScale, 5.5, 12.5)
	cName := ColText
	cName.A = uint8(240 * alpha)
	name := truncateToWidth(b.Font, filepath.Base(c.FilePath), nameFS, 0.3, rect.Width-pad*2)
	rl.DrawTextEx(b.Font, name, rl.NewVector2(rect.X+pad, y), nameFS, 0.3, cName)

	y += nameFS + 6*effScale
	hintFS := clampValFloat(8.2*effScale, 4.6, 10.0)
	cHint := ColMuted
	cHint.A = uint8(175 * alpha)
	rl.DrawTextEx(b.Font, "2x клик — открыть", rl.NewVector2(rect.X+pad, y), hintFS, 0.25, cHint)

	if capTxt := strings.TrimSpace(c.Text); capTxt != "" {
		capFS := clampValFloat(8.8*effScale, 4.8, 10.5)
		capY := rect.Y + rect.Height - capFS - 5*effScale
		if capY > y+hintFS+2*effScale {
			fitCap := truncateToWidth(b.Font, capTxt, capFS, 0.3, rect.Width-pad*2-10)
			b.drawCardLine(fitCap, rect.X+pad, capY, capFS, alpha, accent)
		}
	}
}
