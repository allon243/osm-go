package ui

import (
	"image/color"
	"math"
	"sort"
	"strings"
	"unicode"
)

// oklchToRGBA переводит цвет из перцептивно-равномерного пространства OKLCH в sRGB,
// аккуратно снижая насыщенность до границы sRGB-гамута без искажения оттенка.
func oklchToRGBA(L, maxC, hueDeg float64) color.RGBA {
	hRad := math.Mod(hueDeg, 360.0)
	if hRad < 0 {
		hRad += 360.0
	}
	hRad *= math.Pi / 180.0
	cosH := math.Cos(hRad)
	sinH := math.Sin(hRad)

	toLinRGB := func(C float64) (r, g, b float64) {
		a := C * cosH
		bLab := C * sinH
		l_ := L + 0.3963377774*a + 0.2158037573*bLab
		m_ := L - 0.1055613458*a - 0.0638541728*bLab
		s_ := L - 0.0894841775*a - 1.2914855480*bLab
		l := l_ * l_ * l_
		m := m_ * m_ * m_
		s := s_ * s_ * s_
		r = +4.0767416621*l - 3.3077115913*m + 0.2309699292*s
		g = -1.2684380046*l + 2.6097574011*m - 0.3413193965*s
		b = -0.0041960863*l - 0.7034186147*m + 1.7076147010*s
		return r, g, b
	}

	inGamut := func(r, g, b float64) bool {
		return r >= 0 && r <= 1 && g >= 0 && g <= 1 && b >= 0 && b <= 1
	}

	r, g, b := toLinRGB(maxC)
	if !inGamut(r, g, b) {
		lo, hi := 0.0, maxC
		for i := 0; i < 10; i++ {
			mid := (lo + hi) * 0.5
			mr, mg, mb := toLinRGB(mid)
			if inGamut(mr, mg, mb) {
				lo = mid
				r, g, b = mr, mg, mb
			} else {
				hi = mid
			}
		}
	}

	encode := func(x float64) uint8 {
		if x <= 0 {
			return 0
		}
		if x >= 1 {
			return 255
		}
		var y float64
		if x <= 0.0031308 {
			y = 12.92 * x
		} else {
			y = 1.055*math.Pow(x, 1.0/2.4) - 0.055
		}
		return uint8(math.Round(y * 255.0))
	}

	return color.RGBA{
		R: encode(r),
		G: encode(g),
		B: encode(b),
		A: 255,
	}
}

// pickMaxGapHue находит самую широкую свободную дугу на 360° круге оттенков и возвращает её середину.
func pickMaxGapHue(used []float64, tag string) float64 {
	const startHue = 230.0 // Циан ОСМ для первого кластера
	if len(used) == 0 {
		return startHue
	}

	sorted := make([]float64, len(used))
	copy(sorted, used)
	sort.Float64s(sorted)

	bestGap := -1.0
	var candidates []float64

	for i := 0; i < len(sorted); i++ {
		a := sorted[i]
		var b float64
		if i+1 < len(sorted) {
			b = sorted[i+1]
		} else {
			b = sorted[0] + 360.0
		}
		gap := b - a
		mid := math.Mod(a+gap*0.5, 360.0)
		if gap > bestGap+1e-3 {
			bestGap = gap
			candidates = candidates[:0]
			candidates = append(candidates, mid)
		} else if math.Abs(gap-bestGap) <= 1e-3 {
			candidates = append(candidates, mid)
		}
	}

	if len(candidates) == 0 {
		return startHue
	}
	if len(candidates) == 1 {
		return candidates[0]
	}
	// Детерминированный выбор при нескольких одинаковых по ширине секторах
	return candidates[hashStringFNV64(tag)%uint64(len(candidates))]
}

func cleanTagToken(tok string) string {
	clean := strings.TrimLeft(tok, "#")
	clean = strings.TrimFunc(clean, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_'
	})
	return strings.ToLower(clean)
}

func mixBoardBGWithAccent(base, accent color.RGBA, t float32) color.RGBA {
	return color.RGBA{
		R: uint8(float32(base.R)*(1-t) + float32(accent.R)*t),
		G: uint8(float32(base.G)*(1-t) + float32(accent.G)*t),
		B: uint8(float32(base.B)*(1-t) + float32(accent.B)*t),
		A: base.A,
	}
}

// rebuildTagClusterColors распределяет максимально разнесённые цвета между всеми активными #тег-кластерами (>= 2 карточек).
func (b *DetectiveBoard) rebuildTagClusterColors() {
	if b.tagClusterHues == nil {
		b.tagClusterHues = make(map[string]float64)
	}
	if b.tagClusterColors == nil {
		b.tagClusterColors = make(map[string]color.RGBA)
	} else {
		for k := range b.tagClusterColors {
			delete(b.tagClusterColors, k)
		}
	}

	// 1. Считаем, какие теги образуют кластер (встречаются минимум на 2 карточках)
	tagCounts := make(map[string]int)
	cardTags := make([][]string, len(b.Cards))
	for i, c := range b.Cards {
		tags := extractTags(c.Text)
		cardTags[i] = tags
		for _, tg := range tags {
			tagCounts[tg]++
		}
	}

	activeTags := make(map[string]bool)
	for tg, cnt := range tagCounts {
		if cnt >= 2 {
			activeTags[tg] = true
		}
	}

	// 2. Освобождаем оттенки исчезнувших кластеров
	for tg := range b.tagClusterHues {
		if !activeTags[tg] {
			delete(b.tagClusterHues, tg)
		}
	}

	// 3. Собираем новые кластеры в стабильном порядке
	var newTags []string
	for tg := range activeTags {
		if _, exists := b.tagClusterHues[tg]; !exists {
			newTags = append(newTags, tg)
		}
	}
	sort.Strings(newTags)

	// 4. При первичной загрузке раскладываем кластеры строго равномерно;
	// новые кластеры в процессе работы ставим в середину наибольшего свободного сектора.
	if len(b.tagClusterHues) == 0 && len(newTags) > 0 {
		step := 360.0 / float64(len(newTags))
		for i, tg := range newTags {
			b.tagClusterHues[tg] = math.Mod(230.0+float64(i)*step, 360.0)
		}
	} else if len(newTags) > 0 {
		used := make([]float64, 0, len(b.tagClusterHues)+len(newTags))
		for _, h := range b.tagClusterHues {
			used = append(used, h)
		}
		for _, tg := range newTags {
			h := pickMaxGapHue(used, tg)
			b.tagClusterHues[tg] = h
			used = append(used, h)
		}
	}

	// 5. Вычисляем готовые цвета OKLCH для всех активных кластеров
	for tg, h := range b.tagClusterHues {
		b.tagClusterColors[tg] = oklchToRGBA(0.76, 0.165, h)
	}

	// 6. Присваиваем карточкам цвет их первого кластерного тега (ручной цвет HasColor имеет приоритет в accentColor)
	for i := range b.Cards {
		c := &b.Cards[i]
		c.clusterHasColor = false
		for _, tg := range cardTags[i] {
			if col, ok := b.tagClusterColors[tg]; ok {
				c.clusterHasColor = true
				c.clusterColor = col
				break
			}
		}
	}
}
