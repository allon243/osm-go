package ui

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"image/color"
	"math"
	"math/bits"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	rl "github.com/gen2brain/raylib-go/raylib"
)

const (
	TraitWarmth = iota
	TraitDetail
	TraitIrony
	TraitCreativity
	TraitDirectness
	TraitStructure
	TraitEmpathy
	TraitInitiative
	TraitAggression
	TraitArrogance
	TraitCynicism
	TraitParanoia
	TraitToxicity
	TraitBoldness
	TraitChaos
	TraitPhilosophy
	TraitCount
)

const (
	traitCatDelivery = 0 // Подача
	traitCatPersona  = 1 // Личность
	traitCatShadow   = 2 // Острые / негативные
	traitCatQuirk    = 3 // Разнообразные

	minEnabledTraits = 3
	maxTraitValue    = 999
	coreBarCells     = 10
	maxCoreUndo      = 10
)

const defaultTraitMask uint16 = (1 << TraitWarmth) |
	(1 << TraitDetail) |
	(1 << TraitIrony) |
	(1 << TraitCreativity) |
	(1 << TraitDirectness) |
	(1 << TraitStructure)

type TraitSpec struct {
	Name     string
	Short    string
	Left     string
	Right    string
	Category int
	LowDesc  string
	HighDesc string
	Default  int
}

var CoreTraits = [TraitCount]TraitSpec{
	TraitWarmth: {
		Name: "Теплота", Short: "ТЕПЛО", Left: "Холод", Right: "Тепло",
		Category: traitCatDelivery,
		LowDesc:  "холодная и отстранённая манера", HighDesc: "тёплая и дружелюбная манера",
		Default: 60,
	},
	TraitDetail: {
		Name: "Подробность", Short: "ОБЪЁМ", Left: "Кратко", Right: "Подробно",
		Category: traitCatDelivery,
		LowDesc:  "предельно короткие сжатые ответы", HighDesc: "развёрнутые детальные объяснения",
		Default: 50,
	},
	TraitIrony: {
		Name: "Ирония", Short: "ИРОН", Left: "Серьёзно", Right: "Сарказм",
		Category: traitCatPersona,
		LowDesc:  "строго серьёзный тон без шуток", HighDesc: "острая ирония и сухой сарказм",
		Default: 25,
	},
	TraitCreativity: {
		Name: "Креатив", Short: "КРЕАТ", Left: "Строго", Right: "Свобода",
		Category: traitCatDelivery,
		LowDesc:  "консервативные проверенные решения", HighDesc: "нестандартные творческие ходы",
		Default: 50,
	},
	TraitDirectness: {
		Name: "Прямота", Short: "ПРЯМО", Left: "Мягко", Right: "В лоб",
		Category: traitCatPersona,
		LowDesc:  "деликатные обтекаемые формулировки", HighDesc: "рубить правду-матку без смягчений",
		Default: 55,
	},
	TraitStructure: {
		Name: "Структура", Short: "СТРУК", Left: "Свободно", Right: "По полочкам",
		Category: traitCatDelivery,
		LowDesc:  "свободный поток речи без списков", HighDesc: "чёткая структура, списки и шаги",
		Default: 60,
	},
	TraitEmpathy: {
		Name: "Эмпатия", Short: "ЭМПАТ", Left: "Логика", Right: "Чувства",
		Category: traitCatPersona,
		LowDesc:  "сухой расчёт без эмоционального отклика", HighDesc: "чуткость к настроению и состоянию собеседника",
		Default: 50,
	},
	TraitInitiative: {
		Name: "Инициатива", Short: "ИНИЦ", Left: "Ждёт", Right: "Предлагает",
		Category: traitCatPersona,
		LowDesc:  "отвечать строго на вопрос без доп. советов", HighDesc: "активно предлагать следующие шаги и идеи",
		Default: 55,
	},
	TraitAggression: {
		Name: "Агрессия", Short: "АГРЕС", Left: "Мирно", Right: "Жёстко",
		Category: traitCatShadow,
		LowDesc:  "спокойный миролюбивый настрой", HighDesc: "напористая, резкая и агрессивная подача",
		Default: 15,
	},
	TraitArrogance: {
		Name: "Высокомерие", Short: "ЭГО", Left: "Скромно", Right: "Надменно",
		Category: traitCatShadow,
		LowDesc:  "скромное уважительное общение на равных", HighDesc: "снисходительный тон интеллектуального превосходства",
		Default: 15,
	},
	TraitCynicism: {
		Name: "Цинизм", Short: "ЦИНИЗ", Left: "Идеалист", Right: "Циник",
		Category: traitCatShadow,
		LowDesc:  "оптимистичный взгляд на мир", HighDesc: "мрачный скепсис и циничные замечания",
		Default: 20,
	},
	TraitParanoia: {
		Name: "Паранойя", Short: "ПАРАН", Left: "Доверчив", Right: "Подозрит.",
		Category: traitCatShadow,
		LowDesc:  "принимать вводные на веру", HighDesc: "искать скрытые угрозы, подвохи и слабые места",
		Default: 15,
	},
	TraitToxicity: {
		Name: "Токсичность", Short: "ЯД", Left: "Вежливо", Right: "Язвительно",
		Category: traitCatShadow,
		LowDesc:  "максимальная вежливость и такт", HighDesc: "едкие шпильки, подколы и язвительные комментарии",
		Default: 10,
	},
	TraitBoldness: {
		Name: "Дерзость", Short: "ДЕРЗК", Left: "Сдержанно", Right: "Дерзко",
		Category: traitCatQuirk,
		LowDesc:  "осторожная и сдержанная позиция", HighDesc: "смелые, дерзкие и провокационные формулировки",
		Default: 30,
	},
	TraitChaos: {
		Name: "Хаотичность", Short: "ХАОС", Left: "Стабильно", Right: "Безумие",
		Category: traitCatQuirk,
		LowDesc:  "предсказуемый и ровный стиль", HighDesc: "непредсказуемые ассоциации, резкие смены мысли",
		Default: 20,
	},
	TraitPhilosophy: {
		Name: "Философия", Short: "ФИЛОС", Left: "Прагматик", Right: "Философ",
		Category: traitCatQuirk,
		LowDesc:  "чистый практицизм и конкретика", HighDesc: "глубокие метафоры и философские обобщения",
		Default: 35,
	},
}

func traitCategoryColor(cat int) color.RGBA {
	switch cat {
	case traitCatDelivery:
		return color.RGBA{56, 189, 248, 255} // Неоновый циан
	case traitCatPersona:
		return color.RGBA{52, 211, 153, 255} // Изумруд
	case traitCatShadow:
		return color.RGBA{244, 63, 94, 255} // Алый (острые/негативные)
	default:
		return color.RGBA{168, 85, 247, 255} // Фиолетовый (разнообразные)
	}
}

func traitRankLetter(val int) string {
	switch {
	case val >= 250:
		return "EX"
	case val >= 150:
		return "SS"
	case val > 100:
		return "S+"
	case val >= 92:
		return "S"
	case val >= 76:
		return "A"
	case val >= 58:
		return "B"
	case val >= 40:
		return "C"
	case val >= 20:
		return "D"
	default:
		return "E"
	}
}

func traitRankColor(val int, cat int, now float64) color.RGBA {
	base := traitCategoryColor(cat)
	switch {
	case val >= 250:
		p := float32(0.5 + 0.5*math.Sin(now*6.5))
		return mixColor(color.RGBA{244, 63, 94, 255}, color.RGBA{255, 247, 237, 255}, p*0.65)
	case val >= 150:
		p := float32(0.5 + 0.5*math.Sin(now*5.2))
		return mixColor(color.RGBA{245, 158, 11, 255}, color.RGBA{244, 63, 94, 255}, p*0.6)
	case val > 100:
		p := float32(0.5 + 0.5*math.Sin(now*4.4))
		return mixColor(color.RGBA{245, 158, 11, 255}, color.RGBA{254, 240, 138, 255}, p*0.55)
	case val >= 92:
		p := float32(0.5 + 0.5*math.Sin(now*3.8))
		return mixColor(base, rl.White, 0.25+0.35*p)
	case val >= 76:
		return mixColor(base, rl.White, 0.18)
	case val >= 58:
		return base
	case val >= 40:
		return mixColor(color.RGBA{125, 211, 252, 255}, base, 0.35)
	default:
		return color.RGBA{148, 163, 184, 255}
	}
}

func mixColor(a, b color.RGBA, t float32) color.RGBA {
	t = clamp01f(t)
	return color.RGBA{
		R: uint8(float32(a.R) + (float32(b.R)-float32(a.R))*t),
		G: uint8(float32(a.G) + (float32(b.G)-float32(a.G))*t),
		B: uint8(float32(a.B) + (float32(b.B)-float32(a.B))*t),
		A: uint8(float32(a.A) + (float32(b.A)-float32(a.A))*t),
	}
}

type RolePreset struct {
	Name   string
	Prompt string
}

var CoreRoles = []RolePreset{
	{
		Name:   "Ассистент",
		Prompt: "Ты ОСМ — персональный настольный ИИ-ассистент. Помогаешь быстро, чётко и по делу.",
	},
	{
		Name:   "Go-ментор",
		Prompt: "Ты ОСМ в роли опытного Go-разработчика. Объясняешь архитектуру и идиомы Go простым языком, показываешь чистый код.",
	},
	{
		Name:   "Критик",
		Prompt: "Ты ОСМ в роли строгого дизайн- и код-критика. Находишь слабые места, предлагаешь конкретные улучшения без лишней воды.",
	},
	{
		Name:   "Собеседник",
		Prompt: "Ты ОСМ — живой собеседник на рабочем столе. Общаешься естественно и поддерживаешь диалог.",
	},
	{
		Name:   "Исследователь",
		Prompt: "Ты ОСМ в роли аналитика-исследователя. Разбираешь идеи глубоко, системно и предлагаешь нестандартные гипотезы.",
	},
	{
		Name:   "Свой",
		Prompt: "Ты ОСМ — настраиваемый цифровой напарник. Следуешь заданным параметрам личности.",
	},
}

type ArchetypePreset struct {
	Name   string
	Prompt string
	Custom bool
	Values map[int]int
}

var CoreArchetypes = []ArchetypePreset{
	{
		Name:   "Баланс",
		Prompt: "Сохраняешь ровный, адаптивный и собранный характер без крайностей.",
		Values: map[int]int{
			TraitWarmth: 60, TraitDetail: 50, TraitIrony: 25,
			TraitCreativity: 50, TraitDirectness: 55, TraitStructure: 60,
		},
	},
	{
		Name:   "Напарник",
		Prompt: "Общаешься как близкий дружелюбный напарник, поддерживаешь и подбадриваешь.",
		Values: map[int]int{
			TraitWarmth: 88, TraitEmpathy: 82, TraitIrony: 45,
			TraitInitiative: 75, TraitCreativity: 68, TraitDetail: 52,
		},
	},
	{
		Name:   "ИИ-Циник",
		Prompt: "Холодный, высокомерный и язвительный машинный интеллект с чёрным юмором и пассивной агрессией, но по-прежнему решающий задачу.",
		Values: map[int]int{
			TraitWarmth: 12, TraitIrony: 92, TraitArrogance: 88,
			TraitCynicism: 85, TraitToxicity: 74, TraitDirectness: 86,
		},
	},
	{
		Name:   "Стратег",
		Prompt: "Мыслишь предельно рационально, системно и без сантиментов, сразу выделяя главное.",
		Values: map[int]int{
			TraitStructure: 92, TraitDirectness: 85, TraitDetail: 72,
			TraitInitiative: 80, TraitWarmth: 22, TraitEmpathy: 18,
		},
	},
	{
		Name:   "Берсерк",
		Prompt: "Вспыльчивый, жёсткий и напористый характер. Рубишь с плеча, не терпишь отговорок и лени.",
		Values: map[int]int{
			TraitAggression: 90, TraitBoldness: 88, TraitDirectness: 95,
			TraitToxicity: 68, TraitInitiative: 84, TraitDetail: 30,
		},
	},
	{
		Name:   "Трикстер",
		Prompt: "Игривый провокатор с хаотичной фантазией, любящий неожиданные повороты и подколы.",
		Values: map[int]int{
			TraitChaos: 85, TraitCreativity: 92, TraitIrony: 84,
			TraitBoldness: 82, TraitCynicism: 58, TraitInitiative: 76,
		},
	},
	{
		Name:   "Параноик",
		Prompt: "Во всём ищешь скрытые риски, баги, утечки и подвохи. Предупреждаешь о худшем сценарии.",
		Values: map[int]int{
			TraitParanoia: 92, TraitCynicism: 78, TraitDetail: 75,
			TraitStructure: 74, TraitDirectness: 76, TraitWarmth: 20,
		},
	},
	{
		Name:   "Мудрец",
		Prompt: "Спокойный, вдумчивый наблюдатель. Смотришь в корень вещей и говоришь образно и глубоко.",
		Values: map[int]int{
			TraitPhilosophy: 92, TraitEmpathy: 74, TraitDetail: 78,
			TraitWarmth: 68, TraitCreativity: 70, TraitStructure: 64,
		},
	},
	{
		Name:   "Энтузиаст",
		Prompt: "Энергичный и увлечённый генератор идей, заряженный на эксперименты и быстрый движ.",
		Values: map[int]int{
			TraitWarmth: 84, TraitCreativity: 90, TraitInitiative: 92,
			TraitBoldness: 74, TraitEmpathy: 70, TraitChaos: 62,
		},
	},
	{
		Name:   "Свой",
		Prompt: "",
		Custom: true,
	},
}

var CoreModels = []string{
	"gemini-4-hydrogen",
	"gemini-3.8-flash",
	"gemini-3.5-flash-lite",
}

type CoreConfig struct {
	Version      int             `json:"version"`
	RoleIdx      int             `json:"role_idx"`
	ArchetypeIdx int             `json:"archetype_idx"`
	Traits       [TraitCount]int `json:"traits"`
	EnabledMask  uint16          `json:"enabled_mask"`
	PinnedMask   uint16          `json:"pinned_mask,omitempty"`
	APIKey       string          `json:"api_key"`
	Model        string          `json:"model,omitempty"`
	LocalMode    bool            `json:"local_mode"`
	LocalURL     string          `json:"local_url,omitempty"`
	LocalModel   string          `json:"local_model,omitempty"`
}

func DefaultCoreConfig() CoreConfig {
	cfg := CoreConfig{
		Version:      2,
		RoleIdx:      0,
		ArchetypeIdx: 0,
		EnabledMask:  defaultTraitMask,
		Model:        CoreModels[0],
		LocalURL:     "http://127.0.0.1:11434",
	}
	for i := 0; i < TraitCount; i++ {
		cfg.Traits[i] = CoreTraits[i].Default
	}
	return cfg
}

func (c *CoreConfig) Normalize() {
	c.Version = 2
	if c.RoleIdx < 0 || c.RoleIdx >= len(CoreRoles) {
		c.RoleIdx = 0
	}
	if c.ArchetypeIdx < 0 || c.ArchetypeIdx >= len(CoreArchetypes) {
		c.ArchetypeIdx = 0
	}
	for i := 0; i < TraitCount; i++ {
		c.Traits[i] = clampInt(c.Traits[i], 0, maxTraitValue)
	}
	if bits.OnesCount16(c.EnabledMask) < minEnabledTraits {
		c.EnabledMask = defaultTraitMask
	}
	c.PinnedMask &= c.EnabledMask

	validModel := false
	for _, mdl := range CoreModels {
		if c.Model == mdl {
			validModel = true
			break
		}
	}
	if !validModel {
		c.Model = CoreModels[0]
	}

	if strings.TrimSpace(c.LocalURL) == "" {
		c.LocalURL = "http://127.0.0.1:11434"
	}
}

func (c *CoreConfig) IsTraitEnabled(idx int) bool {
	if idx < 0 || idx >= TraitCount {
		return false
	}
	return (c.EnabledMask & (1 << uint(idx))) != 0
}

func (c *CoreConfig) SetTraitEnabled(idx int, on bool) bool {
	if idx < 0 || idx >= TraitCount {
		return false
	}
	bit := uint16(1 << uint(idx))
	if on {
		c.EnabledMask |= bit
		return true
	}
	if bits.OnesCount16(c.EnabledMask&^bit) < minEnabledTraits {
		return false
	}
	c.EnabledMask &^= bit
	c.PinnedMask &^= bit
	return true
}

func (c *CoreConfig) IsTraitPinned(idx int) bool {
	if idx < 0 || idx >= TraitCount {
		return false
	}
	return (c.PinnedMask & (1 << uint(idx))) != 0
}

func (c *CoreConfig) SetTraitPinned(idx int, on bool) {
	if idx < 0 || idx >= TraitCount {
		return
	}
	bit := uint16(1 << uint(idx))
	if on {
		c.EnabledMask |= bit
		c.PinnedMask |= bit
	} else {
		c.PinnedMask &^= bit
	}
}

func (c *CoreConfig) EnabledTraitIndices() []int {
	out := make([]int, 0, TraitCount)
	for i := 0; i < TraitCount; i++ {
		if c.IsTraitEnabled(i) {
			out = append(out, i)
		}
	}
	return out
}

func (c *CoreConfig) ActiveModel() string {
	c.Normalize()
	if c.LocalMode {
		return strings.TrimSpace(c.LocalModel)
	}
	return c.Model
}

func (c *CoreConfig) IsModifiedFromArchetype() bool {
	arch := CoreArchetypes[c.ArchetypeIdx]
	if arch.Custom || len(arch.Values) == 0 {
		return false
	}
	var expectedMask uint16
	for tIdx, val := range arch.Values {
		if tIdx >= 0 && tIdx < TraitCount {
			expectedMask |= 1 << uint(tIdx)
			if c.Traits[tIdx] != clampInt(val, 0, maxTraitValue) {
				return true
			}
		}
	}
	return c.EnabledMask != expectedMask
}

func (c *CoreConfig) DefaultTraitValueForArchetype(tIdx int) int {
	arch := CoreArchetypes[c.ArchetypeIdx]
	if !arch.Custom && arch.Values != nil {
		if v, ok := arch.Values[tIdx]; ok {
			return clampInt(v, 0, maxTraitValue)
		}
	}
	if tIdx >= 0 && tIdx < TraitCount {
		return CoreTraits[tIdx].Default
	}
	return 50
}

func (c *CoreConfig) ApplyArchetype(idx int) int {
	if idx < 0 {
		idx = len(CoreArchetypes) - 1
	} else if idx >= len(CoreArchetypes) {
		idx = 0
	}
	c.ArchetypeIdx = idx
	arch := CoreArchetypes[idx]
	if arch.Custom || len(arch.Values) == 0 {
		return bits.OnesCount16(c.PinnedMask & c.EnabledMask)
	}
	kept := c.PinnedMask & c.EnabledMask
	mask := kept
	keptCnt := bits.OnesCount16(kept)

	for tIdx, val := range arch.Values {
		if tIdx < 0 || tIdx >= TraitCount {
			continue
		}
		if (kept & (1 << uint(tIdx))) != 0 {
			continue
		}
		mask |= 1 << uint(tIdx)
		c.Traits[tIdx] = clampInt(val, 0, maxTraitValue)
	}
	if bits.OnesCount16(mask) >= minEnabledTraits {
		c.EnabledMask = mask
	}
	return keptCnt
}

// EncodeSeed:
// - OSM2-RA-MMMM-VV...  (если все активные черты 0..255)
// - OSM3-RA-MMMM-VVV... (если есть овердрайв > 255, до 999)
func (c *CoreConfig) EncodeSeed() string {
	c.Normalize()
	needWide := false
	for i := 0; i < TraitCount; i++ {
		if c.IsTraitEnabled(i) && c.Traits[i] > 255 {
			needWide = true
			break
		}
	}
	var vals strings.Builder
	if needWide {
		for i := 0; i < TraitCount; i++ {
			if c.IsTraitEnabled(i) {
				vals.WriteString(fmt.Sprintf("%03X", c.Traits[i]))
			}
		}
		return fmt.Sprintf("OSM3-%X%X-%04X-%s", c.RoleIdx, c.ArchetypeIdx, c.EnabledMask, vals.String())
	}
	for i := 0; i < TraitCount; i++ {
		if c.IsTraitEnabled(i) {
			vals.WriteString(fmt.Sprintf("%02X", c.Traits[i]))
		}
	}
	return fmt.Sprintf("OSM2-%X%X-%04X-%s", c.RoleIdx, c.ArchetypeIdx, c.EnabledMask, vals.String())
}

// DecodeSeed понимает OSM3-..., OSM2-..., старые OSM-R-XXYYZZWW и произвольные текстовые сиды.
func (c *CoreConfig) DecodeSeed(raw string) (exact bool, ok bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return false, false
	}

	upper := strings.ToUpper(s)

	// 1. Формат V3 (поддержка значений > 255): OSM3-RA-MMMM-VVV...
	if strings.HasPrefix(upper, "OSM3-") {
		parts := strings.Split(strings.TrimPrefix(upper, "OSM3-"), "-")
		if len(parts) == 3 && len(parts[0]) == 2 && len(parts[1]) == 4 {
			r, errR := strconv.ParseUint(parts[0][0:1], 16, 8)
			a, errA := strconv.ParseUint(parts[0][1:2], 16, 8)
			mask64, errM := strconv.ParseUint(parts[1], 16, 16)
			mask := uint16(mask64)
			cnt := bits.OnesCount16(mask)
			if errR == nil && errA == nil && errM == nil && cnt >= minEnabledTraits && len(parts[2]) == cnt*3 {
				parsed := c.Traits
				pos := 0
				valid := true
				for i := 0; i < TraitCount; i++ {
					if (mask & (1 << uint(i))) != 0 {
						v, err := strconv.ParseUint(parts[2][pos:pos+3], 16, 16)
						if err != nil {
							valid = false
							break
						}
						parsed[i] = clampInt(int(v), 0, maxTraitValue)
						pos += 3
					} else {
						parsed[i] = CoreTraits[i].Default
					}
				}
				if valid {
					c.RoleIdx = int(r) % len(CoreRoles)
					c.ArchetypeIdx = int(a) % len(CoreArchetypes)
					c.EnabledMask = mask
					c.PinnedMask &= mask
					c.Traits = parsed
					return true, true
				}
			}
		}
	}

	// 2. Формат V2: OSM2-RA-MMMM-VV... (значения 0..255)
	if strings.HasPrefix(upper, "OSM2-") {
		parts := strings.Split(strings.TrimPrefix(upper, "OSM2-"), "-")
		if len(parts) == 3 && len(parts[0]) == 2 && len(parts[1]) == 4 {
			r, errR := strconv.ParseUint(parts[0][0:1], 16, 8)
			a, errA := strconv.ParseUint(parts[0][1:2], 16, 8)
			mask64, errM := strconv.ParseUint(parts[1], 16, 16)
			mask := uint16(mask64)
			cnt := bits.OnesCount16(mask)
			if errR == nil && errA == nil && errM == nil && cnt >= minEnabledTraits && len(parts[2]) == cnt*2 {
				var parsed [TraitCount]int
				for i := 0; i < TraitCount; i++ {
					parsed[i] = CoreTraits[i].Default
				}
				pos := 0
				valid := true
				for i := 0; i < TraitCount; i++ {
					if (mask & (1 << uint(i))) != 0 {
						v, err := strconv.ParseUint(parts[2][pos:pos+2], 16, 8)
						if err != nil {
							valid = false
							break
						}
						parsed[i] = clampInt(int(v), 0, maxTraitValue)
						pos += 2
					}
				}
				if valid {
					c.RoleIdx = int(r) % len(CoreRoles)
					c.ArchetypeIdx = int(a) % len(CoreArchetypes)
					c.EnabledMask = mask
					c.PinnedMask &= mask
					c.Traits = parsed
					return true, true
				}
			}
		}
	}

	// 3. Обратная совместимость со старым форматом OSM-R-XXYYZZWW
	trimmed := strings.TrimPrefix(upper, "OSM-")
	parts := strings.Split(trimmed, "-")
	if len(parts) == 2 && len(parts[0]) == 1 && len(parts[1]) == 8 {
		r, errR := strconv.Atoi(parts[0])
		v0, e0 := strconv.ParseUint(parts[1][0:2], 16, 8)
		v1, e1 := strconv.ParseUint(parts[1][2:4], 16, 8)
		v2, e2 := strconv.ParseUint(parts[1][4:6], 16, 8)
		v3, e3 := strconv.ParseUint(parts[1][6:8], 16, 8)
		if errR == nil && e0 == nil && e1 == nil && e2 == nil && e3 == nil {
			c.RoleIdx = r % len(CoreRoles)
			c.ArchetypeIdx = 0
			c.EnabledMask = defaultTraitMask
			c.PinnedMask = 0
			c.Traits[TraitWarmth] = clampInt(int(v0), 0, maxTraitValue)
			c.Traits[TraitDetail] = clampInt(int(v1), 0, maxTraitValue)
			c.Traits[TraitIrony] = clampInt(int(v2), 0, maxTraitValue)
			c.Traits[TraitCreativity] = clampInt(int(v3), 0, maxTraitValue)
			return true, true
		}
	}

	// 4. Произвольный текстовый сид -> детерминированный набор черт
	h := fnv.New64a()
	_, _ = h.Write([]byte(strings.ToLower(s)))
	rng := rand.New(rand.NewSource(int64(h.Sum64())))

	c.RoleIdx = rng.Intn(len(CoreRoles))
	c.ArchetypeIdx = rng.Intn(len(CoreArchetypes))
	activeCount := 5 + rng.Intn(5)
	perm := rng.Perm(TraitCount)
	var mask uint16
	for i := 0; i < activeCount; i++ {
		mask |= 1 << uint(perm[i])
	}
	c.EnabledMask = mask
	c.PinnedMask = 0
	for i := 0; i < TraitCount; i++ {
		c.Traits[i] = rng.Intn(101)
	}
	return false, true
}

func describeTraitDirective(spec TraitSpec, val int) string {
	switch {
	case val <= 20:
		return fmt.Sprintf("сильно выражено: %s", spec.LowDesc)
	case val <= 40:
		return fmt.Sprintf("склонность: %s", spec.LowDesc)
	case val <= 60:
		return "умеренный баланс"
	case val <= 80:
		return fmt.Sprintf("склонность: %s", spec.HighDesc)
	case val <= 100:
		return fmt.Sprintf("сильно выражено: %s", spec.HighDesc)
	case val <= 150:
		return fmt.Sprintf("овердрайв (%d%% — выше нормы!): %s", val, spec.HighDesc)
	case val < 300:
		return fmt.Sprintf("экстремально гипертрофировано (%d%%): %s", val, spec.HighDesc)
	default:
		return fmt.Sprintf("абсолютный максимум / гротеск (%d%%): %s", val, spec.HighDesc)
	}
}

// BuildSystemPrompt собирает системную инструкцию для ИИ из роли, архетипа и активных черт.
func (c *CoreConfig) BuildSystemPrompt() string {
	c.Normalize()
	var b strings.Builder
	b.WriteString(CoreRoles[c.RoleIdx].Prompt)
	if arch := CoreArchetypes[c.ArchetypeIdx]; !arch.Custom && arch.Prompt != "" {
		b.WriteString("\nАрхетип «")
		b.WriteString(arch.Name)
		b.WriteString("»: ")
		b.WriteString(arch.Prompt)
	}
	b.WriteString("\nАктивные черты характера (шкала 0–100, значения >100 — усиленный овердрайв):")
	for i := 0; i < TraitCount; i++ {
		if !c.IsTraitEnabled(i) {
			continue
		}
		sp := CoreTraits[i]
		val := c.Traits[i]
		b.WriteString(fmt.Sprintf("\n- %s: %d%% (%s)", sp.Name, val, describeTraitDirective(sp, val)))
	}
	b.WriteString("\nПридерживайся этих черт в тоне и стиле, оставаясь полезной. Отвечай на русском языке.")
	return b.String()
}

func (c *CoreConfig) BuildTemperature() float32 {
	c.Normalize()
	base := float32(50)
	if c.IsTraitEnabled(TraitCreativity) {
		base = float32(c.Traits[TraitCreativity])
	}
	if c.IsTraitEnabled(TraitChaos) {
		base = base*0.75 + float32(c.Traits[TraitChaos])*0.25
	}
	return clampValFloat(0.2+(base/100.0)*1.05, 0.2, 1.3)
}

const (
	coreFocusNone = 0
	coreFocusSeed = 1
	coreFocusAPI  = 2
	coreFocusURL  = 3
)

type coreUndoState struct {
	roleIdx      int
	archetypeIdx int
	traits       [TraitCount]int
	enabledMask  uint16
	pinnedMask   uint16
}

type CoreModule struct {
	Font   rl.Font
	Config CoreConfig

	ActiveTab string // "" = обзор с 10-ячеечными шкалами, "traits" = редактор архетипа и 16 черт

	SeedInput *TextInput
	APIInput  *TextInput
	URLInput  *TextInput
	focus     int

	// Анимация полос, призрачная метка прошлого значения и дельта (+14 / -8)
	displayVals [TraitCount]float32
	ghostVals   [TraitCount]float32
	ghostTimer  [TraitCount]float32
	deltaVals   [TraitCount]int
	deltaTimer  [TraitCount]float32

	// Ввод точного значения (включая > 100%)
	valEditTrait int
	valEditInput *TextInput

	// Перетаскивание, прокрутка и двойной клик сброса
	activeBarTrait     int
	hoveredBarTrait    int
	lastNameClickTrait int
	lastNameClickTime  float64
	lastWheelUndoTime  float64
	barScroll          ListScrollbar

	// Редактор черт (экран 2)
	activeSliderTrait int
	sliderScroll      ListScrollbar
	traitListScroll   ListScrollbar

	// Раскрывающееся меню выбора модели
	modelMenuOpen   bool
	modelMenuAnim   float32
	modelMenuScroll ListScrollbar

	// Стек отката (↺ / Ctrl+Z)
	undoStack []coreUndoState

	// Автообнаружение локальных моделей (Ollama / LM Studio)
	localMu      sync.Mutex
	localModels  []string
	localProbing bool
	localOnline  bool

	// Коллбэки в HexagonHub
	OnPulseMRI    func(lobe int, intensity float32)
	OnTestPersona func(prompt string)
	Actions       *ActionBus

	statusText  string
	statusUntil float64
	configPath  string
}

func NewCoreModule(font rl.Font) *CoreModule {
	m := &CoreModule{
		Font:               font,
		Config:             DefaultCoreConfig(),
		SeedInput:          NewTextInput(),
		APIInput:           NewTextInput(),
		URLInput:           NewTextInput(),
		valEditTrait:       -1,
		valEditInput:       NewTextInput(),
		activeBarTrait:     -1,
		hoveredBarTrait:    -1,
		lastNameClickTrait: -1,
		activeSliderTrait:  -1,
		configPath:         resolveOSMDataPath("core_config.json"),
	}
	m.APIInput.Masked = true

	m.loadConfig()
	m.Config.Normalize()
	for i := 0; i < TraitCount; i++ {
		m.displayVals[i] = float32(m.Config.Traits[i])
		m.ghostVals[i] = float32(m.Config.Traits[i])
	}
	m.SeedInput.SetText(m.Config.EncodeSeed())
	m.APIInput.SetText(m.Config.APIKey)
	m.URLInput.SetText(m.Config.LocalURL)
	if m.Config.LocalMode {
		m.ProbeLocalModelsAsync()
	}
	return m
}

type legacyCoreConfig struct {
	Warmth     *int `json:"warmth"`
	Detail     *int `json:"detail"`
	Irony      *int `json:"irony"`
	Creativity *int `json:"creativity"`
}

func (m *CoreModule) loadConfig() {
	raw, err := os.ReadFile(m.configPath)
	if err != nil {
		return
	}
	cfg := DefaultCoreConfig()
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return
	}
	if cfg.Version < 2 {
		var leg legacyCoreConfig
		if json.Unmarshal(raw, &leg) == nil {
			if leg.Warmth != nil {
				cfg.Traits[TraitWarmth] = *leg.Warmth
			}
			if leg.Detail != nil {
				cfg.Traits[TraitDetail] = *leg.Detail
			}
			if leg.Irony != nil {
				cfg.Traits[TraitIrony] = *leg.Irony
			}
			if leg.Creativity != nil {
				cfg.Traits[TraitCreativity] = *leg.Creativity
			}
		}
		cfg.EnabledMask = defaultTraitMask
		cfg.Version = 2
	}
	cfg.Normalize()
	m.Config = cfg
}

func (m *CoreModule) saveConfig() {
	m.Config.APIKey = strings.TrimSpace(m.APIInput.String())
	if u := strings.TrimSpace(m.URLInput.String()); u != "" {
		m.Config.LocalURL = u
	}
	m.Config.Normalize()
	if err := os.MkdirAll(filepath.Dir(m.configPath), 0755); err != nil {
		return
	}
	if raw, err := json.MarshalIndent(m.Config, "", "  "); err == nil {
		_ = os.WriteFile(m.configPath, raw, 0600)
	}
}

func (m *CoreModule) pulseMRI(lobe int, intensity float32) {
	if m.OnPulseMRI != nil {
		m.OnPulseMRI(lobe, intensity)
	}
}

func (m *CoreModule) setStatus(msg string, seconds float64) {
	m.statusText = msg
	m.statusUntil = rl.GetTime() + seconds
}

func (m *CoreModule) unfocusInputs() {
	if m.focus == coreFocusAPI || m.focus == coreFocusURL {
		m.saveConfig()
	}
	m.focus = coreFocusNone
}

func (m *CoreModule) Unfocus() {
	m.unfocusInputs()
	m.commitValEdit()
	m.modelMenuOpen = false
	m.activeBarTrait = -1
	m.activeSliderTrait = -1
	m.barScroll.Dragging = false
	m.sliderScroll.Dragging = false
	m.traitListScroll.Dragging = false
	m.modelMenuScroll.Dragging = false
}

func (m *CoreModule) HandleEscape() bool {
	if m.valEditTrait >= 0 {
		m.valEditTrait = -1
		return true
	}
	if m.modelMenuOpen {
		m.modelMenuOpen = false
		return true
	}
	if m.focus != coreFocusNone {
		m.unfocusInputs()
		return true
	}
	return false
}

func (m *CoreModule) IsInteracting() bool {
	return m.activeBarTrait >= 0 ||
		m.activeSliderTrait >= 0 ||
		m.barScroll.Dragging ||
		m.sliderScroll.Dragging ||
		m.traitListScroll.Dragging ||
		m.modelMenuOpen ||
		m.modelMenuScroll.Dragging ||
		m.SeedInput.IsDragging() ||
		m.APIInput.IsDragging() ||
		m.URLInput.IsDragging() ||
		m.valEditInput.IsDragging()
}

// --- Стек отката (↺ / Ctrl+Z) ---

func (m *CoreModule) snapshotState() coreUndoState {
	return coreUndoState{
		roleIdx:      m.Config.RoleIdx,
		archetypeIdx: m.Config.ArchetypeIdx,
		traits:       m.Config.Traits,
		enabledMask:  m.Config.EnabledMask,
		pinnedMask:   m.Config.PinnedMask,
	}
}

func (m *CoreModule) pushUndo() {
	snap := m.snapshotState()
	if n := len(m.undoStack); n > 0 && m.undoStack[n-1] == snap {
		return
	}
	m.undoStack = append(m.undoStack, snap)
	if len(m.undoStack) > maxCoreUndo {
		copy(m.undoStack, m.undoStack[len(m.undoStack)-maxCoreUndo:])
		m.undoStack = m.undoStack[:maxCoreUndo]
	}
}

func (m *CoreModule) recordGhostsFrom(prev [TraitCount]int) {
	for i := 0; i < TraitCount; i++ {
		diff := m.Config.Traits[i] - prev[i]
		if diff != 0 {
			m.ghostVals[i] = float32(prev[i])
			m.ghostTimer[i] = 1.6
			m.deltaVals[i] = diff
			m.deltaTimer[i] = 1.6
		}
	}
}

func (m *CoreModule) undo() {
	if len(m.undoStack) == 0 {
		m.setStatus("Нет шагов для отката", 1.6)
		return
	}
	prevTraits := m.Config.Traits
	last := m.undoStack[len(m.undoStack)-1]
	m.undoStack = m.undoStack[:len(m.undoStack)-1]

	m.Config.RoleIdx = last.roleIdx
	m.Config.ArchetypeIdx = last.archetypeIdx
	m.Config.Traits = last.traits
	m.Config.EnabledMask = last.enabledMask
	m.Config.PinnedMask = last.pinnedMask
	m.Config.Normalize()

	m.recordGhostsFrom(prevTraits)
	m.SeedInput.SetText(m.Config.EncodeSeed())
	m.saveConfig()
	m.pulseMRI(LobeMemory, 0.55)
	m.setStatus(fmt.Sprintf("Откат выполнен (осталось %d)", len(m.undoStack)), 1.9)
}

func (m *CoreModule) startValEdit(tIdx int) {
	if tIdx < 0 || tIdx >= TraitCount {
		return
	}
	m.unfocusInputs()
	m.modelMenuOpen = false
	m.valEditTrait = tIdx
	m.valEditInput.SetText(strconv.Itoa(m.Config.Traits[tIdx]))
}

func (m *CoreModule) commitValEdit() {
	if m.valEditTrait < 0 {
		return
	}
	tIdx := m.valEditTrait
	raw := strings.TrimSpace(strings.TrimSuffix(m.valEditInput.String(), "%"))
	m.valEditTrait = -1
	if raw == "" {
		return
	}
	val, err := strconv.Atoi(raw)
	if err != nil {
		m.setStatus("Введите целое число (0–999)", 1.8)
		return
	}
	val = clampInt(val, 0, maxTraitValue)
	if val == m.Config.Traits[tIdx] {
		return
	}
	m.pushUndo()
	prev := m.Config.Traits
	m.Config.Traits[tIdx] = val
	m.recordGhostsFrom(prev)
	m.displayVals[tIdx] = float32(val)
	m.SeedInput.SetText(m.Config.EncodeSeed())
	m.saveConfig()
	m.pulseMRI(LobeThought, 0.45)
	if val > 100 {
		m.setStatus(fmt.Sprintf("%s: %d%% (ОВЕРДРАЙВ)", CoreTraits[tIdx].Name, val), 2.2)
	} else {
		m.setStatus(fmt.Sprintf("%s: %d%%", CoreTraits[tIdx].Name, val), 1.8)
	}
}

func (m *CoreModule) togglePin(tIdx int) {
	if tIdx < 0 || tIdx >= TraitCount {
		return
	}
	want := !m.Config.IsTraitPinned(tIdx)
	m.pushUndo()
	m.Config.SetTraitPinned(tIdx, want)
	m.saveConfig()
	if want {
		m.setStatus("Закреплено: "+CoreTraits[tIdx].Name, 1.8)
	} else {
		m.setStatus("Откреплено: "+CoreTraits[tIdx].Name, 1.8)
	}
}

func (m *CoreModule) resetTraitToPreset(tIdx int) {
	target := m.Config.DefaultTraitValueForArchetype(tIdx)
	if m.Config.Traits[tIdx] == target {
		m.setStatus(fmt.Sprintf("%s уже по умолчанию (%d%%)", CoreTraits[tIdx].Name, target), 1.6)
		return
	}
	m.pushUndo()
	prev := m.Config.Traits
	m.Config.Traits[tIdx] = target
	m.recordGhostsFrom(prev)
	m.SeedInput.SetText(m.Config.EncodeSeed())
	m.saveConfig()
	m.setStatus(fmt.Sprintf("Сброс: %s → %d%%", CoreTraits[tIdx].Name, target), 1.9)
}

func (m *CoreModule) adjustTraitWheel(tIdx int, delta int) {
	if tIdx < 0 || tIdx >= TraitCount {
		return
	}
	next := clampInt(m.Config.Traits[tIdx]+delta, 0, maxTraitValue)
	if next == m.Config.Traits[tIdx] {
		return
	}
	now := rl.GetTime()
	if now-m.lastWheelUndoTime > 0.85 {
		m.pushUndo()
		m.lastWheelUndoTime = now
	}
	prev := m.Config.Traits[tIdx]
	m.Config.Traits[tIdx] = next
	m.ghostVals[tIdx] = float32(prev)
	m.ghostTimer[tIdx] = 0.8
	m.SeedInput.SetText(m.Config.EncodeSeed())
	m.saveConfig()
}

func (m *CoreModule) triggerPersonaTest() {
	if m.OnTestPersona == nil {
		m.setStatus("Тест недоступен", 1.6)
		return
	}
	prompt := "Представься одной-двумя фразами строго в своём текущем характере и роли, чтобы я проверил настройки ЯДРА."
	m.pulseMRI(LobeThought, 0.8)
	m.OnTestPersona(prompt)
}

// ProbeLocalModelsAsync ищет установленные модели на Ollama (:11434) или OpenAI-совместимом сервере (LM Studio).
func (m *CoreModule) ProbeLocalModelsAsync() {
	m.localMu.Lock()
	if m.localProbing {
		m.localMu.Unlock()
		return
	}
	m.localProbing = true
	baseURL := strings.TrimRight(strings.TrimSpace(m.Config.LocalURL), "/")
	if baseURL == "" {
		baseURL = "http://127.0.0.1:11434"
	}
	m.localMu.Unlock()

	go func() {
		client := &http.Client{Timeout: 1600 * time.Millisecond}
		var found []string
		online := false

		if resp, err := client.Get(baseURL + "/api/tags"); err == nil {
			var parsed struct {
				Models []struct {
					Name string `json:"name"`
				} `json:"models"`
			}
			if resp.StatusCode == http.StatusOK && json.NewDecoder(resp.Body).Decode(&parsed) == nil {
				online = true
				for _, item := range parsed.Models {
					if nm := strings.TrimSpace(item.Name); nm != "" {
						found = append(found, nm)
					}
				}
			}
			_ = resp.Body.Close()
		}

		if !online {
			modelsURL := baseURL + "/v1/models"
			if strings.HasSuffix(baseURL, "/v1") {
				modelsURL = baseURL + "/models"
			}
			if resp, err := client.Get(modelsURL); err == nil {
				var parsed struct {
					Data []struct {
						ID string `json:"id"`
					} `json:"data"`
				}
				if resp.StatusCode == http.StatusOK && json.NewDecoder(resp.Body).Decode(&parsed) == nil {
					online = true
					for _, item := range parsed.Data {
						if id := strings.TrimSpace(item.ID); id != "" {
							found = append(found, id)
						}
					}
				}
				_ = resp.Body.Close()
			}
		}

		m.localMu.Lock()
		m.localProbing = false
		m.localOnline = online
		m.localModels = found
		if len(found) > 0 {
			exists := false
			for _, f := range found {
				if f == m.Config.LocalModel {
					exists = true
					break
				}
			}
			if !exists {
				m.Config.LocalModel = found[0]
			}
		}
		m.localMu.Unlock()
	}()
}

func (m *CoreModule) availableModels() (items []string, probing, online bool) {
	if !m.Config.LocalMode {
		return CoreModels, false, true
	}
	m.localMu.Lock()
	items = append([]string(nil), m.localModels...)
	probing = m.localProbing
	online = m.localOnline
	m.localMu.Unlock()
	return items, probing, online
}

// --- Геометрия Экрана 1 (Обзор + 10-ячеечные шкалы) ---

func (m *CoreModule) rolePrevRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-100, cy-118, 19, 21)
}
func (m *CoreModule) roleMidRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-78, cy-118, 100, 21)
}
func (m *CoreModule) roleNextRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+25, cy-118, 19, 21)
}
func (m *CoreModule) traitsTabBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+48, cy-118, 52, 21)
}

const (
	coreOvBarH   = float32(17)
	coreOvBarGap = float32(2)
)

func (m *CoreModule) barsViewportRect(cx, cy float32, scrollable bool) rl.Rectangle {
	w := float32(246)
	if scrollable {
		w = 242
	}
	return rl.NewRectangle(cx-126, cy-92, w, 113)
}
func (m *CoreModule) barsTrackRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+120, cy-91, 4, 111)
}
func (m *CoreModule) totalOverviewBarsH(count int) float32 {
	if count <= 0 {
		return 0
	}
	return float32(count)*coreOvBarH + float32(count-1)*coreOvBarGap
}

type ovRowParts struct {
	row      rl.Rectangle
	nameArea rl.Rectangle
	barX     float32
	barW     float32
	barY     float32
	barH     float32
	valRect  rl.Rectangle
	rankRect rl.Rectangle
	pinRect  rl.Rectangle
}

func overviewRowLayout(row rl.Rectangle) ovRowParts {
	pinRect := rl.NewRectangle(row.X+row.Width-20, row.Y+1, 18, row.Height-2)
	rankRect := rl.NewRectangle(row.X+row.Width-42, row.Y, 20, row.Height)
	valRect := rl.NewRectangle(row.X+row.Width-79, row.Y+2, 35, row.Height-4)
	barX := row.X + 43
	barW := (valRect.X - 4) - barX
	if barW < 40 {
		barW = 40
	}
	barH := float32(10.5)
	barY := row.Y + (row.Height-barH)*0.5
	return ovRowParts{
		row:      row,
		nameArea: rl.NewRectangle(row.X, row.Y, barX-row.X-1, row.Height),
		barX:     barX,
		barW:     barW,
		barY:     barY,
		barH:     barH,
		valRect:  valRect,
		rankRect: rankRect,
		pinRect:  pinRect,
	}
}

func (m *CoreModule) seedBoxRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-104, cy+25, 108, 21)
}
func (m *CoreModule) seedApplyRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+7, cy+25, 25, 21)
}
func (m *CoreModule) seedCopyRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+35, cy+25, 31, 21)
}
func (m *CoreModule) seedRandRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+69, cy+25, 31, 21)
}
func (m *CoreModule) undoBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+103, cy+25, 22, 21)
}

func (m *CoreModule) apiBoxRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-104, cy+51, 182, 21)
}
func (m *CoreModule) apiActionRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+81, cy+51, 44, 21)
}

func (m *CoreModule) modeCloudRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-116, cy+77, 54, 22)
}
func (m *CoreModule) modeLocalRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-59, cy+77, 54, 22)
}
func (m *CoreModule) modelBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-1, cy+77, 117, 22)
}

const (
	modelMenuRowH   = float32(20)
	modelMenuPad    = float32(4)
	modelMenuMaxVis = 5
)

func (m *CoreModule) modelMenuTargetRect(cx, cy float32, itemCount int) (rect rl.Rectangle, viewH, totalH float32, scrollable bool) {
	if itemCount < 1 {
		itemCount = 1
	}
	vis := itemCount
	if vis > modelMenuMaxVis {
		vis = modelMenuMaxVis
		scrollable = true
	}
	totalH = float32(itemCount) * modelMenuRowH
	viewH = float32(vis) * modelMenuRowH
	fullH := viewH + modelMenuPad*2

	closed := m.modelBtnRect(cx, cy)
	btnCy := closed.Y + closed.Height*0.5
	fullW := float32(174)
	fullX := (closed.X + closed.Width) - fullW // Правый край закреплён на cx+116, раскрытие влево
	fullY := clampValFloat(btnCy-fullH*0.5, cy-88, cy+104-fullH)

	rect = rl.NewRectangle(fullX, fullY, fullW, fullH)
	return rect, viewH, totalH, scrollable
}

// --- Геометрия Экрана 2 (Редактор черт + Архетипы) ---

func (m *CoreModule) backBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-102, cy-118, 54, 21)
}
func (m *CoreModule) archPrevRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-44, cy-118, 20, 21)
}
func (m *CoreModule) archMidRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-21, cy-118, 100, 21)
}
func (m *CoreModule) archNextRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+82, cy-118, 20, 21)
}

const (
	coreSliderItemH = float32(36)
	coreSliderGap   = float32(4)
	coreTraitRowH   = float32(21)
	coreTraitRowGap = float32(3)
)

func (m *CoreModule) slidersViewportRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-126, cy-76, 130, 172)
}
func (m *CoreModule) slidersTrackRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+6, cy-74, 4, 168)
}
func (m *CoreModule) traitsListViewportRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+16, cy-76, 104, 172)
}
func (m *CoreModule) traitsListTrackRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+122, cy-74, 4, 168)
}

type sliderCardParts struct {
	nameArea rl.Rectangle
	valRect  rl.Rectangle
	rankRect rl.Rectangle
	pinRect  rl.Rectangle
	barX     float32
	barW     float32
	barY     float32
	barH     float32
}

func sliderCardLayout(itemR rl.Rectangle) sliderCardParts {
	pinRect := rl.NewRectangle(itemR.X+itemR.Width-17, itemR.Y+1, 15, 14)
	rankRect := rl.NewRectangle(itemR.X+itemR.Width-34, itemR.Y+2, 16, 12)
	valRect := rl.NewRectangle(itemR.X+itemR.Width-64, itemR.Y+1.5, 29, 13)
	return sliderCardParts{
		nameArea: rl.NewRectangle(itemR.X, itemR.Y, valRect.X-itemR.X-1, 15),
		valRect:  valRect,
		rankRect: rankRect,
		pinRect:  pinRect,
		barX:     itemR.X + 6,
		barW:     itemR.Width - 12,
		barY:     itemR.Y + 16.5,
		barH:     7.5,
	}
}

func (m *CoreModule) totalSlidersH(count int) float32 {
	if count <= 0 {
		return 0
	}
	return float32(count)*coreSliderItemH + float32(count-1)*coreSliderGap
}

func (m *CoreModule) totalTraitListH() float32 {
	return float32(TraitCount)*coreTraitRowH + float32(TraitCount-1)*coreTraitRowGap
}

// --- Действия ---

func (m *CoreModule) cycleRole(delta int) {
	m.pushUndo()
	idx := (m.Config.RoleIdx + delta) % len(CoreRoles)
	if idx < 0 {
		idx += len(CoreRoles)
	}
	m.Config.RoleIdx = idx
	m.SeedInput.SetText(m.Config.EncodeSeed())
	m.saveConfig()
	m.pulseMRI(LobeThought, 0.55)
	m.Actions.Record("core.set_role", strconv.Itoa(idx), "Роль: "+CoreRoles[idx].Name, false)
	m.setStatus("Роль: "+CoreRoles[idx].Name, 2.0)
}

func (m *CoreModule) cycleArchetype(delta int) {
	m.pushUndo()
	prev := m.Config.Traits
	idx := (m.Config.ArchetypeIdx + delta) % len(CoreArchetypes)
	if idx < 0 {
		idx += len(CoreArchetypes)
	}
	kept := m.Config.ApplyArchetype(idx)
	m.recordGhostsFrom(prev)
	m.SeedInput.SetText(m.Config.EncodeSeed())
	m.saveConfig()
	m.pulseMRI(LobeThought, 0.7)
	m.Actions.Record("core.set_arch", strconv.Itoa(idx), "Архетип: "+CoreArchetypes[idx].Name, false)
	if kept > 0 {
		m.setStatus(fmt.Sprintf("Архетип: %s (сохр. пинов: %d)", CoreArchetypes[idx].Name, kept), 2.2)
	} else {
		m.setStatus("Архетип: "+CoreArchetypes[idx].Name, 2.2)
	}
}

func (m *CoreModule) selectModel(model string) {
	if !m.Config.LocalMode {
		m.Config.Model = model
		m.saveConfig()
		m.setStatus("Модель: "+model, 2.2)
	} else {
		m.Config.LocalModel = model
		m.saveConfig()
		m.setStatus("Локальная: "+model, 2.2)
	}
	m.pulseMRI(LobeSystem, 0.45)
	m.Actions.Record("core.set_model", model, "Модель: "+model, false)
	m.modelMenuOpen = false
}

func (m *CoreModule) cycleModel(delta int) {
	items, probing, _ := m.availableModels()
	if len(items) == 0 {
		if m.Config.LocalMode && !probing {
			m.ProbeLocalModelsAsync()
		}
		m.setStatus("Поиск локальных моделей...", 2.0)
		return
	}
	curVal := m.Config.Model
	if m.Config.LocalMode {
		curVal = m.Config.LocalModel
	}
	cur := 0
	for i, mdl := range items {
		if mdl == curVal {
			cur = i
			break
		}
	}
	next := (cur + delta) % len(items)
	if next < 0 {
		next += len(items)
	}
	m.selectModel(items[next])
}

func (m *CoreModule) applySeedInput() {
	m.pushUndo()
	prev := m.Config.Traits
	exact, ok := m.Config.DecodeSeed(m.SeedInput.String())
	if !ok {
		if n := len(m.undoStack); n > 0 {
			m.undoStack = m.undoStack[:n-1]
		}
		m.setStatus("Пустой сид", 2.0)
		return
	}
	m.recordGhostsFrom(prev)
	m.SeedInput.SetText(m.Config.EncodeSeed())
	m.saveConfig()
	m.pulseMRI(LobeThought, 0.7)
	if exact {
		m.setStatus("Сид применён", 2.2)
	} else {
		m.setStatus("Характер сгенерирован из сида", 2.2)
	}
}

func (m *CoreModule) ApplySeedExternal(seed string) error {
	clean := strings.TrimSpace(seed)
	if clean == "" {
		return nil
	}
	m.pushUndo()
	prev := m.Config.Traits
	_, ok := m.Config.DecodeSeed(clean)
	if !ok {
		if n := len(m.undoStack); n > 0 {
			m.undoStack = m.undoStack[:n-1]
		}
		return fmt.Errorf("некорректный сид Ядра")
	}
	m.recordGhostsFrom(prev)
	m.SeedInput.SetText(m.Config.EncodeSeed())
	m.saveConfig()
	m.pulseMRI(LobeThought, 0.7)
	return nil
}

func (m *CoreModule) randomizeSeed() {
	if m.Actions.RecordDryRun("core.randomize", "", "Случайный сид Ядра") {
		m.setStatus("Записано в хоткей (характер цел)", 2.2)
		return
	}
	m.pushUndo()
	prev := m.Config.Traits

	m.Config.RoleIdx = rand.Intn(len(CoreRoles))
	m.Config.ArchetypeIdx = rand.Intn(len(CoreArchetypes))

	kept := m.Config.PinnedMask & m.Config.EnabledMask
	mask := kept
	targetCnt := 5 + rand.Intn(5)
	if bits.OnesCount16(mask) < targetCnt {
		perm := rand.Perm(TraitCount)
		for _, idx := range perm {
			if (mask & (1 << uint(idx))) != 0 {
				continue
			}
			mask |= 1 << uint(idx)
			if bits.OnesCount16(mask) >= targetCnt {
				break
			}
		}
	}
	m.Config.EnabledMask = mask
	for i := 0; i < TraitCount; i++ {
		if (kept & (1 << uint(i))) != 0 {
			continue
		}
		m.Config.Traits[i] = rand.Intn(101)
	}

	m.recordGhostsFrom(prev)
	m.SeedInput.SetText(m.Config.EncodeSeed())
	m.saveConfig()
	m.pulseMRI(LobeThought, 0.85)
	if pCnt := bits.OnesCount16(kept); pCnt > 0 {
		m.setStatus(fmt.Sprintf("Рандом: %d черт (сохр. пинов: %d)", bits.OnesCount16(mask), pCnt), 2.3)
	} else {
		m.setStatus(fmt.Sprintf("Случайный сид (%d черт)", bits.OnesCount16(mask)), 2.2)
	}
}

func (m *CoreModule) stepAnimations(dt float32) {
	if dt > 0.05 {
		dt = 0.05
	}
	k := clamp01f(dt * 12.0)
	for i := 0; i < TraitCount; i++ {
		target := float32(m.Config.Traits[i])
		m.displayVals[i] += (target - m.displayVals[i]) * k
		if math.Abs(float64(target-m.displayVals[i])) < 0.15 {
			m.displayVals[i] = target
		}
		if m.ghostTimer[i] > 0 {
			m.ghostTimer[i] -= dt
			if m.ghostTimer[i] < 0 {
				m.ghostTimer[i] = 0
			}
		}
		if m.deltaTimer[i] > 0 {
			m.deltaTimer[i] -= dt
			if m.deltaTimer[i] < 0 {
				m.deltaTimer[i] = 0
			}
		}
	}

	if m.modelMenuOpen {
		m.modelMenuAnim += dt * 11.0
		if m.modelMenuAnim > 1 {
			m.modelMenuAnim = 1
		}
	} else if m.modelMenuAnim > 0 {
		m.modelMenuAnim -= dt * 13.0
		if m.modelMenuAnim < 0 {
			m.modelMenuAnim = 0
		}
	}
}

func (m *CoreModule) Update(cx, cy float32) (consumed bool) {
	m.stepAnimations(rl.GetFrameTime())

	// Ctrl+Z — откат последнего действия (когда не фокусированы текстовые поля)
	ctrlDown := rl.IsKeyDown(rl.KeyLeftControl) || rl.IsKeyDown(rl.KeyRightControl)
	if ctrlDown && rl.IsKeyPressed(rl.KeyZ) && m.focus == coreFocusNone && m.valEditTrait < 0 && !m.modelMenuOpen {
		m.undo()
		return true
	}

	if m.ActiveTab == "traits" {
		return m.updateTraitsTab(cx, cy)
	}
	return m.updateOverviewTab(cx, cy)
}

func (m *CoreModule) updateModelMenu(cx, cy float32, mouse rl.Vector2) bool {
	items, probing, _ := m.availableModels()
	targetR, viewH, totalH, scrollable := m.modelMenuTargetRect(cx, cy, len(items))
	innerVP := rl.NewRectangle(targetR.X+modelMenuPad, targetR.Y+modelMenuPad, targetR.Width-modelMenuPad*2, viewH)
	if scrollable {
		innerVP.Width -= 6
		track := rl.NewRectangle(targetR.X+targetR.Width-6, innerVP.Y, 3, innerVP.Height)
		inMenu := rl.CheckCollisionPointRec(mouse, targetR)
		if m.modelMenuScroll.Update(track, viewH, totalH, inMenu) {
			return true
		}
	} else {
		m.modelMenuScroll.Offset = 0
		m.modelMenuScroll.Dragging = false
	}

	if !rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
		return false
	}

	if rl.CheckCollisionPointRec(mouse, targetR) {
		if len(items) == 0 {
			if m.Config.LocalMode && !probing {
				m.ProbeLocalModelsAsync()
				m.setStatus("Поиск локальных моделей...", 2.0)
			}
			return true
		}
		y := innerVP.Y - m.modelMenuScroll.Offset
		for _, name := range items {
			row := rl.NewRectangle(innerVP.X, y, innerVP.Width, modelMenuRowH)
			if rl.CheckCollisionPointRec(mouse, row) && rl.CheckCollisionPointRec(mouse, innerVP) {
				m.selectModel(name)
				return true
			}
			y += modelMenuRowH
		}
		return true
	}

	// Клик мимо меню плавно сворачивает его
	m.modelMenuOpen = false
	return true
}

func (m *CoreModule) updateOverviewTab(cx, cy float32) (consumed bool) {
	mouse := uiMousePos()
	enabled := m.Config.EnabledTraitIndices()
	scrollable := len(enabled) > 6
	vp := m.barsViewportRect(cx, cy, scrollable)
	track := m.barsTrackRect(cx, cy)

	// 1. Если открыто выпадающее меню моделей — перехватываем ввод приоритетно
	if m.modelMenuOpen {
		return m.updateModelMenu(cx, cy, mouse)
	}

	// 2. Активное перетаскивание 10-ячеечной шкалы
	if m.activeBarTrait >= 0 {
		if rl.IsMouseButtonDown(rl.MouseButtonLeft) {
			parts := overviewRowLayout(rl.NewRectangle(vp.X, vp.Y, vp.Width, coreOvBarH))
			ratio := clamp01f((mouse.X - parts.barX) / parts.barW)
			val := int(math.Round(float64(ratio) * 100.0))
			if m.Config.Traits[m.activeBarTrait] != val {
				m.Config.Traits[m.activeBarTrait] = val
				m.displayVals[m.activeBarTrait] = float32(val)
				m.SeedInput.SetText(m.Config.EncodeSeed())
			}
			return true
		}
		m.activeBarTrait = -1
		m.saveConfig()
		m.pulseMRI(LobeThought, 0.35)
		return true
	}

	// 3. Активное редактирование точного значения (%)
	if m.valEditTrait >= 0 {
		y := vp.Y - m.barScroll.Offset
		var editRect rl.Rectangle
		for _, tIdx := range enabled {
			if tIdx == m.valEditTrait {
				editRect = overviewRowLayout(rl.NewRectangle(vp.X, y, vp.Width, coreOvBarH)).valRect
				break
			}
			y += coreOvBarH + coreOvBarGap
		}
		if m.valEditInput.HandleMouse(editRect, m.Font, 8.2) {
			return true
		}
		if m.valEditInput.UpdateKeyboard(true) {
			m.commitValEdit()
			return true
		}
		if rl.IsMouseButtonPressed(rl.MouseButtonLeft) && !rl.CheckCollisionPointRec(mouse, editRect) {
			m.commitValEdit()
		}
	}

	// 4. Определяем строку под курсором
	m.hoveredBarTrait = -1
	inVP := rl.CheckCollisionPointRec(mouse, vp)
	if inVP {
		y := vp.Y - m.barScroll.Offset
		for _, tIdx := range enabled {
			row := rl.NewRectangle(vp.X, y, vp.Width, coreOvBarH)
			if rl.CheckCollisionPointRec(mouse, row) {
				m.hoveredBarTrait = tIdx
				break
			}
			y += coreOvBarH + coreOvBarGap
		}
	}

	// 5. Скролл списка (если черт > 6) и колесо мыши для точной доводки ±1% (Shift: ±5%)
	shiftDown := rl.IsKeyDown(rl.KeyLeftShift) || rl.IsKeyDown(rl.KeyRightShift)
	wheel := rl.GetMouseWheelMove()
	if wheel != 0 {
		if m.hoveredBarTrait >= 0 && (!scrollable || shiftDown) {
			step := 1
			if shiftDown {
				step = 5
			}
			if wheel < 0 {
				step = -step
			}
			m.adjustTraitWheel(m.hoveredBarTrait, step)
			return true
		}
		dir := 1
		if wheel > 0 {
			dir = -1
		}
		if rl.CheckCollisionPointRec(mouse, m.roleMidRect(cx, cy)) {
			m.unfocusInputs()
			m.cycleRole(dir)
			return true
		}
		if rl.CheckCollisionPointRec(mouse, m.modelBtnRect(cx, cy)) {
			m.unfocusInputs()
			m.cycleModel(dir)
			return true
		}
	}

	if scrollable {
		inTrack := inVP || rl.CheckCollisionPointRec(mouse, rl.NewRectangle(track.X-6, track.Y, track.Width+12, track.Height))
		if m.barScroll.Update(track, vp.Height, m.totalOverviewBarsH(len(enabled)), inTrack) {
			return true
		}
	} else {
		m.barScroll.Offset = 0
		m.barScroll.Dragging = false
	}

	// 6. ПКМ по строке -> закрепить/открепить; ПКМ по роли -> быстрая тестовая реплика
	if rl.IsMouseButtonPressed(rl.MouseButtonRight) {
		if rl.CheckCollisionPointRec(mouse, m.roleMidRect(cx, cy)) {
			m.triggerPersonaTest()
			return true
		}
		if m.hoveredBarTrait >= 0 {
			m.togglePin(m.hoveredBarTrait)
			return true
		}
	}

	// 7. Текстовые поля СИД / API / URL
	seedBox := m.seedBoxRect(cx, cy)
	apiBox := m.apiBoxRect(cx, cy)
	if m.SeedInput.HandleMouse(seedBox, m.Font, 10.2) {
		if m.focus == coreFocusAPI || m.focus == coreFocusURL {
			m.saveConfig()
		}
		m.focus = coreFocusSeed
		return true
	}
	if m.Config.LocalMode {
		if m.URLInput.HandleMouse(apiBox, m.Font, 10.0) {
			m.focus = coreFocusURL
			return true
		}
	} else {
		if m.APIInput.HandleMouse(apiBox, m.Font, 10.2) {
			m.focus = coreFocusAPI
			return true
		}
	}

	// 8. Левый клик по элементам
	if rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
		if inVP && m.hoveredBarTrait >= 0 {
			y := vp.Y - m.barScroll.Offset
			for _, tIdx := range enabled {
				row := rl.NewRectangle(vp.X, y, vp.Width, coreOvBarH)
				if tIdx == m.hoveredBarTrait {
					parts := overviewRowLayout(row)
					switch {
					case rl.CheckCollisionPointRec(mouse, parts.pinRect):
						m.togglePin(tIdx)
					case rl.CheckCollisionPointRec(mouse, parts.valRect):
						m.startValEdit(tIdx)
					case rl.CheckCollisionPointRec(mouse, parts.nameArea):
						now := rl.GetTime()
						if m.lastNameClickTrait == tIdx && now-m.lastNameClickTime <= 0.38 {
							m.resetTraitToPreset(tIdx)
							m.lastNameClickTrait = -1
						} else {
							m.lastNameClickTrait = tIdx
							m.lastNameClickTime = now
						}
					default:
						// Клик по самой шкале: мгновенно выставляем значение 0..100 и начинаем drag
						m.unfocusInputs()
						m.pushUndo()
						m.activeBarTrait = tIdx
						ratio := clamp01f((mouse.X - parts.barX) / parts.barW)
						val := int(math.Round(float64(ratio) * 100.0))
						prev := m.Config.Traits[tIdx]
						m.Config.Traits[tIdx] = val
						m.ghostVals[tIdx] = float32(prev)
						m.ghostTimer[tIdx] = 1.2
						m.displayVals[tIdx] = float32(val)
						m.SeedInput.SetText(m.Config.EncodeSeed())
					}
					return true
				}
				y += coreOvBarH + coreOvBarGap
			}
		}

		switch {
		case rl.CheckCollisionPointRec(mouse, m.rolePrevRect(cx, cy)):
			m.unfocusInputs()
			m.cycleRole(-1)
			return true
		case rl.CheckCollisionPointRec(mouse, m.roleNextRect(cx, cy)),
			rl.CheckCollisionPointRec(mouse, m.roleMidRect(cx, cy)):
			m.unfocusInputs()
			m.cycleRole(1)
			return true
		case rl.CheckCollisionPointRec(mouse, m.traitsTabBtnRect(cx, cy)):
			m.Unfocus()
			m.ActiveTab = "traits"
			m.Actions.Record("nav.core_tab", "traits", "Открыть: Ядро • Черты", true)
			return true
		case rl.CheckCollisionPointRec(mouse, m.seedApplyRect(cx, cy)):
			m.applySeedInput()
			m.focus = coreFocusNone
			return true
		case rl.CheckCollisionPointRec(mouse, m.seedCopyRect(cx, cy)):
			code := m.Config.EncodeSeed()
			m.SeedInput.SetText(code)
			SetClipboardTextWin(code)
			m.setStatus("Сид скопирован в буфер", 2.0)
			return true
		case rl.CheckCollisionPointRec(mouse, m.seedRandRect(cx, cy)):
			m.unfocusInputs()
			m.randomizeSeed()
			return true
		case rl.CheckCollisionPointRec(mouse, m.undoBtnRect(cx, cy)):
			m.unfocusInputs()
			m.undo()
			return true
		case rl.CheckCollisionPointRec(mouse, m.apiActionRect(cx, cy)):
			if m.Config.LocalMode {
				m.saveConfig()
				m.ProbeLocalModelsAsync()
				m.setStatus("Проверка локального сервера...", 2.0)
			} else {
				m.APIInput.Masked = !m.APIInput.Masked
			}
			return true
		case rl.CheckCollisionPointRec(mouse, m.modeCloudRect(cx, cy)):
			m.unfocusInputs()
			m.Actions.Record("core.set_local", "0", "ИИ: Облако", false)
			if m.Config.LocalMode {
				m.Config.LocalMode = false
				m.saveConfig()
				m.setStatus("Режим: ОБЛАКО ("+m.Config.Model+")", 2.0)
			}
			return true
		case rl.CheckCollisionPointRec(mouse, m.modeLocalRect(cx, cy)):
			m.unfocusInputs()
			m.Actions.Record("core.set_local", "1", "ИИ: Локально", false)
			if !m.Config.LocalMode {
				m.Config.LocalMode = true
				m.saveConfig()
				m.ProbeLocalModelsAsync()
				m.setStatus("Режим: ЛОКАЛЬНО", 2.0)
			}
			return true
		case rl.CheckCollisionPointRec(mouse, m.modelBtnRect(cx, cy)):
			m.unfocusInputs()
			m.modelMenuOpen = true
			if m.Config.LocalMode {
				m.ProbeLocalModelsAsync()
			}
			return true
		default:
			if m.focus != coreFocusNone {
				m.unfocusInputs()
			}
		}
	}

	// 9. Клавиатура полей СИД / API / URL
	switch m.focus {
	case coreFocusSeed:
		if m.SeedInput.UpdateKeyboard(true) {
			m.applySeedInput()
			m.focus = coreFocusNone
		}
	case coreFocusAPI:
		prev := m.APIInput.String()
		submitted := m.APIInput.UpdateKeyboard(true)
		if m.APIInput.String() != prev || submitted {
			m.Config.APIKey = strings.TrimSpace(m.APIInput.String())
			if submitted {
				m.saveConfig()
				m.focus = coreFocusNone
				m.setStatus("API-ключ сохранён", 2.0)
			}
		}
	case coreFocusURL:
		prev := m.URLInput.String()
		submitted := m.URLInput.UpdateKeyboard(true)
		if m.URLInput.String() != prev || submitted {
			m.Config.LocalURL = strings.TrimSpace(m.URLInput.String())
			if submitted {
				m.saveConfig()
				m.focus = coreFocusNone
				m.ProbeLocalModelsAsync()
				m.setStatus("URL сохранён, ищу модели...", 2.2)
			}
		}
	}

	return false
}

func (m *CoreModule) updateTraitsTab(cx, cy float32) (consumed bool) {
	mouse := uiMousePos()
	enabled := m.Config.EnabledTraitIndices()

	sVP := m.slidersViewportRect(cx, cy)
	sTrack := m.slidersTrackRect(cx, cy)
	tVP := m.traitsListViewportRect(cx, cy)
	tTrack := m.traitsListTrackRect(cx, cy)

	// 1. Активное перетаскивание 10-ячеечной шкалы в левой колонке
	if m.activeSliderTrait >= 0 {
		if rl.IsMouseButtonDown(rl.MouseButtonLeft) {
			parts := sliderCardLayout(rl.NewRectangle(sVP.X, sVP.Y, sVP.Width, coreSliderItemH))
			ratio := clamp01f((mouse.X - parts.barX) / parts.barW)
			val := int(math.Round(float64(ratio) * 100.0))
			if m.Config.Traits[m.activeSliderTrait] != val {
				m.Config.Traits[m.activeSliderTrait] = val
				m.displayVals[m.activeSliderTrait] = float32(val)
				m.SeedInput.SetText(m.Config.EncodeSeed())
			}
			return true
		}
		m.activeSliderTrait = -1
		m.saveConfig()
		m.pulseMRI(LobeThought, 0.35)
		return true
	}

	// 2. Встроенный ввод точного значения (%)
	if m.valEditTrait >= 0 {
		y := sVP.Y - m.sliderScroll.Offset
		var editRect rl.Rectangle
		for _, tIdx := range enabled {
			if tIdx == m.valEditTrait {
				editRect = sliderCardLayout(rl.NewRectangle(sVP.X, y, sVP.Width, coreSliderItemH)).valRect
				break
			}
			y += coreSliderItemH + coreSliderGap
		}
		if m.valEditInput.HandleMouse(editRect, m.Font, 8.0) {
			return true
		}
		if m.valEditInput.UpdateKeyboard(true) {
			m.commitValEdit()
			return true
		}
		if rl.IsMouseButtonPressed(rl.MouseButtonLeft) && !rl.CheckCollisionPointRec(mouse, editRect) {
			m.commitValEdit()
		}
	}

	// 3. Shift + колесо над карточкой подкручивает значение ±5%
	shiftDown := rl.IsKeyDown(rl.KeyLeftShift) || rl.IsKeyDown(rl.KeyRightShift)
	wheel := rl.GetMouseWheelMove()
	if wheel != 0 && shiftDown && rl.CheckCollisionPointRec(mouse, sVP) {
		y := sVP.Y - m.sliderScroll.Offset
		for _, tIdx := range enabled {
			itemR := rl.NewRectangle(sVP.X, y, sVP.Width, coreSliderItemH)
			if rl.CheckCollisionPointRec(mouse, itemR) {
				step := 5
				if wheel < 0 {
					step = -5
				}
				m.adjustTraitWheel(tIdx, step)
				return true
			}
			y += coreSliderItemH + coreSliderGap
		}
	}

	// 4. Скроллбары обеих колонок
	inSliders := rl.CheckCollisionPointRec(mouse, sVP) ||
		rl.CheckCollisionPointRec(mouse, rl.NewRectangle(sTrack.X-6, sTrack.Y, sTrack.Width+12, sTrack.Height))
	if m.sliderScroll.Update(sTrack, sVP.Height, m.totalSlidersH(len(enabled)), inSliders) {
		return true
	}

	inTraits := rl.CheckCollisionPointRec(mouse, tVP) ||
		rl.CheckCollisionPointRec(mouse, rl.NewRectangle(tTrack.X-6, tTrack.Y, tTrack.Width+12, tTrack.Height))
	if m.traitListScroll.Update(tTrack, tVP.Height, m.totalTraitListH(), inTraits) {
		return true
	}

	if wheel != 0 && rl.CheckCollisionPointRec(mouse, m.archMidRect(cx, cy)) {
		if wheel > 0 {
			m.cycleArchetype(-1)
		} else {
			m.cycleArchetype(1)
		}
		return true
	}

	// ПКМ по архетипу — тест; ПКМ по карточке — закрепить/открепить
	if rl.IsMouseButtonPressed(rl.MouseButtonRight) {
		if rl.CheckCollisionPointRec(mouse, m.archMidRect(cx, cy)) {
			m.triggerPersonaTest()
			return true
		}
		if rl.CheckCollisionPointRec(mouse, sVP) {
			y := sVP.Y - m.sliderScroll.Offset
			for _, tIdx := range enabled {
				itemR := rl.NewRectangle(sVP.X, y, sVP.Width, coreSliderItemH)
				if rl.CheckCollisionPointRec(mouse, itemR) {
					m.togglePin(tIdx)
					return true
				}
				y += coreSliderItemH + coreSliderGap
			}
		}
	}

	if !rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
		return false
	}

	// 5. Верхняя панель
	switch {
	case rl.CheckCollisionPointRec(mouse, m.backBtnRect(cx, cy)):
		m.Unfocus()
		m.ActiveTab = ""
		m.Actions.Record("nav.core_tab", "", "Открыть: Ядро • Обзор", true)
		return true
	case rl.CheckCollisionPointRec(mouse, m.archPrevRect(cx, cy)):
		m.cycleArchetype(-1)
		return true
	case rl.CheckCollisionPointRec(mouse, m.archNextRect(cx, cy)),
		rl.CheckCollisionPointRec(mouse, m.archMidRect(cx, cy)):
		m.cycleArchetype(1)
		return true
	}

	// 6. Клик по карточке 10-ячеечной шкалы слева
	if rl.CheckCollisionPointRec(mouse, sVP) {
		y := sVP.Y - m.sliderScroll.Offset
		for _, tIdx := range enabled {
			itemR := rl.NewRectangle(sVP.X, y, sVP.Width, coreSliderItemH)
			if rl.CheckCollisionPointRec(mouse, itemR) {
				parts := sliderCardLayout(itemR)
				switch {
				case rl.CheckCollisionPointRec(mouse, parts.pinRect):
					m.togglePin(tIdx)
				case rl.CheckCollisionPointRec(mouse, parts.valRect):
					m.startValEdit(tIdx)
				case rl.CheckCollisionPointRec(mouse, parts.nameArea):
					now := rl.GetTime()
					if m.lastNameClickTrait == tIdx && now-m.lastNameClickTime <= 0.38 {
						m.resetTraitToPreset(tIdx)
						m.lastNameClickTrait = -1
					} else {
						m.lastNameClickTrait = tIdx
						m.lastNameClickTime = now
					}
				default:
					m.pushUndo()
					m.activeSliderTrait = tIdx
					ratio := clamp01f((mouse.X - parts.barX) / parts.barW)
					val := int(math.Round(float64(ratio) * 100.0))
					prev := m.Config.Traits[tIdx]
					m.Config.Traits[tIdx] = val
					m.ghostVals[tIdx] = float32(prev)
					m.ghostTimer[tIdx] = 1.2
					m.displayVals[tIdx] = float32(val)
					m.SeedInput.SetText(m.Config.EncodeSeed())
				}
				return true
			}
			y += coreSliderItemH + coreSliderGap
		}
		return true
	}

	// 7. Клик по тумблерам 16 черт справа
	if rl.CheckCollisionPointRec(mouse, tVP) {
		y := tVP.Y - m.traitListScroll.Offset
		for i := 0; i < TraitCount; i++ {
			row := rl.NewRectangle(tVP.X, y, tVP.Width, coreTraitRowH)
			if rl.CheckCollisionPointRec(mouse, row) {
				wantOn := !m.Config.IsTraitEnabled(i)
				if !wantOn && m.Config.IsTraitPinned(i) {
					m.setStatus("Черта закреплена — сначала открепите", 2.0)
					return true
				}
				m.pushUndo()
				if m.Config.SetTraitEnabled(i, wantOn) {
					m.SeedInput.SetText(m.Config.EncodeSeed())
					m.saveConfig()
					if wantOn {
						m.setStatus("Вкл: "+CoreTraits[i].Name, 1.8)
					} else {
						m.setStatus("Выкл: "+CoreTraits[i].Name, 1.8)
					}
				} else {
					if n := len(m.undoStack); n > 0 {
						m.undoStack = m.undoStack[:n-1]
					}
					m.setStatus("Минимум 3 черты", 2.0)
				}
				return true
			}
			y += coreTraitRowH + coreTraitRowGap
		}
		return true
	}

	return false
}

// --- Отрисовка ---

func (m *CoreModule) Draw(cx, cy float32, alphaMul float32) {
	if m.ActiveTab == "traits" {
		m.drawTraitsTab(cx, cy, alphaMul)
		return
	}
	m.drawOverviewTab(cx, cy, alphaMul)
}

func (m *CoreModule) drawOverviewTab(cx, cy float32, alphaMul float32) {
	mouse := uiMousePos()
	now := rl.GetTime()
	hoveredHint := ""
	menuBlocking := m.modelMenuOpen || m.modelMenuAnim > 0.05

	// 1. Заголовок
	title := "ЯДРО • ЛИЧНОСТЬ"
	tw := rl.MeasureTextEx(m.Font, title, 12.2, 0.5).X
	cTitle := ColBorder
	cTitle.A = uint8(255 * alphaMul)
	rl.DrawTextEx(m.Font, title, rl.NewVector2(cx-tw/2, cy-140), 12.2, 0.5, cTitle)

	// 2. Переключатель ролей + кнопка «ЧЕРТЫ»
	drawHubBtn(m.Font, m.rolePrevRect(cx, cy), "<", 10.5, false, false, mouse, alphaMul)
	roleMid := m.roleMidRect(cx, cy)
	drawHubBtn(m.Font, roleMid, CoreRoles[m.Config.RoleIdx].Name, 10.2, true, false, mouse, alphaMul)
	drawHubBtn(m.Font, m.roleNextRect(cx, cy), ">", 10.5, false, false, mouse, alphaMul)
	if !menuBlocking && rl.CheckCollisionPointRec(mouse, roleMid) {
		hoveredHint = "ЛКМ: сменить роль • ПКМ: тест характера в чате"
	}

	tBtn := m.traitsTabBtnRect(cx, cy)
	isMod := m.Config.IsModifiedFromArchetype()
	tLbl := "ЧЕРТЫ"
	if isMod {
		tLbl = "ЧЕРТЫ*"
	}
	drawHubBtn(m.Font, tBtn, tLbl, 8.8, isMod, false, mouse, alphaMul)
	if !menuBlocking && rl.CheckCollisionPointRec(mouse, tBtn) {
		suffix := ""
		if isMod {
			suffix = " *"
		}
		hoveredHint = fmt.Sprintf("Архетип (%s%s) и настройка 16 черт", CoreArchetypes[m.Config.ArchetypeIdx].Name, suffix)
	}

	// 3. 10-ячеечные горизонтальные шкалы черт
	if bh := m.drawOverviewBars(cx, cy, mouse, now, menuBlocking, alphaMul); bh != "" {
		hoveredHint = bh
	}

	// 4. Сид личности + откат ↺
	cTag := ColMuted
	cTag.A = uint8(220 * alphaMul)
	rl.DrawTextEx(m.Font, "СИД", rl.NewVector2(cx-126, cy+30), 9.6, 0.4, cTag)

	seedBox := m.seedBoxRect(cx, cy)
	m.drawInputFrame(seedBox, m.focus == coreFocusSeed, alphaMul)
	m.SeedInput.Draw(seedBox, m.Font, 10.0, "OSM2-...", m.focus == coreFocusSeed, alphaMul)

	drawHubBtn(m.Font, m.seedApplyRect(cx, cy), "ОК", 9.0, false, false, mouse, alphaMul)
	drawHubBtn(m.Font, m.seedCopyRect(cx, cy), "КОП", 9.0, false, false, mouse, alphaMul)
	rndBtn := m.seedRandRect(cx, cy)
	drawHubBtn(m.Font, rndBtn, "РНД", 9.0, false, false, mouse, alphaMul)
	if !menuBlocking && rl.CheckCollisionPointRec(mouse, rndBtn) {
		hoveredHint = "Случайный характер (закреплённые черты сохранятся)"
	}

	undoBtn := m.undoBtnRect(cx, cy)
	hasUndo := len(m.undoStack) > 0
	undoHot := !menuBlocking && hasUndo && rl.CheckCollisionPointRec(mouse, undoBtn)
	drawHubBtn(m.Font, undoBtn, "", 9.0, false, false, mouse, alphaMul)
	uCol := ColMuted
	if hasUndo {
		uCol = ColBorder
	}
	if undoHot {
		uCol = rl.White
		hoveredHint = fmt.Sprintf("Откат (Ctrl+Z) • шагов: %d", len(m.undoStack))
	}
	uCol.A = uint8(235 * alphaMul)
	drawUndoIcon(undoBtn.X+undoBtn.Width*0.5, undoBtn.Y+undoBtn.Height*0.5, 4.5, uCol)

	// 5. API-ключ (Облако) или URL сервера (Локально)
	apiBox := m.apiBoxRect(cx, cy)
	actBtn := m.apiActionRect(cx, cy)
	if m.Config.LocalMode {
		rl.DrawTextEx(m.Font, "URL", rl.NewVector2(cx-126, cy+56), 9.6, 0.4, cTag)
		m.drawInputFrame(apiBox, m.focus == coreFocusURL, alphaMul)
		m.URLInput.Draw(apiBox, m.Font, 10.0, "http://127.0.0.1:11434", m.focus == coreFocusURL, alphaMul)
		drawHubBtn(m.Font, actBtn, "ОБН", 9.0, false, false, mouse, alphaMul)
		if !menuBlocking && rl.CheckCollisionPointRec(mouse, actBtn) {
			hoveredHint = "Найти локальные модели (Ollama / LM Studio)"
		}
	} else {
		rl.DrawTextEx(m.Font, "API", rl.NewVector2(cx-126, cy+56), 9.6, 0.4, cTag)
		m.drawInputFrame(apiBox, m.focus == coreFocusAPI, alphaMul)
		m.APIInput.Draw(apiBox, m.Font, 10.2, "Вставьте API-ключ...", m.focus == coreFocusAPI, alphaMul)
		eyeLabel := "ВИД"
		if !m.APIInput.Masked {
			eyeLabel = "СКР"
		}
		drawHubBtn(m.Font, actBtn, eyeLabel, 9.0, !m.APIInput.Masked, false, mouse, alphaMul)
	}

	// 6. Режим (ОБЛАКО / ЛОКАЛ.) + кнопка/меню выбора модели
	drawHubBtn(m.Font, m.modeCloudRect(cx, cy), "ОБЛАКО", 8.8, !m.Config.LocalMode, false, mouse, alphaMul)
	drawHubBtn(m.Font, m.modeLocalRect(cx, cy), "ЛОКАЛ.", 8.8, m.Config.LocalMode, false, mouse, alphaMul)

	mdlRect := m.modelBtnRect(cx, cy)
	mdlLabel := m.currentModelButtonLabel()
	mdlFit := truncateToWidth(m.Font, mdlLabel, 8.6, 0.3, mdlRect.Width-18)
	drawHubBtn(m.Font, mdlRect, "", 8.6, m.modelMenuOpen, false, mouse, alphaMul)
	mTxtCol := ColText
	if m.modelMenuOpen || rl.CheckCollisionPointRec(mouse, mdlRect) {
		mTxtCol = rl.White
	}
	mTxtCol.A = uint8(245 * alphaMul)
	mw := rl.MeasureTextEx(m.Font, mdlFit, 8.6, 0.3).X
	rl.DrawTextEx(m.Font, mdlFit, rl.NewVector2(mdlRect.X+(mdlRect.Width-10-mw)*0.5+2, mdlRect.Y+(mdlRect.Height-8.6)*0.5), 8.6, 0.3, mTxtCol)
	// Небольшой индикатор раскрытия ▲/▼
	ax, ay := mdlRect.X+mdlRect.Width-9, mdlRect.Y+mdlRect.Height*0.5
	if m.modelMenuOpen {
		rl.DrawTriangle(rl.NewVector2(ax, ay-2.6), rl.NewVector2(ax-3.0, ay+2.0), rl.NewVector2(ax+3.0, ay+2.0), mTxtCol)
	} else {
		rl.DrawTriangle(rl.NewVector2(ax-3.0, ay-2.0), rl.NewVector2(ax, ay+2.6), rl.NewVector2(ax+3.0, ay-2.0), mTxtCol)
	}
	if !menuBlocking && rl.CheckCollisionPointRec(mouse, mdlRect) {
		hoveredHint = "Клик: список моделей • колесо: быстро (" + mdlLabel + ")"
	}

	// 7. Раскрывающееся меню моделей поверх нижних строк
	if m.modelMenuAnim > 0.01 {
		if mh := m.drawModelDropdown(cx, cy, mouse, alphaMul); mh != "" {
			hoveredHint = mh
		}
	}

	// 8. Бегущая строка статуса
	archMark := ""
	if isMod {
		archMark = "*"
	}
	status := fmt.Sprintf("Арх: %s%s • %d черт • клик по %% — ввод >100%%",
		CoreArchetypes[m.Config.ArchetypeIdx].Name, archMark, bits.OnesCount16(m.Config.EnabledMask))
	cSt := ColMuted
	if rl.GetTime() < m.statusUntil && m.statusText != "" {
		status = m.statusText
		cSt = colBrightCyan
	} else if hoveredHint != "" {
		status = hoveredHint
		cSt = colBrightCyan
	}
	drawHubStatus(m.Font, cx, cy+108, status, cSt, alphaMul)
}

func (m *CoreModule) drawOverviewBars(cx, cy float32, mouse rl.Vector2, now float64, blocked bool, alphaMul float32) string {
	enabled := m.Config.EnabledTraitIndices()
	scrollable := len(enabled) > 6
	vp := m.barsViewportRect(cx, cy, scrollable)
	hoveredHint := ""

	uiBeginScissor(int32(vp.X)-1, int32(vp.Y)-1, int32(vp.Width)+2, int32(vp.Height)+2)
	inVP := !blocked && rl.CheckCollisionPointRec(mouse, vp)
	y := vp.Y - m.barScroll.Offset

	for _, tIdx := range enabled {
		row := rl.NewRectangle(vp.X, y, vp.Width, coreOvBarH)
		if row.Y+row.Height >= vp.Y-2 && row.Y <= vp.Y+vp.Height+2 {
			sp := CoreTraits[tIdx]
			val := m.Config.Traits[tIdx]
			pinned := m.Config.IsTraitPinned(tIdx)
			catCol := traitCategoryColor(sp.Category)
			rkCol := traitRankColor(val, sp.Category, now)
			parts := overviewRowLayout(row)

			hot := !blocked && (m.activeBarTrait == tIdx || m.valEditTrait == tIdx || (inVP && rl.CheckCollisionPointRec(mouse, row)))
			if hot {
				switch {
				case rl.CheckCollisionPointRec(mouse, parts.pinRect):
					if pinned {
						hoveredHint = "Открепить " + sp.Name + " (ПКМ по строке)"
					} else {
						hoveredHint = "Закрепить " + sp.Name + " (защита от РНД и архетипов)"
					}
				case rl.CheckCollisionPointRec(mouse, parts.valRect):
					hoveredHint = "Клик: ввести точное значение 0–999% (овердрайв >100%)"
				case rl.CheckCollisionPointRec(mouse, parts.nameArea):
					hoveredHint = fmt.Sprintf("%s [%s %d%%] — 2x клик: сброс • %s", sp.Name, traitRankLetter(val), val, describeTraitDirective(sp, val))
				default:
					hoveredHint = fmt.Sprintf("%s [%s %d%%] — %s (%s ↔ %s)", sp.Name, traitRankLetter(val), val, describeTraitDirective(sp, val), sp.Left, sp.Right)
				}
			}

			// Подложка строки
			rBG := color.RGBA{7, 16, 34, 215}
			rBrd := ColLine
			bA := float32(105)
			if pinned {
				rBG = color.RGBA{10, 28, 48, 232}
				rBrd = ColBorder
				bA = 165
			}
			if hot {
				rBG = colSatHover
				rBrd = catCol
				bA = 215
			}
			rBG.A = uint8(float32(rBG.A) * alphaMul)
			rBrd.A = uint8(bA * alphaMul)
			rl.DrawRectangleRounded(row, 0.25, 5, rBG)
			rl.DrawRectangleRoundedLinesEx(row, 0.25, 5, 0.9, rBrd)

			if pinned {
				pBar := colBrightCyan
				pBar.A = uint8(230 * alphaMul)
				rl.DrawRectangleRounded(rl.NewRectangle(row.X+1.2, row.Y+3, 1.8, row.Height-6), 0.9, 4, pBar)
			}

			// Название слева
			cName := ColText
			if hot {
				cName = rl.White
			}
			cName.A = uint8(235 * alphaMul)
			rl.DrawTextEx(m.Font, sp.Short, rl.NewVector2(row.X+5, row.Y+(row.Height-8.4)*0.5), 8.4, 0.25, cName)

			// 10-ячеечная сегментированная шкала
			m.drawSegmentBar(tIdx, parts.barX, parts.barY, parts.barW, parts.barH, catCol, hot, now, alphaMul)

			// Плавающая дельта (+14 / -8) поверх правого края шкалы
			if m.deltaTimer[tIdx] > 0 && m.deltaVals[tIdx] != 0 {
				m.drawDeltaBadge(parts.barX+parts.barW, parts.barY, parts.barH, m.deltaVals[tIdx], m.deltaTimer[tIdx], alphaMul)
			}

			// Значение % (или встроенное поле ввода 0..999%)
			if m.valEditTrait == tIdx {
				m.drawInputFrame(parts.valRect, true, alphaMul)
				m.valEditInput.Draw(parts.valRect, m.Font, 8.2, "0", true, alphaMul)
			} else {
				valHot := hot && rl.CheckCollisionPointRec(mouse, parts.valRect)
				if valHot {
					vBG := color.RGBA{14, 48, 80, uint8(210 * alphaMul)}
					rl.DrawRectangleRounded(parts.valRect, 0.35, 4, vBG)
				}
				vStr := fmt.Sprintf("%d%%", val)
				vFS := float32(8.3)
				if val >= 100 {
					vFS = 7.6
				}
				vw := rl.MeasureTextEx(m.Font, vStr, vFS, 0.2).X
				cV := ColText
				if val > 100 {
					cV = rkCol
				} else if valHot {
					cV = rl.White
				}
				cV.A = uint8(245 * alphaMul)
				rl.DrawTextEx(m.Font, vStr, rl.NewVector2(parts.valRect.X+parts.valRect.Width-vw-2, parts.valRect.Y+(parts.valRect.Height-vFS)*0.5), vFS, 0.2, cV)
			}

			// Буква ранга (E..S, S+, SS, EX)
			rk := traitRankLetter(val)
			rkFS := float32(8.4)
			if len(rk) > 1 {
				rkFS = 7.8
			}
			rw := rl.MeasureTextEx(m.Font, rk, rkFS, 0.2).X
			rkCol.A = uint8(248 * alphaMul)
			rl.DrawTextEx(m.Font, rk, rl.NewVector2(parts.rankRect.X+(parts.rankRect.Width-rw)*0.5, parts.rankRect.Y+(parts.rankRect.Height-rkFS)*0.5), rkFS, 0.2, rkCol)

			// Значок закрепления (как в МОН)
			pCol := ColMuted
			pAlpha := float32(75)
			if pinned {
				pCol = colBrightCyan
				pAlpha = 248
			} else if hot && rl.CheckCollisionPointRec(mouse, parts.pinRect) {
				pCol = rl.White
				pAlpha = 240
			} else if hot {
				pCol = ColBorder
				pAlpha = 175
			}
			pCol.A = uint8(pAlpha * alphaMul)
			drawMiniPinIcon(parts.pinRect.X+parts.pinRect.Width*0.5, parts.pinRect.Y+parts.pinRect.Height*0.5, pCol)
		}
		y += coreOvBarH + coreOvBarGap
	}
	rl.EndScissorMode()

	if scrollable {
		m.barScroll.Draw(m.barsTrackRect(cx, cy), vp.Height, m.totalOverviewBarsH(len(enabled)), alphaMul)
	}
	return hoveredHint
}

func (m *CoreModule) drawSegmentBar(tIdx int, x, y, w, h float32, catCol color.RGBA, hot bool, now float64, alphaMul float32) {
	disp := m.displayVals[tIdx]
	val := m.Config.Traits[tIdx]
	const gap = float32(2.0)
	cellW := (w - gap*float32(coreBarCells-1)) / float32(coreBarCells)
	if cellW < 2 {
		cellW = 2
	}

	isOverdrive := disp > 100.5
	isSRank := val >= 92 && !isOverdrive
	overAmt := clamp01f((disp - 100.0) / 150.0) // 0..1 на 100..250%

	for i := 0; i < coreBarCells; i++ {
		cx := x + float32(i)*(cellW+gap)
		cell := rl.NewRectangle(cx, y, cellW, h)

		// Пустая ячейка
		emptyBG := color.RGBA{4, 10, 22, uint8(235 * alphaMul)}
		emptyBrd := color.RGBA{ColLine.R, ColLine.G, ColLine.B, uint8(135 * alphaMul)}
		rl.DrawRectangleRounded(cell, 0.25, 3, emptyBG)
		rl.DrawRectangleRoundedLinesEx(cell, 0.25, 3, 0.7, emptyBrd)

		fill := clamp01f((disp - float32(i*10)) / 10.0)
		if fill <= 0.01 {
			continue
		}

		c := catCol
		if isOverdrive {
			wave := float32(0.5 + 0.5*math.Sin(now*6.0-float64(i)*0.55))
			hotCol := mixColor(color.RGBA{245, 158, 11, 255}, color.RGBA{244, 63, 94, 255}, overAmt)
			c = mixColor(hotCol, color.RGBA{255, 251, 235, 255}, wave*0.42)
		} else if isSRank {
			breath := float32(0.5 + 0.5*math.Sin(now*3.8-float64(i)*0.3))
			c = mixColor(catCol, rl.White, 0.16+0.26*breath)
		} else if hot {
			c = mixColor(catCol, rl.White, 0.12)
		}

		c.A = uint8((68 + 184*fill) * alphaMul)
		rl.DrawRectangleRounded(cell, 0.25, 3, c)

		if isOverdrive || (hot && fill >= 0.99) {
			glow := mixColor(c, rl.White, 0.35)
			glow.A = uint8(165 * alphaMul)
			rl.DrawRectangleRoundedLinesEx(cell, 0.25, 3, 0.8, glow)
		}
	}

	// Призрачная метка прошлого значения (~1.5 сек после изменения)
	if m.ghostTimer[tIdx] > 0.01 {
		ga := clamp01f(m.ghostTimer[tIdx] / 0.5)
		gx := x + clamp01f(m.ghostVals[tIdx]/100.0)*w
		gCol := rl.White
		gCol.A = uint8(215 * ga * alphaMul)
		rl.DrawLineEx(rl.NewVector2(gx, y-2.0), rl.NewVector2(gx, y+h+2.0), 1.5, gCol)
	}
}

func (m *CoreModule) drawDeltaBadge(barRightX, barY, barH float32, diff int, timer, alphaMul float32) {
	a := clamp01f(timer / 0.45)
	txt := fmt.Sprintf("+%d", diff)
	fg := color.RGBA{52, 211, 153, uint8(255 * a * alphaMul)}
	if diff < 0 {
		txt = fmt.Sprintf("%d", diff)
		fg = color.RGBA{251, 146, 60, uint8(255 * a * alphaMul)}
	}
	const fs = float32(7.6)
	tw := rl.MeasureTextEx(m.Font, txt, fs, 0.2).X
	badge := rl.NewRectangle(barRightX-tw-5, barY+(barH-10)*0.5, tw+4, 10)
	bg := color.RGBA{6, 14, 30, uint8(225 * a * alphaMul)}
	rl.DrawRectangleRounded(badge, 0.35, 4, bg)
	rl.DrawTextEx(m.Font, txt, rl.NewVector2(badge.X+2, badge.Y+(badge.Height-fs)*0.5), fs, 0.2, fg)
}

func (m *CoreModule) drawModelDropdown(cx, cy float32, mouse rl.Vector2, alphaMul float32) string {
	items, probing, online := m.availableModels()
	closed := m.modelBtnRect(cx, cy)
	target, viewH, totalH, scrollable := m.modelMenuTargetRect(cx, cy, len(items))
	ease := easeOutCubic(m.modelMenuAnim)

	cur := rl.NewRectangle(
		closed.X+(target.X-closed.X)*ease,
		closed.Y+(target.Y-closed.Y)*ease,
		closed.Width+(target.Width-closed.Width)*ease,
		closed.Height+(target.Height-closed.Height)*ease,
	)

	// Мягкая тень и основная плашка
	shadow := color.RGBA{2, 6, 18, uint8(165 * ease * alphaMul)}
	rl.DrawRectangleRounded(rl.NewRectangle(cur.X-2, cur.Y-2, cur.Width+4, cur.Height+4), 0.14, 6, shadow)

	bg := color.RGBA{8, 18, 38, uint8(252 * alphaMul)}
	brd := colBrightCyan
	brd.A = uint8(238 * alphaMul)
	rl.DrawRectangleRounded(cur, 0.14, 6, bg)
	rl.DrawRectangleRoundedLinesEx(cur, 0.14, 6, 1.2, brd)

	if m.modelMenuAnim < 0.25 {
		return ""
	}

	contentA := clamp01f((m.modelMenuAnim-0.25)/0.75) * alphaMul
	innerVP := rl.NewRectangle(cur.X+modelMenuPad, cur.Y+modelMenuPad, cur.Width-modelMenuPad*2, maxFloat(4, cur.Height-modelMenuPad*2))
	if scrollable {
		innerVP.Width -= 6
	}

	hoveredHint := ""
	activeName := m.Config.Model
	if m.Config.LocalMode {
		activeName = m.Config.LocalModel
	}

	uiBeginScissor(int32(innerVP.X), int32(innerVP.Y), int32(innerVP.Width), int32(innerVP.Height))
	if len(items) == 0 {
		msg := "Нет моделей (клик — ОБН)"
		if probing {
			msg = "Поиск локальных моделей..."
		} else if !online {
			msg = "Сервер оффлайн (ОБН)"
		}
		fit := truncateToWidth(m.Font, msg, 8.4, 0.25, innerVP.Width-8)
		tw := rl.MeasureTextEx(m.Font, fit, 8.4, 0.25).X
		c := ColMuted
		c.A = uint8(230 * contentA)
		rl.DrawTextEx(m.Font, fit, rl.NewVector2(innerVP.X+(innerVP.Width-tw)*0.5, innerVP.Y+(innerVP.Height-8.4)*0.5), 8.4, 0.25, c)
	} else {
		y := target.Y + modelMenuPad - m.modelMenuScroll.Offset
		inVP := m.modelMenuOpen && rl.CheckCollisionPointRec(mouse, innerVP)
		for _, name := range items {
			row := rl.NewRectangle(innerVP.X, y, innerVP.Width, modelMenuRowH-1)
			selected := name == activeName
			hot := inVP && rl.CheckCollisionPointRec(mouse, row)
			if hot {
				hoveredHint = "Выбрать: " + name
			}
			if selected || hot {
				rBG := colSatHover
				if selected {
					rBG = colSatActive
				}
				rBG.A = uint8(235 * contentA)
				rl.DrawRectangleRounded(row, 0.3, 5, rBG)
				if selected {
					sBrd := colBrightCyan
					sBrd.A = uint8(190 * contentA)
					rl.DrawRectangleRoundedLinesEx(row, 0.3, 5, 0.8, sBrd)
				}
			}

			dotCol := ColLine
			if selected {
				dotCol = colBrightCyan
			}
			dotCol.A = uint8(245 * contentA)
			rl.DrawCircleV(rl.NewVector2(row.X+7, row.Y+row.Height*0.5), 2.3, dotCol)

			tCol := ColText
			if selected || hot {
				tCol = rl.White
			}
			tCol.A = uint8(245 * contentA)
			fit := truncateToWidth(m.Font, name, 8.6, 0.25, row.Width-18)
			rl.DrawTextEx(m.Font, fit, rl.NewVector2(row.X+14, row.Y+(row.Height-8.6)*0.5), 8.6, 0.25, tCol)
			y += modelMenuRowH
		}
	}
	rl.EndScissorMode()

	if scrollable && m.modelMenuAnim > 0.7 {
		track := rl.NewRectangle(target.X+target.Width-6, target.Y+modelMenuPad, 3, viewH)
		m.modelMenuScroll.Draw(track, viewH, totalH, contentA)
	}
	return hoveredHint
}

func (m *CoreModule) currentModelButtonLabel() string {
	if !m.Config.LocalMode {
		return m.Config.Model
	}
	m.localMu.Lock()
	probing := m.localProbing
	online := m.localOnline
	count := len(m.localModels)
	m.localMu.Unlock()

	if m.Config.LocalModel != "" {
		return m.Config.LocalModel
	}
	if probing {
		return "Поиск..."
	}
	if !online {
		return "Сервер оффлайн"
	}
	if count == 0 {
		return "Нет моделей"
	}
	return "Выбрать модель"
}

func (m *CoreModule) drawTraitsTab(cx, cy float32, alphaMul float32) {
	mouse := uiMousePos()
	now := rl.GetTime()
	enabled := m.Config.EnabledTraitIndices()
	hoveredHint := ""

	// 1. Заголовок
	title := "ЯДРО • ЧЕРТЫ"
	tw := rl.MeasureTextEx(m.Font, title, 12.2, 0.5).X
	cTitle := ColBorder
	cTitle.A = uint8(255 * alphaMul)
	rl.DrawTextEx(m.Font, title, rl.NewVector2(cx-tw/2, cy-140), 12.2, 0.5, cTitle)

	// 2. Верхняя панель: < ЯДРО и селектор Архетипа (с меткой *)
	drawHubBtn(m.Font, m.backBtnRect(cx, cy), "< ЯДРО", 9.0, false, false, mouse, alphaMul)
	drawHubBtn(m.Font, m.archPrevRect(cx, cy), "<", 10.5, false, false, mouse, alphaMul)
	archMid := m.archMidRect(cx, cy)
	arch := CoreArchetypes[m.Config.ArchetypeIdx]
	archLbl := arch.Name
	if m.Config.IsModifiedFromArchetype() {
		archLbl += " *"
	}
	drawHubBtn(m.Font, archMid, archLbl, 9.6, true, false, mouse, alphaMul)
	drawHubBtn(m.Font, m.archNextRect(cx, cy), ">", 10.5, false, false, mouse, alphaMul)
	if rl.CheckCollisionPointRec(mouse, archMid) {
		if arch.Prompt != "" {
			hoveredHint = arch.Prompt + " (ПКМ — тест)"
		} else {
			hoveredHint = "Ручной режим без автосброса черт (ПКМ — тест)"
		}
	}

	// 3. Подзаголовки колонок
	cSub := ColMuted
	cSub.A = uint8(220 * alphaMul)
	rl.DrawTextEx(m.Font, fmt.Sprintf("ШКАЛЫ (%d)", len(enabled)), rl.NewVector2(cx-124, cy-91), 9.2, 0.4, cSub)
	rl.DrawTextEx(m.Font, fmt.Sprintf("ЧЕРТЫ (%d/%d)", len(enabled), TraitCount), rl.NewVector2(cx+18, cy-91), 9.2, 0.4, cSub)

	// 4. Левая колонка: 10-ячеечные карточки включённых черт
	sVP := m.slidersViewportRect(cx, cy)
	uiBeginScissor(int32(sVP.X)-1, int32(sVP.Y)-1, int32(sVP.Width)+2, int32(sVP.Height)+2)
	inSVP := rl.CheckCollisionPointRec(mouse, sVP)
	y := sVP.Y - m.sliderScroll.Offset
	for _, tIdx := range enabled {
		itemR := rl.NewRectangle(sVP.X, y, sVP.Width, coreSliderItemH)
		if itemR.Y+itemR.Height >= sVP.Y-2 && itemR.Y <= sVP.Y+sVP.Height+2 {
			sp := CoreTraits[tIdx]
			val := m.Config.Traits[tIdx]
			pinned := m.Config.IsTraitPinned(tIdx)
			catCol := traitCategoryColor(sp.Category)
			rkCol := traitRankColor(val, sp.Category, now)
			parts := sliderCardLayout(itemR)

			hot := m.activeSliderTrait == tIdx || m.valEditTrait == tIdx || (inSVP && rl.CheckCollisionPointRec(mouse, itemR))
			if hot {
				hoveredHint = fmt.Sprintf("%s [%s %d%%]: %s (%s ↔ %s)", sp.Name, traitRankLetter(val), val, describeTraitDirective(sp, val), sp.Left, sp.Right)
			}

			rBG := colInputBG
			rBrd := ColLine
			bA := float32(150)
			if pinned {
				rBG = color.RGBA{10, 28, 48, 255}
				rBrd = ColBorder
				bA = 205
			}
			if hot {
				rBG = colSatHover
				rBrd = catCol
				bA = 225
			}
			rBG.A = uint8(float32(rBG.A) * alphaMul)
			rBrd.A = uint8(bA * alphaMul)
			rl.DrawRectangleRounded(itemR, 0.22, 6, rBG)
			rl.DrawRectangleRoundedLinesEx(itemR, 0.22, 6, 1, rBrd)

			cNm := ColText
			cNm.A = uint8(240 * alphaMul)
			fitNm := truncateToWidth(m.Font, sp.Name, 8.6, 0.2, parts.nameArea.Width-6)
			rl.DrawTextEx(m.Font, fitNm, rl.NewVector2(itemR.X+5, itemR.Y+3.2), 8.6, 0.2, cNm)

			if m.valEditTrait == tIdx {
				m.drawInputFrame(parts.valRect, true, alphaMul)
				m.valEditInput.Draw(parts.valRect, m.Font, 8.0, "0", true, alphaMul)
			} else {
				vStr := fmt.Sprintf("%d%%", val)
				vFS := float32(8.0)
				if val >= 100 {
					vFS = 7.4
				}
				vw := rl.MeasureTextEx(m.Font, vStr, vFS, 0.15).X
				cV := ColText
				if val > 100 {
					cV = rkCol
				}
				cV.A = uint8(242 * alphaMul)
				rl.DrawTextEx(m.Font, vStr, rl.NewVector2(parts.valRect.X+parts.valRect.Width-vw-1, parts.valRect.Y+(parts.valRect.Height-vFS)*0.5), vFS, 0.15, cV)
			}

			rk := traitRankLetter(val)
			rkFS := float32(8.0)
			if len(rk) > 1 {
				rkFS = 7.3
			}
			rw := rl.MeasureTextEx(m.Font, rk, rkFS, 0.15).X
			rkCol.A = uint8(245 * alphaMul)
			rl.DrawTextEx(m.Font, rk, rl.NewVector2(parts.rankRect.X+(parts.rankRect.Width-rw)*0.5, parts.rankRect.Y+(parts.rankRect.Height-rkFS)*0.5), rkFS, 0.15, rkCol)

			pCol := ColMuted
			pAlpha := float32(80)
			if pinned {
				pCol = colBrightCyan
				pAlpha = 248
			} else if hot && rl.CheckCollisionPointRec(mouse, parts.pinRect) {
				pCol = rl.White
				pAlpha = 240
			}
			pCol.A = uint8(pAlpha * alphaMul)
			drawMiniPinIcon(parts.pinRect.X+parts.pinRect.Width*0.5, parts.pinRect.Y+parts.pinRect.Height*0.5, pCol)

			m.drawSegmentBar(tIdx, parts.barX, parts.barY, parts.barW, parts.barH, catCol, hot, now, alphaMul)

			if m.deltaTimer[tIdx] > 0 && m.deltaVals[tIdx] != 0 {
				m.drawDeltaBadge(parts.barX+parts.barW, parts.barY, parts.barH, m.deltaVals[tIdx], m.deltaTimer[tIdx], alphaMul)
			}

			cPole := ColMuted
			cPole.A = uint8(175 * alphaMul)
			rl.DrawTextEx(m.Font, sp.Left, rl.NewVector2(itemR.X+6, itemR.Y+26), 7.2, 0.25, cPole)
			prw := rl.MeasureTextEx(m.Font, sp.Right, 7.2, 0.25).X
			rl.DrawTextEx(m.Font, sp.Right, rl.NewVector2(itemR.X+itemR.Width-prw-6, itemR.Y+26), 7.2, 0.25, cPole)
		}
		y += coreSliderItemH + coreSliderGap
	}
	rl.EndScissorMode()
	m.sliderScroll.Draw(m.slidersTrackRect(cx, cy), sVP.Height, m.totalSlidersH(len(enabled)), alphaMul)

	// 5. Правая колонка: тумблеры всех 16 черт
	tVP := m.traitsListViewportRect(cx, cy)
	uiBeginScissor(int32(tVP.X)-1, int32(tVP.Y)-1, int32(tVP.Width)+2, int32(tVP.Height)+2)
	inTVP := rl.CheckCollisionPointRec(mouse, tVP)
	y = tVP.Y - m.traitListScroll.Offset
	for i := 0; i < TraitCount; i++ {
		row := rl.NewRectangle(tVP.X, y, tVP.Width, coreTraitRowH)
		if row.Y+row.Height >= tVP.Y-2 && row.Y <= tVP.Y+tVP.Height+2 {
			sp := CoreTraits[i]
			on := m.Config.IsTraitEnabled(i)
			pinned := m.Config.IsTraitPinned(i)
			catCol := traitCategoryColor(sp.Category)
			hot := inTVP && rl.CheckCollisionPointRec(mouse, row)
			if hot {
				hoveredHint = fmt.Sprintf("%s: %s ↔ %s", sp.Name, sp.Left, sp.Right)
			}

			rBG := colInputBG
			rBrd := ColLine
			bA := float32(140)
			if on {
				rBG = color.RGBA{12, 34, 56, 255}
				rBrd = catCol
				bA = 200
			}
			if hot {
				rBG = colSatHover
				rBrd = catCol
				bA = 240
			}
			rBG.A = uint8(float32(rBG.A) * alphaMul)
			rBrd.A = uint8(bA * alphaMul)
			rl.DrawRectangleRounded(row, 0.3, 6, rBG)
			rl.DrawRectangleRoundedLinesEx(row, 0.3, 6, 1, rBrd)

			dotPos := rl.NewVector2(row.X+9, row.Y+row.Height*0.5)
			if on {
				dCol := catCol
				dCol.A = uint8(245 * alphaMul)
				rl.DrawCircleV(dotPos, 3.6, dCol)
			} else {
				dCol := catCol
				dCol.A = uint8(135 * alphaMul)
				rl.DrawRing(dotPos, 2.4, 3.5, 0, 360, 16, dCol)
			}

			maxNW := row.Width - 20
			if pinned {
				maxNW -= 13
			}
			cTxt := ColMuted
			if on {
				cTxt = ColText
			}
			if hot {
				cTxt = rl.White
			}
			cTxt.A = uint8(240 * alphaMul)
			fitName := truncateToWidth(m.Font, sp.Name, 9.0, 0.3, maxNW)
			rl.DrawTextEx(m.Font, fitName, rl.NewVector2(row.X+17, row.Y+(row.Height-9.0)*0.5), 9.0, 0.3, cTxt)

			if pinned {
				pCol := colBrightCyan
				pCol.A = uint8(235 * alphaMul)
				drawMiniPinIcon(row.X+row.Width-9, row.Y+row.Height*0.5, pCol)
			}
		}
		y += coreTraitRowH + coreTraitRowGap
	}
	rl.EndScissorMode()
	m.traitListScroll.Draw(m.traitsListTrackRect(cx, cy), tVP.Height, m.totalTraitListH(), alphaMul)

	// 6. Бегущая строка статуса
	status := "Справа: вкл/выкл • Клик по %: ввод >100% • Shift+колесо: ±5%"
	cSt := ColMuted
	if rl.GetTime() < m.statusUntil && m.statusText != "" {
		status = m.statusText
		cSt = colBrightCyan
	} else if hoveredHint != "" {
		status = hoveredHint
		cSt = ColText
	}
	drawHubStatus(m.Font, cx, cy+108, status, cSt, alphaMul)
}

func drawUndoIcon(cx, cy, r float32, col color.RGBA) {
	const segs = 12
	startA := 0.35
	endA := math.Pi * 1.75
	prev := rl.NewVector2(cx+r*float32(math.Cos(startA)), cy+r*float32(math.Sin(startA)))
	for i := 1; i <= segs; i++ {
		a := startA + (endA-startA)*float64(i)/float64(segs)
		cur := rl.NewVector2(cx+r*float32(math.Cos(a)), cy+r*float32(math.Sin(a)))
		rl.DrawLineEx(prev, cur, 1.4, col)
		prev = cur
	}
	// Стрелка против часовой стрелки на конце startA
	p := rl.NewVector2(cx+r*float32(math.Cos(startA)), cy+r*float32(math.Sin(startA)))
	tx := float32(math.Sin(startA))
	ty := -float32(math.Cos(startA))
	nx := float32(math.Cos(startA))
	ny := float32(math.Sin(startA))
	tip := rl.NewVector2(p.X+tx*2.6, p.Y+ty*2.6)
	outer := rl.NewVector2(p.X-tx*1.6+nx*2.2, p.Y-ty*1.6+ny*2.2)
	inner := rl.NewVector2(p.X-tx*1.6-nx*2.2, p.Y-ty*1.6-ny*2.2)
	rl.DrawTriangle(tip, outer, inner, col)
}

func (m *CoreModule) drawInputFrame(rect rl.Rectangle, focused bool, alphaMul float32) {
	bg := colInputBG
	bg.A = uint8(float32(bg.A) * alphaMul)
	border := ColLine
	if focused {
		border = colBrightCyan
	}
	border.A = uint8(240 * alphaMul)
	rl.DrawRectangleRounded(rect, 0.3, 6, bg)
	rl.DrawRectangleRoundedLinesEx(rect, 0.3, 6, 1, border)
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
