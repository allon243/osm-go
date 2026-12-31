package ui

import (
	"fmt"
	"image/color"
	"math"
	"os"
	"osm/storage"
	"path/filepath"
	"strings"
	"time"

	rl "github.com/gen2brain/raylib-go/raylib"
)

const (
	HexMainR   = 195.0
	HexCornerR = 26.0
	SatHexR    = 38.0
	SatCornerR = 8.0
)

var (
	colInnerContour = color.RGBA{14, 165, 233, 70}
	colSatHover     = color.RGBA{18, 44, 72, 255}
	colSatActive    = color.RGBA{14, 65, 102, 255}
	colBrightCyan   = color.RGBA{56, 189, 248, 255}
	colCloseRed     = color.RGBA{244, 63, 94, 255}
	colInputBG      = color.RGBA{6, 12, 28, 255}
)

type SatModule struct {
	ID    string
	Label string
	Title string
	Angle float64
}

type chatHitZone struct {
	rect        rl.Rectangle
	msgIdx      int
	toggleFiles bool
	toggleImgs  bool
	speakTTS    bool
	pinMsg      bool
	playAudio   string
	openPath    string
	splitL      float32
	trackX0     float32
	trackX1     float32
}

type hubVisTextLine struct {
	lineIdx  int
	drawX    float32
	drawY    float32
	lineTop  float32
	lineBot  float32
	fontSize float32
	spacing  float32
}

type styledLine struct {
	text        string
	images      []string
	file        *ChatAttachment
	msgIdx      int
	moreFiles   int
	toggleFiles bool
	toggleImgs  bool
	isHeader    bool
	isUser      bool
	canSpeak    bool
	gapAbove    bool
	paraStart   bool
	startRune   int
	endRune     int
	height      float32
}

type HexagonHub struct {
	Font    rl.Font
	Chat    *InvasiveChat
	Core    *CoreModule
	Monitor *MonitorModule
	MRI     *MRIModule
	Memory  *MemoryModule
	Pins    *PinsModule
	Sensor  *SensorModule
	Board   *DetectiveBoard
	Actions *ActionBus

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

	Modules       []SatModule
	ActiveMod     string
	Scroll        Scrollbar
	attachScroll  float32
	chatFocused   bool
	hubInputAnimH float32
	beam          HoloBeam

	cachedLines    []styledLine
	cachedOffsets  []float32
	cachedTotalH   float32
	cachedCount    int
	cachedAttCount int
	cacheDirty     bool
	lastMRICount   int

	cachedPinSpans [][]PinHighlightSpan
	cachedPinVer   int
	cachedPinCount int
	hubStatusText  string
	hubStatusUntil float64

	hubBubbleHits []PinBubbleHit

	// Выделение текста в истории хаб-чата (обычное, пословное с перетягиванием и 3x-клик)
	hubTextVisLines  []hubVisTextLine
	hubSelDragging   bool
	hubSelAnchor     histTextPos
	hubSelCursor     histTextPos
	hubSelActive     bool
	hubLastClickTime float64
	hubLastClickPos  rl.Vector2
	hubClickStreak   int
	hubSelWordMode   bool
	hubSelWordA      histTextPos
	hubSelWordB      histTextPos

	chatAttachments     map[int][]ChatAttachment
	chatTexCache        map[string]rl.Texture2D
	expandedFiles       map[int]bool
	expandedImages      map[int]bool
	chatHitZones        []chatHitZone
	LastSentAttachments []ChatAttachment

	planCheckAccum      float32
	OnFinishedClose     func()
	OnBringBoardToFront func()
	OnPlanTriggered     func(plan storage.PlanItem)
	Voice               VoiceRecorder
	Player              VoicePlayer
	TTS                 TTSPlayer

	scrubAudioPath string
	scrubTrackX0   float32
	scrubTrackX1   float32
	scrubRatio     float32
	lastScrubSeek  float64

	chatFadeShader rl.Shader
	locScreenH     int32
	locTopY        int32
	locTopFade     int32
	locBotY        int32
	locBotFade     int32
}

func NewHexagonHub(font rl.Font, sharedChat *InvasiveChat) *HexagonHub {
	h := &HexagonHub{
		Font:            font,
		Chat:            sharedChat,
		Core:            NewCoreModule(font),
		Monitor:         NewMonitorModule(font),
		MRI:             NewMRIModule(font),
		Memory:          NewMemoryModule(font, sharedChat),
		Pins:            NewPinsModule(font, sharedChat),
		Sensor:          NewSensorModule(font),
		Board:           NewDetectiveBoard(font),
		MainR:           HexMainR,
		hubInputAnimH:   32.0,
		cachedPinVer:    -1,
		cachedPinCount:  -1,
		chatAttachments: make(map[int][]ChatAttachment),
		chatTexCache:    make(map[string]rl.Texture2D),
		expandedFiles:   make(map[int]bool),
		expandedImages:  make(map[int]bool),
		Side:            1,
		Modules: []SatModule{
			{ID: "core", Label: "ЯДРО", Title: "Личность, сид и API", Angle: -60},
			{ID: "mon", Label: "МОН", Title: "CPU / RAM и процессы", Angle: 0},
			{ID: "mri", Label: "МРТ", Title: "Карта активности", Angle: 60},
			{ID: "mem", Label: "ПАМЯТЬ", Title: "Контекст и факты", Angle: 120},
			{ID: "sens", Label: "СЕНСОР", Title: "Экран и буфер", Angle: 180},
			{ID: "pins", Label: "ПИНЫ", Title: "Заметки и сниппеты", Angle: -120},
		},
	}

	h.Monitor.OnTick = func(cpuPerc float64) {
		intensity := float32(0.18 + clampValF(cpuPerc/100.0, 0, 1)*0.65)
		h.MRI.PulseLobe(LobeSystem, intensity)
	}

	h.Monitor.OnAskProcess = func(procName string) {
		h.ActiveMod = ""
		h.chatFocused = true
		h.Scroll.Offset = 0
		h.Chat.SendText(fmt.Sprintf("Что за процесс «%s»? Безопасен ли он и можно ли его закрыть?", procName))
	}

	h.Monitor.OnAnalyzeSystem = func(report string) {
		h.ActiveMod = ""
		h.Chat.AddMessage("Создатель", report)
		if h.Chat.OnSend != nil {
			h.Chat.OnSend(report)
		}
	}
	h.Monitor.OnAlert = func(reason string) {
		h.MRI.PulseLobe(LobeSystem, 0.95)
	}

	h.Core.OnPulseMRI = func(lobe int, intensity float32) {
		h.MRI.PulseLobe(lobe, intensity)
	}
	h.Core.OnTestPersona = func(prompt string) {
		h.ActiveMod = ""
		h.chatFocused = true
		h.Scroll.Offset = 0
		h.Chat.SendText(prompt)
	}

	h.Memory.OnClearChat = func() {
		h.Chat.ClearHistory()
		h.clearChatImages()
		h.cachedLines = nil
		h.cachedCount = -1
		h.cachedAttCount = -1
		h.cachedPinSpans = nil
		h.cachedPinCount = -1
		h.lastMRICount = 0
		h.Scroll.Offset = 0
		h.Chat.AddMessage("Система", "Новый диалог начат. Долгосрочная память сохранена.")
		h.MRI.PulseLobe(LobeMemory, 0.85)
	}

	h.Memory.OnMemoryChanged = func() {
		h.MRI.PulseLobe(LobeMemory, 0.75)
	}

	h.Pins.OnInsertToChat = func(text string) {
		h.Pins.Unfocus()
		h.ActiveMod = ""
		h.chatFocused = true
		h.Chat.Editor.Insert(text)
	}

	h.Pins.OnPinChanged = func() {
		h.MRI.PulseLobe(LobeMemory, 0.6)
	}

	h.Pins.OnOpenBoard = func() {
		h.Board.ToggleOpen(h.ScreenW, h.ScreenH)
		if h.Board.Open && h.OnBringBoardToFront != nil {
			h.OnBringBoardToFront()
		}
		h.MRI.PulseLobe(LobeMemory, 0.7)
	}

	h.Pins.BoardCount = func() int {
		return len(h.Board.Cards)
	}

	h.Pins.IsBoardOpen = func() bool {
		return h.Board.Open
	}

	h.Pins.OnSendToBoard = func(text string) {
		h.Board.OpenBoard(h.ScreenW, h.ScreenH)
		h.Board.AddOrFocusNoteCard(text, true)
		if h.OnBringBoardToFront != nil {
			h.OnBringBoardToFront()
		}
		h.MRI.PulseLobe(LobeMemory, 0.8)
	}

	h.Pins.OnAutoAddToBoard = func(text string) {
		h.Board.AddOrFocusNoteCard(text, false)
	}

	h.Board.OnBoardChanged = func() {
		h.MRI.PulseLobe(LobeMemory, 0.6)
	}

	h.Pins.OnPinRemoved = func(text string) {
		h.Board.RemoveNoteCardByText(text)
	}

	h.Board.OnCardDeleted = func(card BoardCard) {
		if card.ImagePath == "" && card.FilePath == "" && h.Board.FindNoteCardByText(card.Text) == nil {
			h.Pins.RemovePinByTextNoSync(card.Text)
		}
	}

	h.Memory.OnSendToPins = func(fact string) bool {
		return h.Pins.PinMessage("Память", fact)
	}
	h.Memory.HasInPins = func(fact string) bool {
		return h.Pins.HasPin(fact)
	}
	h.Pins.OnSendToMemory = func(text string) bool {
		return h.Memory.AddFactFromPin(text)
	}
	h.Pins.HasInMemory = func(text string) bool {
		return h.Memory.HasFact(text)
	}
	h.Pins.HasOnBoard = func(text string) bool {
		return h.Board.FindNoteCardByText(text) != nil
	}

	h.Board.Player = &h.Player

	h.Sensor.OnSendShotToBoard = func(imgPath string, w, hPx int) {
		h.Board.OpenBoard(h.ScreenW, h.ScreenH)
		h.Board.AddScreenshotCard(imgPath, w, hPx)
		if h.OnBringBoardToFront != nil {
			h.OnBringBoardToFront()
		}
		h.MRI.PulseLobe(LobeMemory, 0.8)
	}

	h.Sensor.OnOpenChatWithShot = func() {
		h.ActiveMod = ""
		h.chatFocused = true
		h.Scroll.Offset = 0
	}

	h.Sensor.OnInsertClipToChat = func(text string) {
		h.ActiveMod = ""
		h.chatFocused = true
		h.Chat.Editor.Insert(text)
	}

	h.Sensor.OnSendClipToBoard = func(text string) {
		h.Board.OpenBoard(h.ScreenW, h.ScreenH)
		h.Board.AddOrFocusNoteCard(text, true)
		if h.OnBringBoardToFront != nil {
			h.OnBringBoardToFront()
		}
		h.MRI.PulseLobe(LobeMemory, 0.75)
	}

	h.Sensor.OnSendFileToBoard = func(path string) {
		h.Board.OpenBoard(h.ScreenW, h.ScreenH)
		h.Board.AddOrFocusFileCard(path, true)
		if h.OnBringBoardToFront != nil {
			h.OnBringBoardToFront()
		}
		h.MRI.PulseLobe(LobeMemory, 0.8)
	}

	h.Sensor.HasFileOnBoard = func(path string) bool {
		return h.Board.HasFileCard(path)
	}

	h.Sensor.HasTextOnBoard = func(text string) bool {
		return h.Board.FindNoteCardByText(text) != nil
	}

	h.Sensor.OnFileDeleted = func(path string) {
		if strings.EqualFold(h.Player.PlayingPath, path) {
			h.Player.Stop()
		}
		h.Board.RemoveFileCard(path)
	}

	h.Sensor.OnPlayAudio = func(path string) {
		h.Player.Toggle(path)
	}

	h.Sensor.OnActivity = func(intensity float32) {
		h.MRI.PulseLobe(LobePerception, intensity)
	}

	h.Chat.OnMicClick = h.ToggleVoice
	h.Chat.IsMicRecording = func() bool { return h.Voice.Recording }
	h.Chat.IsSpeaking = func() bool { return h.TTS.IsSpeaking() }
	h.Chat.PinBoardVersion = func() int { return h.Pins.Version*100003 + h.Board.Version }
	h.Chat.GetPinTexts = func() []string { return h.Pins.PinTexts() }
	h.Chat.GetBoardTexts = func() []string { return h.Board.NoteTexts() }
	h.Chat.IsPinned = func(text string) bool { return h.Pins.HasPin(text) }
	h.Chat.OnTogglePin = func(source, text string) bool { return h.Pins.TogglePin(source, text) }
	h.Chat.OnOpenBubble = func(text string) {
		h.openBubbleOnBoard(text)
	}

	h.LoadState()
	h.lastMRICount = len(h.Chat.History)
	h.initChatFadeShader()
	return h
}

const chatFadeFragShader = `#version 330
in vec2 fragTexCoord;
in vec4 fragColor;
uniform sampler2D texture0;
uniform vec4 colDiffuse;

uniform float uScreenH;
uniform float uTopY;
uniform float uTopFade;
uniform float uBotY;
uniform float uBotFade;

out vec4 finalColor;

void main() {
	vec4 texel = texture(texture0, fragTexCoord);
	vec4 col = texel * colDiffuse * fragColor;

	float sy = uScreenH - gl_FragCoord.y;
	float aTop = (uTopFade > 0.001) ? smoothstep(uTopY, uTopY + uTopFade, sy) : 1.0;
	float aBot = (uBotFade > 0.001) ? (1.0 - smoothstep(uBotY - uBotFade, uBotY, sy)) : 1.0;

	col.a *= aTop * aBot;
	finalColor = col;
}
`

func (h *HexagonHub) initChatFadeShader() {
	sh := rl.LoadShaderFromMemory("", chatFadeFragShader)
	if sh.ID == 0 {
		return
	}
	h.chatFadeShader = sh
	h.locScreenH = rl.GetShaderLocation(sh, "uScreenH")
	h.locTopY = rl.GetShaderLocation(sh, "uTopY")
	h.locTopFade = rl.GetShaderLocation(sh, "uTopFade")
	h.locBotY = rl.GetShaderLocation(sh, "uBotY")
	h.locBotFade = rl.GetShaderLocation(sh, "uBotFade")
}

const hexFlatSideRatio = 0.8660254

func (h *HexagonHub) setHubStatus(msg string, sec float64) {
	h.hubStatusText = msg
	h.hubStatusUntil = rl.GetTime() + sec
}

func (h *HexagonHub) isMessagePinned(msgIdx int) (pinned bool, hasAtts bool) {
	if msgIdx < 0 || msgIdx >= len(h.Chat.History) {
		return false, false
	}
	if atts := h.chatAttachments[msgIdx]; len(atts) > 0 {
		hasPath := false
		for _, a := range atts {
			if strings.TrimSpace(a.Path) == "" {
				continue
			}
			hasPath = true
			if h.Board == nil || !h.Board.HasFileCard(a.Path) {
				return false, true
			}
		}
		return hasPath, true
	}
	msgText := strings.TrimSpace(h.Chat.History[msgIdx].Text)
	if msgText == "" {
		return false, false
	}
	if h.Pins.HasPin(msgText) {
		return true, false
	}
	if h.Board != nil && h.Board.FindNoteCardByText(msgText) != nil {
		return true, false
	}
	return false, false
}

func (h *HexagonHub) openBubbleOnBoard(text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	h.Board.OpenBoard(h.ScreenW, h.ScreenH)
	h.Board.AddOrFocusNoteCard(text, true)
	if h.OnBringBoardToFront != nil {
		h.OnBringBoardToFront()
	}
	h.MRI.PulseLobe(LobeMemory, 0.8)
}

func (h *HexagonHub) ensureHubPinSpans() {
	ver := h.Pins.Version*100003 + h.Board.Version
	if ver == h.cachedPinVer && len(h.Chat.History) == h.cachedPinCount && h.cachedPinSpans != nil {
		return
	}

	pinTexts := h.Pins.PinTexts()
	boardTexts := h.Board.NoteTexts()
	spans := make([][]PinHighlightSpan, len(h.Chat.History))
	if len(pinTexts) > 0 || len(boardTexts) > 0 {
		for idx, m := range h.Chat.History {
			clean := sanitizeInputText(m.Text, true)
			// Целое закреплённое сообщение подсвечивается кнопкой [←] в заголовке,
			// поэтому skipFull=true оставляет пузырики именно для частичных цитат.
			spans[idx] = ComputePinSpans([]rune(clean), pinTexts, boardTexts, true)
		}
	}

	h.cachedPinSpans = spans
	h.cachedPinVer = ver
	h.cachedPinCount = len(h.Chat.History)
}

func (h *HexagonHub) ClusterExtents() (reachX, reachY, reachR float32) {
	z := h.uiScale()
	satR := float32(SatHexR) * z

	reachX = h.MainR * hexFlatSideRatio
	reachY = h.MainR
	reachR = h.MainR

	for _, mod := range h.Modules {
		sx, sy := h.satPosition(mod.Angle, 1.0)
		dx := float64(sx - h.CenterX)
		dy := float64(sy - h.CenterY)

		ex := float32(math.Abs(dx)) + satR*hexFlatSideRatio
		ey := float32(math.Abs(dy)) + satR
		er := float32(math.Hypot(dx, dy)) + satR

		if ex > reachX {
			reachX = ex
		}
		if ey > reachY {
			reachY = ey
		}
		if er > reachR {
			reachR = er
		}
	}
	return reachX, reachY, reachR
}

func clampHubAxis(v, lo, hi float32) float32 {
	if hi < lo {
		return (lo + hi) * 0.5
	}
	return clampValFloat(v, lo, hi)
}

func (h *HexagonHub) PlaceNearAvatar(avatarX, avatarY, avatarR float32) {
	reachX, reachY, _ := h.ClusterExtents()
	gap := float32(18)
	pad := float32(12)

	screenW := h.ScreenW
	if screenW <= 0 {
		screenW = float32(rl.GetScreenWidth())
	}
	screenH := h.ScreenH
	if screenH <= 0 {
		screenH = float32(rl.GetScreenHeight())
	}

	minX, maxX := reachX+pad, screenW-reachX-pad
	minY, maxY := reachY+pad, screenH-reachY-pad

	switch {
	case avatarX+avatarR+gap+reachX <= maxX:
		h.Side = 1
		h.CenterX = avatarX + avatarR + gap + reachX
		h.CenterY = clampHubAxis(avatarY, minY, maxY)
	case avatarX-avatarR-gap-reachX >= minX:
		h.Side = -1
		h.CenterX = avatarX - avatarR - gap - reachX
		h.CenterY = clampHubAxis(avatarY, minY, maxY)
	case avatarY+avatarR+gap+reachY <= maxY:
		h.CenterX = clampHubAxis(avatarX, minX, maxX)
		h.CenterY = avatarY + avatarR + gap + reachY
	case avatarY-avatarR-gap-reachY >= minY:
		h.CenterX = clampHubAxis(avatarX, minX, maxX)
		h.CenterY = avatarY - avatarR - gap - reachY
	default:
		h.CenterX = clampHubAxis(avatarX, minX, maxX)
		h.CenterY = clampHubAxis(avatarY, minY, maxY)
	}
}

func (h *HexagonHub) clampCenterToScreen() {
	reachX, reachY, _ := h.ClusterExtents()
	pad := float32(12)

	screenW := h.ScreenW
	if screenW <= 0 {
		screenW = float32(rl.GetScreenWidth())
	}
	screenH := h.ScreenH
	if screenH <= 0 {
		screenH = float32(rl.GetScreenHeight())
	}

	h.CenterX = clampHubAxis(h.CenterX, reachX+pad, screenW-reachX-pad)
	h.CenterY = clampHubAxis(h.CenterY, reachY+pad, screenH-reachY-pad)
}

func (h *HexagonHub) uiScale() float32 {
	if h.MainR <= 0 {
		return 1.0
	}
	return h.MainR / float32(HexMainR)
}

func (h *HexagonHub) clearHubSelection() {
	h.hubSelDragging = false
	h.hubSelActive = false
	h.hubSelWordMode = false
	h.hubSelAnchor = histTextPos{}
	h.hubSelCursor = histTextPos{}
}

func (h *HexagonHub) hasHubSelection() bool {
	return h.hubSelActive && h.hubSelAnchor != h.hubSelCursor
}

func (h *HexagonHub) hubSelRange() (histTextPos, histTextPos) {
	if histPosLess(h.hubSelCursor, h.hubSelAnchor) {
		return h.hubSelCursor, h.hubSelAnchor
	}
	return h.hubSelAnchor, h.hubSelCursor
}

func isHubSelectableTextLine(ln styledLine) bool {
	return len(ln.images) == 0 && ln.file == nil && !ln.toggleFiles && !ln.toggleImgs
}

func (h *HexagonHub) hubHistPosAt(mouse rl.Vector2) (histTextPos, bool) {
	if len(h.hubTextVisLines) == 0 {
		return histTextPos{}, false
	}

	chosen := h.hubTextVisLines[0]
	found := false
	for _, vl := range h.hubTextVisLines {
		if mouse.Y >= vl.lineTop && mouse.Y <= vl.lineBot {
			chosen = vl
			found = true
			break
		}
	}
	if !found {
		if mouse.Y < h.hubTextVisLines[0].lineTop {
			chosen = h.hubTextVisLines[0]
		} else if mouse.Y > h.hubTextVisLines[len(h.hubTextVisLines)-1].lineBot {
			chosen = h.hubTextVisLines[len(h.hubTextVisLines)-1]
		} else {
			bestD := float32(1e9)
			for _, vl := range h.hubTextVisLines {
				cy := (vl.lineTop + vl.lineBot) * 0.5
				d := float32(math.Abs(float64(mouse.Y - cy)))
				if d < bestD {
					bestD = d
					chosen = vl
				}
			}
		}
	}

	if chosen.lineIdx < 0 || chosen.lineIdx >= len(h.cachedLines) {
		return histTextPos{}, false
	}
	rs := []rune(h.cachedLines[chosen.lineIdx].text)
	relX := mouse.X - chosen.drawX
	if relX <= 0 || len(rs) == 0 {
		return histTextPos{line: chosen.lineIdx, col: 0}, true
	}

	lo, hi := 0, len(rs)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if rl.MeasureTextEx(h.Font, string(rs[:mid]), chosen.fontSize, chosen.spacing).X <= relX {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	if lo < len(rs) {
		w0 := rl.MeasureTextEx(h.Font, string(rs[:lo]), chosen.fontSize, chosen.spacing).X
		w1 := rl.MeasureTextEx(h.Font, string(rs[:lo+1]), chosen.fontSize, chosen.spacing).X
		if relX >= (w0+w1)*0.5 {
			lo++
		}
	}
	return histTextPos{line: chosen.lineIdx, col: lo}, true
}

func (h *HexagonHub) handleHubHistClick(mouse rl.Vector2, pos histTextPos) {
	now := rl.GetTime()
	dist := math.Hypot(float64(mouse.X-h.hubLastClickPos.X), float64(mouse.Y-h.hubLastClickPos.Y))
	if now-h.hubLastClickTime <= 0.38 && dist <= 8.0 {
		h.hubClickStreak++
	} else {
		h.hubClickStreak = 1
	}
	h.hubLastClickTime = now
	h.hubLastClickPos = mouse

	switch {
	case h.hubClickStreak >= 3:
		clickedLn := h.cachedLines[pos.line]
		msgIdx := clickedLn.msgIdx
		includeHeader := clickedLn.isHeader
		firstLine, lastLine := pos.line, pos.line

		for i := pos.line - 1; i >= 0; i-- {
			ln := h.cachedLines[i]
			if ln.msgIdx != msgIdx {
				break
			}
			if isHubSelectableTextLine(ln) && (includeHeader || !ln.isHeader) {
				firstLine = i
			}
		}
		for i := pos.line + 1; i < len(h.cachedLines); i++ {
			ln := h.cachedLines[i]
			if ln.msgIdx != msgIdx {
				break
			}
			if isHubSelectableTextLine(ln) && (includeHeader || !ln.isHeader) {
				lastLine = i
			}
		}

		h.hubSelAnchor = histTextPos{line: firstLine, col: 0}
		h.hubSelCursor = histTextPos{line: lastLine, col: len([]rune(h.cachedLines[lastLine].text))}
		h.hubSelActive = true
		h.hubSelWordMode = false
		h.hubSelDragging = false
		h.hubClickStreak = 0

	case h.hubClickStreak == 2:
		rs := []rune(h.cachedLines[pos.line].text)
		a, b := wordBoundsInRunes(rs, pos.col)
		h.hubSelWordA = histTextPos{line: pos.line, col: a}
		h.hubSelWordB = histTextPos{line: pos.line, col: b}
		h.hubSelAnchor = h.hubSelWordA
		h.hubSelCursor = h.hubSelWordB
		h.hubSelActive = a != b
		h.hubSelWordMode = a != b
		h.hubSelDragging = a != b

	default:
		h.hubSelAnchor = pos
		h.hubSelCursor = pos
		h.hubSelActive = true
		h.hubSelWordMode = false
		h.hubSelDragging = true
	}
}

func (h *HexagonHub) selectedHubText() string {
	if !h.hasHubSelection() || len(h.cachedLines) == 0 {
		return ""
	}
	a, b := h.hubSelRange()
	if a.line < 0 {
		a.line = 0
	}
	if b.line >= len(h.cachedLines) {
		b.line = len(h.cachedLines) - 1
		b.col = len([]rune(h.cachedLines[b.line].text))
	}

	var out strings.Builder
	wroteAny := false
	for i := a.line; i <= b.line; i++ {
		ln := h.cachedLines[i]
		if !isHubSelectableTextLine(ln) {
			continue
		}
		rs := []rune(ln.text)
		sCol := 0
		if i == a.line {
			sCol = a.col
		}
		eCol := len(rs)
		if i == b.line {
			eCol = b.col
		}
		if sCol < 0 {
			sCol = 0
		}
		if eCol > len(rs) {
			eCol = len(rs)
		}
		if eCol < sCol {
			eCol = sCol
		}
		if wroteAny {
			if ln.isHeader || ln.paraStart {
				out.WriteByte('\n')
			} else {
				out.WriteByte(' ')
			}
		}
		out.WriteString(string(rs[sCol:eCol]))
		wroteAny = true
	}
	return strings.TrimSpace(out.String())
}

func (h *HexagonHub) selectedHubSender() string {
	if !h.hasHubSelection() || len(h.cachedLines) == 0 {
		return "Чат"
	}
	a, _ := h.hubSelRange()
	if a.line >= 0 && a.line < len(h.cachedLines) {
		msgIdx := h.cachedLines[a.line].msgIdx
		if msgIdx >= 0 && msgIdx < len(h.Chat.History) && h.Chat.History[msgIdx].Sender != "" {
			return h.Chat.History[msgIdx].Sender
		}
	}
	return "Чат"
}

// hubSelectionBarRects возвращает геометрию плашки [←] [Спросить ОСМ] [Коп.]
func (h *HexagonHub) hubSelectionBarRects() (bar, pinBtn, askBtn, copyBtn rl.Rectangle, ok bool) {
	if h.ActiveMod != "" || h.hubSelDragging || !h.hasHubSelection() || len(h.hubTextVisLines) == 0 {
		return rl.Rectangle{}, rl.Rectangle{}, rl.Rectangle{}, rl.Rectangle{}, false
	}
	a, b := h.hubSelRange()
	minTop := float32(1e9)
	maxBot := float32(-1e9)
	found := false
	for _, vl := range h.hubTextVisLines {
		if vl.lineIdx >= a.line && vl.lineIdx <= b.line {
			if vl.lineTop < minTop {
				minTop = vl.lineTop
			}
			if vl.lineBot > maxBot {
				maxBot = vl.lineBot
			}
			found = true
		}
	}
	if !found {
		return rl.Rectangle{}, rl.Rectangle{}, rl.Rectangle{}, rl.Rectangle{}, false
	}

	z := h.uiScale()
	topY, bottomY, _ := h.chatHistBounds()
	barW := 178 * z
	barH := 23 * z

	by := minTop - barH - 4*z
	if by < topY+4*z {
		by = maxBot + 4*z
	}
	by = clampValFloat(by, topY+4*z, maxFloat(topY+4*z, bottomY-barH-4*z))
	bx := h.CenterX - barW*0.5

	bar = rl.NewRectangle(bx, by, barW, barH)
	pinBtn = rl.NewRectangle(bx+3*z, by+2.5*z, 22*z, barH-5*z)
	askBtn = rl.NewRectangle(bx+28*z, by+2.5*z, 104*z, barH-5*z)
	copyBtn = rl.NewRectangle(bx+135*z, by+2.5*z, 40*z, barH-5*z)
	return bar, pinBtn, askBtn, copyBtn, true
}

func (h *HexagonHub) clearChatImages() {
	for path, tex := range h.chatTexCache {
		if tex.ID != 0 {
			rl.UnloadTexture(tex)
		}
		delete(h.chatTexCache, path)
	}
	for k := range h.chatAttachments {
		delete(h.chatAttachments, k)
	}
	for k := range h.expandedFiles {
		delete(h.expandedFiles, k)
	}
	for k := range h.expandedImages {
		delete(h.expandedImages, k)
	}
	h.chatHitZones = nil
	h.LastSentAttachments = nil
	h.clearHubSelection()
	h.cacheDirty = true
}

func (h *HexagonHub) getChatImageTex(path string) (rl.Texture2D, bool) {
	if path == "" {
		return rl.Texture2D{}, false
	}
	if tex, ok := h.chatTexCache[path]; ok {
		return tex, tex.ID != 0
	}
	tex, ok := loadSensorTexture(path)
	if !ok {
		h.chatTexCache[path] = rl.Texture2D{}
		return rl.Texture2D{}, false
	}
	h.chatTexCache[path] = tex
	return tex, true
}

func copyChatShotFile(src string) (string, error) {
	dir := resolveOSMDataPath("chat_shots")
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	ext := filepath.Ext(src)
	if ext == "" {
		ext = ".png"
	}
	dst := filepath.Join(dir, fmt.Sprintf("msg_%d%s", time.Now().UnixNano(), ext))
	if err := copySensorFile(src, dst); err != nil {
		return "", err
	}
	return dst, nil
}

func (h *HexagonHub) sendHubMessage() {
	text := strings.TrimSpace(h.Chat.Editor.String())
	low := strings.ToLower(text)
	if h.Chat.IsThinking() && low != "выход" && low != "exit" {
		return
	}

	atts := h.Sensor.ConsumeAttachments()
	h.attachScroll = 0

	if text == "" && len(atts) == 0 {
		return
	}

	sensorDir := strings.ToLower(resolveOSMDataPath("sensor_shots"))
	imgCount := 0
	fileCount := 0
	for i := range atts {
		if atts[i].IsImage {
			imgCount++
			attachmentPath := strings.ToLower(filepath.Clean(atts[i].Path))
			if strings.HasPrefix(attachmentPath, sensorDir+string(os.PathSeparator)) {
				if copied, err := copyChatShotFile(atts[i].Path); err == nil {
					atts[i].Path = copied
				}
			}
		} else {
			fileCount++
		}
	}

	if text == "" {
		switch {
		case imgCount == 1 && fileCount == 0:
			text = "Скриншот экрана"
		case imgCount > 1 && fileCount == 0:
			text = fmt.Sprintf("Скриншоты (%d)", imgCount)
		case fileCount == 1 && imgCount == 0:
			text = fmt.Sprintf("Файл: %s", atts[0].Name)
		case fileCount > 1 && imgCount == 0:
			text = fmt.Sprintf("Файлы (%d)", fileCount)
		default:
			text = fmt.Sprintf("Вложения (%d)", len(atts))
		}
	}

	if len(atts) > 0 {
		h.chatAttachments[len(h.Chat.History)] = atts
		h.LastSentAttachments = atts
		h.MRI.PulseLobe(LobePerception, 0.95)
	} else {
		h.LastSentAttachments = nil
	}

	h.Chat.Editor.Clear()
	h.Chat.SendText(text)
	h.clearHubSelection()
	h.cachedCount = -1
	h.cachedPinCount = -1
	h.cacheDirty = true
	h.Scroll.Offset = 0
}

func (h *HexagonHub) ToggleVoice() {
	h.TTS.Stop()
	if !h.Voice.Recording {
		if err := h.Voice.Start(); err != nil {
			h.Chat.AddMessage("Система", "Ошибка микрофона: "+err.Error())
			return
		}
		h.MRI.PulseLobe(LobePerception, 0.9)
		return
	}

	wavPath, err := h.Voice.Stop()
	if err != nil {
		h.Chat.AddMessage("Система", "Ошибка сохранения голоса: "+err.Error())
		return
	}
	if wavPath != "" {
		h.Sensor.AddFileAttachment(wavPath)
		if h.Voice.CurrentConfig().AutoSend {
			if strings.TrimSpace(h.Chat.Editor.String()) == "" {
				h.Chat.Editor.SetText("Голосовое сообщение")
			}
			h.sendHubMessage()
		} else {
			h.setHubStatus("Голос добавлен во вложения", 2.2)
		}
	}
}

func (h *HexagonHub) StartVoicePTT() {
	if h.Voice.Recording || h.Chat.IsThinking() {
		return
	}
	h.TTS.Stop()
	if err := h.Voice.Start(); err != nil {
		h.Chat.AddMessage("Система", "Ошибка микрофона: "+err.Error())
		return
	}
	h.MRI.PulseLobe(LobePerception, 0.9)
}

func (h *HexagonHub) StopVoicePTT() {
	if !h.Voice.Recording {
		return
	}
	wavPath, err := h.Voice.Stop()
	if err != nil {
		h.Chat.AddMessage("Система", "Ошибка сохранения голоса: "+err.Error())
		return
	}
	if wavPath != "" {
		h.Sensor.AddFileAttachment(wavPath)
		if h.Voice.CurrentConfig().AutoSend {
			if strings.TrimSpace(h.Chat.Editor.String()) == "" {
				h.Chat.Editor.SetText("Голосовое сообщение")
			}
			h.sendHubMessage()
		} else {
			h.setHubStatus("Голос добавлен во вложения", 2.2)
		}
	}
}

func (h *HexagonHub) TakeLastAttachments() []ChatAttachment {
	out := h.LastSentAttachments
	h.LastSentAttachments = nil
	return out
}

func (h *HexagonHub) Close() {
	h.SaveState()
	if h.chatFadeShader.ID != 0 {
		rl.UnloadShader(h.chatFadeShader)
	}
	h.Player.Stop()
	h.TTS.Stop()
	h.Monitor.Stop()
	h.clearChatImages()
	h.Memory.Calendar.CloseResources()
	h.Sensor.CloseResources()
	h.Board.CloseResources()
}

func (h *HexagonHub) unfocusAllModules() {
	h.Core.Unfocus()
	h.Memory.Unfocus()
	h.Pins.Unfocus()
	h.Sensor.Unfocus()
	h.clearHubSelection()
}

func (h *HexagonHub) TickBackground(dt float32) {
	h.Chat.FlushPending()
	h.MRI.Step(dt)
	h.Sensor.Tick(dt)
	if h.Chat.IsThinking() {
		h.MRI.PulseLobe(LobeThought, 0.45)
	}

	h.planCheckAccum += dt
	if h.planCheckAccum >= 1.0 && h.Memory != nil && h.Memory.Plans != nil {
		h.planCheckAccum = 0
		due := h.Memory.Plans.PopDuePlans(time.Now())
		for _, p := range due {
			msg := fmt.Sprintf("Напоминание (%s): %s", p.TimeString(), p.Text)
			h.Chat.AddMessage("ОСМ", msg)
			h.MRI.PulseLobe(LobeMemory, 0.95)
			if h.OnPlanTriggered != nil {
				h.OnPlanTriggered(p)
			}
		}
	}

	if len(h.Chat.History) > h.lastMRICount {
		for i := h.lastMRICount; i < len(h.Chat.History); i++ {
			msg := h.Chat.History[i]
			if msg.Sender == "Создатель" {
				h.MRI.PulseLobe(LobePerception, 0.9)
			} else {
				h.MRI.PulseLobe(LobeThought, 0.95)
				if msg.Sender != "Система" && h.TTS.IsEnabled() {
					h.TTS.SpeakMessage(i, msg.Text)
				}
			}
		}
		h.lastMRICount = len(h.Chat.History)
		h.SaveState()
	}
}

func (h *HexagonHub) IsVisible() bool {
	return h.State != 0
}

func (h *HexagonHub) IsInteracting() bool {
	return h.resizingHex ||
		h.scrubAudioPath != "" ||
		h.hubSelDragging ||
		h.Scroll.Dragging ||
		h.Chat.Editor.IsDragging() ||
		h.Core.IsInteracting() ||
		h.Monitor.IsInteracting() ||
		h.Memory.IsInteracting() ||
		h.Pins.IsInteracting() ||
		h.Sensor.IsInteracting()
}

func (h *HexagonHub) SetFocused(v bool) {
	h.chatFocused = v
	if !v {
		h.unfocusAllModules()
	}
}

func (h *HexagonHub) StartOpen(side int, centerX, centerY float32) {
	h.Side = side
	h.CenterX = centerX
	h.CenterY = centerY
	h.State = 1
	h.Progress = 0
	h.BeamAlpha = 210
	h.beam.Reset()
	h.Scroll.Offset = 0
	h.clearHubSelection()
	h.chatFocused = (h.ActiveMod == "")
}

func (h *HexagonHub) StartClose() {
	h.chatFocused = false
	h.Scroll.Dragging = false
	h.resizingHex = false
	h.scrubAudioPath = ""
	h.unfocusAllModules()
	if h.State == 3 {
		h.State = 4
		h.BeamAlpha = 0
	} else if h.State == 1 || h.State == 2 {
		h.State = 5
	}
}

func (h *HexagonHub) stepHubInputAnim(dt float32) {
	if dt > 0.05 {
		dt = 0.05
	}
	if h.hubInputAnimH < 32 {
		h.hubInputAnimH = 32
	}
	target := float32(32)
	if h.State == 3 && h.ActiveMod == "" && h.chatFocused && len(h.Chat.Editor.Text) > 0 {
		z := h.uiScale()
		textW := 118.0 * z
		desired := h.Chat.Editor.DesiredHeight(h.Font, textW, 13*z, 24*z, 76*z) / z
		target = desired + 8
		if target < 32 {
			target = 32
		}
		if target > 84 {
			target = 84
		}
	}
	k := dt * 14.0
	if k > 1 {
		k = 1
	}
	h.hubInputAnimH += (target - h.hubInputAnimH) * k
	if math.Abs(float64(target-h.hubInputAnimH)) < 0.25 {
		h.hubInputAnimH = target
	}
}

func (h *HexagonHub) inputExtraH() float32 {
	if h.hubInputAnimH <= 32 {
		return 0
	}
	return (h.hubInputAnimH - 32.0) * h.uiScale()
}

// Кнопка закрытия X перенесена в нижнюю вершину шестигранника.
func (h *HexagonHub) closeBtnRect() rl.Rectangle {
	z := h.uiScale()
	sz := 26 * z
	return rl.NewRectangle(h.CenterX-sz*0.5, h.CenterY+h.MainR-46*z, sz, sz)
}

// Кнопка вкл/выкл озвучки внизу, между строкой ввода и кнопкой X.
func (h *HexagonHub) ttsToggleBtnRect() rl.Rectangle {
	z := h.uiScale()
	w := 68 * z
	hBtn := 16 * z
	return rl.NewRectangle(
		h.CenterX-w*0.5,
		h.CenterY+126.5*z,
		w,
		hBtn,
	)
}

func (h *HexagonHub) attachBarRect() rl.Rectangle {
	z := h.uiScale()
	w := 236 * z
	return rl.NewRectangle(h.CenterX-w*0.5, h.CenterY+48*z-h.inputExtraH(), w, 35*z)
}

func (h *HexagonHub) attachChipsViewportRect() rl.Rectangle {
	z := h.uiScale()
	b := h.attachBarRect()
	return rl.NewRectangle(b.X+4*z, b.Y+3*z, b.Width-62*z, b.Height-6*z)
}

func (h *HexagonHub) attachClearBtnRect() rl.Rectangle {
	z := h.uiScale()
	b := h.attachBarRect()
	return rl.NewRectangle(b.X+b.Width-23*z, b.Y+7*z, 19*z, 21*z)
}

// Центральная капсула текстового поля (выдвигается вверх независимо от кнопок)
func (h *HexagonHub) inputBarRect() rl.Rectangle {
	z := h.uiScale()
	curH := h.hubInputAnimH
	if curH < 32 {
		curH = 32
	}
	scaledH := curH * z
	return rl.NewRectangle(h.CenterX-78*z, h.CenterY+120*z-scaledH, 126*z, scaledH)
}

// Левая компактная капсула кнопки «+» (всегда 32 px по высоте, центрирована по полю)
func (h *HexagonHub) attachFileBtnRect() rl.Rectangle {
	z := h.uiScale()
	in := h.inputBarRect()
	btnH := 32 * z
	return rl.NewRectangle(h.CenterX-108*z, in.Y+(in.Height-btnH)*0.5, 26*z, btnH)
}

// Правая компактная капсула кнопок «🎙 | ▶» (всегда 32 px по высоте, центрирована по полю)
func (h *HexagonHub) rightInputDockRect() rl.Rectangle {
	z := h.uiScale()
	in := h.inputBarRect()
	btnH := 32 * z
	return rl.NewRectangle(h.CenterX+52*z, in.Y+(in.Height-btnH)*0.5, 56*z, btnH)
}

func (h *HexagonHub) inputTextAreaRect() rl.Rectangle {
	z := h.uiScale()
	in := h.inputBarRect()
	return rl.NewRectangle(in.X+4*z, in.Y+4*z, in.Width-8*z, in.Height-8*z)
}

func (h *HexagonHub) micBtnRect() rl.Rectangle {
	z := h.uiScale()
	dock := h.rightInputDockRect()
	return rl.NewRectangle(dock.X, dock.Y, 27*z, dock.Height)
}

func (h *HexagonHub) sendBtnRect() rl.Rectangle {
	z := h.uiScale()
	dock := h.rightInputDockRect()
	return rl.NewRectangle(dock.X+28*z, dock.Y, 28*z, dock.Height)
}

func (h *HexagonHub) scrollTrackRect() rl.Rectangle {
	z := h.uiScale()
	topY, bottomY, _ := h.chatHistBounds()
	trTop := topY + 48*z
	trBot := bottomY - 12*z
	if trBot < trTop+24*z {
		trTop = topY + 8*z
		trBot = bottomY - 8*z
	}
	if trBot < trTop+10*z {
		trBot = trTop + 10*z
	}
	return rl.NewRectangle(h.CenterX+151*z, trTop, 4*z, trBot-trTop)
}

func (h *HexagonHub) chatHistBounds() (topY, bottomY, histH float32) {
	z := h.uiScale()
	topY = h.CenterY - 120*z
	bottomY = h.CenterY + 80*z - h.inputExtraH()
	if h.Sensor.HasAttachments() {
		bottomY = h.CenterY + 42*z - h.inputExtraH()
	}
	histH = bottomY - topY
	if histH < 20*z {
		histH = 20 * z
	}
	return topY, bottomY, histH
}

func (h *HexagonHub) attachChipWidth(att ChatAttachment) float32 {
	z := h.uiScale()
	if att.IsImage {
		return 38 * z
	}
	return 64 * z
}

func (h *HexagonHub) totalAttachChipsW() float32 {
	gap := 4 * h.uiScale()
	total := float32(0)
	for i, att := range h.Sensor.Attachments {
		if i > 0 {
			total += gap
		}
		total += h.attachChipWidth(att)
	}
	return total
}

func (h *HexagonHub) ensureHistoryCache() {
	sameCounts := len(h.Chat.History) == h.cachedCount && len(h.chatAttachments) == h.cachedAttCount
	if sameCounts && !h.cacheDirty && h.cachedLines != nil {
		return
	}
	z := h.uiScale()
	baseFontSize := 13.5 * z
	baseMaxW := 276.0 * z
	lines := h.wrapHistory(baseMaxW, baseFontSize, z)
	offsets := make([]float32, len(lines))
	totalH := float32(0)
	for i, ln := range lines {
		if i > 0 && ln.gapAbove {
			totalH += 5 * z
		}
		offsets[i] = totalH
		totalH += ln.height
	}
	if len(h.Chat.History) != h.cachedCount {
		h.Scroll.Offset = 0
		h.clearHubSelection()
	}
	h.cachedLines = lines
	h.cachedOffsets = offsets
	h.cachedTotalH = totalH
	h.cachedCount = len(h.Chat.History)
	h.cachedAttCount = len(h.chatAttachments)
	h.cacheDirty = false
}

func (h *HexagonHub) Update(dt float32, blocked bool) (consumedClick bool) {
	if h.State == 0 {
		return false
	}

	step := dt * 30.0

	switch h.State {
	case 1:
		h.Progress += 0.095 * step
		h.BeamAlpha = 210
		if h.Progress >= 1.0 {
			h.Progress = 1.0
			h.State = 2
		}
	case 2:
		h.BeamAlpha -= 14.0 * step
		if h.BeamAlpha <= 0 {
			h.BeamAlpha = 0
			h.State = 3
			h.beam.Reset()
		}
	case 4:
		h.BeamAlpha += 18.0 * step
		if h.BeamAlpha >= 210 {
			h.BeamAlpha = 210
			h.State = 5
		}
	case 5:
		h.Progress -= 0.11 * step
		if h.Progress <= 0 {
			h.Progress = 0
			h.BeamAlpha = 0
			h.State = 0
			h.beam.Reset()
			if h.OnFinishedClose != nil {
				h.OnFinishedClose()
			}
			return true
		}
	}

	if h.State == 1 || h.State == 2 || h.State == 4 || h.State == 5 {
		h.beam.Update(dt, true, 1.45)
	}

	h.stepHubInputAnim(dt)

	if h.State != 3 || blocked {
		return false
	}

	if rl.IsKeyPressed(rl.KeyEscape) {
		if h.ActiveMod == "core" && h.Core.HandleEscape() {
			return true
		}
		if h.ActiveMod == "sens" && h.Sensor.HandleEscape() {
			return true
		}
		if h.ActiveMod == "mem" && h.Memory.HandleEscape() {
			return true
		}
		if h.hasHubSelection() {
			h.clearHubSelection()
			return true
		}
		if h.ActiveMod != "" {
			h.unfocusAllModules()
			h.ActiveMod = ""
			h.chatFocused = true
		} else {
			h.StartClose()
		}
		return true
	}

	switch h.ActiveMod {
	case "core":
		if h.Core.IsInteracting() {
			var res bool
			h.withModuleScale(func() { res = h.Core.Update(h.CenterX, h.CenterY) })
			return res
		}
	case "mon":
		if h.Monitor.IsInteracting() {
			var res bool
			h.withModuleScale(func() { res = h.Monitor.Update(h.CenterX, h.CenterY) })
			return res
		}
	case "mem":
		if h.Memory.IsInteracting() {
			var res bool
			h.withModuleScale(func() { res = h.Memory.Update(h.CenterX, h.CenterY) })
			return res
		}
	case "pins":
		if h.Pins.IsInteracting() {
			var res bool
			h.withModuleScale(func() { res = h.Pins.Update(h.CenterX, h.CenterY) })
			return res
		}
	case "sens":
		if h.Sensor.IsInteracting() {
			var res bool
			h.withModuleScale(func() { res = h.Sensor.Update(h.CenterX, h.CenterY) })
			return res
		}
	}

	z := h.uiScale()
	mouse := uiMousePos()
	edgeDist := h.hexEdgeSignedDist(mouse.X, mouse.Y)
	inHex := edgeDist <= 8*z

	// Активный ресайз перетаскиванием точно по контуру
	if h.resizingHex {
		if rl.IsMouseButtonDown(rl.MouseButtonLeft) {
			newR := clampValFloat(h.hexRadiusForPoint(mouse.X, mouse.Y), 165, 340)
			if math.Abs(float64(newR-h.MainR)) > 0.5 {
				h.MainR = newR
				h.cacheDirty = true
				h.clearHubSelection()
				h.clampCenterToScreen()
			}
			return true
		}
		h.resizingHex = false
		h.SaveState()
		return true
	}

	// Быстрый ресайз через Ctrl + Колесо мыши
	ctrlDown := rl.IsKeyDown(rl.KeyLeftControl) || rl.IsKeyDown(rl.KeyRightControl)
	if ctrlDown && inHex {
		if wheel := rl.GetMouseWheelMove(); wheel != 0 {
			h.MainR = clampValFloat(h.MainR+wheel*14, 165, 340)
			h.cacheDirty = true
			h.clearHubSelection()
			h.clampCenterToScreen()
			h.SaveState()
			return true
		}
	}

	// Начало ресайза строго по 6 граням шестигранника (±9 px от линии)
	onBorder := edgeDist >= -9*z && edgeDist <= 9*z
	if onBorder && rl.IsMouseButtonPressed(rl.MouseButtonLeft) && !rl.CheckCollisionPointRec(mouse, h.closeBtnRect()) {
		h.resizingHex = true
		return true
	}

	if rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
		if rl.CheckCollisionPointRec(mouse, h.closeBtnRect()) {
			h.StartClose()
			return true
		}

		satHitR := float64(float32(SatHexR) * z * 0.92)
		for _, mod := range h.Modules {
			sx, sy := h.satPosition(mod.Angle, 1.0)
			if math.Hypot(float64(mouse.X-sx), float64(mouse.Y-sy)) <= satHitR {
				h.unfocusAllModules()
				if h.ActiveMod == mod.ID {
					h.ActiveMod = ""
					h.chatFocused = true
					h.Actions.Record("nav.hub_mod", "", "Открыть: Хаб-чат", true)
				} else {
					h.ActiveMod = mod.ID
					h.chatFocused = false
					h.Actions.Record("nav.hub_mod", mod.ID, "Открыть: "+mod.Label, true)
				}
				return true
			}
		}
	}

	switch h.ActiveMod {
	case "core":
		var res bool
		h.withModuleScale(func() { res = h.Core.Update(h.CenterX, h.CenterY) })
		if res {
			h.MRI.PulseLobe(LobeMemory, 0.55)
			return true
		}
		return false

	case "mon":
		var res bool
		h.withModuleScale(func() { res = h.Monitor.Update(h.CenterX, h.CenterY) })
		return res

	case "mri":
		var res bool
		h.withModuleScale(func() { res = h.MRI.Update(h.CenterX, h.CenterY) })
		return res

	case "mem":
		var res bool
		h.withModuleScale(func() { res = h.Memory.Update(h.CenterX, h.CenterY) })
		return res

	case "pins":
		var res bool
		h.withModuleScale(func() { res = h.Pins.Update(h.CenterX, h.CenterY) })
		return res

	case "sens":
		var res bool
		h.withModuleScale(func() { res = h.Sensor.Update(h.CenterX, h.CenterY) })
		return res

	case "":
		h.ensureHistoryCache()
		topY, bottomY, histH := h.chatHistBounds()
		// ПКМ по пузырьку — открыть стикер на доске
		if rl.IsMouseButtonPressed(rl.MouseButtonRight) {
			for _, bh := range h.hubBubbleHits {
				if rl.CheckCollisionPointRec(mouse, bh.Rect) {
					h.clearHubSelection()
					h.chatFocused = false
					h.openBubbleOnBoard(bh.Text)
					return true
				}
			}
		}

		// Перетаскивание ползунка на дорожке голосового сообщения
		if h.scrubAudioPath != "" {
			if rl.IsMouseButtonDown(rl.MouseButtonLeft) {
				span := maxFloat(h.scrubTrackX1-h.scrubTrackX0, 1)
				ratio := clamp01f((mouse.X - h.scrubTrackX0) / span)
				h.scrubRatio = ratio
				now := rl.GetTime()
				if now-h.lastScrubSeek >= 0.045 {
					h.Player.Seek(h.scrubAudioPath, ratio)
					h.lastScrubSeek = now
				}
				return true
			}
			h.Player.Seek(h.scrubAudioPath, h.scrubRatio)
			h.scrubAudioPath = ""
			return true
		}

		// Активное выделение текста мышью в истории хаб-чата (обычное и пословное)
		if h.hubSelDragging {
			if rl.IsMouseButtonDown(rl.MouseButtonLeft) {
				maxScroll := h.cachedTotalH - histH
				if maxScroll < 0 {
					maxScroll = 0
				}
				if mouse.Y < topY+12*z && h.Scroll.Offset < maxScroll {
					h.Scroll.Offset = clampValFloat(h.Scroll.Offset+dt*190*z, 0, maxScroll)
				} else if mouse.Y > bottomY-12*z && h.Scroll.Offset > 0 {
					h.Scroll.Offset = clampValFloat(h.Scroll.Offset-dt*190*z, 0, maxScroll)
				}
				if pos, ok := h.hubHistPosAt(mouse); ok {
					if h.hubSelWordMode {
						rs := []rune(h.cachedLines[pos.line].text)
						a, b := wordBoundsInRunes(rs, pos.col)
						wordStart := histTextPos{line: pos.line, col: a}
						wordEnd := histTextPos{line: pos.line, col: b}
						if histPosLess(pos, h.hubSelWordA) {
							h.hubSelAnchor = h.hubSelWordB
							h.hubSelCursor = wordStart
						} else if !histPosLess(pos, h.hubSelWordB) {
							h.hubSelAnchor = h.hubSelWordA
							h.hubSelCursor = wordEnd
						} else {
							h.hubSelAnchor = h.hubSelWordA
							h.hubSelCursor = h.hubSelWordB
						}
					} else {
						h.hubSelCursor = pos
					}
					h.hubSelActive = true
				}
				return true
			}
			h.hubSelDragging = false
			h.hubSelWordMode = false
			if h.hubSelAnchor == h.hubSelCursor {
				h.clearHubSelection()
			}
			return true
		}

		// Клики по всплывающей плашке [←] [Спросить ОСМ] [Коп.]
		if selBar, pinBtn, askBtn, copyBtn, ok := h.hubSelectionBarRects(); ok {
			if rl.IsMouseButtonPressed(rl.MouseButtonLeft) && rl.CheckCollisionPointRec(mouse, selBar) {
				selTxt := h.selectedHubText()
				switch {
				case rl.CheckCollisionPointRec(mouse, pinBtn):
					if selTxt != "" {
						if h.Pins.TogglePin(h.selectedHubSender(), selTxt) {
							h.setHubStatus("Закреплено в Пины", 2.0)
						} else {
							h.setHubStatus("Убрано из Пинов", 2.0)
						}
					}
					h.clearHubSelection()
				case rl.CheckCollisionPointRec(mouse, askBtn):
					if selTxt != "" {
						quote := fmt.Sprintf("«%s» — ", selTxt)
						if len(h.Chat.Editor.Text) > 0 {
							h.Chat.Editor.Insert("\n" + quote)
						} else {
							h.Chat.Editor.SetText(quote)
						}
						h.chatFocused = true
					}
					h.clearHubSelection()
				case rl.CheckCollisionPointRec(mouse, copyBtn):
					if selTxt != "" {
						SetClipboardTextWin(selTxt)
						h.setHubStatus("Скопировано в буфер", 1.8)
					}
					h.clearHubSelection()
				}
				return true
			}
		}

		// Ctrl+C для выделенного текста истории хаба
		if ctrlDown && rl.IsKeyPressed(rl.KeyC) && h.hasHubSelection() && (!h.chatFocused || !h.Chat.Editor.HasSelection()) {
			if selTxt := h.selectedHubText(); selTxt != "" {
				SetClipboardTextWin(selTxt)
				h.setHubStatus("Скопировано в буфер", 1.8)
			}
		}

		overAttachBar := false
		if h.Sensor.HasAttachments() {
			bar := h.attachBarRect()
			chipVP := h.attachChipsViewportRect()
			overAttachBar = rl.CheckCollisionPointRec(mouse, bar)

			if overAttachBar {
				maxScr := h.totalAttachChipsW() - chipVP.Width
				if maxScr < 0 {
					maxScr = 0
				}
				if wheel := rl.GetMouseWheelMove(); wheel != 0 && maxScr > 0 {
					h.attachScroll = clampValFloat(h.attachScroll-wheel*28*z, 0, maxScr)
					consumedClick = true
				}
				if rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
					h.clearHubSelection()
					if rl.CheckCollisionPointRec(mouse, h.attachClearBtnRect()) {
						h.Sensor.ClearAttachments()
						h.attachScroll = 0
						return true
					}
					if rl.CheckCollisionPointRec(mouse, chipVP) {
						x := chipVP.X - h.attachScroll
						for i, att := range h.Sensor.Attachments {
							cw := h.attachChipWidth(att)
							chipR := rl.NewRectangle(x, chipVP.Y, cw, chipVP.Height)
							if rl.CheckCollisionPointRec(mouse, chipR) {
								if mouse.X < chipR.X+chipR.Width*0.5 {
									if isVoiceAudioFile(att) {
										h.Player.Toggle(att.Path)
									} else {
										_ = OpenFileWithSystem(att.Path)
									}
								} else {
									h.Sensor.RemoveAttachment(i)
									maxS := h.totalAttachChipsW() - chipVP.Width
									if maxS < 0 {
										maxS = 0
									}
									h.attachScroll = clampValFloat(h.attachScroll, 0, maxS)
								}
								return true
							}
							x += cw + 4*z
						}
					}
					h.chatFocused = true
					return true
				}
			}
		}

		inBar := h.inputBarRect()
		addRect := h.attachFileBtnRect()
		rightDock := h.rightInputDockRect()
		overInputZone := rl.CheckCollisionPointRec(mouse, inBar) ||
			rl.CheckCollisionPointRec(mouse, addRect) ||
			rl.CheckCollisionPointRec(mouse, rightDock)

		if !overAttachBar && !overInputZone && h.Scroll.Update(h.scrollTrackRect(), 10*z, histH, h.cachedTotalH, inHex) {
			consumedClick = true
		}

		inTextArea := h.inputTextAreaRect()
		isMultiInput := h.hubInputAnimH > 36 || (h.chatFocused && len(h.Chat.Editor.Text) > 0) || h.Chat.Editor.IsDragging()
		if !consumedClick {
			if isMultiInput {
				if h.Chat.Editor.HandleMouseMultiline(inTextArea, h.Font, 13*z) {
					if rl.IsMouseButtonPressed(rl.MouseButtonLeft) && rl.CheckCollisionPointRec(mouse, inTextArea) {
						h.chatFocused = true
						h.clearHubSelection()
					}
					consumedClick = true
				}
			} else if h.Chat.Editor.HandleMouse(inTextArea, h.Font, 13*z) {
				h.chatFocused = true
				h.clearHubSelection()
				consumedClick = true
			}
		}

		if !consumedClick && rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
			if rl.CheckCollisionPointRec(mouse, addRect) {
				h.clearHubSelection()
				h.Sensor.OpenFilePicker()
				h.chatFocused = true
				return true
			}
			if rl.CheckCollisionPointRec(mouse, h.sendBtnRect()) {
				h.sendHubMessage()
				h.chatFocused = true
				return true
			}
			if rl.CheckCollisionPointRec(mouse, h.micBtnRect()) {
				h.clearHubSelection()
				h.ToggleVoice()
				h.chatFocused = true
				return true
			}
			if rl.CheckCollisionPointRec(mouse, inBar) {
				h.clearHubSelection()
				h.chatFocused = true
				return true
			}
			if rl.CheckCollisionPointRec(mouse, rightDock) {
				return true
			}
			if rl.CheckCollisionPointRec(mouse, h.ttsToggleBtnRect()) {
				h.clearHubSelection()
				h.TTS.Toggle()
				h.Actions.Record("tts.toggle", "", "Озвучка: вкл/выкл", false)
				h.chatFocused = false
				return true
			}
			for _, hz := range h.chatHitZones {
				if rl.CheckCollisionPointRec(mouse, hz.rect) {
					h.chatFocused = false
					h.clearHubSelection()
					if hz.pinMsg {
						if hz.msgIdx >= 0 && hz.msgIdx < len(h.Chat.History) {
							msg := h.Chat.History[hz.msgIdx]
							atts := h.chatAttachments[hz.msgIdx]
							if len(atts) > 0 {
								allOnBoard, _ := h.isMessagePinned(hz.msgIdx)
								if allOnBoard {
									for _, a := range atts {
										if a.Path != "" {
											h.Board.RemoveFileCard(a.Path)
										}
									}
									h.setHubStatus("Убрано с Доски", 2.0)
								} else {
									added := false
									for _, a := range atts {
										if a.Path != "" && !h.Board.HasFileCard(a.Path) {
											h.Board.AddFileCard(a.Path)
											added = true
										}
									}
									if added {
										h.setHubStatus("Добавлено на Доску", 2.0)
									}
								}
							} else if !h.Pins.HasPin(msg.Text) && h.Board.FindNoteCardByText(msg.Text) != nil {
								h.Board.RemoveNoteCardByText(msg.Text)
								h.setHubStatus("Убрано с Доски", 2.0)
							} else if h.Pins.TogglePin(msg.Sender, msg.Text) {
								h.setHubStatus("Закреплено в Пины", 2.0)
							} else {
								h.setHubStatus("Убрано из Пинов", 2.0)
							}
						}
						return true
					}
					if hz.speakTTS {
						if h.TTS.IsPlayingMessage(hz.msgIdx) {
							h.TTS.Stop()
						} else if hz.msgIdx >= 0 && hz.msgIdx < len(h.Chat.History) {
							txt := h.Chat.History[hz.msgIdx].Text
							h.Chat.ShowHologram(txt)
							h.TTS.SpeakMessage(hz.msgIdx, txt)
						}
						return true
					}
					if hz.playAudio != "" {
						if mouse.X <= hz.splitL {
							h.Player.Toggle(hz.playAudio)
						} else {
							span := maxFloat(hz.trackX1-hz.trackX0, 1)
							ratio := clamp01f((mouse.X - hz.trackX0) / span)
							if !strings.EqualFold(h.Player.PlayingPath, hz.playAudio) {
								h.Player.Toggle(hz.playAudio)
							}
							h.scrubAudioPath = hz.playAudio
							h.scrubTrackX0 = hz.trackX0
							h.scrubTrackX1 = hz.trackX1
							h.scrubRatio = ratio
						}
						return true
					}
					if hz.openPath != "" {
						_ = OpenFileWithSystem(hz.openPath)
						return true
					}
					if hz.toggleFiles {
						h.expandedFiles[hz.msgIdx] = !h.expandedFiles[hz.msgIdx]
						h.cacheDirty = true
						return true
					}
					if hz.toggleImgs {
						h.expandedImages[hz.msgIdx] = !h.expandedImages[hz.msgIdx]
						h.cacheDirty = true
						return true
					}
				}
			}

			// Клик (1x/2x/3x) в видимой области истории сообщений
			if inHex && mouse.Y >= topY && mouse.Y <= bottomY && len(h.hubTextVisLines) > 0 {
				if pos, ok := h.hubHistPosAt(mouse); ok {
					h.handleHubHistClick(mouse, pos)
					h.chatFocused = false
					return true
				}
			}

			// Клик мимо поля ввода плавно сворачивает его и снимает выделение
			h.chatFocused = false
			h.clearHubSelection()
		}
		if h.Chat.Editor.UpdateKeyboard(h.chatFocused) {
			h.sendHubMessage()
		}
	}

	return consumedClick
}

func (h *HexagonHub) DrawBeam(eyeX, eyeY float32) {
	if h.State != 1 && h.State != 2 && h.State != 4 && h.State != 5 {
		return
	}
	if h.BeamAlpha <= 1 || h.Progress <= 0.01 {
		return
	}

	scale := easeOutCubic(h.Progress)
	dx := h.CenterX - eyeX
	dy := h.CenterY - eyeY
	dist := float32(math.Hypot(float64(dx), float64(dy)))
	if dist < 10 {
		return
	}
	px, py := -dy/dist, dx/dist
	maxHalfW := (h.MainR * 0.78) * scale

	edgeA := rl.NewVector2(h.CenterX-px*maxHalfW, h.CenterY-py*maxHalfW)
	edgeB := rl.NewVector2(h.CenterX+px*maxHalfW, h.CenterY+py*maxHalfW)
	h.beam.Draw(rl.NewVector2(eyeX, eyeY), edgeA, edgeB, activeBeamColor(), clamp01f(h.BeamAlpha/210.0), true)
}

func (h *HexagonHub) DrawBody() {
	if h.State == 0 || h.Progress <= 0.01 {
		return
	}

	z := h.uiScale()
	scale := easeOutCubic(h.Progress)
	curR := h.MainR * scale
	curCorner := float32(HexCornerR) * z * scale

	bg := ColBG
	bg.A = uint8(float32(ColBG.A) * scale)
	border := ColBorder
	border.A = uint8(255 * scale)
	inner := colInnerContour
	inner.A = uint8(float32(colInnerContour.A) * scale)

	mousePos := uiMousePos()
	edgeD := h.hexEdgeSignedDist(mousePos.X, mousePos.Y)
	borderThick := 1.8 * z
	if h.State == 3 && (h.resizingHex || (edgeD >= -9*z && edgeD <= 9*z)) {
		border = colBrightCyan
		borderThick = 2.6 * z
	}

	DrawRoundedHexagon(h.CenterX, h.CenterY, curR, curCorner, bg, border, borderThick)
	if curR > 24 {
		DrawRoundedHexagonOutline(h.CenterX, h.CenterY, curR-8*z, curCorner*0.85, inner, 1.0*z)
	}

	satT := (h.Progress - 0.35) / 0.65
	if satT > 0 {
		if satT > 1 {
			satT = 1
		}
		satEase := easeOutCubic(satT)
		mouse := uiMousePos()
		cpuP, ramP := h.Monitor.Summary()
		mriAct := h.MRI.TotalActivity()
		satHitR := float64(float32(SatHexR) * z * 0.92)

		for _, mod := range h.Modules {
			sx, sy := h.satPosition(mod.Angle, satEase)
			r := float32(SatHexR) * z * satEase
			cr := float32(SatCornerR) * z * satEase

			hovered := h.State == 3 && math.Hypot(float64(mouse.X-sx), float64(mouse.Y-sy)) <= satHitR
			active := h.ActiveMod == mod.ID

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
			} else if mod.ID == "mri" && mriAct > 0.16 {
				boost := uint8(clamp01f((mriAct-0.16)*1.5) * 40)
				fill = color.RGBA{14, 100 + boost, 180 + boost, ColBG.A}
			}
			fill.A = uint8(float32(fill.A) * satEase)
			stroke.A = uint8(255 * satEase)
			txtCol.A = uint8(255 * satEase)

			DrawRoundedHexagon(sx, sy, r, cr, fill, stroke, 1.4*z)

			if satEase > 0.7 {
				cVal := colBrightCyan
				cVal.A = txtCol.A
				sp := 0.5 * z

				switch mod.ID {
				case "mon":
					fsT := 9.2 * z
					fsV := 8.2 * z
					spV := 0.25 * z

					_, _, alertLvl := h.Monitor.AlertState()
					titleCol := txtCol
					if alertLvl == 2 {
						pulse := float32(0.55 + 0.45*math.Sin(rl.GetTime()*7.0))
						titleCol = colCloseRed
						titleCol.A = uint8(float32(txtCol.A) * (0.65 + 0.35*pulse))
					} else if alertLvl == 1 {
						titleCol = color.RGBA{245, 158, 11, txtCol.A}
					}

					wTitle := rl.MeasureTextEx(h.Font, mod.Label, fsT, sp).X
					rl.DrawTextEx(h.Font, mod.Label, rl.NewVector2(sx-wTitle/2, sy-20.5*z), fsT, sp, titleCol)

					th := h.Monitor.ThermalSummary()

					drawMonRow := func(leftText, tempText string, hasTemp bool, tempC float64, y float32) {
						if !hasTemp {
							w := rl.MeasureTextEx(h.Font, leftText, fsV, spV).X
							rl.DrawTextEx(h.Font, leftText, rl.NewVector2(sx-w/2, y), fsV, spV, cVal)
							return
						}
						gap := 3.5 * z
						wL := rl.MeasureTextEx(h.Font, leftText, fsV, spV).X
						wT := rl.MeasureTextEx(h.Font, tempText, fsV, spV).X
						startX := sx - (wL+gap+wT)*0.5
						rl.DrawTextEx(h.Font, leftText, rl.NewVector2(startX, y), fsV, spV, cVal)
						tCol := tempAccentColor(tempC)
						tCol.A = txtCol.A
						rl.DrawTextEx(h.Font, tempText, rl.NewVector2(startX+wL+gap, y), fsV, spV, tCol)
					}

					cpuLeft := fmt.Sprintf("C:%2d%%", int(math.Round(cpuP)))
					cpuTemp := fmt.Sprintf("%.0f°", math.Round(th.CPUTempC))
					drawMonRow(cpuLeft, cpuTemp, th.HasCPUTemp, th.CPUTempC, sy-8.5*z)

					var gpuLeft, gpuTemp string
					switch {
					case th.HasGPULoad && th.HasGPUTemp:
						gpuLeft = fmt.Sprintf("G:%2d%%", int(math.Round(th.GPULoad)))
						gpuTemp = fmt.Sprintf("%.0f°", math.Round(th.GPUTempC))
					case th.HasGPUTemp:
						gpuLeft = "G:"
						gpuTemp = fmt.Sprintf("%.0f°", math.Round(th.GPUTempC))
					case th.HasGPULoad:
						gpuLeft = fmt.Sprintf("G:%2d%%", int(math.Round(th.GPULoad)))
					default:
						gpuLeft = "G: —"
					}
					drawMonRow(gpuLeft, gpuTemp, th.HasGPUTemp, th.GPUTempC, sy+2.0*z)

					ramLine := fmt.Sprintf("R:%d%%", int(math.Round(ramP)))
					if th.GPUMemTotalGB > 0 {
						vp := int(math.Round((th.GPUMemUsedGB / th.GPUMemTotalGB) * 100.0))
						ramLine = fmt.Sprintf("R:%d%% V:%d%%", int(math.Round(ramP)), vp)
					}
					wR := rl.MeasureTextEx(h.Font, ramLine, fsV, spV).X
					rl.DrawTextEx(h.Font, ramLine, rl.NewVector2(sx-wR/2, sy+12.5*z), fsV, spV, cVal)

				case "mri":
					fsT := 10 * z
					fsV := 8.8 * z
					wTitle := rl.MeasureTextEx(h.Font, mod.Label, fsT, sp).X
					rl.DrawTextEx(h.Font, mod.Label, rl.NewVector2(sx-wTitle/2, sy-15*z), fsT, sp, txtCol)
					lobeName, lobePerc := h.MRI.TopLobe()
					l1 := lobeName
					l2 := fmt.Sprintf("%d%%", lobePerc)
					w1 := rl.MeasureTextEx(h.Font, l1, fsV, sp).X
					w2 := rl.MeasureTextEx(h.Font, l2, fsV, sp).X
					rl.DrawTextEx(h.Font, l1, rl.NewVector2(sx-w1/2, sy-3*z), fsV, sp, cVal)
					rl.DrawTextEx(h.Font, l2, rl.NewVector2(sx-w2/2, sy+7*z), fsV, sp, cVal)

				case "mem":
					cnt := h.Memory.Count()
					if cnt > 0 {
						fsT := 10 * z
						fsV := 9.5 * z
						wTitle := rl.MeasureTextEx(h.Font, mod.Label, fsT, sp).X
						rl.DrawTextEx(h.Font, mod.Label, rl.NewVector2(sx-wTitle/2, sy-10*z), fsT, sp, txtCol)
						sub := fmt.Sprintf("[%d]", cnt)
						ws := rl.MeasureTextEx(h.Font, sub, fsV, sp).X
						rl.DrawTextEx(h.Font, sub, rl.NewVector2(sx-ws/2, sy+3*z), fsV, sp, cVal)
					} else {
						fsT := 10.5 * z
						tw := rl.MeasureTextEx(h.Font, mod.Label, fsT, sp).X
						rl.DrawTextEx(h.Font, mod.Label, rl.NewVector2(sx-tw/2, sy-5.5*z), fsT, sp, txtCol)
					}

				case "pins":
					pinsCnt := h.Pins.Count()
					boardCnt := 0
					if h.Board != nil {
						boardCnt = len(h.Board.Cards)
					}
					if pinsCnt > 0 || boardCnt > 0 {
						fsT := 10 * z
						fsV := 9 * z
						wTitle := rl.MeasureTextEx(h.Font, mod.Label, fsT, sp).X
						rl.DrawTextEx(h.Font, mod.Label, rl.NewVector2(sx-wTitle/2, sy-15*z), fsT, sp, txtCol)
						l1 := fmt.Sprintf("П:%d", pinsCnt)
						l2 := fmt.Sprintf("Д:%d", boardCnt)
						w1 := rl.MeasureTextEx(h.Font, l1, fsV, sp).X
						w2 := rl.MeasureTextEx(h.Font, l2, fsV, sp).X
						rl.DrawTextEx(h.Font, l1, rl.NewVector2(sx-w1/2, sy-3*z), fsV, sp, cVal)
						rl.DrawTextEx(h.Font, l2, rl.NewVector2(sx-w2/2, sy+7*z), fsV, sp, cVal)
					} else {
						fsT := 11 * z
						tw := rl.MeasureTextEx(h.Font, mod.Label, fsT, sp).X
						rl.DrawTextEx(h.Font, mod.Label, rl.NewVector2(sx-tw/2, sy-5.5*z), fsT, sp, txtCol)
					}

				case "sens":
					if h.Sensor.HasAttachments() || len(h.Sensor.Clips) > 0 {
						fsT := 10 * z
						fsV := 9.2 * z
						wTitle := rl.MeasureTextEx(h.Font, mod.Label, fsT, sp).X
						rl.DrawTextEx(h.Font, mod.Label, rl.NewVector2(sx-wTitle/2, sy-10*z), fsT, sp, txtCol)
						sub := fmt.Sprintf("[%d]", len(h.Sensor.Clips))
						if h.Sensor.HasAttachments() {
							sub = fmt.Sprintf("[%d/%d]", h.Sensor.AttachmentCount(), h.Sensor.MaxAttachments)
						}
						ws := rl.MeasureTextEx(h.Font, sub, fsV, 0.4*z).X
						rl.DrawTextEx(h.Font, sub, rl.NewVector2(sx-ws/2, sy+3*z), fsV, 0.4*z, cVal)
					} else {
						fsT := 10.5 * z
						tw := rl.MeasureTextEx(h.Font, mod.Label, fsT, sp).X
						rl.DrawTextEx(h.Font, mod.Label, rl.NewVector2(sx-tw/2, sy-5.5*z), fsT, sp, txtCol)
					}

				default:
					fsT := 11 * z
					tw := rl.MeasureTextEx(h.Font, mod.Label, fsT, sp).X
					rl.DrawTextEx(h.Font, mod.Label, rl.NewVector2(sx-tw/2, sy-5.5*z), fsT, sp, txtCol)
				}
			}
		}
	}

	if h.State == 3 || h.Progress > 0.75 {
		alpha := clamp01f((h.Progress - 0.72) / 0.28)
		if h.ActiveMod == "" {
			h.drawLensChat(alpha)
		} else {
			cam := rl.Camera2D{
				Offset: rl.NewVector2(h.CenterX, h.CenterY),
				Target: rl.NewVector2(h.CenterX, h.CenterY),
				Zoom:   z,
			}
			h.withModuleScale(func() {
				rl.BeginMode2D(cam)
				switch h.ActiveMod {
				case "core":
					h.Core.Draw(h.CenterX, h.CenterY, alpha)
				case "mon":
					h.Monitor.Draw(h.CenterX, h.CenterY, alpha)
				case "mri":
					h.MRI.Draw(h.CenterX, h.CenterY, alpha)
				case "mem":
					h.Memory.Draw(h.CenterX, h.CenterY, alpha)
				case "pins":
					h.Pins.Draw(h.CenterX, h.CenterY, alpha)
				case "sens":
					h.Sensor.Draw(h.CenterX, h.CenterY, alpha)
				default:
					h.drawModulePlaceholder(uint8(255 * alpha))
				}
				rl.EndMode2D()
			})
		}
		h.drawCloseButton(uint8(255 * alpha))
	}
}

func (h *HexagonHub) hexInnerWidthAt(dy float32) float32 {
	innerR := h.MainR - 18*h.uiScale()
	ady := float32(math.Abs(float64(dy)))
	if ady >= innerR {
		return 0
	}
	maxHalf := innerR * 0.8660254
	if ady <= innerR*0.5 {
		return maxHalf * 2.0
	}
	return (innerR - ady) * 1.7320508 * 2.0
}

func (h *HexagonHub) drawLensChat(alphaMul float32) {
	z := h.uiScale()
	baseFontSize := 13.5 * z
	baseMaxW := 276.0 * z
	mouse := uiMousePos()

	h.chatHitZones = h.chatHitZones[:0]
	h.hubTextVisLines = h.hubTextVisLines[:0]
	h.hubBubbleHits = h.hubBubbleHits[:0]
	h.ensureHistoryCache()
	h.ensureHubPinSpans()

	topY, bottomY, histH := h.chatHistBounds()
	clipArea := rl.NewRectangle(h.CenterX-h.MainR, topY, h.MainR*2, histH)

	maxScroll := h.cachedTotalH - histH
	if maxScroll < 0 {
		maxScroll = 0
	}
	if h.Scroll.Offset > maxScroll {
		h.Scroll.Offset = maxScroll
	}

	baseY := bottomY - h.cachedTotalH
	if h.cachedTotalH > histH {
		baseY = bottomY - h.cachedTotalH + h.Scroll.Offset
	}

	sepCol := ColLine
	sepCol.A = uint8(220 * alphaMul)
	rl.DrawLine(int32(h.CenterX-128*z), int32(bottomY+3*z), int32(h.CenterX+128*z), int32(bottomY+3*z), sepCol)

	// Кнопка озвучки внизу
	h.drawTTSToggleBtn(alphaMul, mouse)

	// Предварительный проход: геометрия видимых строк и сбор «мыльных пузыриков»
	type visRenderItem struct {
		idx      int
		ln       styledLine
		ly       float32
		lineCy   float32
		availW   float32
		colW     float32
		scale    float32
		drawX    float32
		drawY    float32
		fontSize float32
		spacing  float32
	}
	type bubbleKey struct {
		msgIdx  int
		spanIdx int
	}
	type bubbleBatch struct {
		span    PinHighlightSpan
		segs    []PinBubbleSeg
		hovered bool
	}

	var visItems []visRenderItem
	batches := make(map[bubbleKey]*bubbleBatch)
	var batchOrder []bubbleKey
	hoveredHint := ""
	inClip := rl.CheckCollisionPointRec(mouse, clipArea)

	for i, ln := range h.cachedLines {
		ly := baseY + h.cachedOffsets[i]
		if ly > bottomY+6*z {
			break
		}
		if ly+ln.height < topY-6*z {
			continue
		}
		lineCy := ly + ln.height*0.5

		dy := lineCy - h.CenterY
		availW := h.hexInnerWidthAt(dy) - 24*z
		if availW < 40*z {
			continue
		}

		geoScale := clamp01f(availW / baseMaxW)
		curveScale := float32(1.0)
		if dy < 0 {
			normDy := -dy / (126.0 * z)
			if normDy > 0.52 {
				t := clamp01f((normDy - 0.52) / 0.48)
				curveScale = 1.0 - 0.24*t*t
			}
		}
		scale := geoScale
		if curveScale < scale {
			scale = curveScale
		}
		if scale < 0.52 {
			scale = 0.52
		}

		colW := baseMaxW * scale
		if colW > availW {
			colW = availW
		}

		drawX := h.CenterX - colW*0.5 - 3*z
		fontSize := baseFontSize * scale
		spacing := 0.5 * z * scale
		drawY := lineCy - fontSize*0.5

		visItems = append(visItems, visRenderItem{
			idx:      i,
			ln:       ln,
			ly:       ly,
			lineCy:   lineCy,
			availW:   availW,
			colW:     colW,
			scale:    scale,
			drawX:    drawX,
			drawY:    drawY,
			fontSize: fontSize,
			spacing:  spacing,
		})

		if isHubSelectableTextLine(ln) && !ln.isHeader && ln.msgIdx >= 0 && ln.msgIdx < len(h.cachedPinSpans) {
			spans := h.cachedPinSpans[ln.msgIdx]
			if len(spans) > 0 && ln.endRune > ln.startRune {
				rs := []rune(ln.text)
				for si, sp := range spans {
					if sp.End <= ln.startRune || sp.Start >= ln.endRune {
						continue
					}
					a := sp.Start - ln.startRune
					if a < 0 {
						a = 0
					}
					b := sp.End - ln.startRune
					if b > len(rs) {
						b = len(rs)
					}
					if b <= a {
						continue
					}
					padX := 2.6 * z * scale
					x1 := drawX + rl.MeasureTextEx(h.Font, string(rs[:a]), fontSize, spacing).X - padX
					x2 := drawX + rl.MeasureTextEx(h.Font, string(rs[:b]), fontSize, spacing).X + padX
					seg := PinBubbleSeg{X1: x1, X2: x2, Y1: ly, Y2: ly + ln.height}
					key := bubbleKey{msgIdx: ln.msgIdx, spanIdx: si}
					bt, exists := batches[key]
					if !exists {
						bt = &bubbleBatch{span: sp}
						batches[key] = bt
						batchOrder = append(batchOrder, key)
					}
					bt.segs = append(bt.segs, seg)
					if inClip && mouse.X >= seg.X1 && mouse.X <= seg.X2 && mouse.Y >= seg.Y1 && mouse.Y <= seg.Y2 {
						bt.hovered = true
						hoveredHint = sp.HintText()
					}
					visSeg := intersectRects(rl.NewRectangle(seg.X1, seg.Y1, seg.X2-seg.X1, seg.Y2-seg.Y1), clipArea)
					if visSeg.Width > 2 && visSeg.Height > 2 && sp.TargetText != "" {
						h.hubBubbleHits = append(h.hubBubbleHits, PinBubbleHit{
							Rect: visSeg,
							Text: sp.TargetText,
						})
					}
				}
			}
		}
	}

	hasSel := h.hasHubSelection()
	selA, selB := h.hubSelRange()
	selCol := color.RGBA{56, 189, 248, uint8(105 * alphaMul)}
	finalAlpha := uint8(255.0 * alphaMul)

	uiBeginScissor(
		int32(clipArea.X),
		int32(clipArea.Y),
		int32(clipArea.Width),
		int32(clipArea.Height),
	)

	if h.chatFadeShader.ID != 0 {
		screenH := float32(rl.GetScreenHeight())
		topFade := 32.0 * z
		botFade := clamp01f(h.Scroll.Offset/(18.0*z)) * 18.0 * z

		rl.SetShaderValue(h.chatFadeShader, h.locScreenH, []float32{screenH}, rl.ShaderUniformFloat)
		rl.SetShaderValue(h.chatFadeShader, h.locTopY, []float32{topY}, rl.ShaderUniformFloat)
		rl.SetShaderValue(h.chatFadeShader, h.locTopFade, []float32{topFade}, rl.ShaderUniformFloat)
		rl.SetShaderValue(h.chatFadeShader, h.locBotY, []float32{bottomY}, rl.ShaderUniformFloat)
		rl.SetShaderValue(h.chatFadeShader, h.locBotFade, []float32{botFade}, rl.ShaderUniformFloat)
		rl.BeginShaderMode(h.chatFadeShader)
	}

	// Проход 1: маркерная заливка + общий сглаженный контур пузыриков (под текстом)
	for _, key := range batchOrder {
		bt := batches[key]
		fill, brd := pinBubbleColors(bt.span, bt.hovered, alphaMul)
		DrawPinBubble(bt.segs, 4.4*z, 1.15*z, fill, brd)
	}

	// Проход 2: изображения, файлы, пользовательское выделение, текст и кнопки заголовков
	for _, it := range visItems {
		ln := it.ln

		if len(ln.images) > 0 {
			h.drawChatImageGrid(ln.msgIdx, ln.images, it.ly, ln.height, topY, bottomY, it.availW, it.colW, baseMaxW, it.scale, alphaMul, clipArea)
			continue
		}

		if ln.file != nil || ln.toggleFiles || ln.toggleImgs {
			h.drawChatFilePill(ln, it.lineCy, it.availW, it.colW, it.scale, finalAlpha, clipArea)
			continue
		}

		h.hubTextVisLines = append(h.hubTextVisLines, hubVisTextLine{
			lineIdx:  it.idx,
			drawX:    it.drawX,
			drawY:    it.drawY,
			lineTop:  it.ly,
			lineBot:  it.ly + ln.height,
			fontSize: it.fontSize,
			spacing:  it.spacing,
		})

		if hasSel && it.idx >= selA.line && it.idx <= selB.line {
			rs := []rune(ln.text)
			sc := 0
			if it.idx == selA.line {
				sc = selA.col
			}
			ec := len(rs)
			if it.idx == selB.line {
				ec = selB.col
			}
			if sc < 0 {
				sc = 0
			}
			if ec > len(rs) {
				ec = len(rs)
			}
			if ec > sc {
				x1 := it.drawX + rl.MeasureTextEx(h.Font, string(rs[:sc]), it.fontSize, it.spacing).X
				x2 := it.drawX + rl.MeasureTextEx(h.Font, string(rs[:ec]), it.fontSize, it.spacing).X
				rl.DrawRectangleRec(rl.NewRectangle(x1, it.drawY-1*z, x2-x1, it.fontSize+2*z), selCol)
			}
		}

		col := ColText
		if ln.isHeader {
			if ln.isUser {
				col = colBrightCyan
			} else {
				col = ColBorder
			}
		}
		col.A = finalAlpha

		rl.DrawTextEx(h.Font, ln.text, rl.NewVector2(it.drawX, it.drawY), it.fontSize, it.spacing, col)

		// Кнопки в заголовке: [←] левее, затем [▶] (озвучка)
		if ln.isHeader && ln.msgIdx >= 0 && ln.msgIdx < len(h.Chat.History) {
			hdrW := rl.MeasureTextEx(h.Font, ln.text, it.fontSize, it.spacing).X
			btnSz := 14.0 * z * it.scale
			btnX := it.drawX + hdrW + 6*z*it.scale

			msgText := strings.TrimSpace(h.Chat.History[ln.msgIdx].Text)
			if msgText != "" || len(h.chatAttachments[ln.msgIdx]) > 0 {
				pinRect := rl.NewRectangle(btnX, it.lineCy-btnSz*0.5, btnSz, btnSz)
				visPin := intersectRects(pinRect, clipArea)
				if visPin.Width > 3 && visPin.Height > 3 {
					h.chatHitZones = append(h.chatHitZones, chatHitZone{
						rect:   visPin,
						msgIdx: ln.msgIdx,
						pinMsg: true,
					})
					isPinned, hasAtts := h.isMessagePinned(ln.msgIdx)
					hotPin := rl.CheckCollisionPointRec(mouse, visPin)
					if hotPin {
						switch {
						case hasAtts && isPinned:
							hoveredHint = "На доске (клик — убрать)"
						case hasAtts:
							hoveredHint = "Закрепить вложение на Доску"
						case isPinned:
							hoveredHint = "В пинах (клик — убрать)"
						default:
							hoveredHint = "Закрепить в Пины"
						}
					}

					pBrd := ColBorder
					pIcon := ColBorder
					pBG := color.RGBA{6, 20, 38, uint8(float32(finalAlpha) * 0.85)}
					if isPinned {
						pBrd = colBrightCyan
						pIcon = rl.White
						pBG = color.RGBA{14, 65, 102, uint8(float32(finalAlpha) * 0.92)}
					}
					if hotPin {
						pBrd = rl.White
						pIcon = rl.White
					}
					pBrd.A = finalAlpha
					pIcon.A = finalAlpha

					rl.DrawRectangleRounded(pinRect, 0.25, 6, pBG)
					rl.DrawRectangleRoundedLinesEx(pinRect, 0.25, 6, 1, pBrd)
					drawLeftArrowIcon(
						pinRect.X+pinRect.Width*0.5,
						pinRect.Y+pinRect.Height*0.5,
						3.4*z*it.scale,
						pIcon,
					)
				}
				btnX += btnSz + 4*z*it.scale
			}

			if ln.canSpeak {
				btnRect := rl.NewRectangle(btnX, it.lineCy-btnSz*0.5, btnSz, btnSz)
				visBtn := intersectRects(btnRect, clipArea)
				if visBtn.Width > 3 && visBtn.Height > 3 {
					h.chatHitZones = append(h.chatHitZones, chatHitZone{
						rect:     visBtn,
						msgIdx:   ln.msgIdx,
						speakTTS: true,
					})
					isSpk := h.TTS.IsPlayingMessage(ln.msgIdx)
					hotBtn := rl.CheckCollisionPointRec(mouse, visBtn)
					if hotBtn {
						if isSpk {
							hoveredHint = "Остановить озвучку"
						} else {
							hoveredHint = "Озвучить сообщение"
						}
					}

					bCol := ColBorder
					bBG := color.RGBA{6, 20, 38, uint8(float32(finalAlpha) * 0.85)}
					if isSpk {
						bCol = colBrightCyan
						bBG = color.RGBA{14, 65, 102, uint8(float32(finalAlpha) * 0.92)}
					}
					if hotBtn {
						bCol = rl.White
					}
					bCol.A = finalAlpha

					rl.DrawRectangleRounded(btnRect, 0.25, 6, bBG)
					rl.DrawRectangleRoundedLinesEx(btnRect, 0.25, 6, 1, bCol)

					cx, cy := btnRect.X+btnRect.Width*0.5, btnRect.Y+btnRect.Height*0.5
					r := 3.2 * z * it.scale
					if isSpk {
						rl.DrawRectangleV(rl.NewVector2(cx-r, cy-r), rl.NewVector2(r*2, r*2), bCol)
					} else {
						rl.DrawTriangle(
							rl.NewVector2(cx-r*0.55, cy-r*0.85),
							rl.NewVector2(cx-r*0.55, cy+r*0.85),
							rl.NewVector2(cx+r*0.85, cy),
							bCol,
						)
					}
				}
			}
		}
	}

	if h.chatFadeShader.ID != 0 {
		rl.EndShaderMode()
	}
	rl.EndScissorMode()

	h.Scroll.Draw(h.scrollTrackRect(), histH, h.cachedTotalH, alphaMul)

	// Всплывающая плашка [←] [Спросить ОСМ] [Коп.] над выделенным текстом
	if selBar, pinBtn, askBtn, copyBtn, ok := h.hubSelectionBarRects(); ok {
		bgBar := color.RGBA{6, 14, 32, uint8(248 * alphaMul)}
		brdBar := colBrightCyan
		brdBar.A = uint8(230 * alphaMul)
		rl.DrawRectangleRounded(selBar, 0.35, 6, bgBar)
		rl.DrawRectangleRoundedLinesEx(selBar, 0.35, 6, 1.1*z, brdBar)

		selTxt := h.selectedHubText()
		isPinned := h.Pins.HasPin(selTxt)
		drawHubBtn(h.Font, pinBtn, "", 9.2*z, isPinned, false, mouse, alphaMul)
		arrCol := ColText
		if isPinned || rl.CheckCollisionPointRec(mouse, pinBtn) {
			arrCol = rl.White
		}
		arrCol.A = uint8(255 * alphaMul)
		drawLeftArrowIcon(pinBtn.X+pinBtn.Width*0.5, pinBtn.Y+pinBtn.Height*0.5, 4.0*z, arrCol)

		if rl.CheckCollisionPointRec(mouse, pinBtn) {
			if isPinned {
				hoveredHint = "Убрать выделенное из Пинов"
			} else {
				hoveredHint = "Закрепить выделенное в Пины"
			}
		}

		drawHubBtn(h.Font, askBtn, "Спросить ОСМ", 9.2*z, true, false, mouse, alphaMul)
		drawHubBtn(h.Font, copyBtn, "Коп.", 9.2*z, false, false, mouse, alphaMul)
	}

	if h.Sensor.HasAttachments() {
		h.drawAttachmentQueueBar(alphaMul)
	}
	h.drawHexInputBar(alphaMul)

	// Верхний заголовок / динамическая подсказка (как в остальных модулях)
	statusText := "ОСМ • ЧАТ"
	statusCol := ColBorder
	stFont := 12.0 * z
	switch {
	case h.Chat.IsThinking():
		dots := strings.Repeat(".", int(rl.GetTime()*3)%3+1)
		statusText = "ОСМ ДУМАЕТ" + dots
		statusCol = colBrightCyan
	case rl.GetTime() < h.hubStatusUntil && h.hubStatusText != "":
		statusText = h.hubStatusText
		statusCol = colBrightCyan
		stFont = 10.2 * z
	case hoveredHint != "":
		statusText = hoveredHint
		statusCol = colBrightCyan
		stFont = 10.2 * z
	case h.Sensor.HasAttachments():
		statusText = fmt.Sprintf("ВЛОЖЕНИЯ: %d/%d", h.Sensor.AttachmentCount(), h.Sensor.MaxAttachments)
		statusCol = colBrightCyan
		stFont = 11.2 * z
	}

	stSpace := 0.45 * z
	fitSt := truncateToWidth(h.Font, statusText, stFont, stSpace, 134*z)
	stW := rl.MeasureTextEx(h.Font, fitSt, stFont, stSpace).X
	statusCol.A = uint8(245 * alphaMul)
	stY := h.CenterY - 137*z - stFont*0.5
	rl.DrawTextEx(h.Font, fitSt, rl.NewVector2(h.CenterX-stW*0.5, stY), stFont, stSpace, statusCol)
}

func (h *HexagonHub) drawTTSToggleBtn(alphaMul float32, mouse rl.Vector2) {
	z := h.uiScale()
	ttsRect := h.ttsToggleBtnRect()
	ttsOn := h.TTS.IsEnabled()

	ttsLabel := "ГОЛОС: ВЫКЛ"
	ttsBorder := ColBorder
	ttsTextCol := ColMuted
	if ttsOn {
		ttsLabel = "ГОЛОС: ВКЛ"
		ttsBorder = colBrightCyan
		ttsTextCol = colBrightCyan
	}
	if h.State == 3 && rl.CheckCollisionPointRec(mouse, ttsRect) {
		ttsBorder = rl.White
		ttsTextCol = rl.White
	}

	ttsBG := colInputBG
	ttsBG.A = uint8(float32(ttsBG.A) * alphaMul)
	ttsBorder.A = uint8(255 * alphaMul)
	ttsTextCol.A = uint8(230 * alphaMul)

	rl.DrawRectangleRounded(ttsRect, 0.5, 8, ttsBG)
	rl.DrawRectangleRoundedLinesEx(ttsRect, 0.5, 8, 1, ttsBorder)

	fontSize := 7.6 * z
	tw := rl.MeasureTextEx(h.Font, ttsLabel, fontSize, 0.3*z).X
	tx := ttsRect.X + (ttsRect.Width-tw)*0.5
	ty := ttsRect.Y + (ttsRect.Height-fontSize)*0.5
	rl.DrawTextEx(h.Font, ttsLabel, rl.NewVector2(tx, ty), fontSize, 0.3*z, ttsTextCol)
}

func (h *HexagonHub) drawChatImageGrid(msgIdx int, paths []string, ly, blockH, topY, bottomY, availW, colW, baseMaxW, scale, alphaMul float32, clipArea rl.Rectangle) {
	z := h.uiScale()
	lineCy := ly + blockH*0.5
	visTop := maxFloat(ly+4*z, topY)
	visBot := minFloat(ly+blockH-4*z, bottomY)
	topW := h.hexInnerWidthAt(visTop - h.CenterY)
	botW := h.hexInnerWidthAt(visBot - h.CenterY)
	safeW := minFloat(availW, minFloat(topW, botW)-28*z)
	if safeW < 28*z {
		return
	}

	imgAlpha := uint8(255.0 * alphaMul)

	narrowScale := clamp01f(safeW / (baseMaxW * 0.84))
	effScale := minFloat(scale, 0.55+0.45*narrowScale)
	gap := 4.0 * z * effScale
	mouse := uiMousePos()

	if len(paths) == 1 {
		tex, ok := h.getChatImageTex(paths[0])
		if !ok {
			return
		}
		boxH := (blockH - 8*z) * effScale
		boxW := minFloat(colW*0.86, safeW)
		texAsp := float32(tex.Width) / float32(tex.Height)
		w := boxH * texAsp
		ht := boxH
		if w > boxW {
			w = boxW
			ht = w / texAsp
		}

		realTopW := h.hexInnerWidthAt(maxFloat(lineCy-ht*0.5-2*z, topY)-h.CenterY) - 28*z
		realBotW := h.hexInnerWidthAt(minFloat(lineCy+ht*0.5+2*z, bottomY)-h.CenterY) - 28*z
		maxAllowedW := minFloat(realTopW, realBotW)
		if maxAllowedW < 24*z {
			return
		}
		if w > maxAllowedW {
			w = maxAllowedW
			ht = w / texAsp
		}

		dst := rl.NewRectangle(h.CenterX-w*0.5, lineCy-ht*0.5, w, ht)
		visRect := intersectRects(dst, clipArea)
		hot := false
		if visRect.Width > 4 && visRect.Height > 4 {
			h.chatHitZones = append(h.chatHitZones, chatHitZone{
				rect:     visRect,
				msgIdx:   msgIdx,
				openPath: paths[0],
			})
			hot = rl.CheckCollisionPointRec(mouse, visRect)
		}
		h.drawImageTile(tex, dst, imgAlpha, "")
		if hot {
			hotBrd := rl.White
			hotBrd.A = imgAlpha
			rl.DrawRectangleRoundedLinesEx(dst, 0.1, 6, 1.4*z, hotBrd)
		}
		return
	}

	if len(paths) <= 3 {
		cols := len(paths)
		gridH := (blockH - 8*z) * effScale
		realTopW := h.hexInnerWidthAt(maxFloat(lineCy-gridH*0.5-2*z, topY)-h.CenterY) - 28*z
		realBotW := h.hexInnerWidthAt(minFloat(lineCy+gridH*0.5+2*z, bottomY)-h.CenterY) - 28*z
		gridW := minFloat(colW*0.92, minFloat(safeW, minFloat(realTopW, realBotW)))
		if gridW < 40*z {
			return
		}
		cellW := (gridW - gap*float32(cols-1)) / float32(cols)
		cellH := minFloat(gridH, cellW*0.86)
		startX := h.CenterX - gridW*0.5
		startY := lineCy - cellH*0.5

		for i, p := range paths {
			cell := rl.NewRectangle(startX+float32(i)*(cellW+gap), startY, cellW, cellH)
			visRect := intersectRects(cell, clipArea)
			hot := false
			if visRect.Width > 4 && visRect.Height > 4 {
				h.chatHitZones = append(h.chatHitZones, chatHitZone{
					rect:     visRect,
					msgIdx:   msgIdx,
					openPath: p,
				})
				hot = rl.CheckCollisionPointRec(mouse, visRect)
			}
			tex, _ := h.getChatImageTex(p)
			h.drawImageTile(tex, cell, imgAlpha, "")
			if hot {
				hotBrd := rl.White
				hotBrd.A = imgAlpha
				rl.DrawRectangleRoundedLinesEx(cell, 0.1, 6, 1.4*z, hotBrd)
			}
		}
		return
	}

	gridH := (blockH - 8*z) * effScale
	realTopW := h.hexInnerWidthAt(maxFloat(lineCy-gridH*0.5-2*z, topY)-h.CenterY) - 28*z
	realBotW := h.hexInnerWidthAt(minFloat(lineCy+gridH*0.5+2*z, bottomY)-h.CenterY) - 28*z
	maxAllowedW := minFloat(safeW, minFloat(realTopW, realBotW))
	gridW := minFloat(colW*0.86, maxAllowedW)
	if gridW < 48*z {
		return
	}
	if gridH > gridW*0.72 {
		gridH = gridW * 0.72
	}

	cellW := (gridW - gap) * 0.5
	cellH := (gridH - gap) * 0.5
	startX := h.CenterX - gridW*0.5
	startY := lineCy - gridH*0.5

	for idx := 0; idx < 4; idx++ {
		col := idx % 2
		row := idx / 2
		cell := rl.NewRectangle(
			startX+float32(col)*(cellW+gap),
			startY+float32(row)*(cellH+gap),
			cellW,
			cellH,
		)
		tex, _ := h.getChatImageTex(paths[idx])
		overlay := ""
		isExpandTile := idx == 3 && len(paths) > 4
		if isExpandTile {
			overlay = fmt.Sprintf("+%d", len(paths)-4)
		}

		visCell := intersectRects(cell, clipArea)
		hot := false
		if visCell.Width > 4 && visCell.Height > 4 {
			if isExpandTile {
				h.chatHitZones = append(h.chatHitZones, chatHitZone{
					rect:       visCell,
					msgIdx:     msgIdx,
					toggleImgs: true,
				})
			} else {
				h.chatHitZones = append(h.chatHitZones, chatHitZone{
					rect:     visCell,
					msgIdx:   msgIdx,
					openPath: paths[idx],
				})
			}
			hot = rl.CheckCollisionPointRec(mouse, visCell)
		}

		h.drawImageTile(tex, cell, imgAlpha, overlay)
		if hot {
			hotBrd := rl.White
			hotBrd.A = imgAlpha
			rl.DrawRectangleRoundedLinesEx(cell, 0.1, 6, 1.4*z, hotBrd)
		}
	}
}

func (h *HexagonHub) drawImageTile(tex rl.Texture2D, cell rl.Rectangle, alpha uint8, overlay string) {
	rl.DrawRectangleRounded(cell, 0.1, 6, color.RGBA{2, 6, 23, uint8(float32(alpha) * 0.88)})
	if tex.ID != 0 {
		pad := float32(1.5)
		inner := rl.NewRectangle(cell.X+pad, cell.Y+pad, cell.Width-pad*2, cell.Height-pad*2)
		if inner.Width > 2 && inner.Height > 2 {
			texAsp := float32(tex.Width) / float32(tex.Height)
			boxAsp := inner.Width / inner.Height
			dst := inner
			if texAsp > boxAsp {
				nh := inner.Width / texAsp
				dst.Y += (inner.Height - nh) * 0.5
				dst.Height = nh
			} else {
				nw := inner.Height * texAsp
				dst.X += (inner.Width - nw) * 0.5
				dst.Width = nw
			}
			rl.DrawTexturePro(
				tex,
				rl.NewRectangle(0, 0, float32(tex.Width), float32(tex.Height)),
				dst,
				rl.Vector2{},
				0,
				color.RGBA{255, 255, 255, alpha},
			)
		}
	}

	if overlay != "" {
		rl.DrawRectangleRounded(cell, 0.1, 6, color.RGBA{2, 6, 23, uint8(float32(alpha) * 0.72)})
		fs := clampValFloat(cell.Height*0.42, 10, 22)
		tw := rl.MeasureTextEx(h.Font, overlay, fs, 0.5).X
		cOv := colBrightCyan
		cOv.A = alpha
		rl.DrawTextEx(h.Font, overlay, rl.NewVector2(cell.X+(cell.Width-tw)*0.5, cell.Y+(cell.Height-fs)*0.5), fs, 0.5, cOv)
	}

	brd := ColBorder
	brd.A = alpha
	rl.DrawRectangleRoundedLinesEx(cell, 0.1, 6, 1, brd)
}

func (h *HexagonHub) drawChatFilePill(ln styledLine, lineCy, availW, colW, scale float32, alpha uint8, clipArea rl.Rectangle) {
	z := h.uiScale()
	pillW := minFloat(colW*0.92, availW-12*z)
	pillH := 18.0 * z * scale
	if pillW < 50*z || pillH < 9*z {
		return
	}
	pill := rl.NewRectangle(h.CenterX-pillW*0.5, lineCy-pillH*0.5, pillW, pillH)

	if ln.toggleFiles || ln.toggleImgs {
		visRect := intersectRects(pill, clipArea)
		hot := false
		if visRect.Width > 4 && visRect.Height > 4 {
			h.chatHitZones = append(h.chatHitZones, chatHitZone{
				rect:        visRect,
				msgIdx:      ln.msgIdx,
				toggleFiles: ln.toggleFiles,
				toggleImgs:  ln.toggleImgs,
			})
			hot = rl.CheckCollisionPointRec(uiMousePos(), visRect)
		}

		bg := color.RGBA{2, 6, 23, uint8(float32(alpha) * 0.85)}
		brd := colBrightCyan
		brd.A = uint8(float32(alpha) * 0.8)
		cT := colBrightCyan
		if hot {
			bg = color.RGBA{14, 165, 233, uint8(float32(alpha) * 0.38)}
			brd = rl.White
			brd.A = alpha
			cT = rl.White
		}
		cT.A = alpha

		rl.DrawRectangleRounded(pill, 0.3, 6, bg)
		rl.DrawRectangleRoundedLinesEx(pill, 0.3, 6, 1, brd)

		txt := ""
		switch {
		case ln.toggleFiles && ln.moreFiles > 0:
			txt = fmt.Sprintf("+ ещё %d файл(ов)", ln.moreFiles)
		case ln.toggleFiles:
			txt = "- Свернуть файлы"
		case ln.toggleImgs:
			txt = "- Свернуть скриншоты"
		}
		fs := 10.0 * z * scale
		tw := rl.MeasureTextEx(h.Font, txt, fs, 0.4*z).X
		rl.DrawTextEx(h.Font, txt, rl.NewVector2(pill.X+(pill.Width-tw)*0.5, pill.Y+(pill.Height-fs)*0.5), fs, 0.4*z, cT)
		return
	}

	if ln.file != nil && isVoiceAudioFile(*ln.file) {
		pillH = 30.0 * z * scale
		pill = rl.NewRectangle(h.CenterX-pillW*0.5, lineCy-pillH*0.5, pillW, pillH)

		prog, durSec, playing, paused := h.Player.Progress(ln.file.Path)
		if durSec <= 0 {
			durSec = cachedAudioDurationSec(ln.file.Path)
		}
		scrubbing := h.scrubAudioPath == ln.file.Path
		dispProg := prog
		if scrubbing {
			dispProg = h.scrubRatio
		}

		splitL := pill.X + 26*z*scale
		padR := 5 * z * scale
		trackX0 := splitL + padR
		trackX1 := pill.X + pill.Width - padR
		if trackX1 < trackX0+16*z*scale {
			trackX1 = trackX0 + 16*z*scale
		}

		visRect := intersectRects(pill, clipArea)
		hot := false
		if visRect.Width > 4 && visRect.Height > 4 {
			h.chatHitZones = append(h.chatHitZones, chatHitZone{
				rect:      visRect,
				msgIdx:    ln.msgIdx,
				playAudio: ln.file.Path,
				splitL:    splitL,
				trackX0:   trackX0,
				trackX1:   trackX1,
			})
			hot = rl.CheckCollisionPointRec(uiMousePos(), visRect)
		}

		bg := color.RGBA{6, 24, 42, uint8(float32(alpha) * 0.92)}
		if hot || playing || scrubbing {
			bg = color.RGBA{12, 46, 76, uint8(float32(alpha) * 0.95)}
		}
		rl.DrawRectangleRounded(pill, 0.28, 6, bg)

		brd := colBrightCyan
		if hot || scrubbing {
			brd = rl.White
		}
		brd.A = uint8(float32(alpha) * 0.88)
		rl.DrawRectangleRoundedLinesEx(pill, 0.28, 6, 1, brd)

		sepCol := ColLine
		sepCol.A = uint8(float32(alpha) * 0.95)
		rl.DrawLineEx(
			rl.NewVector2(splitL, pill.Y+4*z*scale),
			rl.NewVector2(splitL, pill.Y+pill.Height-4*z*scale),
			1.0,
			sepCol,
		)

		icCol := colBrightCyan
		if hot && uiMousePos().X <= splitL {
			icCol = rl.White
		}
		icCol.A = alpha
		icX := pill.X + 13*z*scale
		icY := pill.Y + pill.Height*0.5
		rSz := 4.8 * z * scale
		if playing && !paused {
			rl.DrawRectangleV(rl.NewVector2(icX-rSz*0.7, icY-rSz*0.8), rl.NewVector2(rSz*0.45, rSz*1.6), icCol)
			rl.DrawRectangleV(rl.NewVector2(icX+rSz*0.25, icY-rSz*0.8), rl.NewVector2(rSz*0.45, rSz*1.6), icCol)
		} else {
			rl.DrawTriangle(
				rl.NewVector2(icX-rSz*0.55, icY-rSz*0.85),
				rl.NewVector2(icX-rSz*0.55, icY+rSz*0.85),
				rl.NewVector2(icX+rSz*0.85, cyOr(icY)),
				icCol,
			)
		}

		curSec := int(float32(durSec)*dispProg + 0.5)
		if curSec > durSec {
			curSec = durSec
		}
		timeTxt := "0:00"
		if durSec > 0 {
			if playing || paused || scrubbing || dispProg > 0 {
				timeTxt = fmt.Sprintf("%d:%02d / %d:%02d", curSec/60, curSec%60, durSec/60, durSec%60)
			} else {
				timeTxt = fmt.Sprintf("%d:%02d", durSec/60, durSec%60)
			}
		}

		extTag := strings.ToUpper(strings.TrimPrefix(filepath.Ext(ln.file.Path), "."))
		if extTag == "" {
			extTag = strings.ToUpper(strings.TrimPrefix(ln.file.Ext, "."))
		}
		szStr := formatFileSize(ln.file.Size)
		metaTxt := fmt.Sprintf("[%s] %s", extTag, szStr)

		fsTop := 9.2 * z * scale
		fsMeta := 8.5 * z * scale
		topY := pill.Y + 4.5*z*scale
		timeW := rl.MeasureTextEx(h.Font, timeTxt, fsTop, 0.3*z).X
		metaW := rl.MeasureTextEx(h.Font, metaTxt, fsMeta, 0.3*z).X
		if timeW+metaW+6*z*scale > (trackX1 - trackX0) {
			metaTxt = szStr
			metaW = rl.MeasureTextEx(h.Font, metaTxt, fsMeta, 0.3*z).X
		}

		cTime := ColText
		if playing || scrubbing {
			cTime = colBrightCyan
		}
		cTime.A = alpha
		rl.DrawTextEx(h.Font, timeTxt, rl.NewVector2(trackX0, topY), fsTop, 0.3*z, cTime)

		cMeta := ColMuted
		cMeta.A = uint8(float32(alpha) * 0.9)
		rl.DrawTextEx(h.Font, metaTxt, rl.NewVector2(trackX1-metaW, topY+0.5*z*scale), fsMeta, 0.3*z, cMeta)

		trackY := pill.Y + pill.Height - 8.5*z*scale
		trackW := trackX1 - trackX0
		trackCol := ColLine
		trackCol.A = uint8(float32(alpha) * 0.95)
		rl.DrawLineEx(rl.NewVector2(trackX0, trackY), rl.NewVector2(trackX1, trackY), 2.4*z*scale, trackCol)

		thumbX := trackX0 + trackW*dispProg
		if dispProg > 0 {
			pCol := colBrightCyan
			pCol.A = alpha
			rl.DrawLineEx(rl.NewVector2(trackX0, trackY), rl.NewVector2(thumbX, trackY), 2.6*z*scale, pCol)
		}

		knobR := 3.8 * z * scale
		knobCol := colBrightCyan
		if scrubbing || (hot && uiMousePos().X > splitL) {
			knobR = 4.8 * z * scale
			knobCol = rl.White
		}
		knobCol.A = alpha
		rl.DrawCircleV(rl.NewVector2(thumbX, trackY), knobR, knobCol)
		return
	}

	if ln.file == nil {
		return
	}

	visRect := intersectRects(pill, clipArea)
	hot := false
	if visRect.Width > 4 && visRect.Height > 4 {
		h.chatHitZones = append(h.chatHitZones, chatHitZone{
			rect:     visRect,
			msgIdx:   ln.msgIdx,
			openPath: ln.file.Path,
		})
		hot = rl.CheckCollisionPointRec(uiMousePos(), visRect)
	}

	bg := color.RGBA{2, 6, 23, uint8(float32(alpha) * 0.85)}
	if hot {
		bg = color.RGBA{18, 44, 72, uint8(float32(alpha) * 0.95)}
	}
	rl.DrawRectangleRounded(pill, 0.3, 6, bg)

	extCol := attachmentExtColor(ln.file.Ext)
	brd := extCol
	if hot {
		brd = rl.White
		brd.A = alpha
	} else {
		brd.A = uint8(float32(alpha) * 0.78)
	}
	rl.DrawRectangleRoundedLinesEx(pill, 0.3, 6, 1, brd)

	fs := 9.8 * z * scale
	tag := "[" + truncateRunes(ln.file.Ext, 4) + "]"
	cTag := extCol
	cTag.A = alpha
	tx := pill.X + 6*z*scale
	ty := pill.Y + (pill.Height-fs)*0.5
	rl.DrawTextEx(h.Font, tag, rl.NewVector2(tx, ty), fs, 0.4*z, cTag)
	tagW := rl.MeasureTextEx(h.Font, tag+" ", fs, 0.4*z).X

	sizeTxt := formatFileSize(ln.file.Size)
	sizeW := rl.MeasureTextEx(h.Font, sizeTxt, fs*0.9, 0.4*z).X
	cSz := ColMuted
	cSz.A = uint8(float32(alpha) * 0.85)
	rl.DrawTextEx(h.Font, sizeTxt, rl.NewVector2(pill.X+pill.Width-sizeW-6*z*scale, ty+0.5*z*scale), fs*0.9, 0.4*z, cSz)

	cName := ColText
	if hot {
		cName = rl.White
	}
	cName.A = alpha
	maxNameChars := int((pill.Width - tagW - sizeW - 18*z*scale) / maxFloat(fs*0.58, 3.0))
	if maxNameChars < 4 {
		maxNameChars = 4
	}
	rl.DrawTextEx(h.Font, truncateRunes(ln.file.Name, maxNameChars), rl.NewVector2(tx+tagW, ty), fs, 0.4*z, cName)
}

func cyOr(v float32) float32 {
	return v
}

// drawEyeIcon рисует миндалевидный глаз с острыми уголками по бокам и зрачком.
func drawEyeIcon(cx, cy, z float32, col color.RGBA) {
	halfW := 6.0 * z
	halfH := 3.6 * z
	const segs = 10
	var prevTop, prevBot rl.Vector2
	for i := 0; i <= segs; i++ {
		t := -1.0 + 2.0*float32(i)/float32(segs)
		x := cx + t*halfW
		dy := halfH * (1.0 - t*t)
		ptTop := rl.NewVector2(x, cy-dy)
		ptBot := rl.NewVector2(x, cy+dy)
		if i > 0 {
			rl.DrawLineEx(prevTop, ptTop, 1.3*z, col)
			rl.DrawLineEx(prevBot, ptBot, 1.3*z, col)
		}
		prevTop = ptTop
		prevBot = ptBot
	}
	rl.DrawCircleV(rl.NewVector2(cx, cy), 1.9*z, col)
}

func (h *HexagonHub) drawAttachmentQueueBar(alphaMul float32) {
	z := h.uiScale()
	bar := h.attachBarRect()
	chipVP := h.attachChipsViewportRect()
	mouse := uiMousePos()

	bg := colInputBG
	bg.A = uint8(232 * alphaMul)
	brd := colBrightCyan
	brd.A = uint8(230 * alphaMul)
	rl.DrawRectangleRounded(bar, 0.28, 6, bg)
	rl.DrawRectangleRoundedLinesEx(bar, 0.28, 6, 1, brd)

	maxScr := h.totalAttachChipsW() - chipVP.Width
	if maxScr < 0 {
		maxScr = 0
	}
	h.attachScroll = clampValFloat(h.attachScroll, 0, maxScr)

	uiBeginScissor(int32(chipVP.X), int32(chipVP.Y), int32(chipVP.Width), int32(chipVP.Height))
	x := chipVP.X - h.attachScroll
	inVP := rl.CheckCollisionPointRec(mouse, chipVP)
	for _, att := range h.Sensor.Attachments {
		cw := h.attachChipWidth(att)
		chip := rl.NewRectangle(x, chipVP.Y, cw, chipVP.Height)
		if chip.X+chip.Width >= chipVP.X-2 && chip.X <= chipVP.X+chipVP.Width+2 {
			hot := inVP && rl.CheckCollisionPointRec(mouse, chip)
			if att.IsImage {
				tex, _ := h.getChatImageTex(att.Path)
				h.drawImageTile(tex, chip, uint8(245*alphaMul), "")
			} else {
				ec := attachmentExtColor(att.Ext)
				cBG := color.RGBA{15, 23, 42, uint8(235 * alphaMul)}
				cBrd := ec
				cBrd.A = uint8(215 * alphaMul)
				rl.DrawRectangleRounded(chip, 0.22, 6, cBG)
				rl.DrawRectangleRoundedLinesEx(chip, 0.22, 6, 1, cBrd)

				cExt := ec
				cExt.A = uint8(245 * alphaMul)
				rl.DrawTextEx(h.Font, truncateRunes(att.Ext, 4), rl.NewVector2(chip.X+4*z, chip.Y+3*z), 8.2*z, 0.4*z, cExt)
				cNm := ColText
				cNm.A = uint8(230 * alphaMul)
				rl.DrawTextEx(h.Font, truncateRunes(att.Name, 9), rl.NewVector2(chip.X+4*z, chip.Y+14*z), 8.2*z, 0.3*z, cNm)
			}

			if hot {
				halfW := chip.Width * 0.5
				leftR := rl.NewRectangle(chip.X, chip.Y, halfW, chip.Height)
				rightR := rl.NewRectangle(chip.X+halfW, chip.Y, halfW, chip.Height)
				onLeft := mouse.X < chip.X+halfW

				lAlpha := float32(110)
				rAlpha := float32(110)
				if onLeft {
					lAlpha = 185
				} else {
					rAlpha = 185
				}

				rl.DrawRectangleRec(leftR, color.RGBA{14, 165, 233, uint8(lAlpha * alphaMul)})
				rl.DrawRectangleRec(rightR, color.RGBA{244, 63, 94, uint8(rAlpha * alphaMul)})

				sepC := rl.White
				sepC.A = uint8(160 * alphaMul)
				rl.DrawLineEx(rl.NewVector2(chip.X+halfW, chip.Y+2*z), rl.NewVector2(chip.X+halfW, chip.Y+chip.Height-2*z), 1.0*z, sepC)
				brdC := colCloseRed
				if onLeft {
					brdC = colBrightCyan
				}
				brdC.A = uint8(245 * alphaMul)
				rl.DrawRectangleRoundedLinesEx(chip, 0.2, 6, 1.2*z, brdC)

				lx, ly := leftR.X+leftR.Width*0.5, leftR.Y+leftR.Height*0.5
				if isVoiceAudioFile(att) || IsVideoFile(att.Path) {
					rSz := 4.0 * z
					rl.DrawTriangle(
						rl.NewVector2(lx-rSz*0.55, ly-rSz*0.85),
						rl.NewVector2(lx-rSz*0.55, ly+rSz*0.85),
						rl.NewVector2(lx+rSz*0.85, ly),
						rl.White,
					)
				} else {
					drawEyeIcon(lx, ly, z, rl.White)
				}

				rx, ry := rightR.X+rightR.Width*0.5, rightR.Y+rightR.Height*0.5
				rl.DrawLineEx(rl.NewVector2(rx-3.5*z, ry-3.5*z), rl.NewVector2(rx+3.5*z, ry+3.5*z), 1.5*z, rl.White)
				rl.DrawLineEx(rl.NewVector2(rx+3.5*z, ry-3.5*z), rl.NewVector2(rx-3.5*z, ry+3.5*z), 1.5*z, rl.White)
			}
		}
		x += cw + 4*z
	}
	rl.EndScissorMode()

	cntStr := fmt.Sprintf("%d/%d", h.Sensor.AttachmentCount(), h.Sensor.MaxAttachments)
	cCnt := colBrightCyan
	if h.Sensor.AttachmentCount() >= h.Sensor.MaxAttachments {
		cCnt = color.RGBA{249, 115, 22, 255}
	}
	cCnt.A = uint8(235 * alphaMul)
	cw := rl.MeasureTextEx(h.Font, cntStr, 9.5*z, 0.4*z).X
	rl.DrawTextEx(h.Font, cntStr, rl.NewVector2(bar.X+bar.Width-26*z-cw-3*z, bar.Y+12*z), 9.5*z, 0.4*z, cCnt)

	clrRect := h.attachClearBtnRect()
	drawHubBtn(h.Font, clrRect, "X", 9.5*z, false, rl.CheckCollisionPointRec(mouse, clrRect), mouse, alphaMul)
}

func (h *HexagonHub) drawHexInputBar(alphaMul float32) {
	z := h.uiScale()
	rect := h.inputBarRect()
	addRect := h.attachFileBtnRect()
	dockRect := h.rightInputDockRect()
	micRect := h.micBtnRect()
	sendRect := h.sendBtnRect()
	mouse := uiMousePos()

	bg := colInputBG
	bg.A = uint8(float32(bg.A) * alphaMul)
	baseBrd := ColBorder
	baseBrd.A = uint8(255 * alphaMul)
	lCol := ColLine
	lCol.A = uint8(255 * alphaMul)

	// 1. Левая компактная капсула «+»
	addBrd := baseBrd
	addCol := ColBorder
	if h.State == 3 && rl.CheckCollisionPointRec(mouse, addRect) {
		addCol = rl.White
		addBrd = colBrightCyan
		addBrd.A = uint8(255 * alphaMul)
	}
	addCol.A = uint8(255 * alphaMul)
	rl.DrawRectangleRounded(addRect, 0.35, 8, bg)
	rl.DrawRectangleRoundedLinesEx(addRect, 0.35, 8, 1, addBrd)

	ax, ay := addRect.X+addRect.Width*0.5, addRect.Y+addRect.Height*0.5
	rl.DrawLineEx(rl.NewVector2(ax-4.5*z, ay), rl.NewVector2(ax+4.5*z, ay), 1.6*z, addCol)
	rl.DrawLineEx(rl.NewVector2(ax, ay-4.5*z), rl.NewVector2(ax, ay+4.5*z), 1.6*z, addCol)

	// 2. Центральная раздвигаемая капсула текстового поля
	inBrd := ColBorder
	if h.chatFocused {
		inBrd = colBrightCyan
	}
	inBrd.A = uint8(255 * alphaMul)
	roundness := clampValFloat(11.0*z/minFloat(rect.Width, rect.Height), 0.14, 0.35)
	rl.DrawRectangleRounded(rect, roundness, 8, bg)
	rl.DrawRectangleRoundedLinesEx(rect, roundness, 8, 1, inBrd)

	ph := h.Chat.Placeholders[h.Chat.PhIndex]
	if h.Chat.IsThinking() {
		dots := strings.Repeat(".", int(rl.GetTime()*3)%3+1)
		ph = "ОСМ думает" + dots
	} else if h.Sensor.HasAttachments() {
		ph = "Комментарий..."
	}
	inArea := h.inputTextAreaRect()
	if h.hubInputAnimH > 36 || (h.chatFocused && len(h.Chat.Editor.Text) > 0) || h.Chat.Editor.IsDragging() {
		h.Chat.Editor.DrawMultiline(inArea, h.Font, 13*z, ph, h.chatFocused, alphaMul)
	} else {
		h.Chat.Editor.Draw(inArea, h.Font, 13*z, ph, h.chatFocused, alphaMul)
	}

	// 3. Правая компактная капсула «🎙 | ▶» с коротким разделителем
	rl.DrawRectangleRounded(dockRect, 0.35, 8, bg)
	rl.DrawRectangleRoundedLinesEx(dockRect, 0.35, 8, 1, baseBrd)

	divX := dockRect.X + 27.5*z
	rl.DrawLine(int32(divX), int32(dockRect.Y+8*z), int32(divX), int32(dockRect.Y+dockRect.Height-8*z), lCol)

	mx, my := micRect.X+micRect.Width*0.5, micRect.Y+micRect.Height*0.5
	if h.Voice.Recording {
		rc := colCloseRed
		rc.A = uint8(255 * alphaMul)
		rl.DrawCircleV(rl.NewVector2(mx, my), 5.5*z, rc)
	} else {
		micCol := ColBorder
		if h.State == 3 && rl.CheckCollisionPointRec(mouse, micRect) {
			micCol = rl.White
		}
		micCol.A = uint8(255 * alphaMul)
		rl.DrawCircleV(rl.NewVector2(mx, my-1.5*z), 3.5*z, micCol)
		rl.DrawLineEx(rl.NewVector2(mx, my+2*z), rl.NewVector2(mx, my+6*z), 1.5*z, micCol)
		rl.DrawLineEx(rl.NewVector2(mx-3*z, my+6*z), rl.NewVector2(mx+3*z, my+6*z), 1.5*z, micCol)
	}

	sendCol := ColBorder
	if h.Chat.IsThinking() {
		sendCol = ColMuted
	} else if h.State == 3 && rl.CheckCollisionPointRec(mouse, sendRect) {
		sendCol = rl.White
	}
	sendCol.A = uint8(255 * alphaMul)
	sx, sy := sendRect.X+sendRect.Width/2, sendRect.Y+sendRect.Height/2
	rl.DrawTriangle(rl.NewVector2(sx-5*z, sy-5*z), rl.NewVector2(sx-5*z, sy+5*z), rl.NewVector2(sx+6*z, sy), sendCol)
}

func (h *HexagonHub) wrapHistory(maxW, fontSize, z float32) []styledLine {
	lineStep := 16.5 * z
	wrapW := maxW - 4*z
	if wrapW < 40 {
		wrapW = 40
	}
	var out []styledLine
	for idx, m := range h.Chat.History {
		isUser := (m.Sender == "Создатель")
		canSpeak := !isUser && m.Sender != "Система" && strings.TrimSpace(m.Text) != ""
		header := fmt.Sprintf("[%s] %s:", m.Time, m.Sender)
		out = append(out, styledLine{
			text:      header,
			msgIdx:    idx,
			isHeader:  true,
			isUser:    isUser,
			canSpeak:  canSpeak,
			gapAbove:  true,
			paraStart: true,
			height:    lineStep,
		})

		cleanText := sanitizeInputText(m.Text, true)
		msgRunes := []rune(cleanText)
		const maxHistRunes = 24000
		if len(msgRunes) > maxHistRunes {
			rem := len(msgRunes) - maxHistRunes
			msgRunes = append(msgRunes[:maxHistRunes], []rune(fmt.Sprintf("\n... (+%d симв.)", rem))...)
		}
		wrapped := wrapInputRunesFast(h.Font, msgRunes, wrapW, fontSize)
		for wi, wl := range wrapped {
			isPara := wi == 0 || (wl.startRune > 0 && msgRunes[wl.startRune-1] == '\n')
			out = append(out, styledLine{
				text:      wl.text,
				msgIdx:    idx,
				paraStart: isPara,
				startRune: wl.startRune,
				endRune:   wl.endRune,
				height:    lineStep,
			})
		}

		if atts, ok := h.chatAttachments[idx]; ok && len(atts) > 0 {
			var imgs []string
			var docs []ChatAttachment
			for _, a := range atts {
				if a.IsImage {
					imgs = append(imgs, a.Path)
				} else {
					docs = append(docs, a)
				}
			}

			if len(imgs) > 0 {
				if len(imgs) > 4 && h.expandedImages[idx] {
					for start := 0; start < len(imgs); start += 3 {
						end := start + 3
						if end > len(imgs) {
							end = len(imgs)
						}
						out = append(out, styledLine{
							msgIdx: idx,
							images: imgs[start:end],
							height: 66.0 * z,
						})
					}
					out = append(out, styledLine{
						msgIdx:     idx,
						toggleImgs: true,
						height:     22.0 * z,
					})
				} else {
					blockH := 86.0 * z
					if len(imgs) == 2 || len(imgs) == 3 {
						blockH = 66.0 * z
					} else if len(imgs) >= 4 {
						blockH = 110.0 * z
					}
					out = append(out, styledLine{
						msgIdx: idx,
						images: imgs,
						height: blockH,
					})
				}
			}

			if len(docs) > 0 {
				showCount := len(docs)
				if showCount > 3 && !h.expandedFiles[idx] {
					showCount = 3
				}
				for j := 0; j < showCount; j++ {
					attCopy := docs[j]
					itemH := 22.0 * z
					if isVoiceAudioFile(attCopy) {
						itemH = 34.0 * z
					}
					out = append(out, styledLine{
						msgIdx: idx,
						file:   &attCopy,
						height: itemH,
					})
				}
				if len(docs) > 3 {
					more := len(docs) - 3
					if h.expandedFiles[idx] {
						more = 0
					}
					out = append(out, styledLine{
						msgIdx:      idx,
						moreFiles:   more,
						toggleFiles: true,
						height:      22.0 * z,
					})
				}
			}
		}
	}
	return out
}

func (h *HexagonHub) drawModulePlaceholder(alpha uint8) {
	title := ""
	sub := "Модуль не подключён"
	for _, mod := range h.Modules {
		if mod.ID == h.ActiveMod {
			title = mod.Label + " — " + mod.Title
			break
		}
	}

	cTitle := ColBorder
	cTitle.A = alpha
	cSub := ColText
	cSub.A = uint8(float32(alpha) * 0.7)
	cLine := ColLine
	cLine.A = alpha

	tw := rl.MeasureTextEx(h.Font, title, 14, 0.5).X
	rl.DrawTextEx(h.Font, title, rl.NewVector2(h.CenterX-tw/2, h.CenterY-22), 14, 0.5, cTitle)
	rl.DrawLine(int32(h.CenterX-110), int32(h.CenterY), int32(h.CenterX+110), int32(h.CenterY), cLine)
	sw := rl.MeasureTextEx(h.Font, sub, 12, 0.5).X
	rl.DrawTextEx(h.Font, sub, rl.NewVector2(h.CenterX-sw/2, h.CenterY+12), 12, 0.5, cSub)
}

func (h *HexagonHub) drawCloseButton(alpha uint8) {
	z := h.uiScale()
	rect := h.closeBtnRect()
	mouse := uiMousePos()
	hot := h.State == 3 && rl.CheckCollisionPointRec(mouse, rect)

	col := ColBorder
	if hot {
		col = colCloseRed
		rl.DrawRectangleRounded(rect, 0.35, 6, color.RGBA{244, 63, 94, 45})
	}
	col.A = alpha
	rl.DrawRectangleRoundedLinesEx(rect, 0.35, 6, 1*z, col)

	cx, cy := rect.X+rect.Width/2, rect.Y+rect.Height/2
	rl.DrawLineEx(rl.NewVector2(cx-4.5*z, cy-4.5*z), rl.NewVector2(cx+4.5*z, cy+4.5*z), 1.6*z, col)
	rl.DrawLineEx(rl.NewVector2(cx+4.5*z, cy-4.5*z), rl.NewVector2(cx-4.5*z, cy+4.5*z), 1.6*z, col)
}

func (h *HexagonHub) satPosition(angleDeg float64, expand float32) (float32, float32) {
	z := h.uiScale()
	apothemMain := h.MainR * 0.8660254
	apothemSat := float32(SatHexR) * z * 0.8660254
	targetDist := apothemMain + apothemSat + 12.0*z
	dist := float64(targetDist) * (0.65 + 0.35*float64(expand))

	rad := angleDeg * math.Pi / 180.0
	return h.CenterX + float32(math.Cos(rad)*dist), h.CenterY + float32(math.Sin(rad)*dist)
}

func (h *HexagonHub) ContainsPoint(x, y float32) bool {
	if h.State == 0 {
		return false
	}
	z := h.uiScale()
	if h.hexEdgeSignedDist(x, y) <= 10*z {
		return true
	}
	satHitR := float64(float32(SatHexR)*z) + 6*float64(z)
	for _, mod := range h.Modules {
		sx, sy := h.satPosition(mod.Angle, 1.0)
		if math.Hypot(float64(x-sx), float64(y-sy)) <= satHitR {
			return true
		}
	}
	return false
}

func BuildRoundedHexPoints(cx, cy, radius, cornerR float32) []rl.Vector2 {
	if radius < 4 {
		return nil
	}
	if maxC := radius * 0.45; cornerR > maxC {
		cornerR = maxC
	}

	const arcSteps = 7
	pts := make([]rl.Vector2, 0, 6*(arcSteps+1))
	const sin60 = 0.8660254037844386
	centerDist := float64(radius) - float64(cornerR)/sin60

	for i := 0; i < 6; i++ {
		theta := -math.Pi/2.0 - float64(i)*(math.Pi/3.0)
		arcCx := float64(cx) + math.Cos(theta)*centerDist
		arcCy := float64(cy) + math.Sin(theta)*centerDist

		startA := theta + math.Pi/6.0
		endA := theta - math.Pi/6.0
		for s := 0; s <= arcSteps; s++ {
			t := float64(s) / float64(arcSteps)
			a := startA + (endA-startA)*t
			pts = append(pts, rl.NewVector2(
				float32(arcCx+math.Cos(a)*float64(cornerR)),
				float32(arcCy+math.Sin(a)*float64(cornerR)),
			))
		}
	}
	return pts
}

func DrawRoundedHexagon(cx, cy, radius, cornerR float32, fill, border color.RGBA, borderThick float32) {
	pts := BuildRoundedHexPoints(cx, cy, radius, cornerR)
	if len(pts) < 3 {
		return
	}
	center := rl.NewVector2(cx, cy)
	n := len(pts)
	for i := 0; i < n; i++ {
		rl.DrawTriangle(center, pts[i], pts[(i+1)%n], fill)
	}
	for i := 0; i < n; i++ {
		rl.DrawLineEx(pts[i], pts[(i+1)%n], borderThick, border)
	}
}

func DrawRoundedHexagonOutline(cx, cy, radius, cornerR float32, border color.RGBA, borderThick float32) {
	pts := BuildRoundedHexPoints(cx, cy, radius, cornerR)
	n := len(pts)
	for i := 0; i < n; i++ {
		rl.DrawLineEx(pts[i], pts[(i+1)%n], borderThick, border)
	}
}

func easeOutCubic(t float32) float32 {
	t = clamp01f(t)
	u := 1.0 - t
	return 1.0 - u*u*u
}

func clamp01f(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func clampValF(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

var (
	uiScaleActive  bool
	uiScaleFactor  float32 = 1.0
	uiScaleOriginX float32
	uiScaleOriginY float32
)

func (h *HexagonHub) withModuleScale(fn func()) {
	uiScaleActive = true
	uiScaleFactor = h.uiScale()
	uiScaleOriginX = h.CenterX
	uiScaleOriginY = h.CenterY
	defer func() { uiScaleActive = false }()
	fn()
}

func uiMousePos() rl.Vector2 {
	m := rl.GetMousePosition()
	if !uiScaleActive || uiScaleFactor == 1.0 || uiScaleFactor <= 0 {
		return m
	}
	return rl.NewVector2(
		uiScaleOriginX+(m.X-uiScaleOriginX)/uiScaleFactor,
		uiScaleOriginY+(m.Y-uiScaleOriginY)/uiScaleFactor,
	)
}

func uiBeginScissor(x, y, w, h int32) {
	if !uiScaleActive || uiScaleFactor == 1.0 || uiScaleFactor <= 0 {
		rl.BeginScissorMode(x, y, w, h)
		return
	}
	sx := int32(uiScaleOriginX + (float32(x)-uiScaleOriginX)*uiScaleFactor)
	sy := int32(uiScaleOriginY + (float32(y)-uiScaleOriginY)*uiScaleFactor)
	sw := int32(float32(w) * uiScaleFactor)
	sh := int32(float32(h) * uiScaleFactor)
	rl.BeginScissorMode(sx, sy, sw, sh)
}

func (h *HexagonHub) hexEdgeSignedDist(x, y float32) float32 {
	dx := float32(math.Abs(float64(x - h.CenterX)))
	dy := float32(math.Abs(float64(y - h.CenterY)))
	apothem := h.MainR * 0.8660254
	dVert := dx - apothem
	dSlant := (dx*0.5 + dy*0.8660254) - apothem
	if dVert > dSlant {
		return dVert
	}
	return dSlant
}

func (h *HexagonHub) hexRadiusForPoint(x, y float32) float32 {
	dx := float32(math.Abs(float64(x - h.CenterX)))
	dy := float32(math.Abs(float64(y - h.CenterY)))
	reqApothem := dx
	if slant := dx*0.5 + dy*0.8660254; slant > reqApothem {
		reqApothem = slant
	}
	return reqApothem / 0.8660254
}

// truncateToWidth обрезает строку с ".." так, чтобы она гарантированно помещалась в maxW пикселей.
func truncateToWidth(font rl.Font, text string, fontSize, spacing, maxW float32) string {
	if maxW <= 0 || text == "" {
		return ""
	}
	if rl.MeasureTextEx(font, text, fontSize, spacing).X <= maxW {
		return text
	}
	runes := []rune(text)
	lo, hi := 0, len(runes)-1
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if rl.MeasureTextEx(font, string(runes[:mid])+"..", fontSize, spacing).X <= maxW {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	if lo <= 0 {
		return ".."
	}
	return string(runes[:lo]) + ".."
}

// drawHubStatus рисует нижнюю строку статуса по центру шестиугольника с безопасными отступами.
var hubMarqueeState struct {
	slot      string
	sig       string
	startTime float64
}

// marqueeSkeleton заменяет числа на #, чтобы тикающие % не дёргали бегущую строку в начало
func marqueeSkeleton(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	prevDigit := false
	for _, r := range s {
		if r >= '0' && r <= '9' {
			if !prevDigit {
				b.WriteByte('#')
				prevDigit = true
			}
		} else {
			b.WriteRune(r)
			prevDigit = false
		}
	}
	return b.String()
}

func drawHubStatus(font rl.Font, cx, y float32, text string, col color.RGBA, alphaMul float32) {
	if text == "" {
		return
	}
	const (
		fs         = float32(9.2)
		sp         = float32(0.35)
		maxW       = float32(182.0) // Подходит и для МОН (cy+85), и для ЯДРА (cy+108)
		startPause = 0.85
		endPause   = 1.25
		scrollSpd  = float32(38.0)
		returnSpd  = float32(55.0)
	)

	c := col
	c.A = uint8(float32(c.A) * alphaMul)

	tw := rl.MeasureTextEx(font, text, fs, sp).X
	if tw <= maxW {
		rl.DrawTextEx(font, text, rl.NewVector2(cx-tw*0.5, y), fs, sp, c)
		return
	}

	now := rl.GetTime()
	slot := fmt.Sprintf("%d_%d", int(math.Round(float64(cx/12))), int(math.Round(float64(y/12))))
	sig := marqueeSkeleton(text)
	if hubMarqueeState.slot != slot || hubMarqueeState.sig != sig {
		hubMarqueeState.slot = slot
		hubMarqueeState.sig = sig
		hubMarqueeState.startTime = now
	}

	travel := tw - maxW + 6
	goDur := float64(travel / scrollSpd)
	backDur := float64(travel / returnSpd)
	cycle := startPause + goDur + endPause + backDur + 0.35

	t := math.Mod(now-hubMarqueeState.startTime, cycle)
	if t < 0 {
		t = 0
	}

	var offset float32
	switch {
	case t < startPause:
		offset = 0
	case t < startPause+goDur:
		offset = float32((t-startPause)/goDur) * travel
	case t < startPause+goDur+endPause:
		offset = travel
	case t < startPause+goDur+endPause+backDur:
		p := float32((t - startPause - goDur - endPause) / backDur)
		offset = travel * (1.0 - p)
	default:
		offset = 0
	}

	clipX := cx - maxW*0.5
	uiBeginScissor(int32(clipX), int32(y)-2, int32(maxW), 16)
	rl.DrawTextEx(font, text, rl.NewVector2(clipX-offset, y), fs, sp, c)
	rl.EndScissorMode()
}
