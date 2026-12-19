package ui

import (
	"image/color"
	"math"
	"strings"
	"unicode"

	rl "github.com/gen2brain/raylib-go/raylib"
)

const (
	maxTextInputRunes = 16000
	maxUndoStates     = 64

	dragModeNone   = 0
	dragModeSingle = 1
	dragModeMulti  = 2
)

type wrappedInputLine struct {
	text      string
	startRune int
	endRune   int
}

type textSnapshot struct {
	text      []rune
	cursor    int
	selAnchor int
}

type mlScrollGeom struct {
	hasScroll bool
	trackX    float32
	trackTop  float32
	trackH    float32
	thumbY    float32
	thumbH    float32
	hitRect   rl.Rectangle
	thumbRect rl.Rectangle
	maxScr    float32
}

// --- Текстовое поле с полным набором хоткеев, Undo/Redo, 2x/3x-кликом и многострочностью ---

type TextInput struct {
	Text        []rune
	Cursor      int
	SelAnchor   int // -1, если выделения нет
	ScrollX     float32
	ScrollY     float32
	Masked      bool
	Multiline   bool
	draggingSel bool
	blinkReset  float64

	mlLines        []wrappedInputLine
	mlWidth        float32
	mlFontSize     float32
	mlDirty        bool
	scrollToCursor bool
	mlScrollDrag   bool
	mlScrollGrabY  float32
	mlScrollHover  bool

	undoStack    []textSnapshot
	redoStack    []textSnapshot
	lastEditKind int // 1 = набор, 2 = удаление, 3 = прочее
	lastEditTime float64

	lastClickTime float64
	lastClickPos  rl.Vector2
	clickStreak   int

	dragMode      int
	dragStartPos  rl.Vector2
	dragAnchorIdx int
	dragMoved     bool
	wordDragMode  bool
	wordAnchorA   int
	wordAnchorB   int
}

func NewTextInput() *TextInput {
	return &TextInput{SelAnchor: -1, mlDirty: true}
}

func sanitizeInputText(s string, multiline bool) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\t", "  ")
	if !multiline {
		s = strings.ReplaceAll(s, "\n", " ")
	}
	return s
}

func (t *TextInput) String() string {
	return string(t.Text)
}

func (t *TextInput) CancelDrag() {
	t.draggingSel = false
	t.wordDragMode = false
	t.dragMoved = false
	t.dragMode = dragModeNone
}

func (t *TextInput) Clear() {
	t.Text = t.Text[:0]
	t.Cursor = 0
	t.SelAnchor = -1
	t.ScrollX = 0
	t.ScrollY = 0
	t.CancelDrag()
	t.mlScrollDrag = false
	t.mlDirty = true
	t.undoStack = nil
	t.redoStack = nil
	t.lastEditKind = 0
}

func (t *TextInput) SetText(s string) {
	s = sanitizeInputText(s, t.Multiline)
	rs := []rune(s)
	if len(rs) > maxTextInputRunes {
		rs = rs[:maxTextInputRunes]
	}
	t.Text = rs
	t.Cursor = len(t.Text)
	t.SelAnchor = -1
	t.ScrollX = 0
	t.ScrollY = 0
	t.CancelDrag()
	t.mlScrollDrag = false
	t.mlDirty = true
	t.scrollToCursor = true
	t.undoStack = nil
	t.redoStack = nil
	t.lastEditKind = 0
}

func (t *TextInput) makeSnapshot() textSnapshot {
	cp := make([]rune, len(t.Text))
	copy(cp, t.Text)
	return textSnapshot{
		text:      cp,
		cursor:    t.Cursor,
		selAnchor: t.SelAnchor,
	}
}

func (t *TextInput) pushUndo(kind int) {
	now := rl.GetTime()
	if (kind == 1 || kind == 2) && kind == t.lastEditKind && now-t.lastEditTime < 0.65 && len(t.undoStack) > 0 {
		t.lastEditTime = now
		return
	}
	t.undoStack = append(t.undoStack, t.makeSnapshot())
	if len(t.undoStack) > maxUndoStates {
		t.undoStack = t.undoStack[len(t.undoStack)-maxUndoStates:]
	}
	t.redoStack = t.redoStack[:0]
	t.lastEditKind = kind
	t.lastEditTime = now
}

func (t *TextInput) Undo() {
	if len(t.undoStack) == 0 {
		return
	}
	t.redoStack = append(t.redoStack, t.makeSnapshot())
	if len(t.redoStack) > maxUndoStates {
		t.redoStack = t.redoStack[len(t.redoStack)-maxUndoStates:]
	}
	snap := t.undoStack[len(t.undoStack)-1]
	t.undoStack = t.undoStack[:len(t.undoStack)-1]

	t.Text = snap.text
	t.Cursor = snap.cursor
	t.SelAnchor = snap.selAnchor
	t.clampCursor()
	t.mlDirty = true
	t.scrollToCursor = true
	t.lastEditKind = 0
	t.blinkReset = rl.GetTime()
}

func (t *TextInput) Redo() {
	if len(t.redoStack) == 0 {
		return
	}
	t.undoStack = append(t.undoStack, t.makeSnapshot())
	if len(t.undoStack) > maxUndoStates {
		t.undoStack = t.undoStack[len(t.undoStack)-maxUndoStates:]
	}
	snap := t.redoStack[len(t.redoStack)-1]
	t.redoStack = t.redoStack[:len(t.redoStack)-1]

	t.Text = snap.text
	t.Cursor = snap.cursor
	t.SelAnchor = snap.selAnchor
	t.clampCursor()
	t.mlDirty = true
	t.scrollToCursor = true
	t.lastEditKind = 0
	t.blinkReset = rl.GetTime()
}

func (t *TextInput) displayString(n int) string {
	if n > len(t.Text) {
		n = len(t.Text)
	}
	if n <= 0 {
		return ""
	}
	if t.Masked {
		return strings.Repeat("*", n)
	}
	return string(t.Text[:n])
}

func (t *TextInput) displayRange(a, b int) string {
	if a < 0 {
		a = 0
	}
	if b > len(t.Text) {
		b = len(t.Text)
	}
	if b <= a {
		return ""
	}
	if t.Masked {
		return strings.Repeat("*", b-a)
	}
	return string(t.Text[a:b])
}

func (t *TextInput) IsDragging() bool {
	return t.draggingSel || t.mlScrollDrag
}

func (t *TextInput) HasSelection() bool {
	return t.SelAnchor >= 0 && t.SelAnchor != t.Cursor
}

func (t *TextInput) SelectionRange() (int, int) {
	if !t.HasSelection() {
		return t.Cursor, t.Cursor
	}
	if t.SelAnchor < t.Cursor {
		return t.SelAnchor, t.Cursor
	}
	return t.Cursor, t.SelAnchor
}

func (t *TextInput) SelectAll() {
	if len(t.Text) == 0 {
		return
	}
	t.SelAnchor = 0
	t.Cursor = len(t.Text)
	t.blinkReset = rl.GetTime()
}

func (t *TextInput) clampCursor() {
	if t.Cursor < 0 {
		t.Cursor = 0
	}
	if t.Cursor > len(t.Text) {
		t.Cursor = len(t.Text)
	}
	if t.SelAnchor > len(t.Text) {
		t.SelAnchor = len(t.Text)
	}
	if t.SelAnchor == t.Cursor {
		t.SelAnchor = -1
	}
}

func (t *TextInput) deleteSelectionRaw() bool {
	if !t.HasSelection() {
		return false
	}
	a, b := t.SelectionRange()
	t.Text = append(t.Text[:a], t.Text[b:]...)
	t.Cursor = a
	t.SelAnchor = -1
	t.mlDirty = true
	t.scrollToCursor = true
	return true
}

func (t *TextInput) DeleteSelection() bool {
	if !t.HasSelection() {
		return false
	}
	t.pushUndo(3)
	return t.deleteSelectionRaw()
}

func (t *TextInput) Insert(s string) {
	s = sanitizeInputText(s, t.Multiline)
	rs := []rune(s)
	if len(rs) == 0 {
		return
	}

	kind := 1
	if len(rs) > 1 || t.HasSelection() || rs[0] == '\n' || rs[0] == ' ' {
		kind = 3
	}
	t.pushUndo(kind)
	t.deleteSelectionRaw()

	avail := maxTextInputRunes - len(t.Text)
	if avail <= 0 {
		return
	}
	if len(rs) > avail {
		rs = rs[:avail]
	}
	out := make([]rune, 0, len(t.Text)+len(rs))
	out = append(out, t.Text[:t.Cursor]...)
	out = append(out, rs...)
	out = append(out, t.Text[t.Cursor:]...)
	t.Text = out
	t.Cursor += len(rs)
	t.mlDirty = true
	t.scrollToCursor = true
	t.blinkReset = rl.GetTime()
}

func (t *TextInput) copySelection() {
	if !t.HasSelection() {
		return
	}
	a, b := t.SelectionRange()
	SetClipboardTextWin(string(t.Text[a:b]))
}

func (t *TextInput) cutSelection() {
	if !t.HasSelection() {
		return
	}
	t.copySelection()
	t.DeleteSelection()
	t.blinkReset = rl.GetTime()
}

func (t *TextInput) pasteClipboard() {
	txt, _, _, ok := ReadClipboardWin()
	if !ok || txt == "" {
		txt = rl.GetClipboardText()
	}
	if txt != "" {
		t.Insert(txt)
	}
}

func (t *TextInput) moveCursor(newPos int, extendSel bool) {
	if extendSel {
		if t.SelAnchor < 0 {
			t.SelAnchor = t.Cursor
		}
	} else {
		t.SelAnchor = -1
	}
	t.Cursor = newPos
	t.clampCursor()
	t.scrollToCursor = true
	t.blinkReset = rl.GetTime()
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
}

func runeCategory(r rune) int {
	switch {
	case isWordRune(r):
		return 1
	case r == ' ' || r == '\t':
		return 2
	case r == '\n':
		return 3
	default:
		return 4
	}
}

func wordBoundsInRunes(rs []rune, idx int) (int, int) {
	n := len(rs)
	if n == 0 {
		return 0, 0
	}
	if idx >= n {
		idx = n - 1
	}
	if idx < 0 {
		idx = 0
	}
	if rs[idx] == '\n' && idx > 0 {
		idx--
	}
	cat := runeCategory(rs[idx])
	start := idx
	for start > 0 && runeCategory(rs[start-1]) == cat {
		start--
	}
	end := idx + 1
	for end < n && runeCategory(rs[end]) == cat {
		end++
	}
	return start, end
}

func (t *TextInput) handleClickGesture(mouse rl.Vector2, idx int, mode int) {
	now := rl.GetTime()
	dist := math.Hypot(float64(mouse.X-t.lastClickPos.X), float64(mouse.Y-t.lastClickPos.Y))
	if now-t.lastClickTime <= 0.38 && dist <= 8.0 {
		t.clickStreak++
	} else {
		t.clickStreak = 1
	}
	t.lastClickTime = now
	t.lastClickPos = mouse

	shift := rl.IsKeyDown(rl.KeyLeftShift) || rl.IsKeyDown(rl.KeyRightShift)
	switch {
	case t.clickStreak >= 3:
		t.SelectAll()
		t.CancelDrag()
		t.clickStreak = 0

	case t.clickStreak == 2:
		a, b := wordBoundsInRunes(t.Text, idx)
		t.SelAnchor = a
		t.Cursor = b
		t.wordAnchorA = a
		t.wordAnchorB = b
		t.wordDragMode = a != b
		t.draggingSel = a != b
		t.dragMoved = true
		t.dragMode = mode
		t.dragStartPos = mouse
		t.clampCursor()
		t.blinkReset = rl.GetTime()

	default:
		t.wordDragMode = false
		if shift {
			if t.SelAnchor < 0 {
				t.SelAnchor = t.Cursor
			}
			t.dragAnchorIdx = t.SelAnchor
			t.Cursor = idx
			t.clampCursor()
			t.dragMoved = true
		} else {
			t.SelAnchor = -1
			t.Cursor = idx
			t.clampCursor()
			t.dragAnchorIdx = t.Cursor
			t.dragMoved = false
		}
		t.dragStartPos = mouse
		t.dragMode = mode
		t.draggingSel = true
		t.blinkReset = rl.GetTime()
	}
}

func (t *TextInput) updateDragSelection(idx int) {
	if len(t.Text) == 0 {
		return
	}
	if t.wordDragMode {
		a, b := wordBoundsInRunes(t.Text, idx)
		if idx < t.wordAnchorA {
			t.SelAnchor = t.wordAnchorB
			t.Cursor = a
		} else if idx >= t.wordAnchorB {
			t.SelAnchor = t.wordAnchorA
			t.Cursor = b
		} else {
			t.SelAnchor = t.wordAnchorA
			t.Cursor = t.wordAnchorB
		}
		t.clampCursor()
		t.blinkReset = rl.GetTime()
		return
	}
	t.SelAnchor = t.dragAnchorIdx
	t.Cursor = idx
	t.clampCursor()
	t.blinkReset = rl.GetTime()
}

func (t *TextInput) prevWordPos(from int) int {
	i := from
	for i > 0 && !isWordRune(t.Text[i-1]) {
		i--
	}
	for i > 0 && isWordRune(t.Text[i-1]) {
		i--
	}
	return i
}

func (t *TextInput) nextWordPos(from int) int {
	n := len(t.Text)
	i := from
	for i < n && isWordRune(t.Text[i]) {
		i++
	}
	for i < n && !isWordRune(t.Text[i]) {
		i++
	}
	return i
}

func (t *TextInput) prevParagraphPos(from int) int {
	i := from
	for i > 0 && t.Text[i-1] == '\n' {
		i--
	}
	for i > 0 && t.Text[i-1] != '\n' {
		i--
	}
	return i
}

func (t *TextInput) nextParagraphPos(from int) int {
	n := len(t.Text)
	i := from
	for i < n && t.Text[i] != '\n' {
		i++
	}
	for i < n && t.Text[i] == '\n' {
		i++
	}
	return i
}

func (t *TextInput) currentLineBounds() (int, int) {
	if t.Multiline && len(t.mlLines) > 0 {
		for _, ln := range t.mlLines {
			if t.Cursor >= ln.startRune && t.Cursor <= ln.endRune {
				return ln.startRune, ln.endRune
			}
		}
		last := t.mlLines[len(t.mlLines)-1]
		return last.startRune, last.endRune
	}
	start := t.Cursor
	for start > 0 && t.Text[start-1] != '\n' {
		start--
	}
	end := t.Cursor
	for end < len(t.Text) && t.Text[end] != '\n' {
		end++
	}
	return start, end
}

func (t *TextInput) measurePrefix(idx int, font rl.Font, fontSize float32) float32 {
	if idx <= 0 {
		return 0
	}
	if idx > len(t.Text) {
		idx = len(t.Text)
	}
	return rl.MeasureTextEx(font, t.displayString(idx), fontSize, 0.5).X
}

func (t *TextInput) indexFromX(mouseX float32, area rl.Rectangle, font rl.Font, fontSize float32) int {
	relX := mouseX - (area.X + 4 - t.ScrollX)
	if relX <= 0 || len(t.Text) == 0 {
		return 0
	}
	n := len(t.Text)
	if relX >= t.measurePrefix(n, font, fontSize) {
		return n
	}

	lo, hi := 0, n
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if t.measurePrefix(mid, font, fontSize) <= relX {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	if lo < n {
		w0 := t.measurePrefix(lo, font, fontSize)
		w1 := t.measurePrefix(lo+1, font, fontSize)
		if relX >= (w0+w1)*0.5 {
			return lo + 1
		}
	}
	return lo
}

// HandleMouse обрабатывает клик, 2x/3x-клик и выделение текста мышью в однострочной зоне ввода
func (t *TextInput) HandleMouse(area rl.Rectangle, font rl.Font, fontSize float32) (clicked bool) {
	mouse := uiMousePos()
	if rl.IsMouseButtonPressed(rl.MouseButtonLeft) && rl.CheckCollisionPointRec(mouse, area) {
		idx := t.indexFromX(mouse.X, area, font, fontSize)
		t.handleClickGesture(mouse, idx, dragModeSingle)
		return true
	}

	if t.draggingSel {
		if t.dragMode != dragModeSingle {
			if !rl.IsMouseButtonDown(rl.MouseButtonLeft) {
				t.CancelDrag()
				t.clickStreak = 0
			}
			return true
		}
		if rl.IsMouseButtonDown(rl.MouseButtonLeft) {
			if !t.wordDragMode && !t.dragMoved {
				if math.Hypot(float64(mouse.X-t.dragStartPos.X), float64(mouse.Y-t.dragStartPos.Y)) < 4.0 {
					return true
				}
				t.dragMoved = true
			}
			dt := rl.GetFrameTime()
			if dt > 0.05 {
				dt = 0.05
			}
			if mouse.X < area.X+4 && t.ScrollX > 0 {
				t.ScrollX = maxFloat(0, t.ScrollX-dt*260)
			} else if mouse.X > area.X+area.Width-4 {
				t.ScrollX += dt * 260
			}
			idx := t.indexFromX(mouse.X, area, font, fontSize)
			t.updateDragSelection(idx)
			return true
		}
		t.CancelDrag()
	}
	return false
}

// UpdateKeyboard обрабатывает ввод символов и все стандартные горячие клавиши редактирования
func (t *TextInput) UpdateKeyboard(focused bool) (submitted bool) {
	if !focused {
		return false
	}

	ctrl := rl.IsKeyDown(rl.KeyLeftControl) || rl.IsKeyDown(rl.KeyRightControl)
	shift := rl.IsKeyDown(rl.KeyLeftShift) || rl.IsKeyDown(rl.KeyRightShift)
	alt := rl.IsKeyDown(rl.KeyLeftAlt) || rl.IsKeyDown(rl.KeyRightAlt)

	// Ctrl+A / C / X / V / Z / Y и Ctrl+Insert
	if ctrl && !alt {
		switch {
		case rl.IsKeyPressed(rl.KeyA):
			t.SelectAll()

		case rl.IsKeyPressed(rl.KeyC), rl.IsKeyPressed(rl.KeyInsert):
			t.copySelection()

		case rl.IsKeyPressed(rl.KeyX):
			t.cutSelection()

		case rl.IsKeyPressed(rl.KeyV):
			t.pasteClipboard()

		case rl.IsKeyPressed(rl.KeyZ) || rl.IsKeyPressedRepeat(rl.KeyZ):
			if shift {
				t.Redo()
			} else {
				t.Undo()
			}

		case rl.IsKeyPressed(rl.KeyY) || rl.IsKeyPressedRepeat(rl.KeyY):
			t.Redo()
		}
	}

	// Классические Windows-хоткеи: Shift+Insert (вставить), Shift+Delete (вырезать)
	if !ctrl && !alt && shift {
		if rl.IsKeyPressed(rl.KeyInsert) {
			t.pasteClipboard()
		}
		if rl.IsKeyPressed(rl.KeyDelete) && t.HasSelection() {
			t.cutSelection()
		}
	}

	// Навигация стрелками, Home, End, PageUp, PageDown (с поддержкой Shift и Ctrl)
	if rl.IsKeyPressed(rl.KeyLeft) || rl.IsKeyPressedRepeat(rl.KeyLeft) {
		if !shift && t.HasSelection() && !ctrl {
			a, _ := t.SelectionRange()
			t.moveCursor(a, false)
		} else if ctrl {
			t.moveCursor(t.prevWordPos(t.Cursor), shift)
		} else {
			t.moveCursor(t.Cursor-1, shift)
		}
	}

	if rl.IsKeyPressed(rl.KeyRight) || rl.IsKeyPressedRepeat(rl.KeyRight) {
		if !shift && t.HasSelection() && !ctrl {
			_, b := t.SelectionRange()
			t.moveCursor(b, false)
		} else if ctrl {
			t.moveCursor(t.nextWordPos(t.Cursor), shift)
		} else {
			t.moveCursor(t.Cursor+1, shift)
		}
	}

	if t.Multiline {
		if rl.IsKeyPressed(rl.KeyUp) || rl.IsKeyPressedRepeat(rl.KeyUp) {
			if ctrl {
				t.moveCursor(t.prevParagraphPos(t.Cursor), shift)
			} else if len(t.mlLines) > 1 {
				t.moveCursorVertical(-1, shift)
			} else {
				t.moveCursor(0, shift)
			}
		}
		if rl.IsKeyPressed(rl.KeyDown) || rl.IsKeyPressedRepeat(rl.KeyDown) {
			if ctrl {
				t.moveCursor(t.nextParagraphPos(t.Cursor), shift)
			} else if len(t.mlLines) > 1 {
				t.moveCursorVertical(1, shift)
			} else {
				t.moveCursor(len(t.Text), shift)
			}
		}
		if len(t.mlLines) > 1 {
			if rl.IsKeyPressed(rl.KeyPageUp) || rl.IsKeyPressedRepeat(rl.KeyPageUp) {
				t.moveCursorVertical(-4, shift)
			}
			if rl.IsKeyPressed(rl.KeyPageDown) || rl.IsKeyPressedRepeat(rl.KeyPageDown) {
				t.moveCursorVertical(4, shift)
			}
		}
	}

	if rl.IsKeyPressed(rl.KeyHome) {
		if ctrl || !t.Multiline {
			t.moveCursor(0, shift)
		} else {
			lineStart, _ := t.currentLineBounds()
			t.moveCursor(lineStart, shift)
		}
	}
	if rl.IsKeyPressed(rl.KeyEnd) {
		if ctrl || !t.Multiline {
			t.moveCursor(len(t.Text), shift)
		} else {
			_, lineEnd := t.currentLineBounds()
			t.moveCursor(lineEnd, shift)
		}
	}

	// Backspace / Ctrl+Backspace / Ctrl+Shift+Backspace (до начала строки)
	if rl.IsKeyPressed(rl.KeyBackspace) || rl.IsKeyPressedRepeat(rl.KeyBackspace) {
		if t.HasSelection() {
			t.DeleteSelection()
		} else if t.Cursor > 0 {
			from := t.Cursor - 1
			kind := 2
			if ctrl && shift {
				from, _ = t.currentLineBounds()
				kind = 3
			} else if ctrl {
				from = t.prevWordPos(t.Cursor)
				kind = 3
			}
			if from < t.Cursor {
				t.pushUndo(kind)
				t.Text = append(t.Text[:from], t.Text[t.Cursor:]...)
				t.Cursor = from
				t.mlDirty = true
				t.scrollToCursor = true
			}
		}
		t.blinkReset = rl.GetTime()
	}

	// Delete / Ctrl+Delete / Ctrl+Shift+Delete (до конца строки)
	if (rl.IsKeyPressed(rl.KeyDelete) || rl.IsKeyPressedRepeat(rl.KeyDelete)) && !(shift && !ctrl) {
		if t.HasSelection() {
			t.DeleteSelection()
		} else if t.Cursor < len(t.Text) {
			to := t.Cursor + 1
			kind := 2
			if ctrl && shift {
				_, to = t.currentLineBounds()
				kind = 3
			} else if ctrl {
				to = t.nextWordPos(t.Cursor)
				kind = 3
			}
			if to > t.Cursor {
				t.pushUndo(kind)
				t.Text = append(t.Text[:t.Cursor], t.Text[to:]...)
				t.mlDirty = true
				t.scrollToCursor = true
			}
		}
		t.blinkReset = rl.GetTime()
	}

	// Ввод символов (всегда вычитываем очередь, игнорируя управляющие комбинации с Ctrl)
	for {
		r := rl.GetCharPressed()
		if r == 0 {
			break
		}
		if (!ctrl || alt) && r >= 32 {
			t.Insert(string(rune(r)))
		}
	}

	if rl.IsKeyPressed(rl.KeyEnter) || rl.IsKeyPressed(rl.KeyKpEnter) {
		if t.Multiline && shift {
			t.Insert("\n")
			return false
		}
		return true
	}
	return false
}

func (t *TextInput) moveCursorVertical(dir int, extendSel bool) {
	if len(t.mlLines) == 0 {
		return
	}
	curLine := len(t.mlLines) - 1
	for i, ln := range t.mlLines {
		if t.Cursor >= ln.startRune && t.Cursor <= ln.endRune {
			curLine = i
			break
		}
	}
	targetLine := curLine + dir
	if targetLine < 0 {
		t.moveCursor(0, extendSel)
		return
	}
	if targetLine >= len(t.mlLines) {
		t.moveCursor(len(t.Text), extendSel)
		return
	}
	colOffset := t.Cursor - t.mlLines[curLine].startRune
	dst := t.mlLines[targetLine]
	dstLen := dst.endRune - dst.startRune
	if colOffset > dstLen {
		colOffset = dstLen
	}
	t.moveCursor(dst.startRune+colOffset, extendSel)
}

func (t *TextInput) Draw(area rl.Rectangle, font rl.Font, fontSize float32, placeholder string, focused bool, alphaMul float32) {
	if area.Width < 10 {
		return
	}
	t.clampCursor()

	padX := float32(4)
	viewW := area.Width - padX*2 - 2
	cursorX := t.measurePrefix(t.Cursor, font, fontSize)

	if cursorX-t.ScrollX > viewW {
		t.ScrollX = cursorX - viewW
	}
	if cursorX-t.ScrollX < 0 {
		t.ScrollX = cursorX
	}
	if t.ScrollX > 0 {
		totalW := t.measurePrefix(len(t.Text), font, fontSize)
		maxScrollX := totalW - viewW
		if maxScrollX < 0 {
			maxScrollX = 0
		}
		if t.ScrollX > maxScrollX {
			t.ScrollX = maxScrollX
		}
	}
	if t.ScrollX < 0 {
		t.ScrollX = 0
	}

	uiBeginScissor(int32(area.X), int32(area.Y), int32(area.Width), int32(area.Height))
	defer rl.EndScissorMode()

	drawX := area.X + padX - t.ScrollX
	textY := area.Y + (area.Height-fontSize)*0.5

	if len(t.Text) == 0 {
		mCol := ColMuted
		mCol.A = uint8(float32(mCol.A) * alphaMul)
		rl.DrawTextEx(font, placeholder, rl.NewVector2(area.X+padX, textY), fontSize, 0.5, mCol)
	} else {
		visStart := 0
		if t.ScrollX > 0 {
			lo, hi := 0, len(t.Text)
			for lo < hi {
				mid := (lo + hi + 1) / 2
				if t.measurePrefix(mid, font, fontSize) <= t.ScrollX {
					lo = mid
				} else {
					hi = mid - 1
				}
			}
			visStart = lo
		}

		visEnd := len(t.Text)
		rightEdge := t.ScrollX + viewW + 14
		if visStart < len(t.Text) && t.measurePrefix(len(t.Text), font, fontSize) > rightEdge {
			lo, hi := visStart+1, len(t.Text)
			for lo < hi {
				mid := (lo + hi) / 2
				if t.measurePrefix(mid, font, fontSize) >= rightEdge {
					hi = mid
				} else {
					lo = mid + 1
				}
			}
			visEnd = lo
		}

		if t.HasSelection() {
			a, b := t.SelectionRange()
			if a < visStart {
				a = visStart
			}
			if b > visEnd {
				b = visEnd
			}
			if b > a {
				x1 := drawX + t.measurePrefix(a, font, fontSize)
				x2 := drawX + t.measurePrefix(b, font, fontSize)
				selCol := color.RGBA{56, 189, 248, uint8(105 * alphaMul)}
				rl.DrawRectangleRec(rl.NewRectangle(x1, textY-2, x2-x1, fontSize+4), selCol)
			}
		}

		startOffX := t.measurePrefix(visStart, font, fontSize)
		tCol := ColBorder
		tCol.A = uint8(255 * alphaMul)
		rl.DrawTextEx(font, t.displayRange(visStart, visEnd), rl.NewVector2(drawX+startOffX, textY), fontSize, 0.5, tCol)
	}

	if focused {
		elapsed := rl.GetTime() - t.blinkReset
		if elapsed < 0.45 || int(elapsed*2)%2 == 0 {
			cx := drawX + cursorX
			cCol := colBrightCyan
			cCol.A = uint8(255 * alphaMul)
			rl.DrawLineEx(
				rl.NewVector2(cx, textY-1),
				rl.NewVector2(cx, textY+fontSize+1),
				1.5,
				cCol,
			)
		}
	}
}

// --- Многострочный режим с автовысотой, скроллом колесом и перетаскиваемым ползунком ---

func (t *TextInput) mlTextMaxW(areaW float32) float32 {
	w := areaW - 16
	if w < 24 {
		w = 24
	}
	return w
}

func (t *TextInput) mlContentTopY(area rl.Rectangle, fontSize float32) float32 {
	const padY = float32(4)
	if len(t.mlLines) <= 1 && area.Height > fontSize+padY*2 {
		return area.Y + (area.Height-fontSize)*0.5
	}
	return area.Y + padY
}

func (t *TextInput) ensureMultilineCache(font rl.Font, maxW, fontSize float32) {
	if maxW < 24 {
		maxW = 24
	}
	if !t.mlDirty && t.mlLines != nil &&
		math.Abs(float64(t.mlWidth-maxW)) < 0.5 &&
		math.Abs(float64(t.mlFontSize-fontSize)) < 0.1 {
		return
	}
	t.mlLines = wrapInputRunesFast(font, t.Text, maxW, fontSize)
	t.mlWidth = maxW
	t.mlFontSize = fontSize
	t.mlDirty = false
}

func (t *TextInput) DesiredHeight(font rl.Font, width, fontSize, minH, maxH float32) float32 {
	if len(t.Text) == 0 {
		return minH
	}
	t.ensureMultilineCache(font, t.mlTextMaxW(width), fontSize)
	lineH := fontSize * 1.24
	h := float32(len(t.mlLines))*lineH + 10
	if h < minH {
		h = minH
	}
	if h > maxH {
		h = maxH
	}
	return h
}

func (t *TextInput) mlScrollbarGeom(area rl.Rectangle, fontSize float32) mlScrollGeom {
	padY := float32(4)
	viewH := area.Height - padY*2
	lineH := fontSize * 1.24
	totalH := float32(len(t.mlLines)) * lineH
	maxScr := totalH - viewH
	if maxScr <= 1 || viewH < 14 {
		return mlScrollGeom{}
	}

	trackTop := area.Y + padY
	trackH := viewH
	thumbH := trackH * (viewH / totalH)
	if thumbH < 18 {
		thumbH = 18
	}
	if thumbH > trackH {
		thumbH = trackH
	}
	ratio := clamp01f(t.ScrollY / maxScr)
	thumbY := trackTop + (trackH-thumbH)*ratio
	trackX := area.X + area.Width - 5

	return mlScrollGeom{
		hasScroll: true,
		trackX:    trackX,
		trackTop:  trackTop,
		trackH:    trackH,
		thumbY:    thumbY,
		thumbH:    thumbH,
		hitRect:   rl.NewRectangle(trackX-7, trackTop-2, 13, trackH+4),
		thumbRect: rl.NewRectangle(trackX-7, thumbY-2, 13, thumbH+4),
		maxScr:    maxScr,
	}
}

func (t *TextInput) multilineIndexAt(mouse rl.Vector2, area rl.Rectangle, font rl.Font, fontSize float32) int {
	t.ensureMultilineCache(font, t.mlTextMaxW(area.Width), fontSize)
	if len(t.mlLines) == 0 {
		return 0
	}
	lineH := fontSize * 1.24
	topY := t.mlContentTopY(area, fontSize)
	relY := mouse.Y - (topY - t.ScrollY)
	lineIdx := int(math.Floor(float64(relY / lineH)))
	if lineIdx < 0 {
		lineIdx = 0
	}
	if lineIdx >= len(t.mlLines) {
		lineIdx = len(t.mlLines) - 1
	}

	ln := t.mlLines[lineIdx]
	lineRunes := []rune(ln.text)
	if len(lineRunes) == 0 {
		return ln.startRune
	}

	relX := mouse.X - (area.X + 4)
	if relX <= 0 {
		return ln.startRune
	}

	lo, hi := 0, len(lineRunes)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		w := rl.MeasureTextEx(font, string(lineRunes[:mid]), fontSize, 0.5).X
		if w <= relX {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	if lo < len(lineRunes) {
		w0 := rl.MeasureTextEx(font, string(lineRunes[:lo]), fontSize, 0.5).X
		w1 := rl.MeasureTextEx(font, string(lineRunes[:lo+1]), fontSize, 0.5).X
		if relX >= (w0+w1)*0.5 {
			lo++
		}
	}
	return ln.startRune + lo
}

func (t *TextInput) HandleMouseMultiline(area rl.Rectangle, font rl.Font, fontSize float32) (consumed bool) {
	mouse := uiMousePos()
	t.ensureMultilineCache(font, t.mlTextMaxW(area.Width), fontSize)
	lineH := fontSize * 1.24
	sg := t.mlScrollbarGeom(area, fontSize)

	// 1. Активное перетаскивание ползунка
	if t.mlScrollDrag {
		if rl.IsMouseButtonDown(rl.MouseButtonLeft) {
			if sg.hasScroll && sg.trackH > sg.thumbH {
				ratio := clamp01f((mouse.Y - t.mlScrollGrabY - sg.trackTop) / (sg.trackH - sg.thumbH))
				t.ScrollY = ratio * sg.maxScr
				t.scrollToCursor = false
			}
			return true
		}
		t.mlScrollDrag = false
		return true
	}

	t.mlScrollHover = sg.hasScroll && rl.CheckCollisionPointRec(mouse, sg.hitRect)

	// 2. Прокрутка колесом мыши
	if sg.hasScroll && rl.CheckCollisionPointRec(mouse, area) {
		if wheel := rl.GetMouseWheelMove(); wheel != 0 {
			t.ScrollY = clampValFloat(t.ScrollY-wheel*lineH*1.8, 0, sg.maxScr)
			t.scrollToCursor = false
			consumed = true
		}
	}

	// 3. Клик по ползунку или дорожке скролла
	if rl.IsMouseButtonPressed(rl.MouseButtonLeft) && sg.hasScroll && rl.CheckCollisionPointRec(mouse, sg.hitRect) {
		t.mlScrollDrag = true
		t.scrollToCursor = false
		if rl.CheckCollisionPointRec(mouse, sg.thumbRect) {
			t.mlScrollGrabY = mouse.Y - sg.thumbY
		} else {
			t.mlScrollGrabY = sg.thumbH * 0.5
			if sg.trackH > sg.thumbH {
				ratio := clamp01f((mouse.Y - t.mlScrollGrabY - sg.trackTop) / (sg.trackH - sg.thumbH))
				t.ScrollY = ratio * sg.maxScr
			}
		}
		return true
	}

	// 4. Клик, 2x/3x-клик и выделение текста мышью
	if rl.IsMouseButtonPressed(rl.MouseButtonLeft) && rl.CheckCollisionPointRec(mouse, area) {
		idx := t.multilineIndexAt(mouse, area, font, fontSize)
		t.handleClickGesture(mouse, idx, dragModeMulti)
		return true
	}

	if t.draggingSel {
		if t.dragMode != dragModeMulti {
			// Клик начался в свёрнутом однострочном режиме — не выделяем текст при раскрытии поля
			if !rl.IsMouseButtonDown(rl.MouseButtonLeft) {
				t.CancelDrag()
				t.clickStreak = 0
			}
			return true
		}
		if rl.IsMouseButtonDown(rl.MouseButtonLeft) {
			if !t.wordDragMode && !t.dragMoved {
				if math.Hypot(float64(mouse.X-t.dragStartPos.X), float64(mouse.Y-t.dragStartPos.Y)) < 4.0 {
					return true
				}
				t.dragMoved = true
			}
			if sg.hasScroll {
				dt := rl.GetFrameTime()
				if dt > 0.05 {
					dt = 0.05
				}
				if mouse.Y < area.Y+6 && t.ScrollY > 0 {
					t.ScrollY = clampValFloat(t.ScrollY-dt*180, 0, sg.maxScr)
				} else if mouse.Y > area.Y+area.Height-6 && t.ScrollY < sg.maxScr {
					t.ScrollY = clampValFloat(t.ScrollY+dt*180, 0, sg.maxScr)
				}
			}
			idx := t.multilineIndexAt(mouse, area, font, fontSize)
			t.updateDragSelection(idx)
			return true
		}
		t.CancelDrag()
	}
	return consumed
}

func (t *TextInput) DrawMultiline(area rl.Rectangle, font rl.Font, fontSize float32, placeholder string, focused bool, alphaMul float32) {
	if area.Width < 12 || area.Height < 10 {
		return
	}
	t.clampCursor()
	padX := float32(4)
	padY := float32(4)
	viewH := area.Height - padY*2
	lineH := fontSize * 1.24

	t.ensureMultilineCache(font, t.mlTextMaxW(area.Width), fontSize)

	totalH := float32(len(t.mlLines)) * lineH
	maxScr := totalH - viewH
	if maxScr < 0 {
		maxScr = 0
	}

	// Автопрокрутка к курсору только при вводе/клавиатуре (не мешает выделению и колесу)
	if focused && t.scrollToCursor && len(t.mlLines) > 0 {
		curLine := len(t.mlLines) - 1
		for i, ln := range t.mlLines {
			if t.Cursor >= ln.startRune && t.Cursor <= ln.endRune {
				curLine = i
				break
			}
		}
		curY := float32(curLine) * lineH
		if curY < t.ScrollY {
			t.ScrollY = curY
		} else if curY+lineH > t.ScrollY+viewH && viewH >= lineH {
			t.ScrollY = curY + lineH - viewH
		}
		t.scrollToCursor = false
	}
	t.ScrollY = clampValFloat(t.ScrollY, 0, maxScr)

	uiBeginScissor(int32(area.X), int32(area.Y), int32(area.Width), int32(area.Height))
	defer rl.EndScissorMode()

	if len(t.Text) == 0 {
		mCol := ColMuted
		mCol.A = uint8(float32(mCol.A) * alphaMul)
		textY := area.Y + (area.Height-fontSize)*0.5
		rl.DrawTextEx(font, placeholder, rl.NewVector2(area.X+padX, textY), fontSize, 0.5, mCol)

		if focused {
			elapsed := rl.GetTime() - t.blinkReset
			if elapsed < 0.45 || int(elapsed*2)%2 == 0 {
				cCol := colBrightCyan
				cCol.A = uint8(255 * alphaMul)
				rl.DrawLineEx(rl.NewVector2(area.X+padX, textY-1), rl.NewVector2(area.X+padX, textY+fontSize+1), 1.5, cCol)
			}
		}
		return
	}

	selA, selB := t.SelectionRange()
	hasSel := t.HasSelection()

	firstIdx := int(t.ScrollY/lineH) - 1
	if firstIdx < 0 {
		firstIdx = 0
	}

	topY := t.mlContentTopY(area, fontSize)
	tCol := ColBorder
	tCol.A = uint8(255 * alphaMul)
	selCol := color.RGBA{56, 189, 248, uint8(105 * alphaMul)}
	curCol := colBrightCyan
	curCol.A = uint8(255 * alphaMul)

	for i := firstIdx; i < len(t.mlLines); i++ {
		ln := t.mlLines[i]
		ly := topY + float32(i)*lineH - t.ScrollY
		if ly > area.Y+area.Height {
			break
		}
		if ly+lineH < area.Y {
			continue
		}

		lineRunes := []rune(ln.text)
		drawX := area.X + padX

		if hasSel && selB > ln.startRune && selA < ln.endRune {
			a := selA - ln.startRune
			if a < 0 {
				a = 0
			}
			b := selB - ln.startRune
			if b > len(lineRunes) {
				b = len(lineRunes)
			}
			if b > a {
				x1 := drawX + rl.MeasureTextEx(font, string(lineRunes[:a]), fontSize, 0.5).X
				x2 := drawX + rl.MeasureTextEx(font, string(lineRunes[:b]), fontSize, 0.5).X
				rl.DrawRectangleRec(rl.NewRectangle(x1, ly-1, x2-x1, fontSize+3), selCol)
			}
		}

		if ln.text != "" {
			rl.DrawTextEx(font, ln.text, rl.NewVector2(drawX, ly), fontSize, 0.5, tCol)
		}

		if focused && t.Cursor >= ln.startRune && t.Cursor <= ln.endRune {
			elapsed := rl.GetTime() - t.blinkReset
			if elapsed < 0.45 || int(elapsed*2)%2 == 0 {
				localIdx := t.Cursor - ln.startRune
				if localIdx > len(lineRunes) {
					localIdx = len(lineRunes)
				}
				pw := float32(0)
				if localIdx > 0 {
					pw = rl.MeasureTextEx(font, string(lineRunes[:localIdx]), fontSize, 0.5).X
				}
				cx := drawX + pw
				rl.DrawLineEx(rl.NewVector2(cx, ly-1), rl.NewVector2(cx, ly+fontSize+1), 1.5, curCol)
			}
		}
	}

	// Перетаскиваемый ползунок прокрутки справа
	sg := t.mlScrollbarGeom(area, fontSize)
	if sg.hasScroll {
		trCol := ColLine
		if t.mlScrollHover || t.mlScrollDrag {
			trCol.A = uint8(170 * alphaMul)
		} else {
			trCol.A = uint8(115 * alphaMul)
		}
		rl.DrawRectangleRounded(rl.NewRectangle(sg.trackX-1.5, sg.trackTop, 3.0, sg.trackH), 0.8, 4, trCol)

		thumbW := float32(3.6)
		bCol := ColBorder
		if t.mlScrollDrag {
			thumbW = 4.6
			bCol = rl.White
		} else if t.mlScrollHover {
			thumbW = 4.2
			bCol = colBrightCyan
		}
		bCol.A = uint8(235 * alphaMul)
		rl.DrawRectangleRounded(rl.NewRectangle(sg.trackX-thumbW*0.5, sg.thumbY, thumbW, sg.thumbH), 0.8, 4, bCol)
	}
}

func wrapInputRunesFast(font rl.Font, runes []rune, maxW, fontSize float32) []wrappedInputLine {
	n := len(runes)
	if n == 0 {
		return []wrappedInputLine{{text: "", startRune: 0, endRune: 0}}
	}

	var out []wrappedInputLine
	lineStart := 0
	estChars := 28

	for lineStart < n {
		paraEnd := lineStart
		for paraEnd < n && runes[paraEnd] != '\n' {
			paraEnd++
		}

		if paraEnd == lineStart {
			out = append(out, wrappedInputLine{text: "", startRune: lineStart, endRune: lineStart})
			lineStart = paraEnd + 1
			continue
		}

		for lineStart < paraEnd {
			rem := paraEnd - lineStart
			if rem <= estChars+16 && rl.MeasureTextEx(font, string(runes[lineStart:paraEnd]), fontSize, 0.5).X <= maxW {
				out = append(out, wrappedInputLine{
					text:      string(runes[lineStart:paraEnd]),
					startRune: lineStart,
					endRune:   paraEnd,
				})
				lineStart = paraEnd
				break
			}

			lo := 1
			hi := estChars
			if hi < 1 {
				hi = 1
			}
			if hi > rem {
				hi = rem
			}
			for hi < rem && rl.MeasureTextEx(font, string(runes[lineStart:lineStart+hi]), fontSize, 0.5).X <= maxW {
				lo = hi
				hi *= 2
				if hi > rem {
					hi = rem
				}
			}

			if hi == rem && rl.MeasureTextEx(font, string(runes[lineStart:paraEnd]), fontSize, 0.5).X <= maxW {
				out = append(out, wrappedInputLine{
					text:      string(runes[lineStart:paraEnd]),
					startRune: lineStart,
					endRune:   paraEnd,
				})
				lineStart = paraEnd
				break
			}

			for lo < hi {
				mid := (lo + hi + 1) / 2
				if rl.MeasureTextEx(font, string(runes[lineStart:lineStart+mid]), fontSize, 0.5).X <= maxW {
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

			if fitEnd < paraEnd {
				if runes[fitEnd] == ' ' {
					out = append(out, wrappedInputLine{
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
					out = append(out, wrappedInputLine{
						text:      string(runes[lineStart:sp]),
						startRune: lineStart,
						endRune:   sp,
					})
					lineStart = sp + 1
					continue
				}
			}

			out = append(out, wrappedInputLine{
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
		out = append(out, wrappedInputLine{text: "", startRune: n, endRune: n})
	}
	return out
}

// --- Перетаскиваемый ползунок прокрутки ---

type Scrollbar struct {
	Offset    float32 // 0 = самый низ (новые сообщения), maxScroll = самый верх
	Dragging  bool
	Hovered   bool
	dragGrabY float32
}

func (s *Scrollbar) ThumbRect(track rl.Rectangle, viewH, totalH float32) (rl.Rectangle, float32) {
	maxScroll := totalH - viewH
	if maxScroll <= 1 {
		return rl.Rectangle{}, 0
	}
	thumbH := track.Height * (viewH / totalH)
	if thumbH < 24 {
		thumbH = 24
	}
	if thumbH > track.Height {
		thumbH = track.Height
	}
	travel := track.Height - thumbH
	if travel < 1 {
		return track, maxScroll
	}
	ratio := clamp01f(1.0 - (s.Offset / maxScroll))
	thumbY := track.Y + travel*ratio
	return rl.NewRectangle(track.X, thumbY, track.Width, thumbH), maxScroll
}

func (s *Scrollbar) Update(track rl.Rectangle, hitPadX float32, viewH, totalH float32, wheelActive bool) (consumed bool) {
	thumb, maxScroll := s.ThumbRect(track, viewH, totalH)
	if maxScroll <= 0 {
		s.Offset = 0
		s.Dragging = false
		s.Hovered = false
		return false
	}

	if s.Offset < 0 {
		s.Offset = 0
	}
	if s.Offset > maxScroll {
		s.Offset = maxScroll
	}

	// Колесо мыши
	if wheelActive {
		wheel := rl.GetMouseWheelMove()
		if wheel != 0 {
			s.Offset += wheel * 24
			if s.Offset < 0 {
				s.Offset = 0
			}
			if s.Offset > maxScroll {
				s.Offset = maxScroll
			}
			thumb, _ = s.ThumbRect(track, viewH, totalH)
		}
	}

	mouse := uiMousePos()
	hitTrack := rl.NewRectangle(track.X-hitPadX, track.Y-4, track.Width+hitPadX*2, track.Height+8)
	hitThumb := rl.NewRectangle(thumb.X-hitPadX, thumb.Y-3, thumb.Width+hitPadX*2, thumb.Height+6)

	s.Hovered = s.Dragging || rl.CheckCollisionPointRec(mouse, hitTrack)

	if rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
		if rl.CheckCollisionPointRec(mouse, hitThumb) {
			s.Dragging = true
			s.dragGrabY = mouse.Y - thumb.Y
			consumed = true
		} else if rl.CheckCollisionPointRec(mouse, hitTrack) {
			s.Dragging = true
			s.dragGrabY = thumb.Height * 0.5
			consumed = true
		}
	}

	if s.Dragging {
		if rl.IsMouseButtonDown(rl.MouseButtonLeft) {
			travel := track.Height - thumb.Height
			if travel > 0 {
				newThumbY := mouse.Y - s.dragGrabY
				ratio := clamp01f((newThumbY - track.Y) / travel)
				s.Offset = (1.0 - ratio) * maxScroll
			}
			consumed = true
		} else {
			s.Dragging = false
		}
	}

	return consumed
}

func (s *Scrollbar) Draw(track rl.Rectangle, viewH, totalH float32, alphaMul float32) {
	thumb, maxScroll := s.ThumbRect(track, viewH, totalH)
	if maxScroll <= 0 {
		return
	}

	tCol := ColLine
	tCol.A = uint8(130 * alphaMul)
	rl.DrawRectangleRounded(track, 0.8, 4, tCol)

	bCol := ColBorder
	if s.Dragging {
		bCol = rl.White
	} else if s.Hovered {
		bCol = colBrightCyan
	}
	bCol.A = uint8(230 * alphaMul)
	rl.DrawRectangleRounded(thumb, 0.8, 4, bCol)
}