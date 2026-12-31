package storage

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type PlanItem struct {
	ID        string `json:"id"`
	Date      string `json:"date"`   // Формат YYYY-MM-DD
	Minute    int    `json:"minute"` // 0..1439 (минуты от начала суток)
	Text      string `json:"text"`
	Done      bool   `json:"done,omitempty"`
	Notified  bool   `json:"notified,omitempty"`
	CreatedAt int64  `json:"created_at,omitempty"`
}

func (p PlanItem) TimeString() string {
	m := p.Minute
	if m < 0 {
		m = 0
	} else if m > 1439 {
		m = 1439
	}
	return fmt.Sprintf("%02d:%02d", m/60, m%60)
}

func (p PlanItem) ScheduledTime(loc *time.Location) (time.Time, bool) {
	if loc == nil {
		loc = time.Local
	}
	d, err := time.ParseInLocation("2006-01-02", p.Date, loc)
	if err != nil {
		return time.Time{}, false
	}
	m := p.Minute
	if m < 0 {
		m = 0
	} else if m > 1439 {
		m = 1439
	}
	return d.Add(time.Duration(m) * time.Minute), true
}

type PlanStore struct {
	mu       sync.RWMutex
	savePath string
	items    []PlanItem
}

func NewPlanStore() *PlanStore {
	s := &PlanStore{
		savePath: ResolveOSMDataPath("plans.json"),
	}
	s.load()
	return s
}

func (s *PlanStore) load() {
	raw, err := os.ReadFile(s.savePath)
	if err != nil {
		return
	}
	var loaded []PlanItem
	if err := json.Unmarshal(raw, &loaded); err != nil {
		return
	}
	valid := make([]PlanItem, 0, len(loaded))
	for _, it := range loaded {
		it.Text = strings.TrimSpace(it.Text)
		if it.Text == "" || it.Date == "" {
			continue
		}
		if it.Minute < 0 {
			it.Minute = 0
		} else if it.Minute > 1439 {
			it.Minute = 1439
		}
		if it.ID == "" {
			it.ID = fmt.Sprintf("p%d", time.Now().UnixNano())
		}
		valid = append(valid, it)
	}
	s.items = valid
	s.sortLocked()
}

func (s *PlanStore) sortLocked() {
	sort.SliceStable(s.items, func(i, j int) bool {
		if s.items[i].Date != s.items[j].Date {
			return s.items[i].Date < s.items[j].Date
		}
		if s.items[i].Minute != s.items[j].Minute {
			return s.items[i].Minute < s.items[j].Minute
		}
		return s.items[i].CreatedAt < s.items[j].CreatedAt
	})
}

func (s *PlanStore) saveLocked() {
	if s.savePath == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(s.savePath), 0755); err != nil {
		return
	}
	if raw, err := json.MarshalIndent(s.items, "", "  "); err == nil {
		_ = os.WriteFile(s.savePath, raw, 0644)
	}
}

func (s *PlanStore) Add(date string, minute int, text string) (PlanItem, bool) {
	text = strings.TrimSpace(text)
	if text == "" || strings.TrimSpace(date) == "" {
		return PlanItem{}, false
	}
	if minute < 0 {
		minute = 0
	} else if minute > 1439 {
		minute = 1439
	}

	now := time.Now()
	item := PlanItem{
		ID:        fmt.Sprintf("p%d", now.UnixNano()),
		Date:      date,
		Minute:    minute,
		Text:      text,
		CreatedAt: now.Unix(),
	}
	// Если план добавлен на уже прошедшее время — не будим ОСМ мгновенно
	if sched, ok := item.ScheduledTime(now.Location()); ok && sched.Before(now.Add(-1*time.Minute)) {
		item.Notified = true
	}

	s.mu.Lock()
	s.items = append(s.items, item)
	s.sortLocked()
	s.saveLocked()
	s.mu.Unlock()
	return item, true
}

func (s *PlanStore) ToggleDone(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.items {
		if s.items[i].ID == id {
			s.items[i].Done = !s.items[i].Done
			s.saveLocked()
			return true
		}
	}
	return false
}

func (s *PlanStore) Update(id string, minute int, text string) bool {
	text = strings.TrimSpace(text)
	if id == "" || text == "" {
		return false
	}
	if minute < 0 {
		minute = 0
	} else if minute > 1439 {
		minute = 1439
	}

	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.items {
		if s.items[i].ID == id {
			s.items[i].Minute = minute
			s.items[i].Text = text
			if sched, ok := s.items[i].ScheduledTime(now.Location()); ok {
				s.items[i].Notified = sched.Before(now.Add(-1 * time.Minute))
			}
			s.sortLocked()
			s.saveLocked()
			return true
		}
	}
	return false
}

func (s *PlanStore) Delete(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.items {
		if s.items[i].ID == id {
			s.items = append(s.items[:i], s.items[i+1:]...)
			s.saveLocked()
			return true
		}
	}
	return false
}

func (s *PlanStore) PlansForDate(date string) []PlanItem {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []PlanItem
	for _, it := range s.items {
		if it.Date == date {
			out = append(out, it)
		}
	}
	return out
}

func (s *PlanStore) ActiveCountForDate(date string) int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cnt := 0
	for _, it := range s.items {
		if it.Date == date && !it.Done {
			cnt++
		}
	}
	return cnt
}

// MonthDayCounts возвращает количество планов на каждый день указанного месяца (day -> [total, active]).
func (s *PlanStore) MonthDayCounts(year int, month time.Month) map[int][2]int {
	prefix := fmt.Sprintf("%04d-%02d-", year, int(month))
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make(map[int][2]int)
	for _, it := range s.items {
		if !strings.HasPrefix(it.Date, prefix) || len(it.Date) != 10 {
			continue
		}
		var day int
		if _, err := fmt.Sscanf(it.Date[8:10], "%d", &day); err == nil && day >= 1 && day <= 31 {
			cur := out[day]
			cur[0]++
			if !it.Done {
				cur[1]++
			}
			out[day] = cur
		}
	}
	return out
}

func (s *PlanStore) Search(query string) []PlanItem {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()

	var out []PlanItem
	for _, it := range s.items {
		if strings.Contains(strings.ToLower(it.Text), q) ||
			strings.Contains(it.Date, q) ||
			strings.Contains(it.TimeString(), q) {
			out = append(out, it)
		}
	}
	return out
}

// PopDuePlans возвращает планы, чьё время наступило (в окне последних 6 часов), и помечает их как озвученные.
// Сильно просроченные (>6 ч) тихо помечаются без внезапного пробуждения при старте.
func (s *PlanStore) PopDuePlans(now time.Time) []PlanItem {
	s.mu.Lock()
	defer s.mu.Unlock()

	var due []PlanItem
	dirty := false
	loc := now.Location()

	for i := range s.items {
		it := &s.items[i]
		if it.Done || it.Notified {
			continue
		}
		sched, ok := it.ScheduledTime(loc)
		if !ok || sched.After(now) {
			continue
		}
		it.Notified = true
		dirty = true
		if now.Sub(sched) <= 6*time.Hour {
			due = append(due, *it)
		}
	}
	if dirty {
		s.saveLocked()
	}
	return due
}

// BuildPromptSummary формирует блок ближайших планов (на 7 дней) для контекста ИИ.
func (s *PlanStore) BuildPromptSummary(now time.Time) string {
	s.mu.RLock()
	defer s.mu.RUnlock()

	today := now.Format("2006-01-02")
	tomorrow := now.AddDate(0, 0, 1).Format("2006-01-02")
	limitDate := now.AddDate(0, 0, 7).Format("2006-01-02")

	var lines []string
	for _, it := range s.items {
		if it.Done || it.Date < today || it.Date > limitDate {
			continue
		}
		dayTag := it.Date
		switch it.Date {
		case today:
			dayTag = "Сегодня (" + it.Date + ")"
		case tomorrow:
			dayTag = "Завтра (" + it.Date + ")"
		}
		lines = append(lines, fmt.Sprintf("- %s в %s: %s", dayTag, it.TimeString(), it.Text))
		if len(lines) >= 15 {
			break
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return "Календарь планов пользователя (ближайшие задачи):\n" + strings.Join(lines, "\n") + "\n"
}
