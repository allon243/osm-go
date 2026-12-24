package ui

import (
	"encoding/json"
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"time"

	rl "github.com/gen2brain/raylib-go/raylib"
)

type PinItem struct {
	Time   string `json:"time"`
	Source string `json:"source"`
	Text   string `json:"text"`
}

type pinsSaveData struct {
	AutoToBoard bool      `json:"auto_to_board"`
	Items       []PinItem `json:"items"`
}

type PinsModule struct {
	Font        rl.Font
	Chat        *InvasiveChat
	Items       []PinItem
	AutoToBoard bool
	Version     int

	Input   *TextInput
	focused bool
	Scroll  ListScrollbar
	rowMenu RowActionMenu

	statusText  string
	statusUntil float64
	savePath    string

	OnInsertToChat   func(text string)
	OnPinChanged     func()
	OnOpenBoard      func()
	OnSendToBoard    func(text string)
	BoardCount       func() int
	IsBoardOpen      func() bool
	OnAutoAddToBoard func(text string)
	OnPinRemoved     func(text string)
	OnSendToMemory   func(text string) bool
	HasInMemory      func(text string) bool
	HasOnBoard       func(text string) bool
}

func NewPinsModule(font rl.Font, sharedChat *InvasiveChat) *PinsModule {
	m := &PinsModule{
		Font:        font,
		Chat:        sharedChat,
		AutoToBoard: true,
		Input:       NewTextInput(),
		savePath:    resolveOSMDataPath("pins.json"),
	}
	m.load()
	m.Version++
	return m
}

func (m *PinsModule) load() {
	raw, err := os.ReadFile(m.savePath)
	if err != nil {
		return
	}
	var wrapped pinsSaveData
	if err := json.Unmarshal(raw, &wrapped); err == nil && (wrapped.Items != nil || strings.Contains(string(raw), `"auto_to_board"`)) {
		m.AutoToBoard = wrapped.AutoToBoard
		m.Items = wrapped.Items
		return
	}
	var legacy []PinItem
	if err := json.Unmarshal(raw, &legacy); err == nil {
		m.Items = legacy
	}
	m.Version++
}

func (m *PinsModule) save() {
	if err := os.MkdirAll(filepath.Dir(m.savePath), 0755); err != nil {
		return
	}
	data := pinsSaveData{
		AutoToBoard: m.AutoToBoard,
		Items:       m.Items,
	}
	if raw, err := json.MarshalIndent(data, "", "  "); err == nil {
		_ = os.WriteFile(m.savePath, raw, 0644)
	}
}

func (m *PinsModule) setStatus(msg string, sec float64) {
	m.statusText = msg
	m.statusUntil = rl.GetTime() + sec
}

func (m *PinsModule) Unfocus() {
	m.focused = false
	m.Scroll.Dragging = false
	m.rowMenu.Close()
}

func (m *PinsModule) IsInteracting() bool {
	return m.Scroll.Dragging || m.Input.IsDragging()
}

func (m *PinsModule) Count() int {
	return len(m.Items)
}

func (m *PinsModule) HasPin(text string) bool {
	clean := strings.TrimSpace(text)
	if clean == "" {
		return false
	}
	for _, it := range m.Items {
		if strings.EqualFold(strings.TrimSpace(it.Text), clean) {
			return true
		}
	}
	return false
}

func (m *PinsModule) addPin(source, text string) bool {
	text = strings.TrimSpace(text)
	if text == "" {
		return false
	}
	if m.HasPin(text) {
		m.setStatus("Уже закреплено", 1.8)
		return false
	}
	item := PinItem{
		Time:   time.Now().Format("15:04"),
		Source: source,
		Text:   text,
	}
	m.Items = append([]PinItem{item}, m.Items...)
	m.Scroll.Offset = 0
	m.Version++
	m.rowMenu.Close()
	m.save()
	if m.AutoToBoard && m.OnAutoAddToBoard != nil {
		m.OnAutoAddToBoard(text)
	}
	if m.OnPinChanged != nil {
		m.OnPinChanged()
	}
	return true
}

// PinMessage закрепляет конкретное сообщение из чата без дубликатов.
func (m *PinsModule) PinMessage(source, text string) bool {
	if !m.addPin(source, text) {
		return false
	}
	m.setStatus("Закреплено из чата", 2.0)
	return true
}

func (m *PinsModule) removePinByText(text string, notify bool) bool {
	clean := strings.TrimSpace(text)
	if clean == "" {
		return false
	}
	for i, it := range m.Items {
		if strings.EqualFold(strings.TrimSpace(it.Text), clean) {
			removedText := it.Text
			m.Items = append(m.Items[:i], m.Items[i+1:]...)
			m.Version++
			m.rowMenu.Close()
			m.save()
			m.setStatus("Убрано из Пинов", 1.8)
			if notify && m.OnPinRemoved != nil {
				m.OnPinRemoved(removedText)
			}
			if m.OnPinChanged != nil {
				m.OnPinChanged()
			}
			return true
		}
	}
	return false
}

func (m *PinsModule) RemovePinByText(text string) bool {
	return m.removePinByText(text, true)
}

func (m *PinsModule) RemovePinByTextNoSync(text string) bool {
	return m.removePinByText(text, false)
}

// TogglePin закрепляет текст или снимает его, если он уже есть в Пинах.
func (m *PinsModule) TogglePin(source, text string) (pinned bool) {
	if m.HasPin(text) {
		m.RemovePinByText(text)
		return false
	}
	return m.PinMessage(source, text)
}

func (m *PinsModule) PinTexts() []string {
	out := make([]string, 0, len(m.Items))
	for _, it := range m.Items {
		if strings.TrimSpace(it.Text) != "" {
			out = append(out, it.Text)
		}
	}
	return out
}

func (m *PinsModule) pinLastFromChat() {
	if len(m.Chat.History) == 0 {
		m.setStatus("Чат пока пуст", 2.0)
		return
	}

	chosen := m.Chat.History[len(m.Chat.History)-1]
	for i := len(m.Chat.History) - 1; i >= 0; i-- {
		if m.Chat.History[i].Sender == "ОСМ" {
			chosen = m.Chat.History[i]
			break
		}
	}

	m.PinMessage(chosen.Sender, chosen.Text)
}

// --- Геометрия ---

const (
	pinCardH   = float32(34)
	pinCardGap = float32(5)
)

func (m *PinsModule) boardBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-38, cy-111, 50, 22)
}
func (m *PinsModule) toMemBtnRect(card rl.Rectangle) rl.Rectangle {
	return rl.NewRectangle(card.X+card.Width-110, card.Y+7, 19, 20)
}
func (m *PinsModule) autoBoardBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+16, cy-111, 56, 22)
}
func (m *PinsModule) pinChatBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+76, cy-111, 36, 22)
}
func (m *PinsModule) listViewportRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-124, cy-82, 240, 160)
}
func (m *PinsModule) scrollTrackRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+120, cy-80, 4, 156)
}
func (m *PinsModule) inputBoxRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-108, cy+84, 186, 25)
}
func (m *PinsModule) addBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+82, cy+84, 26, 25)
}
func (m *PinsModule) toBoardBtnRect(card rl.Rectangle) rl.Rectangle {
	return rl.NewRectangle(card.X+card.Width-88, card.Y+7, 19, 20)
}
func (m *PinsModule) copyBtnRect(card rl.Rectangle) rl.Rectangle {
	return rl.NewRectangle(card.X+card.Width-66, card.Y+7, 19, 20)
}
func (m *PinsModule) sendBtnRect(card rl.Rectangle) rl.Rectangle {
	return rl.NewRectangle(card.X+card.Width-44, card.Y+7, 19, 20)
}
func (m *PinsModule) delBtnRect(card rl.Rectangle) rl.Rectangle {
	return rl.NewRectangle(card.X+card.Width-22, card.Y+7, 19, 20)
}

func (m *PinsModule) totalListH() float32 {
	if len(m.Items) == 0 {
		return 0
	}
	return float32(len(m.Items))*pinCardH + float32(len(m.Items)-1)*pinCardGap
}

func (m *PinsModule) Update(cx, cy float32) (consumed bool) {
	m.rowMenu.Step(len(m.Items))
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
		return true
	}

	if rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
		switch {
		case rl.CheckCollisionPointRec(mouse, m.boardBtnRect(cx, cy)):
			m.focused = false
			m.rowMenu.Close()
			if m.OnOpenBoard != nil {
				m.OnOpenBoard()
			}
			return true

		case rl.CheckCollisionPointRec(mouse, m.autoBoardBtnRect(cx, cy)):
			m.focused = false
			m.rowMenu.Close()
			m.AutoToBoard = !m.AutoToBoard
			m.save()
			if m.AutoToBoard {
				m.setStatus("Автодобавление на доску: ВКЛ", 1.8)
			} else {
				m.setStatus("Автодобавление на доску: ВЫКЛ", 1.8)
			}
			return true

		case rl.CheckCollisionPointRec(mouse, m.pinChatBtnRect(cx, cy)):
			m.focused = false
			m.rowMenu.Close()
			m.pinLastFromChat()
			return true

		case rl.CheckCollisionPointRec(mouse, m.addBtnRect(cx, cy)):
			m.rowMenu.Close()
			if txt := strings.TrimSpace(m.Input.String()); txt != "" {
				if m.addPin("Заметка", txt) {
					m.Input.Clear()
					m.setStatus("Заметка добавлена", 1.8)
				}
			}
			m.focused = true
			return true

		case rl.CheckCollisionPointRec(mouse, vp):
			m.focused = false
			y := vp.Y - m.Scroll.Offset
			for i, item := range m.Items {
				card := rl.NewRectangle(vp.X, y, vp.Width, pinCardH)
				if rl.CheckCollisionPointRec(mouse, card) {
					kebab := m.rowMenu.KebabRect(card, 20)
					if rl.CheckCollisionPointRec(mouse, kebab) {
						m.rowMenu.Toggle(i)
						return true
					}
					if m.rowMenu.IsOpen(i) {
						memR := m.rowMenu.SlotRect(kebab, 5, 0, 19, 3)
						brdR := m.rowMenu.SlotRect(kebab, 5, 1, 19, 3)
						cpyR := m.rowMenu.SlotRect(kebab, 5, 2, 19, 3)
						sndR := m.rowMenu.SlotRect(kebab, 5, 3, 19, 3)
						delR := m.rowMenu.SlotRect(kebab, 5, 4, 19, 3)

						if rl.CheckCollisionPointRec(mouse, memR) {
							m.rowMenu.Close()
							if m.OnSendToMemory != nil {
								if m.OnSendToMemory(item.Text) {
									m.setStatus("Сохранено в Память", 1.8)
								} else {
									m.setStatus("Уже есть в Памяти", 1.8)
								}
							}
							return true
						}
						if rl.CheckCollisionPointRec(mouse, brdR) {
							m.rowMenu.Close()
							if m.OnSendToBoard != nil {
								m.OnSendToBoard(item.Text)
							}
							m.setStatus("Показано на доске", 1.8)
							return true
						}
						if rl.CheckCollisionPointRec(mouse, cpyR) {
							m.rowMenu.Close()
							SetClipboardTextWin(item.Text)
							m.setStatus("Скопировано в буфер", 1.8)
							return true
						}
						if rl.CheckCollisionPointRec(mouse, sndR) {
							m.rowMenu.Close()
							if m.OnInsertToChat != nil {
								m.OnInsertToChat(item.Text)
							}
							m.setStatus("Вставлено в чат", 1.8)
							return true
						}
						if rl.CheckCollisionPointRec(mouse, delR) {
							removedText := item.Text
							m.Items = append(m.Items[:i], m.Items[i+1:]...)
							m.rowMenu.Close()
							m.Version++
							m.save()
							m.setStatus("Пин удалён", 1.8)
							if m.OnPinRemoved != nil {
								m.OnPinRemoved(removedText)
							}
							if m.OnPinChanged != nil {
								m.OnPinChanged()
							}
							return true
						}
						if rl.CheckCollisionPointRec(mouse, m.rowMenu.PanelRect(kebab, 5, 19, 3, 1.0)) {
							return true
						}
					}
					m.rowMenu.Close()
					return false
				}
				y += pinCardH + pinCardGap
			}
			m.rowMenu.Close()
			return false

		default:
			m.focused = false
			m.rowMenu.Close()
		}
	}

	if m.Input.UpdateKeyboard(m.focused) {
		if txt := strings.TrimSpace(m.Input.String()); txt != "" {
			if m.addPin("Заметка", txt) {
				m.Input.Clear()
				m.setStatus("Заметка добавлена", 1.8)
			}
		}
	}

	return false
}

func (m *PinsModule) Draw(cx, cy float32, alphaMul float32) {
	mouse := uiMousePos()

	title := "ПИНЫ • ДОСКА"
	tw := rl.MeasureTextEx(m.Font, title, 12.5, 0.5).X
	cTitle := ColBorder
	cTitle.A = uint8(255 * alphaMul)
	rl.DrawTextEx(m.Font, title, rl.NewVector2(cx-tw/2, cy-136), 12.5, 0.5, cTitle)

	sub := fmt.Sprintf("ПИНЫ: %d", len(m.Items))
	cSub := ColMuted
	cSub.A = uint8(220 * alphaMul)
	rl.DrawTextEx(m.Font, sub, rl.NewVector2(cx-112, cy-111), 10, 0.5, cSub)

	boardCnt := 0
	if m.BoardCount != nil {
		boardCnt = m.BoardCount()
	}
	boardTxt := fmt.Sprintf("ДОСКА: %d", boardCnt)
	rl.DrawTextEx(m.Font, boardTxt, rl.NewVector2(cx-112, cy-98), 10, 0.5, cSub)

	boardR := m.boardBtnRect(cx, cy)
	autoR := m.autoBoardBtnRect(cx, cy)
	pinChatR := m.pinChatBtnRect(cx, cy)

	boardOpen := m.IsBoardOpen != nil && m.IsBoardOpen()
	drawHubBtn(m.Font, boardR, "ДОСКА", 9.2, boardOpen, false, mouse, alphaMul)
	drawHubBtn(m.Font, autoR, "АВТО-Д", 9.0, m.AutoToBoard, false, mouse, alphaMul)

	// Кнопка стрелочки влево вместо «+ ИЗ ЧАТА»
	drawHubBtn(m.Font, pinChatR, "", 9.0, false, false, mouse, alphaMul)
	arrCol := ColText
	if rl.CheckCollisionPointRec(mouse, pinChatR) {
		arrCol = rl.White
	}
	arrCol.A = uint8(255 * alphaMul)
	drawLeftArrowIcon(pinChatR.X+pinChatR.Width*0.5, pinChatR.Y+pinChatR.Height*0.5, 4.8, arrCol)

	vp := m.listViewportRect(cx, cy)
	hoveredHint := ""
	switch {
	case rl.CheckCollisionPointRec(mouse, boardR):
		hoveredHint = "Открыть / скрыть детективную доску"
	case rl.CheckCollisionPointRec(mouse, autoR):
		if m.AutoToBoard {
			hoveredHint = "Новые пины автодобавляются на доску (ВКЛ)"
		} else {
			hoveredHint = "Автодобавление пинов на доску (ВЫКЛ)"
		}
	case rl.CheckCollisionPointRec(mouse, pinChatR):
		hoveredHint = "Закрепить последний ответ из чата"
	}

	uiBeginScissor(int32(vp.X)-1, int32(vp.Y)-1, int32(vp.Width)+2, int32(vp.Height)+2)
	if len(m.Items) == 0 {
		e1 := "Закреплённых заметок нет"
		e2 := "Откройте «ДОСКА» или добавьте ниже"
		w1 := rl.MeasureTextEx(m.Font, e1, 11.5, 0.5).X
		w2 := rl.MeasureTextEx(m.Font, e2, 10, 0.5).X
		cE := ColMuted
		cE.A = uint8(180 * alphaMul)
		rl.DrawTextEx(m.Font, e1, rl.NewVector2(vp.X+(vp.Width-w1)/2, vp.Y+54), 11.5, 0.5, cE)
		rl.DrawTextEx(m.Font, e2, rl.NewVector2(vp.X+(vp.Width-w2)/2, vp.Y+72), 10, 0.5, cE)
	} else {
		inVP := rl.CheckCollisionPointRec(mouse, vp)
		y := vp.Y - m.Scroll.Offset
		for i, item := range m.Items {
			card := rl.NewRectangle(vp.X, y, vp.Width, pinCardH)
			if card.Y+card.Height >= vp.Y-2 && card.Y <= vp.Y+vp.Height+2 {
				hover := inVP && rl.CheckCollisionPointRec(mouse, card)
				if hover {
					hoveredHint = item.Text
				}

				cBG := colInputBG
				cBrd := ColLine
				bA := float32(165)
				if hover {
					cBG = colSatHover
					cBrd = ColBorder
					bA = 200
				}
				cBG.A = uint8(float32(cBG.A) * alphaMul)
				cBrd.A = uint8(bA * alphaMul)

				rl.DrawRectangleRounded(card, 0.28, 6, cBG)
				rl.DrawRectangleRoundedLinesEx(card, 0.28, 6, 1, cBrd)

				meta := fmt.Sprintf("[%s] %s", item.Time, item.Source)
				cMeta := ColBorder
				cMeta.A = uint8(215 * alphaMul)
				rl.DrawTextEx(m.Font, meta, rl.NewVector2(card.X+8, card.Y+4), 9, 0.5, cMeta)

				cTxt := ColText
				cTxt.A = uint8(238 * alphaMul)
				fitPin := truncateToWidth(m.Font, item.Text, 10.5, 0.5, card.Width-36)
				rl.DrawTextEx(m.Font, fitPin, rl.NewVector2(card.X+8, card.Y+16.5), 10.5, 0.5, cTxt)

				kebab := m.rowMenu.KebabRect(card, 20)
				open := m.rowMenu.IsOpen(i)
				inMem := m.HasInMemory != nil && m.HasInMemory(item.Text)
				onBoard := m.HasOnBoard != nil && m.HasOnBoard(item.Text)

				if open {
					ease := easeOutCubic(m.rowMenu.Anim)
					drawRowActionPanel(m.rowMenu.PanelRect(kebab, 5, 19, 3, ease), alphaMul*clamp01f(ease*2))
					if ease > 0.12 {
						btnA := alphaMul * clamp01f((ease-0.12)/0.55)
						memR := m.rowMenu.AnimSlotRect(kebab, 5, 0, 19, 3, ease)
						brdR := m.rowMenu.AnimSlotRect(kebab, 5, 1, 19, 3, ease)
						cpyR := m.rowMenu.AnimSlotRect(kebab, 5, 2, 19, 3, ease)
						sndR := m.rowMenu.AnimSlotRect(kebab, 5, 3, 19, 3, ease)
						delR := m.rowMenu.AnimSlotRect(kebab, 5, 4, 19, 3, ease)

						drawHubBtn(m.Font, memR, "М", 9.5, inMem, false, mouse, btnA)
						drawHubBtn(m.Font, brdR, "Д", 9.5, onBoard, false, mouse, btnA)
						drawHubBtn(m.Font, cpyR, "К", 9.5, false, false, mouse, btnA)
						drawHubBtn(m.Font, sndR, ">", 10, false, false, mouse, btnA)
						drawHubBtn(m.Font, delR, "X", 9.5, false, false, mouse, btnA)

						if hover {
							switch {
							case rl.CheckCollisionPointRec(mouse, memR):
								if inMem {
									hoveredHint = "М: уже есть в Памяти"
								} else {
									hoveredHint = "М: перенести заметку в Память"
								}
							case rl.CheckCollisionPointRec(mouse, brdR):
								hoveredHint = "Д: прикрепить или найти на доске"
							case rl.CheckCollisionPointRec(mouse, cpyR):
								hoveredHint = "К: скопировать в буфер обмена"
							case rl.CheckCollisionPointRec(mouse, sndR):
								hoveredHint = ">: вставить текст в чат"
							case rl.CheckCollisionPointRec(mouse, delR):
								hoveredHint = "X: удалить заметку"
							}
						}
					}
				}

				drawKebabBtn(kebab, open, inMem || onBoard, mouse, alphaMul)
				if hover && rl.CheckCollisionPointRec(mouse, kebab) {
					if open {
						hoveredHint = "Свернуть действия"
					} else {
						hoveredHint = "Действия: память / доска / копия / чат"
					}
				}
			}
			y += pinCardH + pinCardGap
		}
	}
	rl.EndScissorMode()

	m.Scroll.Draw(m.scrollTrackRect(cx, cy), vp.Height, m.totalListH(), alphaMul)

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

	m.Input.Draw(inBox, m.Font, 11.5, "Новая заметка или #тег...", m.focused, alphaMul)
	drawHubBtn(m.Font, m.addBtnRect(cx, cy), "+", 13, false, false, mouse, alphaMul)

	status := "Три точки — меню • < — из чата"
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

// drawLeftArrowIcon рисует минималистичную стрелку «<» в едином стиле с кнопкой «>» в Пинах.
func drawLeftArrowIcon(cx, cy, r float32, col color.RGBA) {
	halfW := r * 0.55
	halfH := r * 0.92
	thick := maxFloat(1.35, r*0.34)
	tip := rl.NewVector2(cx-halfW, cy)
	top := rl.NewVector2(cx+halfW, cy-halfH)
	bot := rl.NewVector2(cx+halfW, cy+halfH)
	rl.DrawLineEx(top, tip, thick, col)
	rl.DrawLineEx(tip, bot, thick, col)
	rl.DrawCircleV(tip, thick*0.48, col)
}
