package ui

import (
	"fmt"
	"image/color"
	"math"
	"strings"
	"sync/atomic"
	"time"

	rl "github.com/gen2brain/raylib-go/raylib"
)

var (
	ColBG     = color.RGBA{15, 23, 42, 255}
	ColBorder = color.RGBA{14, 165, 233, 255}
	ColText   = color.RGBA{226, 232, 240, 255}
	ColLine   = color.RGBA{51, 65, 85, 255}
	ColMuted  = color.RGBA{14, 165, 233, 120}
)

type ChatMessage struct {
	Time   string
	Sender string
	Text   string
}

type chatHistLine struct {
	text      string
	paraStart bool
	msgIdx    int
	sender    string
	startRune int
	endRune   int
}

type histTextPos struct {
	line int
	col  int
}

func histPosLess(a, b histTextPos) bool {
	if a.line != b.line {
		return a.line < b.line
	}
	return a.col < b.col
}

type InvasiveChat struct {
	Expanded     bool
	Focused      bool
	History      []ChatMessage
	Placeholders []string
	PhIndex      int
	Editor       *TextInput
	Scroll       Scrollbar
	Font         rl.Font

	thinking  int32
	pendingCh chan func()

	// Плавная анимация раскрытия истории (0..1) и высоты поля ввода
	expandAnim float32
	inputAnimH float32

	// Выделение текста в истории сообщений (включая 2x/3x клик и пословную протяжку)
	histSelDragging   bool
	histSelAnchor     histTextPos
	histSelCursor     histTextPos
	histSelActive     bool
	histLastClickTime float64
	histLastClickPos  rl.Vector2
	histClickStreak   int
	histSelWordMode   bool
	histSelWordA      histTextPos
	histSelWordB      histTextPos

	// Голограмма ответа и эффект набора текста для свёрнутого ЛКМ-чата
	holoAlpha      float32
	holoFullRunes  []rune
	holoVisible    float32
	holoHoldUntil  float64
	holoDismissed  bool
	holoLastMsgIdx int
	holoBeam       HoloBeam
	HoloOrigin     rl.Vector2
	HoloScreenW    float32
	hasHoloOrigin  bool
	IsSpeaking     func() bool

	cachedLines    []chatHistLine
	cachedCount    int
	cachedWidth    float32
	cachedPinSpans [][]PinHighlightSpan
	cachedPinVer   int
	cachedPinCount int

	bubbleHits []PinBubbleHit

	statusText  string
	statusUntil float64

	OnSend         func(text string)
	OnMicClick     func()
	IsMicRecording func() bool

	// Связь с Пинами и Доской для пузыриков и кнопки ← на плашке выделения
	PinBoardVersion func() int
	GetPinTexts     func() []string
	GetBoardTexts   func() []string
	IsPinned        func(text string) bool
	OnTogglePin     func(source, text string) bool
	OnOpenBubble    func(text string)
}

func NewInvasiveChat(font rl.Font) *InvasiveChat {
	ed := NewTextInput()
	ed.Multiline = true
	return &InvasiveChat{
		Font:           font,
		Editor:         ed,
		pendingCh:      make(chan func(), 64),
		inputAnimH:     40,
		holoLastMsgIdx: -1,
		cachedPinVer:   -1,
		cachedPinCount: -1,
		Placeholders: []string{
			"Команда...",
			"Сообщение...",
			"Введите запрос...",
			"ОСМ на связи...",
			"Написать ОСМ...",
		},
	}
}

func (c *InvasiveChat) SetStatus(msg string, sec float64) {
	c.statusText = msg
	c.statusUntil = rl.GetTime() + sec
}

func (c *InvasiveChat) Post(fn func()) {
	if fn == nil {
		return
	}
	c.pendingCh <- fn
}

func (c *InvasiveChat) FlushPending() {
	for {
		select {
		case fn := <-c.pendingCh:
			fn()
		default:
			return
		}
	}
}

func (c *InvasiveChat) SetThinking(v bool) {
	if v {
		atomic.StoreInt32(&c.thinking, 1)
		c.holoDismissed = false
	} else {
		atomic.StoreInt32(&c.thinking, 0)
	}
}

func (c *InvasiveChat) IsThinking() bool {
	return atomic.LoadInt32(&c.thinking) != 0
}

func (c *InvasiveChat) IsInteracting() bool {
	return c.Scroll.Dragging || c.Editor.IsDragging() || c.histSelDragging
}

func (c *InvasiveChat) RotatePlaceholder() {
	c.PhIndex = (c.PhIndex + 1) % len(c.Placeholders)
}

func (c *InvasiveChat) AddMessage(sender, text string) {
	c.History = append(c.History, ChatMessage{
		Time:   time.Now().Format("15:04:05"),
		Sender: sender,
		Text:   text,
	})
	c.Scroll.Offset = 0
	c.cachedPinCount = -1
	c.clearHistSelection()

	if sender == "ОСМ" || sender == "Система" {
		c.ShowHologram(text)
		c.holoLastMsgIdx = len(c.History) - 1
	}
}

func (c *InvasiveChat) ShowHologram(text string) {
	clean := strings.TrimSpace(text)
	if clean == "" {
		return
	}
	c.holoFullRunes = []rune(clean)
	c.holoVisible = 0
	c.holoHoldUntil = rl.GetTime() + 9.0
	c.holoDismissed = false
}

func (c *InvasiveChat) ClearHistory() {
	c.History = nil
	c.Scroll.Offset = 0
	c.cachedLines = nil
	c.cachedCount = -1
	c.cachedPinSpans = nil
	c.cachedPinCount = -1
	c.holoFullRunes = nil
	c.holoVisible = 0
	c.holoAlpha = 0
	c.holoLastMsgIdx = -1
	c.clearHistSelection()
}

func (c *InvasiveChat) clearHistSelection() {
	c.histSelDragging = false
	c.histSelActive = false
	c.histSelWordMode = false
	c.histSelAnchor = histTextPos{}
	c.histSelCursor = histTextPos{}
}

func (c *InvasiveChat) hasHistSelection() bool {
	return c.histSelActive && c.histSelAnchor != c.histSelCursor
}

func (c *InvasiveChat) histSelRange() (histTextPos, histTextPos) {
	if histPosLess(c.histSelCursor, c.histSelAnchor) {
		return c.histSelCursor, c.histSelAnchor
	}
	return c.histSelAnchor, c.histSelCursor
}

func (c *InvasiveChat) selectedHistText(lines []chatHistLine) string {
	if !c.hasHistSelection() || len(lines) == 0 {
		return ""
	}
	a, b := c.histSelRange()
	if a.line < 0 {
		a.line = 0
	}
	if b.line >= len(lines) {
		b.line = len(lines) - 1
		b.col = len([]rune(lines[b.line].text))
	}

	var out strings.Builder
	for i := a.line; i <= b.line; i++ {
		rs := []rune(lines[i].text)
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
		if i > a.line {
			if lines[i].paraStart {
				out.WriteByte('\n')
			} else {
				out.WriteByte(' ')
			}
		}
		out.WriteString(string(rs[sCol:eCol]))
	}
	return strings.TrimSpace(out.String())
}

func (c *InvasiveChat) selectedHistSender(lines []chatHistLine) string {
	if !c.hasHistSelection() || len(lines) == 0 {
		return "Чат"
	}
	a, _ := c.histSelRange()
	if a.line >= 0 && a.line < len(lines) && lines[a.line].sender != "" {
		return lines[a.line].sender
	}
	return "Чат"
}

func (c *InvasiveChat) ensurePinSpans() {
	ver := 0
	if c.PinBoardVersion != nil {
		ver = c.PinBoardVersion()
	}
	if ver == c.cachedPinVer && len(c.History) == c.cachedPinCount && c.cachedPinSpans != nil {
		return
	}

	var pinTexts, boardTexts []string
	if c.GetPinTexts != nil {
		pinTexts = c.GetPinTexts()
	}
	if c.GetBoardTexts != nil {
		boardTexts = c.GetBoardTexts()
	}

	spans := make([][]PinHighlightSpan, len(c.History))
	if len(pinTexts) > 0 || len(boardTexts) > 0 {
		for idx, m := range c.History {
			clean := sanitizeInputText(m.Text, true)
			msgRunes := []rune(clean)
			prefixLen := len([]rune(fmt.Sprintf("[%s] %s: ", m.Time, m.Sender)))
			found := ComputePinSpans(msgRunes, pinTexts, boardTexts, false)
			for i := range found {
				found[i].Start += prefixLen
				found[i].End += prefixLen
			}
			spans[idx] = found
		}
	}

	c.cachedPinSpans = spans
	c.cachedPinVer = ver
	c.cachedPinCount = len(c.History)
}

func (c *InvasiveChat) currentInputBarH() float32 {
	if c.inputAnimH < 40 {
		return 40
	}
	return c.inputAnimH
}

// GetRect рассчитывает общий прямоугольник чата:
// при раскрытии истории верхняя грань не поднимается выше аватара (глаз и крыло всегда открыты).
func (c *InvasiveChat) GetRect(anchorX, anchorY, width, screenW float32, above bool) rl.Rectangle {
	inH := c.currentInputBarH()
	ease := easeOutCubic(c.expandAnim)
	histPanelH := float32(162) * ease
	gap := float32(6) * ease
	h := inH + histPanelH + gap
	if width < 1 {
		width = 1
	}
	x := anchorX - width*0.5
	if screenW > width+24 {
		x = clampValFloat(x, 12, screenW-width-12)
	}
	var y float32
	if above {
		// В нижней части экрана поле ввода фиксируется над крылом, а история растёт вверх
		y = anchorY - h
	} else {
		upShift := float32(54) * ease
		y = anchorY - upShift
	}
	return rl.NewRectangle(x, y, width, h)
}

func (c *InvasiveChat) histBoxRect(rect rl.Rectangle) rl.Rectangle {
	ease := easeOutCubic(c.expandAnim)
	return rl.NewRectangle(rect.X, rect.Y, rect.Width, float32(162)*ease)
}

func (c *InvasiveChat) inputBoxRect(rect rl.Rectangle) rl.Rectangle {
	inH := c.currentInputBarH()
	inputBarY := rect.Y + rect.Height - inH
	if rect.Width < 110 {
		return rl.NewRectangle(rect.X, inputBarY, rect.Width, inH)
	}
	return rl.NewRectangle(rect.X, inputBarY, rect.Width-90, inH)
}

func (c *InvasiveChat) btnDockRect(rect rl.Rectangle) rl.Rectangle {
	inH := c.currentInputBarH()
	inputBarY := rect.Y + rect.Height - inH
	dockY := inputBarY + (inH-40)*0.5
	return rl.NewRectangle(rect.X+rect.Width-86, dockY, 86, 40)
}

func (c *InvasiveChat) inputAreaRect(rect rl.Rectangle) rl.Rectangle {
	box := c.inputBoxRect(rect)
	return rl.NewRectangle(box.X+6, box.Y+5, maxFloat(box.Width-10, 4), box.Height-10)
}

func (c *InvasiveChat) scrollTrackRect(rect rl.Rectangle) (rl.Rectangle, float32) {
	hb := c.histBoxRect(rect)
	histH := hb.Height - 10
	if histH < 0 {
		histH = 0
	}
	track := rl.NewRectangle(hb.X+hb.Width-9, hb.Y+8, 4, maxFloat(histH-6, 1))
	return track, histH
}

func (c *InvasiveChat) histStartY(hb rl.Rectangle, histH float32, lineCount int) float32 {
	const lineH = float32(15)
	totalH := float32(lineCount) * lineH
	startY := hb.Y + 6
	if totalH > histH {
		startY = hb.Y + 6 - (totalH - histH) + c.Scroll.Offset
	}
	return startY
}

func (c *InvasiveChat) histPosAt(mouse rl.Vector2, hb rl.Rectangle, startY float32, lines []chatHistLine) histTextPos {
	if len(lines) == 0 {
		return histTextPos{}
	}
	const lineH = float32(15)
	idx := int((mouse.Y - startY) / lineH)
	if idx < 0 {
		idx = 0
	}
	if idx >= len(lines) {
		idx = len(lines) - 1
	}

	rs := []rune(lines[idx].text)
	relX := mouse.X - (hb.X + 8)
	if relX <= 0 || len(rs) == 0 {
		return histTextPos{line: idx, col: 0}
	}

	lo, hi := 0, len(rs)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if rl.MeasureTextEx(c.Font, string(rs[:mid]), 12, 0.5).X <= relX {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	if lo < len(rs) {
		w0 := rl.MeasureTextEx(c.Font, string(rs[:lo]), 12, 0.5).X
		w1 := rl.MeasureTextEx(c.Font, string(rs[:lo+1]), 12, 0.5).X
		if relX >= (w0+w1)*0.5 {
			lo++
		}
	}
	return histTextPos{line: idx, col: lo}
}

// histSelectionBarRects возвращает геометрию плашки [←] [Спросить ОСМ] [Коп.]
func (c *InvasiveChat) histSelectionBarRects(rect rl.Rectangle, histH float32, lines []chatHistLine) (bar, pinBtn, askBtn, copyBtn rl.Rectangle, ok bool) {
	if !c.Expanded || c.expandAnim < 0.85 || c.histSelDragging || !c.hasHistSelection() || len(lines) == 0 {
		return rl.Rectangle{}, rl.Rectangle{}, rl.Rectangle{}, rl.Rectangle{}, false
	}
	const lineH = float32(15)
	hb := c.histBoxRect(rect)
	startY := c.histStartY(hb, histH, len(lines))
	a, b := c.histSelRange()

	barW := float32(174)
	barH := float32(22)
	selTopY := startY + float32(a.line)*lineH
	selBotY := startY + float32(b.line+1)*lineH

	by := selTopY - barH - 4
	if by < hb.Y+4 {
		by = selBotY + 4
	}
	by = clampValFloat(by, hb.Y+4, maxFloat(hb.Y+4, hb.Y+hb.Height-barH-4))
	bx := clampValFloat(hb.X+(hb.Width-barW)*0.5, hb.X+6, maxFloat(hb.X+6, hb.X+hb.Width-barW-14))

	bar = rl.NewRectangle(bx, by, barW, barH)
	pinBtn = rl.NewRectangle(bx+3, by+2.5, 22, barH-5)
	askBtn = rl.NewRectangle(bx+28, by+2.5, 100, barH-5)
	copyBtn = rl.NewRectangle(bx+131, by+2.5, 40, barH-5)
	return bar, pinBtn, askBtn, copyBtn, true
}

func (c *InvasiveChat) holoPanelRect(chatRect rl.Rectangle) (rl.Rectangle, []string) {
	w := chatRect.Width
	if w < 248 {
		w = 248
	}
	maxTextW := w - 26

	var lines []string
	if c.IsThinking() {
		dots := strings.Repeat(".", int(rl.GetTime()*3)%3+1)
		lines = []string{"ОСМ печатает" + dots}
	} else if len(c.holoFullRunes) > 0 {
		n := int(c.holoVisible)
		if n > len(c.holoFullRunes) {
			n = len(c.holoFullRunes)
		}
		shown := string(c.holoFullRunes[:n])
		if n < len(c.holoFullRunes) {
			shown += "..."
		}
		lines = c.wrapSimpleText(shown, maxTextW, 11.5)
		if len(lines) > 4 {
			lines = lines[len(lines)-4:]
		}
	}

	lineH := float32(14.5)
	panelH := 25.0 + float32(len(lines))*lineH
	if panelH < 42 {
		panelH = 42
	}
	px := chatRect.X + (chatRect.Width-w)*0.5
	if c.HoloScreenW > w+24 {
		px = clampValFloat(px, 12, c.HoloScreenW-w-12)
	}
	py := chatRect.Y - panelH - 12
	if py < 12 {
		py = chatRect.Y + chatRect.Height + 14
	}
	return rl.NewRectangle(px, py, w, panelH), lines
}

// HoloRect возвращает экранный прямоугольник видимой голограммы (для перехвата кликов).
func (c *InvasiveChat) HoloRect(chatRect rl.Rectangle) (rl.Rectangle, bool) {
	if c.Expanded || c.expandAnim > 0.35 || c.holoAlpha <= 0.05 {
		return rl.Rectangle{}, false
	}
	panel, _ := c.holoPanelRect(chatRect)
	return panel, true
}

func (c *InvasiveChat) DrawStandaloneHologram(anchorRect rl.Rectangle) {
	if !c.Expanded && c.expandAnim < 0.25 && c.holoAlpha > 0.02 {
		c.drawHologram(anchorRect)
	}
}

func (c *InvasiveChat) holoCloseRect(panel rl.Rectangle) rl.Rectangle {
	return rl.NewRectangle(panel.X+panel.Width-24, panel.Y+2, 22, 22)
}

func (c *InvasiveChat) stepAnimations(dt float32, rect rl.Rectangle, visible bool) {
	if dt > 0.05 {
		dt = 0.05
	}

	targetExp := float32(0)
	if visible && c.Expanded {
		targetExp = 1.0
	}
	expSpeed := dt * 11.5
	if expSpeed > 1 {
		expSpeed = 1
	}
	c.expandAnim += (targetExp - c.expandAnim) * expSpeed
	if c.expandAnim < 0.005 && targetExp == 0 {
		c.expandAnim = 0
	} else if c.expandAnim > 0.995 && targetExp == 1 {
		c.expandAnim = 1
	}

	targetInH := float32(40)
	if visible && c.Focused && len(c.Editor.Text) > 0 {
		w := rect.Width
		if w < 180 {
			w = 250
		}
		textAreaW := w - 100
		desiredTextH := c.Editor.DesiredHeight(c.Font, textAreaW, 13, 26, 92)
		targetInH = desiredTextH + 14
		if targetInH < 40 {
			targetInH = 40
		}
	}
	inSpeed := dt * 14.0
	if inSpeed > 1 {
		inSpeed = 1
	}
	c.inputAnimH += (targetInH - c.inputAnimH) * inSpeed
	if math.Abs(float64(targetInH-c.inputAnimH)) < 0.3 {
		c.inputAnimH = targetInH
	}
}

func (c *InvasiveChat) stepHologram(dt float32, chatRect rl.Rectangle, visible bool) {
	if !visible || c.Expanded || c.expandAnim > 0.15 || c.holoDismissed {
		c.holoAlpha -= dt * 5.0
		if c.holoAlpha < 0 {
			c.holoAlpha = 0
		}
		if c.holoAlpha > 0.01 {
			c.holoBeam.Update(dt, false, 0.5)
		} else {
			c.holoBeam.Reset()
		}
		return
	}

	now := rl.GetTime()
	if c.holoAlpha > 0.05 {
		panel, _ := c.holoPanelRect(chatRect)
		if rl.CheckCollisionPointRec(uiMousePos(), panel) {
			c.holoHoldUntil = now + 3.0
		}
	}

	speaking := c.IsSpeaking != nil && c.IsSpeaking()
	if speaking {
		c.holoDismissed = false
		c.holoHoldUntil = now + 3.5
	}

	active := c.IsThinking() || speaking
	if len(c.holoFullRunes) > 0 {
		if int(c.holoVisible) < len(c.holoFullRunes) {
			c.holoVisible += dt * 58.0
			if int(c.holoVisible) >= len(c.holoFullRunes) {
				c.holoVisible = float32(len(c.holoFullRunes))
				if c.holoHoldUntil < now+6.0 {
					c.holoHoldUntil = now + 6.0
				}
			}
			active = true
		} else if now < c.holoHoldUntil {
			active = true
		}
	}

	if active {
		c.holoAlpha += dt * 5.5
		if c.holoAlpha > 1 {
			c.holoAlpha = 1
		}
	} else {
		c.holoAlpha -= dt * 3.0
		if c.holoAlpha < 0 {
			c.holoAlpha = 0
		}
	}

	if c.holoAlpha > 0.01 {
		c.holoBeam.Update(dt, c.holoAlpha > 0.08, 0.55)
	} else {
		c.holoBeam.Reset()
	}
}

func (c *InvasiveChat) getWrappedLines(maxW float32) []chatHistLine {
	if len(c.History) == c.cachedCount && maxW == c.cachedWidth && c.cachedLines != nil {
		return c.cachedLines
	}
	c.cachedLines = c.buildWrappedLines(maxW)
	c.cachedCount = len(c.History)
	c.cachedWidth = maxW
	return c.cachedLines
}

func (c *InvasiveChat) handleHistClick(mouse rl.Vector2, pos histTextPos, lines []chatHistLine) {
	now := rl.GetTime()
	dist := math.Hypot(float64(mouse.X-c.histLastClickPos.X), float64(mouse.Y-c.histLastClickPos.Y))
	if now-c.histLastClickTime <= 0.38 && dist <= 8.0 {
		c.histClickStreak++
	} else {
		c.histClickStreak = 1
	}
	c.histLastClickTime = now
	c.histLastClickPos = mouse

	switch {
	case c.histClickStreak >= 3:
		msgIdx := lines[pos.line].msgIdx
		firstLine, lastLine := pos.line, pos.line
		for firstLine > 0 && lines[firstLine-1].msgIdx == msgIdx {
			firstLine--
		}
		for lastLine+1 < len(lines) && lines[lastLine+1].msgIdx == msgIdx {
			lastLine++
		}
		c.histSelAnchor = histTextPos{line: firstLine, col: 0}
		c.histSelCursor = histTextPos{line: lastLine, col: len([]rune(lines[lastLine].text))}
		c.histSelActive = true
		c.histSelDragging = false
		c.histSelWordMode = false
		c.histClickStreak = 0

	case c.histClickStreak == 2:
		rs := []rune(lines[pos.line].text)
		a, b := wordBoundsInRunes(rs, pos.col)
		c.histSelWordA = histTextPos{line: pos.line, col: a}
		c.histSelWordB = histTextPos{line: pos.line, col: b}
		c.histSelAnchor = c.histSelWordA
		c.histSelCursor = c.histSelWordB
		c.histSelActive = a != b
		c.histSelWordMode = a != b
		c.histSelDragging = a != b

	default:
		c.histSelAnchor = pos
		c.histSelCursor = pos
		c.histSelActive = true
		c.histSelWordMode = false
		c.histSelDragging = true
	}
}

func (c *InvasiveChat) Update(rect rl.Rectangle, visible bool) (consumedClick bool) {
	dt := rl.GetFrameTime()
	c.stepAnimations(dt, rect, visible)
	c.stepHologram(dt, rect, visible)

	if !visible || rect.Width < 80 {
		c.Scroll.Dragging = false
		c.clearHistSelection()
		return false
	}

	mouse := uiMousePos()

	// Клик по голограмме в свёрнутом режиме
	if panel, ok := c.HoloRect(rect); ok && rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
		if rl.CheckCollisionPointRec(mouse, panel) {
			if rl.CheckCollisionPointRec(mouse, c.holoCloseRect(panel)) {
				c.holoDismissed = true
			} else {
				c.Expanded = true
				c.Scroll.Offset = 0
				c.Focused = true
			}
			return true
		}
	}

	inBox := c.inputBoxRect(rect)
	dock := c.btnDockRect(rect)
	inputArea := c.inputAreaRect(rect)
	btnMicRect := rl.NewRectangle(dock.X+1, dock.Y+4, 27, 32)
	btnArrowRect := rl.NewRectangle(dock.X+29, dock.Y+4, 27, 32)
	btnSendRect := rl.NewRectangle(dock.X+57, dock.Y+4, 28, 32)

	var lines []chatHistLine
	var histH float32
	if c.Expanded && c.expandAnim > 0.5 {
		hb := c.histBoxRect(rect)
		track, hh := c.scrollTrackRect(rect)
		histH = hh
		lines = c.getWrappedLines(hb.Width - 22)
		totalH := float32(len(lines)) * 15.0
		histArea := rl.NewRectangle(hb.X+4, hb.Y+4, hb.Width-16, histH)

		// ПКМ по пузырьку — открыть стикер на доске
		if rl.IsMouseButtonPressed(rl.MouseButtonRight) && c.OnOpenBubble != nil {
			for _, bh := range c.bubbleHits {
				if rl.CheckCollisionPointRec(mouse, bh.Rect) {
					c.clearHistSelection()
					c.Focused = false
					c.OnOpenBubble(bh.Text)
					return true
				}
			}
		}

		// 1. Клики по всплывающей плашке [←] [Спросить ОСМ] [Коп.]
		if selBar, pinBtn, askBtn, copyBtn, ok := c.histSelectionBarRects(rect, histH, lines); ok {
			if rl.IsMouseButtonPressed(rl.MouseButtonLeft) && rl.CheckCollisionPointRec(mouse, selBar) {
				selTxt := c.selectedHistText(lines)
				switch {
				case rl.CheckCollisionPointRec(mouse, pinBtn):
					if selTxt != "" && c.OnTogglePin != nil {
						if c.OnTogglePin(c.selectedHistSender(lines), selTxt) {
							c.SetStatus("Закреплено в Пины", 2.0)
						} else {
							c.SetStatus("Убрано из Пинов", 2.0)
						}
					}
					c.clearHistSelection()
				case rl.CheckCollisionPointRec(mouse, askBtn):
					if selTxt != "" {
						quote := fmt.Sprintf("«%s» — ", selTxt)
						if len(c.Editor.Text) > 0 {
							c.Editor.Insert("\n" + quote)
						} else {
							c.Editor.SetText(quote)
						}
						c.Focused = true
					}
					c.clearHistSelection()
				case rl.CheckCollisionPointRec(mouse, copyBtn):
					if selTxt != "" {
						SetClipboardTextWin(selTxt)
						c.SetStatus("Скопировано в буфер", 1.8)
					}
					c.clearHistSelection()
				}
				return true
			}
		}

		// 2. Продолжение выделения текста в истории
		if c.histSelDragging {
			if rl.IsMouseButtonDown(rl.MouseButtonLeft) {
				maxScroll := totalH - histH
				if maxScroll < 0 {
					maxScroll = 0
				}
				if mouse.Y < hb.Y+8 && c.Scroll.Offset < maxScroll {
					c.Scroll.Offset = clampValFloat(c.Scroll.Offset+dt*180, 0, maxScroll)
				} else if mouse.Y > hb.Y+hb.Height-8 && c.Scroll.Offset > 0 {
					c.Scroll.Offset = clampValFloat(c.Scroll.Offset-dt*180, 0, maxScroll)
				}
				startY := c.histStartY(hb, histH, len(lines))
				pos := c.histPosAt(mouse, hb, startY, lines)
				if c.histSelWordMode {
					rs := []rune(lines[pos.line].text)
					a, b := wordBoundsInRunes(rs, pos.col)
					wordStart := histTextPos{line: pos.line, col: a}
					wordEnd := histTextPos{line: pos.line, col: b}
					if histPosLess(pos, c.histSelWordA) {
						c.histSelAnchor = c.histSelWordB
						c.histSelCursor = wordStart
					} else if !histPosLess(pos, c.histSelWordB) {
						c.histSelAnchor = c.histSelWordA
						c.histSelCursor = wordEnd
					} else {
						c.histSelAnchor = c.histSelWordA
						c.histSelCursor = c.histSelWordB
					}
				} else {
					c.histSelCursor = pos
				}
				c.histSelActive = true
				return true
			}
			c.histSelDragging = false
			c.histSelWordMode = false
			if c.histSelAnchor == c.histSelCursor {
				c.clearHistSelection()
			}
			return true
		}

		// 3. Ползунок и колесо истории
		inHist := rl.CheckCollisionPointRec(mouse, hb)
		if c.Scroll.Update(track, 6, histH, totalH, inHist) {
			consumedClick = true
		}

		// 4. Клик (1x/2x/3x) в истории сообщений
		if !consumedClick && rl.IsMouseButtonPressed(rl.MouseButtonLeft) && rl.CheckCollisionPointRec(mouse, histArea) && len(lines) > 0 {
			startY := c.histStartY(hb, histH, len(lines))
			pos := c.histPosAt(mouse, hb, startY, lines)
			c.handleHistClick(mouse, pos, lines)
			c.Focused = false
			return true
		}

		// Ctrl+C для выделенного текста истории
		ctrl := rl.IsKeyDown(rl.KeyLeftControl) || rl.IsKeyDown(rl.KeyRightControl)
		if ctrl && rl.IsKeyPressed(rl.KeyC) && c.hasHistSelection() && (!c.Focused || !c.Editor.HasSelection()) {
			if selTxt := c.selectedHistText(lines); selTxt != "" {
				SetClipboardTextWin(selTxt)
				c.SetStatus("Скопировано в буфер", 1.8)
			}
		}
	} else if c.hasHistSelection() {
		c.clearHistSelection()
	}

	inH := c.currentInputBarH()
	isMulti := inH > 44 || (c.Focused && len(c.Editor.Text) > 0) || c.Editor.IsDragging()
	if !consumedClick {
		if isMulti {
			if c.Editor.HandleMouseMultiline(inputArea, c.Font, 13) {
				if rl.IsMouseButtonPressed(rl.MouseButtonLeft) && rl.CheckCollisionPointRec(mouse, inputArea) {
					c.Focused = true
					c.clearHistSelection()
				}
				consumedClick = true
			}
		} else if c.Editor.HandleMouse(inputArea, c.Font, 13) {
			c.Focused = true
			c.clearHistSelection()
			consumedClick = true
		}
	}

	if !consumedClick && rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
		switch {
		case rl.CheckCollisionPointRec(mouse, dock):
			consumedClick = true
			c.clearHistSelection()
			if rl.CheckCollisionPointRec(mouse, btnMicRect) {
				if c.OnMicClick != nil {
					c.OnMicClick()
				}
			} else if rl.CheckCollisionPointRec(mouse, btnArrowRect) {
				c.Expanded = !c.Expanded
				c.Scroll.Offset = 0
			} else if rl.CheckCollisionPointRec(mouse, btnSendRect) {
				c.send()
			}

		case rl.CheckCollisionPointRec(mouse, inBox):
			consumedClick = true
			c.clearHistSelection()
			c.Focused = true

		case c.Expanded && rl.CheckCollisionPointRec(mouse, c.histBoxRect(rect)):
			consumedClick = true
			c.Focused = false
			c.clearHistSelection()

		default:
			c.Focused = false
			c.clearHistSelection()
		}
	}

	if c.Editor.UpdateKeyboard(c.Focused) {
		c.send()
	}

	return consumedClick
}

func (c *InvasiveChat) Send() {
	c.send()
}

func (c *InvasiveChat) SendText(txt string) {
	txt = strings.TrimSpace(txt)
	if txt == "" {
		return
	}
	c.AddMessage("Создатель", txt)
	if c.OnSend != nil {
		c.OnSend(txt)
	}
}

func (c *InvasiveChat) send() {
	txt := strings.TrimSpace(c.Editor.String())
	if txt == "" {
		return
	}
	low := strings.ToLower(txt)
	if c.IsThinking() && low != "выход" && low != "exit" {
		return
	}
	c.Editor.Clear()
	c.SendText(txt)
}

func (c *InvasiveChat) Draw(rect rl.Rectangle) {
	if rect.Width < 4 {
		return
	}

	// 0. Голограмма с лучом поверх свёрнутого чата
	if !c.Expanded && c.expandAnim < 0.25 && c.holoAlpha > 0.02 {
		c.drawHologram(rect)
	}

	mouse := uiMousePos()
	hoveredHint := ""

	// 1. Панель истории (отдельная капсула сверху, плавно выдвигается)
	if c.expandAnim > 0.02 {
		histAlpha := easeOutCubic(c.expandAnim)
		hb := c.histBoxRect(rect)
		if hb.Height >= 6 {
			hRound := clampValFloat(14.0/minFloat(hb.Width, hb.Height), 0.08, 0.35)
			hBG := ColBG
			hBG.A = uint8(255 * histAlpha)
			hBrd := ColBorder
			hBrd.A = uint8(255 * histAlpha)
			rl.DrawRectangleRounded(hb, hRound, 8, hBG)
			rl.DrawRectangleRoundedLinesEx(hb, hRound, 8, 1, hBrd)

			track, histH := c.scrollTrackRect(rect)
			if histH > 6 {
				lines := c.getWrappedLines(hb.Width - 22)
				c.ensurePinSpans()

				lineH := float32(15)
				totalH := float32(len(lines)) * lineH
				maxScroll := totalH - histH
				if maxScroll < 0 {
					maxScroll = 0
				}
				if c.Scroll.Offset > maxScroll {
					c.Scroll.Offset = maxScroll
				}

				startY := c.histStartY(hb, histH, len(lines))
				txtC := ColText
				txtC.A = uint8(255 * histAlpha)
				selCol := colBrightCyan
				selCol.A = uint8(105 * histAlpha)
				hasSel := c.hasHistSelection()
				selA, selB := c.histSelRange()

				firstIdx := int((hb.Y - startY) / lineH)
				if firstIdx < 0 {
					firstIdx = 0
				}
				lastIdx := firstIdx
				for lastIdx < len(lines) {
					ly := startY + float32(lastIdx)*lineH
					if ly > hb.Y+hb.Height {
						break
					}
					lastIdx++
				}

				// Собираем «мыльные пузырики» по видимым строкам
				type bubbleKey struct {
					msgIdx  int
					spanIdx int
				}
				type bubbleBatch struct {
					span    PinHighlightSpan
					segs    []PinBubbleSeg
					hovered bool
				}
				batches := make(map[bubbleKey]*bubbleBatch)
				var batchOrder []bubbleKey

				c.bubbleHits = c.bubbleHits[:0]
				histClipRect := rl.NewRectangle(hb.X+4, hb.Y+4, hb.Width-16, histH)
				inHistClip := rl.CheckCollisionPointRec(mouse, histClipRect)

				for i := firstIdx; i < lastIdx; i++ {
					ln := lines[i]
					ly := startY + float32(i)*lineH
					if ly+lineH < hb.Y {
						continue
					}
					if ln.msgIdx < 0 || ln.msgIdx >= len(c.cachedPinSpans) {
						continue
					}
					spans := c.cachedPinSpans[ln.msgIdx]
					if len(spans) == 0 {
						continue
					}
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
						x1 := hb.X + 8 + rl.MeasureTextEx(c.Font, string(rs[:a]), 12, 0.5).X - 2.5
						x2 := hb.X + 8 + rl.MeasureTextEx(c.Font, string(rs[:b]), 12, 0.5).X + 2.5
						seg := PinBubbleSeg{X1: x1, X2: x2, Y1: ly - 1.5, Y2: ly + lineH - 1.5}
						key := bubbleKey{msgIdx: ln.msgIdx, spanIdx: si}
						bt, exists := batches[key]
						if !exists {
							bt = &bubbleBatch{span: sp}
							batches[key] = bt
							batchOrder = append(batchOrder, key)
						}
						bt.segs = append(bt.segs, seg)
						visSeg := intersectRects(rl.NewRectangle(seg.X1, seg.Y1, seg.X2-seg.X1, seg.Y2-seg.Y1), histClipRect)
						if visSeg.Width > 2 && visSeg.Height > 2 && sp.TargetText != "" {
							c.bubbleHits = append(c.bubbleHits, PinBubbleHit{
								Rect: visSeg,
								Text: sp.TargetText,
							})
						}
						if inHistClip && mouse.X >= seg.X1 && mouse.X <= seg.X2 && mouse.Y >= seg.Y1 && mouse.Y <= seg.Y2 {
							bt.hovered = true
							hoveredHint = sp.HintText()
						}
					}
				}

				uiBeginScissor(int32(hb.X+4), int32(hb.Y+4), int32(hb.Width-16), int32(histH))

				// Проход 1: маркерная заливка + единый сглаженный контур пузыриков
				for _, key := range batchOrder {
					bt := batches[key]
					fill, brd := pinBubbleColors(bt.span, bt.hovered, histAlpha)
					DrawPinBubble(bt.segs, 4.2, 1.1, fill, brd)
				}

				// Проход 2: пользовательское выделение и текст поверх пузыриков
				for i := firstIdx; i < lastIdx; i++ {
					ly := startY + float32(i)*lineH
					if ly+lineH < hb.Y {
						continue
					}

					if hasSel && i >= selA.line && i <= selB.line {
						rs := []rune(lines[i].text)
						sc := 0
						if i == selA.line {
							sc = selA.col
						}
						ec := len(rs)
						if i == selB.line {
							ec = selB.col
						}
						if sc < 0 {
							sc = 0
						}
						if ec > len(rs) {
							ec = len(rs)
						}
						if ec > sc {
							x1 := hb.X + 8 + rl.MeasureTextEx(c.Font, string(rs[:sc]), 12, 0.5).X
							x2 := hb.X + 8 + rl.MeasureTextEx(c.Font, string(rs[:ec]), 12, 0.5).X
							rl.DrawRectangleRec(rl.NewRectangle(x1, ly-1, x2-x1, lineH), selCol)
						}
					}

					rl.DrawTextEx(c.Font, lines[i].text, rl.NewVector2(hb.X+8, ly), 12, 0.5, txtC)
				}
				rl.EndScissorMode()

				c.Scroll.Draw(track, histH, totalH, histAlpha)

				// Всплывающая плашка [←] [Спросить ОСМ] [Коп.]
				if selBar, pinBtn, askBtn, copyBtn, ok := c.histSelectionBarRects(rect, histH, lines); ok {
					bgBar := colInputBG
					bgBar.A = uint8(248 * histAlpha)
					brdBar := colBrightCyan
					brdBar.A = uint8(230 * histAlpha)
					rl.DrawRectangleRounded(selBar, 0.35, 6, bgBar)
					rl.DrawRectangleRoundedLinesEx(selBar, 0.35, 6, 1.1, brdBar)

					selTxt := c.selectedHistText(lines)
					isPinned := c.IsPinned != nil && c.IsPinned(selTxt)
					drawHubBtn(c.Font, pinBtn, "", 9.2, isPinned, false, mouse, histAlpha)
					arrCol := ColText
					if isPinned || rl.CheckCollisionPointRec(mouse, pinBtn) {
						arrCol = rl.White
					}
					arrCol.A = uint8(255 * histAlpha)
					drawLeftArrowIcon(pinBtn.X+pinBtn.Width*0.5, pinBtn.Y+pinBtn.Height*0.5, 4.0, arrCol)

					if rl.CheckCollisionPointRec(mouse, pinBtn) {
						if isPinned {
							hoveredHint = "Убрать выделенное из Пинов"
						} else {
							hoveredHint = "Закрепить выделенное в Пины"
						}
					}

					drawHubBtn(c.Font, askBtn, "Спросить ОСМ", 9.2, true, false, mouse, histAlpha)
					drawHubBtn(c.Font, copyBtn, "Коп.", 9.2, false, false, mouse, histAlpha)
				}

				// Подсказка / статус внутри низа окна истории
				hintMsg := ""
				if rl.GetTime() < c.statusUntil && c.statusText != "" {
					hintMsg = c.statusText
				} else if hoveredHint != "" {
					hintMsg = hoveredHint
				}
				if hintMsg != "" {
					footerH := float32(19)
					footerR := rl.NewRectangle(hb.X+2, hb.Y+hb.Height-footerH-1, hb.Width-4, footerH)
					fBG := ColBG
					fBG.A = uint8(244 * histAlpha)
					rl.DrawRectangleRounded(footerR, 0.25, 6, fBG)

					fLine := ColLine
					fLine.A = uint8(200 * histAlpha)
					rl.DrawLine(int32(hb.X+6), int32(footerR.Y), int32(hb.X+hb.Width-6), int32(footerR.Y), fLine)

					fit := truncateToWidth(c.Font, hintMsg, 9.6, 0.4, footerR.Width-12)
					tw := rl.MeasureTextEx(c.Font, fit, 9.6, 0.4).X
					hCol := colBrightCyan
					hCol.A = uint8(245 * histAlpha)
					rl.DrawTextEx(c.Font, fit, rl.NewVector2(footerR.X+(footerR.Width-tw)*0.5, footerR.Y+(footerH-9.6)*0.5), 9.6, 0.4, hCol)
				}
			}
		}
	}

	// 2. Левая капсула: само текстовое поле (раздвигается независимо от кнопок)
	inBox := c.inputBoxRect(rect)
	inRound := clampValFloat(14.0/minFloat(inBox.Width, inBox.Height), 0.14, 0.4)
	inBrd := ColBorder
	if c.Focused {
		inBrd = colBrightCyan
	}
	rl.DrawRectangleRounded(inBox, inRound, 8, ColBG)
	rl.DrawRectangleRoundedLinesEx(inBox, inRound, 8, 1, inBrd)

	if rect.Width >= 110 {
		ph := c.Placeholders[c.PhIndex]
		if c.IsThinking() {
			dots := strings.Repeat(".", int(rl.GetTime()*3)%3+1)
			ph = "ОСМ думает" + dots
		}
		inputArea := c.inputAreaRect(rect)
		inH := c.currentInputBarH()
		if inH > 44 || (c.Focused && len(c.Editor.Text) > 0) || c.Editor.IsDragging() {
			c.Editor.DrawMultiline(inputArea, c.Font, 13, ph, c.Focused, 1.0)
		} else {
			c.Editor.Draw(inputArea, c.Font, 13, ph, c.Focused, 1.0)
		}

		// 3. Правая капсула: компактный док с кнопками (всегда 40 px по высоте, короткие разделители)
		dock := c.btnDockRect(rect)
		dockAlpha := clamp01f((rect.Width - 110) / 35.0)
		if dockAlpha > 0.02 {
			dBG := ColBG
			dBG.A = uint8(255 * dockAlpha)
			dBrd := ColBorder
			dBrd.A = uint8(255 * dockAlpha)
			dLine := ColLine
			dLine.A = uint8(255 * dockAlpha)

			rl.DrawRectangleRounded(dock, 0.38, 8, dBG)
			rl.DrawRectangleRoundedLinesEx(dock, 0.38, 8, 1, dBrd)

			rl.DrawLine(int32(dock.X+28), int32(dock.Y+12), int32(dock.X+28), int32(dock.Y+28), dLine)
			rl.DrawLine(int32(dock.X+56), int32(dock.Y+12), int32(dock.X+56), int32(dock.Y+28), dLine)

			btnMicRect := rl.NewRectangle(dock.X+1, dock.Y+4, 27, 32)
			btnArrowRect := rl.NewRectangle(dock.X+29, dock.Y+4, 27, 32)
			btnSendRect := rl.NewRectangle(dock.X+57, dock.Y+4, 28, 32)

			mx, my := btnMicRect.X+btnMicRect.Width/2, btnMicRect.Y+btnMicRect.Height/2
			if c.IsMicRecording != nil && c.IsMicRecording() {
				rc := colCloseRed
				rc.A = uint8(255 * dockAlpha)
				rl.DrawCircleV(rl.NewVector2(mx, my), 5.5, rc)
			} else {
				micCol := ColBorder
				if rl.CheckCollisionPointRec(mouse, btnMicRect) {
					micCol = rl.White
				}
				micCol.A = uint8(255 * dockAlpha)
				rl.DrawCircleV(rl.NewVector2(mx, my-1.5), 3.5, micCol)
				rl.DrawLineEx(rl.NewVector2(mx, my+2), rl.NewVector2(mx, my+6), 1.5, micCol)
				rl.DrawLineEx(rl.NewVector2(mx-3, my+6), rl.NewVector2(mx+3, my+6), 1.5, micCol)
			}

			arrowCol := ColBorder
			if rl.CheckCollisionPointRec(mouse, btnArrowRect) {
				arrowCol = rl.White
			}
			arrowCol.A = uint8(255 * dockAlpha)
			ax, ay := btnArrowRect.X+btnArrowRect.Width/2, btnArrowRect.Y+btnArrowRect.Height/2
			ang := float64(c.expandAnim) * math.Pi
			rotPt := func(lx, ly float32) rl.Vector2 {
				ca, sa := float32(math.Cos(ang)), float32(math.Sin(ang))
				return rl.NewVector2(ax+lx*ca-ly*sa, ay+lx*sa+ly*ca)
			}
			rl.DrawTriangle(rotPt(0, -4), rotPt(-5, 3), rotPt(5, 3), arrowCol)

			sendCol := ColBorder
			if c.IsThinking() {
				sendCol = ColMuted
			} else if rl.CheckCollisionPointRec(mouse, btnSendRect) {
				sendCol = rl.White
			}
			sendCol.A = uint8(255 * dockAlpha)
			sx, sy := btnSendRect.X+btnSendRect.Width/2, btnSendRect.Y+btnSendRect.Height/2
			rl.DrawTriangle(rl.NewVector2(sx-5, sy-5), rl.NewVector2(sx-5, sy+5), rl.NewVector2(sx+6, sy), sendCol)
		}
	}
}

func pinBubbleColors(sp PinHighlightSpan, hovered bool, alphaMul float32) (fill, border color.RGBA) {
	var r, g, b uint8
	switch {
	case sp.InPins && sp.OnBoard:
		r, g, b = 56, 189, 248
	case sp.OnBoard:
		r, g, b = 129, 140, 248
	default:
		r, g, b = 14, 165, 233
	}

	fillA := float32(40)
	brdA := float32(175)
	if hovered {
		fillA = 68
		brdA = 245
	}
	return color.RGBA{r, g, b, uint8(fillA * alphaMul)}, color.RGBA{r, g, b, uint8(brdA * alphaMul)}
}

func (c *InvasiveChat) drawHologram(chatRect rl.Rectangle) {
	a := clamp01f(c.holoAlpha * (1.0 - c.expandAnim*3.0))
	if a <= 0.01 {
		return
	}
	panel, lines := c.holoPanelRect(chatRect)

	src := rl.NewVector2(chatRect.X+chatRect.Width*0.5, chatRect.Y)
	if c.hasHoloOrigin {
		src = c.HoloOrigin
	}
	edgeA := rl.NewVector2(panel.X+16, panel.Y+panel.Height)
	edgeB := rl.NewVector2(panel.X+panel.Width-16, panel.Y+panel.Height)
	c.holoBeam.Draw(src, edgeA, edgeB, ColBorder, a*0.78, false)

	pulse := float32(0.85 + 0.15*math.Sin(rl.GetTime()*4.5))
	bg := ColBG
	bg.A = uint8(float32(ColBG.A) * a)
	brd := colBrightCyan
	brd.A = uint8(230 * a * pulse)
	rl.DrawRectangleRounded(panel, 0.14, 8, bg)
	rl.DrawRectangleRoundedLinesEx(panel, 0.14, 8, 1.2, brd)

	hdr := "ОСМ • ГОЛОГРАММА"
	if c.IsThinking() {
		hdr = "ОСМ • ПЕРЕДАЧА..."
	}
	cHdr := colBrightCyan
	cHdr.A = uint8(235 * a)
	rl.DrawTextEx(c.Font, hdr, rl.NewVector2(panel.X+10, panel.Y+6), 9.5, 0.5, cHdr)

	cls := c.holoCloseRect(panel)
	hotCls := rl.CheckCollisionPointRec(uiMousePos(), cls)
	cCls := ColBorder
	if hotCls {
		cCls = colCloseRed
		rl.DrawRectangleRounded(cls, 0.35, 6, color.RGBA{244, 63, 94, uint8(55 * a)})
	}
	cCls.A = uint8(240 * a)
	cx, cy := cls.X+cls.Width*0.5, cls.Y+cls.Height*0.5
	rl.DrawLineEx(rl.NewVector2(cx-4, cy-4), rl.NewVector2(cx+4, cy+4), 1.5, cCls)
	rl.DrawLineEx(rl.NewVector2(cx+4, cy-4), rl.NewVector2(cx-4, cy+4), 1.5, cCls)

	cTxt := ColText
	cTxt.A = uint8(245 * a)
	for i, ln := range lines {
		rl.DrawTextEx(c.Font, ln, rl.NewVector2(panel.X+10, panel.Y+20+float32(i)*14.5), 11.5, 0.5, cTxt)
	}
}

func (c *InvasiveChat) wrapSimpleText(text string, maxW, fontSize float32) []string {
	wrapped := wrapInputRunesFast(c.Font, []rune(text), maxW, fontSize)
	out := make([]string, 0, len(wrapped))
	for _, w := range wrapped {
		if strings.TrimSpace(w.text) != "" {
			out = append(out, w.text)
		}
	}
	return out
}

func (c *InvasiveChat) buildWrappedLines(maxW float32) []chatHistLine {
	var out []chatHistLine
	for idx, m := range c.History {
		clean := sanitizeInputText(m.Text, true)
		full := fmt.Sprintf("[%s] %s: %s", m.Time, m.Sender, clean)
		fullRunes := []rune(full)
		wrapped := wrapInputRunesFast(c.Font, fullRunes, maxW, 12)
		for i, w := range wrapped {
			out = append(out, chatHistLine{
				text:      w.text,
				paraStart: i == 0 || (w.startRune > 0 && fullRunes[w.startRune-1] == '\n'),
				msgIdx:    idx,
				sender:    m.Sender,
				startRune: w.startRune,
				endRune:   w.endRune,
			})
		}
	}
	return out
}

func minFloat(a, b float32) float32 {
	if a < b {
		return a
	}
	return b
}
