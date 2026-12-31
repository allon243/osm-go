package ui

import (
	"encoding/json"
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"osm/storage"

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

type memDisplayItem struct {
	isPlan   bool
	factIdx  int
	factText string
	plan     storage.PlanItem
}

type MemoryModule struct {
	Font     rl.Font
	Chat     *InvasiveChat
	Facts    []string
	Plans    *storage.PlanStore
	Weather  *storage.WeatherService
	Calendar *CalendarModule

	CalendarOpen   bool
	SharePinsToAI  bool
	ShareBoardToAI bool

	SearchInput   *TextInput
	searchFocused bool
	Input         *TextInput
	focused       bool
	Scroll        ListScrollbar
	rowMenu       RowActionMenu

	statusText  string
	statusUntil float64
	savePath    string

	OnClearChat     func()
	OnMemoryChanged func()
	OnSendToPins    func(fact string) bool
	HasInPins       func(fact string) bool
	Actions         *ActionBus
}

func NewMemoryModule(font rl.Font, sharedChat *InvasiveChat) *MemoryModule {
	plans := storage.NewPlanStore()
	weather := storage.NewWeatherService()
	m := &MemoryModule{
		Font:           font,
		Chat:           sharedChat,
		Plans:          plans,
		Weather:        weather,
		SharePinsToAI:  true,
		ShareBoardToAI: true,
		SearchInput:    NewTextInput(),
		Input:          NewTextInput(),
		savePath:       resolveOSMDataPath("memory_facts.json"),
	}
	m.Calendar = NewCalendarModule(font, plans, weather)
	m.Calendar.OnBackToMemory = func() {
		m.Calendar.Unfocus()
		m.CalendarOpen = false
	}
	m.Calendar.OnPlansChanged = func() {
		if m.OnMemoryChanged != nil {
			m.OnMemoryChanged()
		}
	}
	m.load()
	return m
}

func (m *MemoryModule) load() {
	raw, err := os.ReadFile(m.savePath)
	if err != nil {
		return
	}
	var legacy []string
	if err := json.Unmarshal(raw, &legacy); err == nil {
		m.Facts = legacy
		return
	}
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
	m.searchFocused = false
	m.Scroll.Dragging = false
	m.Calendar.Unfocus()
}

func (m *MemoryModule) HandleEscape() bool {
	if m.CalendarOpen {
		if m.Calendar.HandleEscape() {
			return true
		}
		m.Calendar.Unfocus()
		m.CalendarOpen = false
		return true
	}
	if m.searchFocused || strings.TrimSpace(m.SearchInput.String()) != "" {
		m.searchFocused = false
		m.SearchInput.Clear()
		return true
	}
	return false
}

func (m *MemoryModule) IsInteracting() bool {
	if m.CalendarOpen {
		return m.Calendar.IsInteracting()
	}
	return m.Scroll.Dragging || m.Input.IsDragging() || m.SearchInput.IsDragging()
}

func (m *MemoryModule) Count() int {
	return len(m.Facts)
}

func (m *MemoryModule) ChatStats() (msgCount int, tokens int) {
	return len(m.Chat.History), m.estimateTokens()
}

func (m *MemoryModule) BuildMemoryPrompt() string {
	var b strings.Builder
	if len(m.Facts) > 0 {
		b.WriteString("Закреплённые факты о пользователе (долгосрочная память):\n")
		for _, f := range m.Facts {
			b.WriteString("- ")
			b.WriteString(f)
			b.WriteByte('\n')
		}
	}
	if m.Plans != nil {
		if planTxt := m.Plans.BuildPromptSummary(time.Now()); planTxt != "" {
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(planTxt)
		}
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

func (m *MemoryModule) displayItems() (items []memDisplayItem, searching bool) {
	q := strings.ToLower(strings.TrimSpace(m.SearchInput.String()))
	if q == "" {
		items = make([]memDisplayItem, len(m.Facts))
		for i, f := range m.Facts {
			items[i] = memDisplayItem{factIdx: i, factText: f}
		}
		return items, false
	}
	for i, f := range m.Facts {
		if strings.Contains(strings.ToLower(f), q) {
			items = append(items, memDisplayItem{factIdx: i, factText: f})
		}
	}
	if m.Plans != nil {
		for _, p := range m.Plans.Search(q) {
			items = append(items, memDisplayItem{isPlan: true, plan: p})
		}
	}
	return items, true
}

// --- Геометрия ---

const (
	memRowH   = float32(25)
	memRowGap = float32(4)
)

func (m *MemoryModule) calendarBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-118, cy-112, 120, 23)
}
func (m *MemoryModule) searchBoxRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+6, cy-112, 112, 23)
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
func (m *MemoryModule) pinsCtxBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+14, cy-82, 48, 17)
}
func (m *MemoryModule) boardCtxBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+66, cy-82, 50, 17)
}

func (m *MemoryModule) totalListH(count int) float32 {
	if count == 0 {
		return 0
	}
	return float32(count)*memRowH + float32(count-1)*memRowGap
}

func (m *MemoryModule) Update(cx, cy float32) (consumed bool) {
	if m.CalendarOpen {
		return m.Calendar.Update(cx, cy)
	}

	items, _ := m.displayItems()
	m.rowMenu.Step(len(items))

	mouse := uiMousePos()
	vp := m.listViewportRect(cx, cy)
	track := m.scrollTrackRect(cx, cy)
	inList := rl.CheckCollisionPointRec(mouse, vp) ||
		rl.CheckCollisionPointRec(mouse, rl.NewRectangle(track.X-6, track.Y, track.Width+12, track.Height))

	if m.Scroll.Update(track, vp.Height, m.totalListH(len(items)), inList) {
		return true
	}

	searchR := m.searchBoxRect(cx, cy)
	hasQuery := strings.TrimSpace(m.SearchInput.String()) != ""
	searchClrR := rl.NewRectangle(searchR.X+searchR.Width-18, searchR.Y+3, 15, 17)
	searchInR := rl.NewRectangle(searchR.X+4, searchR.Y+2, searchR.Width-8, searchR.Height-4)
	if hasQuery {
		searchInR.Width -= 16
	}

	if !(hasQuery && rl.CheckCollisionPointRec(mouse, searchClrR)) && m.SearchInput.HandleMouse(searchInR, m.Font, 9.6) {
		m.searchFocused = true
		m.focused = false
		return true
	}

	inBox := m.inputBoxRect(cx, cy)
	if m.Input.HandleMouse(inBox, m.Font, 11.5) {
		m.focused = true
		m.searchFocused = false
		return true
	}

	if rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
		switch {
		case rl.CheckCollisionPointRec(mouse, m.calendarBtnRect(cx, cy)):
			m.Unfocus()
			m.CalendarOpen = true
			if m.Weather != nil {
				m.Weather.RefreshAsync(CurrentAppSettings().Calendar.WeatherCity, false)
			}
			m.Actions.Record("nav.calendar", "", "Открыть: Календарь планов", true)
			return true

		case hasQuery && rl.CheckCollisionPointRec(mouse, searchClrR):
			m.SearchInput.Clear()
			m.searchFocused = false
			m.Scroll.Offset = 0
			return true

		case rl.CheckCollisionPointRec(mouse, searchR):
			m.searchFocused = true
			m.focused = false
			return true

		case rl.CheckCollisionPointRec(mouse, m.pinsCtxBtnRect(cx, cy)):
			m.SharePinsToAI = !m.SharePinsToAI
			m.save()
			m.Actions.Record("mem.toggle_pins_ctx", "", "Контекст ИИ: Пины вкл/выкл", false)
			if m.SharePinsToAI {
				m.setStatus("Контекст ИИ: Пины ВКЛ", 1.8)
			} else {
				m.setStatus("Контекст ИИ: Пины ВЫКЛ", 1.8)
			}
			return true

		case rl.CheckCollisionPointRec(mouse, m.boardCtxBtnRect(cx, cy)):
			m.ShareBoardToAI = !m.ShareBoardToAI
			m.save()
			m.Actions.Record("mem.toggle_board_ctx", "", "Контекст ИИ: Доска вкл/выкл", false)
			if m.ShareBoardToAI {
				m.setStatus("Контекст ИИ: Доска ВКЛ", 1.8)
			} else {
				m.setStatus("Контекст ИИ: Доска ВЫКЛ", 1.8)
			}
			return true

		case rl.CheckCollisionPointRec(mouse, m.addBtnRect(cx, cy)):
			m.addFactFromInput()
			m.focused = true
			return true

		case rl.CheckCollisionPointRec(mouse, inBox):
			m.focused = true
			m.searchFocused = false
			return true

		case rl.CheckCollisionPointRec(mouse, vp):
			m.focused = false
			m.searchFocused = false
			y := vp.Y - m.Scroll.Offset
			for i, it := range items {
				row := rl.NewRectangle(vp.X, y, vp.Width, memRowH)
				if rl.CheckCollisionPointRec(mouse, row) {
					if it.isPlan {
						m.rowMenu.Close()
						m.Calendar.OpenDate(it.plan.Date, it.plan.Minute)
						m.CalendarOpen = true
						return true
					}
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
								if m.OnSendToPins(it.factText) {
									m.setStatus("Факт отправлен в Пины", 2.0)
								} else {
									m.setStatus("Уже есть в Пинах", 1.8)
								}
							}
							return true
						}
						if rl.CheckCollisionPointRec(mouse, delR) {
							idx := it.factIdx
							if idx >= 0 && idx < len(m.Facts) {
								m.Facts = append(m.Facts[:idx], m.Facts[idx+1:]...)
								m.rowMenu.Close()
								m.save()
								m.setStatus("Факт удалён", 1.8)
								if m.OnMemoryChanged != nil {
									m.OnMemoryChanged()
								}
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
			m.searchFocused = false
			m.rowMenu.Close()
		}
	}

	if m.searchFocused {
		_ = m.SearchInput.UpdateKeyboard(true)
	} else if m.Input.UpdateKeyboard(m.focused) {
		m.addFactFromInput()
	}

	return false
}

func (m *MemoryModule) Draw(cx, cy float32, alphaMul float32) {
	if m.CalendarOpen {
		m.Calendar.Draw(cx, cy, alphaMul)
		return
	}

	mouse := uiMousePos()
	items, searching := m.displayItems()

	// 1. Заголовок
	title := "ПАМЯТЬ • КОНТЕКСТ"
	tw := rl.MeasureTextEx(m.Font, title, 12.5, 0.5).X
	cTitle := ColBorder
	cTitle.A = uint8(255 * alphaMul)
	rl.DrawTextEx(m.Font, title, rl.NewVector2(cx-tw/2, cy-136), 12.5, 0.5, cTitle)

	// 2. Кнопка «КАЛЕНДАРЬ ПЛАНОВ» + единая строка поиска по памяти и планам
	calBtn := m.calendarBtnRect(cx, cy)
	todayCnt := 0
	if m.Plans != nil {
		todayCnt = m.Plans.ActiveCountForDate(time.Now().Format("2006-01-02"))
	}
	calLbl := "КАЛЕНДАРЬ ПЛАНОВ"
	if todayCnt > 0 {
		calLbl = fmt.Sprintf("КАЛЕНДАРЬ (%d)", todayCnt)
	}
	drawHubBtn(m.Font, calBtn, calLbl, 8.2, todayCnt > 0, false, mouse, alphaMul)

	searchR := m.searchBoxRect(cx, cy)
	sBG := colInputBG
	sBG.A = uint8(245 * alphaMul)
	sBrd := ColBorder
	if m.searchFocused {
		sBrd = colBrightCyan
	}
	sBrd.A = uint8(230 * alphaMul)
	rl.DrawRectangleRounded(searchR, 0.3, 6, sBG)
	rl.DrawRectangleRoundedLinesEx(searchR, 0.3, 6, 1, sBrd)

	hasQuery := strings.TrimSpace(m.SearchInput.String()) != ""
	searchClrR := rl.NewRectangle(searchR.X+searchR.Width-18, searchR.Y+3, 15, 17)
	searchInR := rl.NewRectangle(searchR.X+5, searchR.Y+2, searchR.Width-10, searchR.Height-4)
	if hasQuery {
		searchInR.Width -= 16
	}
	m.SearchInput.Draw(searchInR, m.Font, 9.6, "Поиск...", m.searchFocused, alphaMul)
	if hasQuery {
		clrHot := rl.CheckCollisionPointRec(mouse, searchClrR)
		drawHubBtn(m.Font, searchClrR, "×", 9.0, false, clrHot, mouse, alphaMul)
	}

	// 3. Подзаголовок списка + тумблеры доступа ИИ к Пинам и Доске
	sub := fmt.Sprintf("ФАКТЫ (%d)", len(m.Facts))
	if searching {
		sub = fmt.Sprintf("НАЙДЕНО (%d)", len(items))
	}
	cSub := ColMuted
	cSub.A = uint8(220 * alphaMul)
	rl.DrawTextEx(m.Font, sub, rl.NewVector2(cx-118, cy-78), 10, 0.5, cSub)
	rl.DrawTextEx(m.Font, "ИИ:", rl.NewVector2(cx-8, cy-78), 9.5, 0.5, cSub)

	pinsCtxBtn := m.pinsCtxBtnRect(cx, cy)
	boardCtxBtn := m.boardCtxBtnRect(cx, cy)
	drawHubBtn(m.Font, pinsCtxBtn, "ПИНЫ", 8.8, m.SharePinsToAI, false, mouse, alphaMul)
	drawHubBtn(m.Font, boardCtxBtn, "ДОСКА", 8.8, m.ShareBoardToAI, false, mouse, alphaMul)

	hoveredHint := ""
	switch {
	case rl.CheckCollisionPointRec(mouse, calBtn):
		hoveredHint = "Открыть календарь планов и напоминаний"
	case rl.CheckCollisionPointRec(mouse, searchR):
		hoveredHint = "Поиск сразу по фактам памяти и планам"
	case rl.CheckCollisionPointRec(mouse, pinsCtxBtn):
		if m.SharePinsToAI {
			hoveredHint = "Контекст ИИ: Пины включены"
		} else {
			hoveredHint = "Контекст ИИ: Пины скрыты"
		}
	case rl.CheckCollisionPointRec(mouse, boardCtxBtn):
		if m.ShareBoardToAI {
			hoveredHint = "Контекст ИИ: Доска включена"
		} else {
			hoveredHint = "Контекст ИИ: Доска скрыта"
		}
	}

	// 4. Список фактов (и найденных планов при поиске)
	vp := m.listViewportRect(cx, cy)
	hoveredFact := ""

	uiBeginScissor(int32(vp.X)-1, int32(vp.Y)-1, int32(vp.Width)+2, int32(vp.Height)+2)
	if len(items) == 0 {
		empty1 := "Память пока пуста"
		empty2 := "Запишите факт ниже — ОСМ учтёт его"
		if searching {
			empty1 = "Ничего не найдено"
			empty2 = "Попробуйте другой запрос"
		}
		w1 := rl.MeasureTextEx(m.Font, empty1, 11.5, 0.5).X
		w2 := rl.MeasureTextEx(m.Font, empty2, 10, 0.5).X
		cE := ColMuted
		cE.A = uint8(180 * alphaMul)
		rl.DrawTextEx(m.Font, empty1, rl.NewVector2(vp.X+(vp.Width-w1)/2, vp.Y+46), 11.5, 0.5, cE)
		rl.DrawTextEx(m.Font, empty2, rl.NewVector2(vp.X+(vp.Width-w2)/2, vp.Y+64), 10, 0.5, cE)
	} else {
		inVP := rl.CheckCollisionPointRec(mouse, vp)
		y := vp.Y - m.Scroll.Offset
		for i, it := range items {
			row := rl.NewRectangle(vp.X, y, vp.Width, memRowH)
			if row.Y+row.Height >= vp.Y-2 && row.Y <= vp.Y+vp.Height+2 {
				hover := inVP && rl.CheckCollisionPointRec(mouse, row)
				rBG := colInputBG
				rBorder := ColLine
				bA := float32(165)
				planBase, planBright := calendarPlanAccent()
				if it.isPlan {
					rBorder = planBase
					bA = 195
				}
				if hover {
					rBG = colSatHover
					rBorder = ColBorder
					bA = 215
				}
				rBG.A = uint8(float32(rBG.A) * alphaMul)
				rBorder.A = uint8(bA * alphaMul)

				rl.DrawRectangleRounded(row, 0.3, 6, rBG)
				rl.DrawRectangleRoundedLinesEx(row, 0.3, 6, 1, rBorder)

				if it.isPlan {
					dateShort := it.plan.Date
					if len(dateShort) == 10 {
						dateShort = dateShort[8:10] + "." + dateShort[5:7]
					}
					badge := fmt.Sprintf("[%s %s]", dateShort, it.plan.TimeString())
					cB := planBright
					cB.A = uint8(240 * alphaMul)
					rl.DrawTextEx(m.Font, badge, rl.NewVector2(row.X+6, row.Y+7), 8.8, 0.25, cB)
					bw := rl.MeasureTextEx(m.Font, badge+" ", 8.8, 0.25).X

					txtCol := ColText
					if it.plan.Done {
						txtCol = ColMuted
					}
					txtCol.A = uint8(235 * alphaMul)
					cleanP := strings.ReplaceAll(it.plan.Text, "\n", " ")
					fitP := truncateToWidth(m.Font, cleanP, 9.8, 0.35, row.Width-bw-12)
					rl.DrawTextEx(m.Font, fitP, rl.NewVector2(row.X+6+bw, row.Y+6.5), 9.8, 0.35, txtCol)
					if hover {
						hoveredFact = fmt.Sprintf("План %s %s: %s (клик — открыть)", dateShort, it.plan.TimeString(), cleanP)
					}
				} else {
					fact := it.factText
					if hover {
						hoveredFact = fact
					}
					idxCol := ColBorder
					idxCol.A = uint8(220 * alphaMul)
					rl.DrawTextEx(m.Font, fmt.Sprintf("%d.", it.factIdx+1), rl.NewVector2(row.X+7, row.Y+6.5), 10, 0.5, idxCol)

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
							drawHubBtn(m.Font, delRect, "X", 9.5, false, rl.CheckCollisionPointRec(mouse, delRect), mouse, btnA)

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
			}
			y += memRowH + memRowGap
		}
	}
	rl.EndScissorMode()

	m.Scroll.Draw(m.scrollTrackRect(cx, cy), vp.Height, m.totalListH(len(items)), alphaMul)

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
	status := "Факты и планы сохраняются автоматически"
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
