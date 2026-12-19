package ui

import (
	"encoding/json"
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	rl "github.com/gen2brain/raylib-go/raylib"
)

// ListScrollbar — перетаскиваемый вертикальный ползунок сверху вниз (общий для ПАМЯТЬ и ПИНЫ)
type ListScrollbar struct {
	Offset   float32
	Dragging bool
	Hovered  bool
	grabY    float32
}

func (s *ListScrollbar) thumbRect(track rl.Rectangle, viewH, totalH float32) (rl.Rectangle, float32) {
	maxScroll := totalH - viewH
	if maxScroll <= 1 {
		return rl.Rectangle{}, 0
	}
	thumbH := track.Height * (viewH / totalH)
	if thumbH < 22 {
		thumbH = 22
	}
	if thumbH > track.Height {
		thumbH = track.Height
	}
	travel := track.Height - thumbH
	if travel < 1 {
		return track, maxScroll
	}
	ratio := clamp01f(s.Offset / maxScroll)
	return rl.NewRectangle(track.X, track.Y+travel*ratio, track.Width, thumbH), maxScroll
}

func (s *ListScrollbar) Update(track rl.Rectangle, viewH, totalH float32, wheelActive bool) (consumed bool) {
	thumb, maxScroll := s.thumbRect(track, viewH, totalH)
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

	if wheelActive {
		if wheel := rl.GetMouseWheelMove(); wheel != 0 {
			s.Offset -= wheel * 26
			if s.Offset < 0 {
				s.Offset = 0
			}
			if s.Offset > maxScroll {
				s.Offset = maxScroll
			}
			thumb, _ = s.thumbRect(track, viewH, totalH)
		}
	}

	mouse := uiMousePos()
	hitTrack := rl.NewRectangle(track.X-6, track.Y-3, track.Width+12, track.Height+6)
	hitThumb := rl.NewRectangle(thumb.X-6, thumb.Y-3, thumb.Width+12, thumb.Height+6)
	s.Hovered = s.Dragging || rl.CheckCollisionPointRec(mouse, hitTrack)

	if rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
		if rl.CheckCollisionPointRec(mouse, hitThumb) {
			s.Dragging = true
			s.grabY = mouse.Y - thumb.Y
			return true
		}
		if rl.CheckCollisionPointRec(mouse, hitTrack) {
			s.Dragging = true
			s.grabY = thumb.Height * 0.5
			return true
		}
	}

	if s.Dragging {
		if rl.IsMouseButtonDown(rl.MouseButtonLeft) {
			travel := track.Height - thumb.Height
			if travel > 0 {
				ratio := clamp01f((mouse.Y - s.grabY - track.Y) / travel)
				s.Offset = ratio * maxScroll
			}
			return true
		}
		s.Dragging = false
	}

	return false
}

func (s *ListScrollbar) Draw(track rl.Rectangle, viewH, totalH float32, alphaMul float32) {
	thumb, maxScroll := s.thumbRect(track, viewH, totalH)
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

// --- Модуль ПАМЯТЬ ---

type memorySaveData struct {
	Facts          []string `json:"facts"`
	SharePinsToAI  *bool    `json:"share_pins_to_ai,omitempty"`
	ShareBoardToAI *bool    `json:"share_board_to_ai,omitempty"`
}

type MemoryModule struct {
	Font  rl.Font
	Chat  *InvasiveChat
	Facts []string

	SharePinsToAI  bool
	ShareBoardToAI bool

	Input        *TextInput
	focused      bool
	Scroll       ListScrollbar
	rowMenu      RowActionMenu
	confirmClear bool
	confirmUntil float64

	statusText  string
	statusUntil float64
	savePath    string

	OnClearChat     func()
	OnMemoryChanged func()
	OnSendToPins    func(fact string) bool
	HasInPins       func(fact string) bool
}

func NewMemoryModule(font rl.Font, sharedChat *InvasiveChat) *MemoryModule {
	m := &MemoryModule{
		Font:           font,
		Chat:           sharedChat,
		SharePinsToAI:  true,
		ShareBoardToAI: true,
		Input:          NewTextInput(),
		savePath:       resolveOSMDataPath("memory_facts.json"),
	}
	m.load()
	return m
}

func (m *MemoryModule) load() {
	raw, err := os.ReadFile(m.savePath)
	if err != nil {
		return
	}
	// 1. Старый формат: простой JSON-массив строк
	var legacy []string
	if err := json.Unmarshal(raw, &legacy); err == nil {
		m.Facts = legacy
		return
	}
	// 2. Новый формат: факты + флаги контекста ИИ
	var data memorySaveData
	if err := json.Unmarshal(raw, &data); err == nil {
		m.Facts = data.Facts
		if data.SharePinsToAI != nil {
			m.SharePinsToAI = *data.SharePinsToAI
		}
		if data.ShareBoardToAI != nil {
			m.ShareBoardToAI = *data.ShareBoardToAI
		}
	}
}

func (m *MemoryModule) save() {
	if err := os.MkdirAll(filepath.Dir(m.savePath), 0755); err != nil {
		return
	}
	sharePins := m.SharePinsToAI
	shareBoard := m.ShareBoardToAI
	data := memorySaveData{
		Facts:          m.Facts,
		SharePinsToAI:  &sharePins,
		ShareBoardToAI: &shareBoard,
	}
	if raw, err := json.MarshalIndent(data, "", "  "); err == nil {
		_ = os.WriteFile(m.savePath, raw, 0644)
	}
}


func (m *MemoryModule) setStatus(msg string, sec float64) {
	m.statusText = msg
	m.statusUntil = rl.GetTime() + sec
}

func (m *MemoryModule) Unfocus() {
	m.rowMenu.Close()
	m.focused = false
	m.Scroll.Dragging = false
	m.confirmClear = false
}

func (m *MemoryModule) IsInteracting() bool {
	return m.Scroll.Dragging || m.Input.IsDragging()
}

func (m *MemoryModule) Count() int {
	return len(m.Facts)
}

// BuildMemoryPrompt формирует блок долгосрочной памяти для системного промпта ИИ (Этап 4)
func (m *MemoryModule) BuildMemoryPrompt() string {
	if len(m.Facts) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Закреплённые факты о пользователе (долгосрочная память):\n")
	for _, f := range m.Facts {
		b.WriteString("- ")
		b.WriteString(f)
		b.WriteByte('\n')
	}
	return b.String()
}

func (m *MemoryModule) estimateTokens() int {
	chars := 0
	for _, msg := range m.Chat.History {
		chars += utf8.RuneCountInString(msg.Text) + 12
	}
	for _, f := range m.Facts {
		chars += utf8.RuneCountInString(f) + 4
	}
	if chars == 0 {
		return 0
	}
	return (chars + 2) / 3
}

func (m *MemoryModule) addFactFromInput() {
	txt := strings.TrimSpace(m.Input.String())
	if txt == "" {
		return
	}
	m.Facts = append(m.Facts, txt)
	m.Input.Clear()
	m.save()
	m.setStatus("Факт закреплён", 2.0)
	if m.OnMemoryChanged != nil {
		m.OnMemoryChanged()
	}
}

// AddFactAuto сохраняет факт из тега [[MEM: ...]] от ИИ без дубликатов
func (m *MemoryModule) AddFactAuto(fact string) bool {
	fact = strings.TrimSpace(fact)
	if fact == "" {
		return false
	}
	low := strings.ToLower(fact)
	for _, existing := range m.Facts {
		if strings.ToLower(strings.TrimSpace(existing)) == low {
			return false
		}
	}
	m.Facts = append(m.Facts, fact)
	m.save()
	m.setStatus("Авто-память: +1 факт", 2.4)
	if m.OnMemoryChanged != nil {
		m.OnMemoryChanged()
	}
	return true
}

func (m *MemoryModule) HasFact(fact string) bool {
	clean := strings.TrimSpace(fact)
	if clean == "" {
		return false
	}
	for _, existing := range m.Facts {
		if strings.EqualFold(strings.TrimSpace(existing), clean) {
			return true
		}
	}
	return false
}

// AddFactFromPin добавляет заметку из Пинов в долгосрочную память без дубликатов
func (m *MemoryModule) AddFactFromPin(fact string) bool {
	fact = strings.TrimSpace(fact)
	if fact == "" || m.HasFact(fact) {
		return false
	}
	m.Facts = append(m.Facts, fact)
	m.save()
	m.setStatus("Перенесено из Пинов", 2.0)
	if m.OnMemoryChanged != nil {
		m.OnMemoryChanged()
	}
	return true
}

// --- Геометрия ---

const (
	memRowH   = float32(25)
	memRowGap = float32(4)
)

func (m *MemoryModule) ctxBoxRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-114, cy-110, 152, 25)
}
func (m *MemoryModule) clearBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+42, cy-110, 72, 25)
}
func (m *MemoryModule) listViewportRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-124, cy-62, 240, 140)
}
func (m *MemoryModule) scrollTrackRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+120, cy-60, 4, 136)
}
func (m *MemoryModule) inputBoxRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-108, cy+84, 186, 25)
}
func (m *MemoryModule) addBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+82, cy+84, 26, 25)
}
func (m *MemoryModule) delBtnRect(row rl.Rectangle) rl.Rectangle {
	return rl.NewRectangle(row.X+row.Width-24, row.Y+3, 20, 19)
}
func (m *MemoryModule) pinBtnRect(row rl.Rectangle) rl.Rectangle {
	return rl.NewRectangle(row.X+row.Width-47, row.Y+3, 20, 19)
}
func (m *MemoryModule) pinsCtxBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+14, cy-82, 48, 17)
}
func (m *MemoryModule) boardCtxBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+66, cy-82, 50, 17)
}

func (m *MemoryModule) totalListH() float32 {
	if len(m.Facts) == 0 {
		return 0
	}
	return float32(len(m.Facts))*memRowH + float32(len(m.Facts)-1)*memRowGap
}

func (m *MemoryModule) Update(cx, cy float32) (consumed bool) {
	m.rowMenu.Step(len(m.Facts))
	if m.confirmClear && rl.GetTime() > m.confirmUntil {
		m.confirmClear = false
	}

	mouse := uiMousePos()
	vp := m.listViewportRect(cx, cy)
	track := m.scrollTrackRect(cx, cy)
	inList := rl.CheckCollisionPointRec(mouse, vp) ||
		rl.CheckCollisionPointRec(mouse, rl.NewRectangle(track.X-6, track.Y, track.Width+12, track.Height))

	if m.Scroll.Update(track, vp.Height, m.totalListH(), inList) {
		return true
	}

	inBox := m.inputBoxRect(cx, cy)
	if m.Input.HandleMouse(inBox, m.Font, 11.5) {
		m.focused = true
		m.confirmClear = false
		return true
	}

	if rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
		switch {
		case rl.CheckCollisionPointRec(mouse, vp):
			m.focused = false
			m.confirmClear = false
			y := vp.Y - m.Scroll.Offset
			for i := range m.Facts {
				row := rl.NewRectangle(vp.X, y, vp.Width, memRowH)
				if rl.CheckCollisionPointRec(mouse, row) {
					kebab := m.rowMenu.KebabRect(row, 19)
					if rl.CheckCollisionPointRec(mouse, kebab) {
						m.rowMenu.Toggle(i)
						return true
					}
					if m.rowMenu.IsOpen(i) {
						pinR := m.rowMenu.SlotRect(kebab, 2, 0, 20, 3)
						delR := m.rowMenu.SlotRect(kebab, 2, 1, 20, 3)
						if rl.CheckCollisionPointRec(mouse, pinR) {
							m.rowMenu.Close()
							if m.OnSendToPins != nil {
								if m.OnSendToPins(m.Facts[i]) {
									m.setStatus("Факт отправлен в Пины", 2.0)
								} else {
									m.setStatus("Уже есть в Пинах", 1.8)
								}
							}
							return true
						}
						if rl.CheckCollisionPointRec(mouse, delR) {
							m.Facts = append(m.Facts[:i], m.Facts[i+1:]...)
							m.rowMenu.Close()
							m.save()
							m.setStatus("Факт удалён", 1.8)
							if m.OnMemoryChanged != nil {
								m.OnMemoryChanged()
							}
							return true
						}
						if rl.CheckCollisionPointRec(mouse, m.rowMenu.PanelRect(kebab, 2, 20, 3, 1.0)) {
							return true
						}
					}
					m.rowMenu.Close()
					return false
				}
				y += memRowH + memRowGap
			}
			m.rowMenu.Close()
			return false

		default:
			m.focused = false
			m.confirmClear = false
			m.rowMenu.Close()
		}
	}

	if m.Input.UpdateKeyboard(m.focused) {
		m.addFactFromInput()
	}

	return false
}

func (m *MemoryModule) Draw(cx, cy float32, alphaMul float32) {
	mouse := uiMousePos()

	// 1. Заголовок
	title := "ПАМЯТЬ • КОНТЕКСТ"
	tw := rl.MeasureTextEx(m.Font, title, 12.5, 0.5).X
	cTitle := ColBorder
	cTitle.A = uint8(255 * alphaMul)
	rl.DrawTextEx(m.Font, title, rl.NewVector2(cx-tw/2, cy-136), 12.5, 0.5, cTitle)

	// 2. Индикатор контекста и кнопка «Новый диалог»
	ctxBox := m.ctxBoxRect(cx, cy)
	tokens := m.estimateTokens()
	const softCap = 8000.0
	perc := clampValF(float64(tokens)/softCap*100.0, 0, 100)

	bgCtx := colInputBG
	bgCtx.A = uint8(255 * alphaMul)
	rl.DrawRectangleRounded(ctxBox, 0.3, 6, bgCtx)

	ctxBorder := ColBorder
	if perc >= 80 {
		ctxBorder = colCloseRed
	}
	ctxBorder.A = uint8(220 * alphaMul)
	rl.DrawRectangleRoundedLinesEx(ctxBox, 0.3, 6, 1, ctxBorder)

	ctxLbl := fmt.Sprintf("ЧАТ: %d • ~%d ТОК.", len(m.Chat.History), tokens)
	cTxt := ColText
	cTxt.A = uint8(235 * alphaMul)
	rl.DrawTextEx(m.Font, ctxLbl, rl.NewVector2(ctxBox.X+7, ctxBox.Y+4), 9.5, 0.5, cTxt)

	barTrack := rl.NewRectangle(ctxBox.X+7, ctxBox.Y+ctxBox.Height-7, ctxBox.Width-14, 3.5)
	cTr := ColLine
	cTr.A = uint8(180 * alphaMul)
	rl.DrawRectangleRounded(barTrack, 0.8, 4, cTr)
	if w := barTrack.Width * clamp01f(float32(perc/100.0)); w > 1 {
		rl.DrawRectangleRounded(rl.NewRectangle(barTrack.X, barTrack.Y, w, barTrack.Height), 0.8, 4, ctxBorder)
	}

	clearLbl := "НОВЫЙ ЧАТ"
	if m.confirmClear {
		clearLbl = "ТОЧНО?"
	}
	drawHubBtn(m.Font, m.clearBtnRect(cx, cy), clearLbl, 9.5, false, m.confirmClear, mouse, alphaMul)

	// 3. Подзаголовок списка + тумблеры доступа ИИ к Пинам и Доске
	sub := fmt.Sprintf("ФАКТЫ (%d)", len(m.Facts))
	cSub := ColMuted
	cSub.A = uint8(220 * alphaMul)
	rl.DrawTextEx(m.Font, sub, rl.NewVector2(cx-118, cy-78), 10, 0.5, cSub)
	rl.DrawTextEx(m.Font, "ИИ:", rl.NewVector2(cx-8, cy-78), 9.5, 0.5, cSub)

	pinsCtxBtn := m.pinsCtxBtnRect(cx, cy)
	boardCtxBtn := m.boardCtxBtnRect(cx, cy)
	drawHubBtn(m.Font, pinsCtxBtn, "ПИНЫ", 8.8, m.SharePinsToAI, false, mouse, alphaMul)
	drawHubBtn(m.Font, boardCtxBtn, "ДОСКА", 8.8, m.ShareBoardToAI, false, mouse, alphaMul)

	hoveredHint := ""
	if rl.CheckCollisionPointRec(mouse, pinsCtxBtn) {
		if m.SharePinsToAI {
			hoveredHint = "Контекст ИИ: Пины включены"
		} else {
			hoveredHint = "Контекст ИИ: Пины скрыты"
		}
	} else if rl.CheckCollisionPointRec(mouse, boardCtxBtn) {
		if m.ShareBoardToAI {
			hoveredHint = "Контекст ИИ: Доска включена"
		} else {
			hoveredHint = "Контекст ИИ: Доска скрыта"
		}
	}

	// 4. Список фактов
	vp := m.listViewportRect(cx, cy)
	hoveredFact := ""

	uiBeginScissor(int32(vp.X)-1, int32(vp.Y)-1, int32(vp.Width)+2, int32(vp.Height)+2)
	if len(m.Facts) == 0 {
		empty1 := "Память пока пуста"
		empty2 := "Запишите факт ниже — ОСМ учтёт его"
		w1 := rl.MeasureTextEx(m.Font, empty1, 11.5, 0.5).X
		w2 := rl.MeasureTextEx(m.Font, empty2, 10, 0.5).X
		cE := ColMuted
		cE.A = uint8(180 * alphaMul)
		rl.DrawTextEx(m.Font, empty1, rl.NewVector2(vp.X+(vp.Width-w1)/2, vp.Y+46), 11.5, 0.5, cE)
		rl.DrawTextEx(m.Font, empty2, rl.NewVector2(vp.X+(vp.Width-w2)/2, vp.Y+64), 10, 0.5, cE)
	} else {
		inVP := rl.CheckCollisionPointRec(mouse, vp)
		y := vp.Y - m.Scroll.Offset
		for i, fact := range m.Facts {
			row := rl.NewRectangle(vp.X, y, vp.Width, memRowH)
			if row.Y+row.Height >= vp.Y-2 && row.Y <= vp.Y+vp.Height+2 {
				hover := inVP && rl.CheckCollisionPointRec(mouse, row)
				if hover {
					hoveredFact = fact
				}

				rBG := colInputBG
				rBorder := ColLine
				bA := float32(165)
				if hover {
					rBG = colSatHover
					rBorder = ColBorder
					bA = 200
				}
				rBG.A = uint8(float32(rBG.A) * alphaMul)
				rBorder.A = uint8(bA * alphaMul)

				rl.DrawRectangleRounded(row, 0.3, 6, rBG)
				rl.DrawRectangleRoundedLinesEx(row, 0.3, 6, 1, rBorder)

				idxCol := ColBorder
				idxCol.A = uint8(220 * alphaMul)
				rl.DrawTextEx(m.Font, fmt.Sprintf("%d.", i+1), rl.NewVector2(row.X+7, row.Y+6.5), 10, 0.5, idxCol)

				txtCol := ColText
				txtCol.A = uint8(235 * alphaMul)
				fitFact := truncateToWidth(m.Font, fact, 10.5, 0.5, row.Width-50)
				rl.DrawTextEx(m.Font, fitFact, rl.NewVector2(row.X+24, row.Y+6.5), 10.5, 0.5, txtCol)

				kebab := m.rowMenu.KebabRect(row, 19)
				open := m.rowMenu.IsOpen(i)
				inPins := m.HasInPins != nil && m.HasInPins(fact)

				if open {
					ease := easeOutCubic(m.rowMenu.Anim)
					drawRowActionPanel(m.rowMenu.PanelRect(kebab, 2, 20, 3, ease), alphaMul*clamp01f(ease*2))
					if ease > 0.12 {
						btnA := alphaMul * clamp01f((ease-0.12)/0.55)
						pinRect := m.rowMenu.AnimSlotRect(kebab, 2, 0, 20, 3, ease)
						delRect := m.rowMenu.AnimSlotRect(kebab, 2, 1, 20, 3, ease)
						drawHubBtn(m.Font, pinRect, "П", 9.5, inPins, false, mouse, btnA)
						drawHubBtn(m.Font, delRect, "X", 9.5, false, false, mouse, btnA)

						if hover {
							if rl.CheckCollisionPointRec(mouse, pinRect) {
								if inPins {
									hoveredHint = "Уже есть в Пинах"
								} else {
									hoveredHint = "Отправить факт в Пины"
								}
							} else if rl.CheckCollisionPointRec(mouse, delRect) {
								hoveredHint = "Удалить факт из Памяти"
							}
						}
					}
				}

				drawKebabBtn(kebab, open, inPins, mouse, alphaMul)
				if hover && rl.CheckCollisionPointRec(mouse, kebab) {
					if open {
						hoveredHint = "Свернуть действия"
					} else {
						hoveredHint = "Действия: в Пины / удалить"
					}
				}
			}
			y += memRowH + memRowGap
		}
	}
	rl.EndScissorMode()

	m.Scroll.Draw(m.scrollTrackRect(cx, cy), vp.Height, m.totalListH(), alphaMul)

	// 5. Поле ввода нового факта + кнопка «+»
	inBox := m.inputBoxRect(cx, cy)
	inBG := colInputBG
	inBG.A = uint8(255 * alphaMul)
	inBorder := ColLine
	if m.focused {
		inBorder = colBrightCyan
	}
	inBorder.A = uint8(240 * alphaMul)
	rl.DrawRectangleRounded(inBox, 0.3, 6, inBG)
	rl.DrawRectangleRoundedLinesEx(inBox, 0.3, 6, 1, inBorder)

	m.Input.Draw(inBox, m.Font, 11.5, "Добавить факт о себе...", m.focused, alphaMul)
	drawHubBtn(m.Font, m.addBtnRect(cx, cy), "+", 13, false, false, mouse, alphaMul)

	// 6. Нижняя строка статуса
	status := "Факты сохраняются автоматически"
	cSt := ColMuted
	switch {
	case rl.GetTime() < m.statusUntil && m.statusText != "":
		status = m.statusText
		cSt = colBrightCyan
	case hoveredHint != "":
		status = hoveredHint
		cSt = colBrightCyan
	case hoveredFact != "":
		status = hoveredFact
		cSt = ColText
	}
	drawHubStatus(m.Font, cx, cy+115, status, cSt, alphaMul)
}


// drawHubBtn — компактная кнопка в единой стилистике хаба
func drawHubBtn(font rl.Font, rect rl.Rectangle, label string, fontSize float32, active, danger bool, mouse rl.Vector2, alphaMul float32) {
	hovered := rl.CheckCollisionPointRec(mouse, rect)
	bg := colInputBG
	border := ColBorder
	txtCol := ColText

	switch {
	case danger:
		bg = color.RGBA{127, 29, 29, 255}
		border = colCloseRed
		txtCol = rl.White
	case active:
		bg = colSatActive
		border = colBrightCyan
		txtCol = rl.White
	case hovered:
		bg = colSatHover
		border = colBrightCyan
		txtCol = rl.White
	}

	bg.A = uint8(float32(bg.A) * alphaMul)
	border.A = uint8(225 * alphaMul)
	txtCol.A = uint8(255 * alphaMul)

	rl.DrawRectangleRounded(rect, 0.3, 6, bg)
	rl.DrawRectangleRoundedLinesEx(rect, 0.3, 6, 1, border)

	tw := rl.MeasureTextEx(font, label, fontSize, 0.5).X
	rl.DrawTextEx(font, label, rl.NewVector2(rect.X+(rect.Width-tw)/2, rect.Y+(rect.Height-fontSize)*0.5), fontSize, 0.5, txtCol)
}

// RowActionMenu — выдвижная панель кнопок на строке списка по кнопке «⋮»
type RowActionMenu struct {
	open int // 0 = закрыто, i+1 = открыта строка i
	Anim float32
}

func (m *RowActionMenu) IsOpen(idx int) bool {
	return m.open == idx+1
}

func (m *RowActionMenu) Close() {
	m.open = 0
	m.Anim = 0
}

func (m *RowActionMenu) Toggle(idx int) {
	if m.open == idx+1 {
		m.Close()
		return
	}
	m.open = idx + 1
	m.Anim = 0
}

func (m *RowActionMenu) Step(count int) {
	if m.open <= 0 || m.open > count {
		m.Close()
		return
	}
	dt := rl.GetFrameTime()
	if dt > 0.05 {
		dt = 0.05
	}
	m.Anim += dt * 11.0
	if m.Anim > 1 {
		m.Anim = 1
	}
}

func (m *RowActionMenu) KebabRect(row rl.Rectangle, btnH float32) rl.Rectangle {
	const w = float32(18)
	return rl.NewRectangle(row.X+row.Width-w-4, row.Y+(row.Height-btnH)*0.5, w, btnH)
}

func (m *RowActionMenu) SlotRect(kebab rl.Rectangle, count, pos int, btnW, gap float32) rl.Rectangle {
	fromRight := count - pos
	x := kebab.X - float32(fromRight)*(btnW+gap) - 1
	return rl.NewRectangle(x, kebab.Y, btnW, kebab.Height)
}

func (m *RowActionMenu) AnimSlotRect(kebab rl.Rectangle, count, pos int, btnW, gap, ease float32) rl.Rectangle {
	target := m.SlotRect(kebab, count, pos, btnW, gap)
	startX := kebab.X + (kebab.Width-btnW)*0.5
	target.X = startX + (target.X-startX)*ease
	return target
}

func (m *RowActionMenu) PanelRect(kebab rl.Rectangle, count int, btnW, gap, progress float32) rl.Rectangle {
	fullExt := float32(count)*(btnW+gap) + 4
	curExt := fullExt * clamp01f(progress)
	return rl.NewRectangle(kebab.X-curExt, kebab.Y-1.5, curExt+kebab.Width+1.5, kebab.Height+3)
}

func drawRowActionPanel(rect rl.Rectangle, alphaMul float32) {
	bg := color.RGBA{8, 16, 34, uint8(248 * alphaMul)}
	brd := ColBorder
	brd.A = uint8(190 * alphaMul)
	rl.DrawRectangleRounded(rect, 0.28, 6, bg)
	rl.DrawRectangleRoundedLinesEx(rect, 0.28, 6, 1, brd)
}

func drawKebabBtn(rect rl.Rectangle, open, hasBadge bool, mouse rl.Vector2, alphaMul float32) {
	hovered := rl.CheckCollisionPointRec(mouse, rect)
	bg := colInputBG
	border := ColBorder
	dotCol := ColText

	switch {
	case open:
		bg = colSatActive
		border = rl.White
		dotCol = rl.White
	case hasBadge:
		bg = colSatActive
		border = colBrightCyan
		dotCol = rl.White
		if hovered {
			border = rl.White
		}
	case hovered:
		bg = colSatHover
		border = colBrightCyan
		dotCol = rl.White
	}

	bg.A = uint8(float32(bg.A) * alphaMul)
	border.A = uint8(235 * alphaMul)
	dotCol.A = uint8(255 * alphaMul)

	rl.DrawRectangleRounded(rect, 0.3, 6, bg)
	rl.DrawRectangleRoundedLinesEx(rect, 0.3, 6, 1, border)

	cx := rect.X + rect.Width*0.5
	cy := rect.Y + rect.Height*0.5
	const step = float32(4.2)
	const r = float32(1.45)
	rl.DrawCircleV(rl.NewVector2(cx, cy-step), r, dotCol)
	rl.DrawCircleV(rl.NewVector2(cx, cy), r, dotCol)
	rl.DrawCircleV(rl.NewVector2(cx, cy+step), r, dotCol)
}