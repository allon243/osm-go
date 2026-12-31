package ui

import (
	"fmt"
	"strings"

	"osm/storage"

	rl "github.com/gen2brain/raylib-go/raylib"
)

// ActionBus — единый регистр действий ОСМ и рекордер пользовательских хоткеев.
// Позволяет записывать итоги действий пользователя и воспроизводить их в фоне без открытия UI.
type ActionBus struct {
	handlers map[string]func(param string)

	recording bool
	executing bool
	steps     []storage.ActionStep
	lastNav   *storage.ActionStep

	noticeText  string
	noticeUntil float64
}

func NewActionBus() *ActionBus {
	return &ActionBus{
		handlers: make(map[string]func(param string)),
	}
}

// Register связывает строковый идентификатор действия с его прямым фоновым исполнителем.
func (b *ActionBus) Register(id string, fn func(param string)) {
	if b == nil || id == "" || fn == nil {
		return
	}
	b.handlers[id] = fn
}

func (b *ActionBus) IsRecording() bool {
	return b != nil && b.recording
}

func (b *ActionBus) StartRecording() {
	if b == nil {
		return
	}
	b.recording = true
	b.steps = nil
	b.lastNav = nil
	b.setNotice("Выполните нужное действие в ОСМ", 3.5)
}

func (b *ActionBus) CancelRecording() {
	if b == nil {
		return
	}
	b.recording = false
	b.steps = nil
	b.lastNav = nil
	b.noticeText = ""
	b.noticeUntil = 0
}

func (b *ActionBus) setNotice(msg string, sec float64) {
	b.noticeText = msg
	b.noticeUntil = rl.GetTime() + sec
}

// isCollapsibleAction возвращает true для действий-установок (FPS, громкость, роль, скин),
// где при многократном изменении за одну запись нужно оставлять только итоговое значение.
func isCollapsibleAction(id string) bool {
	switch id {
	case "rec.set_fps", "rec.set_res", "rec.set_audio", "rec.set_delay",
		"rec.set_source",
		"core.set_role", "core.set_arch", "core.set_model", "core.set_local",
		"tts.set_model", "tts.set_speed", "tts.set_volume", "tts.set_effect",
		"theme.set_preset", "theme.set_style",
		"avatar.set_overlay":
		return true
	}
	return false
}

// Record фиксирует свершившееся действие, если сейчас включён режим записи хоткея.
// Если isNav == true (переход на вкладку), действие сохраняется как запасной вариант
// на случай, если пользователь не сделал никаких других действий.
func (b *ActionBus) Record(id, param, label string, isNav bool) {
	if b == nil || !b.recording || b.executing || id == "" {
		return
	}
	step := storage.ActionStep{
		ID:    id,
		Param: param,
		Label: strings.TrimSpace(label),
	}
	if step.Label == "" {
		step.Label = id
	}

	if isNav {
		cp := step
		b.lastNav = &cp
		if len(b.steps) == 0 {
			b.setNotice("Переход: "+step.Label, 2.2)
		}
		return
	}

	if isCollapsibleAction(id) {
		for i := len(b.steps) - 1; i >= 0; i-- {
			if b.steps[i].ID == id {
				b.steps[i] = step
				b.setNotice("Обновлено: "+step.Label, 2.2)
				return
			}
		}
	}

	// Ограничиваем длину одной цепочки разумным пределом
	if len(b.steps) >= 12 {
		b.setNotice("Лимит: максимум 12 шагов на хоткей", 2.4)
		return
	}

	b.steps = append(b.steps, step)
	b.setNotice("Записано: "+step.Label, 2.4)
}

// RecordDryRun перехватывает разрушительные действия (Шредер, очистка чата/буфера/кэша)
// во время записи хоткея: шаг записывается, но само удаление не выполняется.
// Возвращает true, если реальное выполнение нужно пропустить.
func (b *ActionBus) RecordDryRun(id, param, label string) bool {
	if b == nil || !b.recording || b.executing {
		return false
	}
	b.Record(id, param, label, false)
	b.setNotice("Записано (без выполнения): "+label, 2.6)
	return true
}

func (b *ActionBus) UndoLastStep() {
	if b == nil || !b.recording {
		return
	}
	if len(b.steps) > 0 {
		removed := b.steps[len(b.steps)-1].Label
		b.steps = b.steps[:len(b.steps)-1]
		b.setNotice("Убран шаг: "+removed, 2.0)
		return
	}
	if b.lastNav != nil {
		b.lastNav = nil
		b.setNotice("Выбор сброшен", 1.8)
	}
}

func (b *ActionBus) HasRecordedAction() bool {
	if b == nil {
		return false
	}
	return len(b.steps) > 0 || b.lastNav != nil
}

func (b *ActionBus) StepCount() int {
	if b == nil {
		return 0
	}
	if len(b.steps) > 0 {
		return len(b.steps)
	}
	if b.lastNav != nil {
		return 1
	}
	return 0
}

// ActiveSummary возвращает текст для верхней плашки во время записи хоткея.
func (b *ActionBus) ActiveSummary() string {
	if b == nil {
		return ""
	}
	if rl.GetTime() < b.noticeUntil && b.noticeText != "" {
		return b.noticeText
	}
	if len(b.steps) == 1 {
		return b.steps[0].Label
	}
	if len(b.steps) > 1 {
		last := b.steps[len(b.steps)-1].Label
		return fmt.Sprintf("%s (+ ещё %d)", last, len(b.steps)-1)
	}
	if b.lastNav != nil {
		return b.lastNav.Label
	}
	return "Кликните по нужной кнопке в ОСМ..."
}

// Finalize завершает запись и возвращает итоговый список шагов и автоназвание хоткея.
func (b *ActionBus) Finalize() (steps []storage.ActionStep, autoName string) {
	if b == nil {
		return nil, ""
	}
	defer b.CancelRecording()

	if len(b.steps) > 0 {
		steps = append([]storage.ActionStep(nil), b.steps...)
	} else if b.lastNav != nil {
		steps = []storage.ActionStep{*b.lastNav}
	} else {
		return nil, ""
	}

	if len(steps) == 1 {
		return steps, steps[0].Label
	}
	last := steps[len(steps)-1].Label
	return steps, fmt.Sprintf("%s (+%d)", last, len(steps)-1)
}

// Execute последовательно выполняет записанные шаги напрямую в фоне.
func (b *ActionBus) Execute(steps []storage.ActionStep) {
	if b == nil || len(steps) == 0 {
		return
	}
	b.executing = true
	defer func() { b.executing = false }()

	for _, st := range steps {
		if fn, ok := b.handlers[st.ID]; ok {
			fn(st.Param)
		} else {
			fmt.Printf("OSM ACTION: неизвестное действие %q\n", st.ID)
		}
	}
}
