package ui

import (
	"fmt"
	"image/color"
	"math"
	"math/rand"
	"sync"

	rl "github.com/gen2brain/raylib-go/raylib"
)

const (
	LobePerception = 0 // Восприятие (ввод, сенсоры)
	LobeThought    = 1 // Мышление (ответы ИИ, логика)
	LobeMemory     = 2 // Память (конфиг, факты)
	LobeSystem     = 3 // Система (железо, процессы)
)

var mriLobeNames = [4]string{
	"Восприятие",
	"Мышление",
	"Память",
	"Система",
}

var mriLobeShort = [4]string{
	"ВОСПР",
	"МЫСЛЬ",
	"ПАМЯТЬ",
	"СИСТ",
}

type mriNode struct {
	ox, oy    float32 // Смещение относительно центра среза
	lobe      int
	energy    float32
	phase     float64
	neighbors []int
}

type MRIModule struct {
	Font  rl.Font
	mu    sync.Mutex
	nodes []mriNode
	rng   *rand.Rand
}

func NewMRIModule(font rl.Font) *MRIModule {
	m := &MRIModule{
		Font: font,
		rng:  rand.New(rand.NewSource(2026)),
	}
	m.buildBrainMesh()
	return m
}

func (m *MRIModule) buildBrainMesh() {
	// Генерируем 52 узла внутри стилизованного среза мозга (4 доли по 13 точек)
	const perLobe = 13
	m.nodes = make([]mriNode, 0, perLobe*4)

	quadSigns := [4][2]float32{
		{-1, -1}, // 0: Восприятие (верх-лево)
		{+1, -1}, // 1: Мышление (верх-право)
		{-1, +1}, // 2: Память (низ-лево)
		{+1, +1}, // 3: Система (низ-право)
	}

	for lobe := 0; lobe < 4; lobe++ {
		sx, sy := quadSigns[lobe][0], quadSigns[lobe][1]
		for i := 0; i < perLobe; i++ {
			// Распределяем по концентрическим дугам с лёгким шумом, чтобы узлы не слипались
			a := 0.16 + (float64(i%5)/4.0)*1.24 + (m.rng.Float64()-0.5)*0.12
			r := 0.28 + (float64(i/5)/2.2)*0.64 + (m.rng.Float64()-0.5)*0.08
			if r > 0.94 {
				r = 0.94
			}
			ox := sx * float32(math.Cos(a)*r*112.0)
			oy := sy * float32(math.Sin(a)*r*74.0)
			// Лёгкий разрез между полушариями по центру
			if math.Abs(float64(ox)) < 11 {
				ox = sx * 11
			}
			m.nodes = append(m.nodes, mriNode{
				ox:     ox,
				oy:     oy,
				lobe:   lobe,
				energy: 0.08 + m.rng.Float32()*0.1,
				phase:  m.rng.Float64() * math.Pi * 2,
			})
		}
	}

	// Строим локальные связи между ближайшими точками
	for i := range m.nodes {
		for j := i + 1; j < len(m.nodes); j++ {
			d := math.Hypot(
				float64(m.nodes[i].ox-m.nodes[j].ox),
				float64(m.nodes[i].oy-m.nodes[j].oy),
			)
			maxD := 44.0
			if m.nodes[i].lobe != m.nodes[j].lobe {
				maxD = 36.0 // Мозолистые мостики между долями
			}
			if d <= maxD && len(m.nodes[i].neighbors) < 4 && len(m.nodes[j].neighbors) < 4 {
				m.nodes[i].neighbors = append(m.nodes[i].neighbors, j)
				m.nodes[j].neighbors = append(m.nodes[j].neighbors, i)
			}
		}
	}
}

// PulseLobe запускает волну активности в нужной доле (потокобезопасно)
func (m *MRIModule) PulseLobe(lobe int, intensity float32) {
	if lobe < 0 || lobe > 3 {
		return
	}
	intensity = clamp01f(intensity)

	m.mu.Lock()
	defer m.mu.Unlock()

	for i := range m.nodes {
		if m.nodes[i].lobe == lobe && m.rng.Float32() < 0.65 {
			m.nodes[i].energy = clamp01f(m.nodes[i].energy + intensity*(0.55+m.rng.Float32()*0.45))
		}
	}
}

// PulseAll запускает диагностическую волну по всем 4 долям
func (m *MRIModule) PulseAll() {
	for lobe := 0; lobe < 4; lobe++ {
		m.PulseLobe(lobe, 0.85)
	}
}

func (m *MRIModule) TotalActivity() float32 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.nodes) == 0 {
		return 0
	}
	sum := float32(0)
	for _, n := range m.nodes {
		sum += n.energy
	}
	return clamp01f(sum / float32(len(m.nodes)))
}

// TopLobe возвращает короткое название самой активной доли мозга и её процент (0..100).
func (m *MRIModule) TopLobe() (shortName string, perc int) {
	m.mu.Lock()
	defer m.mu.Unlock()

	var sum [4]float32
	var cnt [4]int
	for _, n := range m.nodes {
		sum[n.lobe] += n.energy
		cnt[n.lobe]++
	}

	bestLobe := 0
	bestVal := float32(-1)
	for i := 0; i < 4; i++ {
		if cnt[i] == 0 {
			continue
		}
		avg := sum[i] / float32(cnt[i])
		if avg > bestVal {
			bestVal = avg
			bestLobe = i
		}
	}
	if bestVal < 0 {
		bestVal = 0
	}
	return mriLobeShort[bestLobe], int(math.Round(float64(bestVal * 100)))
}


// Step обновляет распространение и затухание волн (вызывается каждый кадр)
func (m *MRIModule) Step(dt float32) {
	m.mu.Lock()
	defer m.mu.Unlock()

	n := len(m.nodes)
	next := make([]float32, n)
	decay := float32(math.Exp(float64(-dt) * 1.45))
	spread := dt * 1.35

	for i := range m.nodes {
		e := m.nodes[i].energy * decay
		for _, nb := range m.nodes[i].neighbors {
			if m.nodes[nb].energy > m.nodes[i].energy {
				e += (m.nodes[nb].energy - m.nodes[i].energy) * spread * 0.45
			}
		}
		if e < 0.05 {
			e = 0.05
		}
		next[i] = clamp01f(e)
	}

	for i := range m.nodes {
		m.nodes[i].energy = next[i]
	}
}

func (m *MRIModule) testBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-60, cy+104, 120, 24)
}

func (m *MRIModule) Update(cx, cy float32) (consumed bool) {
	if !rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
		return false
	}

	mouse := uiMousePos()
	if rl.CheckCollisionPointRec(mouse, m.testBtnRect(cx, cy)) {
		m.PulseAll()
		return true
	}

	// Клик по области мозга запускает волну в ближайшей доле
	bcx, bcy := cx, cy-14
	dx := mouse.X - bcx
	dy := mouse.Y - bcy
	if (dx*dx)/(122*122)+(dy*dy)/(84*84) <= 1.0 {
		lobe := LobePerception
		switch {
		case dx >= 0 && dy < 0:
			lobe = LobeThought
		case dx < 0 && dy >= 0:
			lobe = LobeMemory
		case dx >= 0 && dy >= 0:
			lobe = LobeSystem
		}
		m.PulseLobe(lobe, 0.95)
		return true
	}

	return false
}

func (m *MRIModule) Draw(cx, cy float32, alphaMul float32) {
	mouse := uiMousePos()
	now := rl.GetTime()

	// 1. Заголовок
	title := "МРТ • АКТИВНОСТЬ"
	tw := rl.MeasureTextEx(m.Font, title, 12.5, 0.5).X
	cTitle := ColBorder
	cTitle.A = uint8(255 * alphaMul)
	rl.DrawTextEx(m.Font, title, rl.NewVector2(cx-tw/2, cy-136), 12.5, 0.5, cTitle)

	bcx, bcy := cx, cy-14

	// 2. Тонкий контур среза и оси 4 долей
	drawEllipseOutline(bcx, bcy, 120, 82, color.RGBA{14, 165, 233, uint8(45 * alphaMul)})
	axisCol := color.RGBA{51, 65, 85, uint8(110 * alphaMul)}
	rl.DrawLine(int32(bcx), int32(bcy-80), int32(bcx), int32(bcy+80), axisCol)
	rl.DrawLine(int32(bcx-118), int32(bcy), int32(bcx+118), int32(bcy), axisCol)

	// Снимок состояния узлов для отрисовки
	m.mu.Lock()
	var lobeSum [4]float32
	var lobeCnt [4]int
	snap := make([]mriNode, len(m.nodes))
	copy(snap, m.nodes)
	m.mu.Unlock()

	for _, nd := range snap {
		lobeSum[nd.lobe] += nd.energy
		lobeCnt[nd.lobe]++
	}

	// 3. Нейронные связи
	for i, nd := range snap {
		p1 := rl.NewVector2(bcx+nd.ox, bcy+nd.oy)
		for _, j := range nd.neighbors {
			if j <= i {
				continue
			}
			nb := snap[j]
			p2 := rl.NewVector2(bcx+nb.ox, bcy+nb.oy)
			avg := (nd.energy + nb.energy) * 0.5
			a := uint8((22.0 + avg*165.0) * alphaMul)
			rl.DrawLineEx(p1, p2, 1.0+avg*1.1, color.RGBA{14, 165, 233, a})
		}
	}

	// 4. Светящиеся узлы-точки
	for _, nd := range snap {
		px, py := bcx+nd.ox, bcy+nd.oy
		shimmer := float32(math.Sin(now*2.6+nd.phase)) * 0.04
		e := clamp01f(nd.energy + shimmer)

		// Внешний ореол при высокой активности
		if e > 0.22 {
			glowA := uint8((e - 0.2) * 110.0 * alphaMul)
			rl.DrawCircleV(rl.NewVector2(px, py), 4.5+e*5.5, color.RGBA{14, 165, 233, glowA})
		}

		// Ядро точки: от глубокого синего к яркому бело-голубому
		r := uint8(14 + e*220)
		g := uint8(165 + e*85)
		b := uint8(233 + e*22)
		a := uint8((110 + e*145) * alphaMul)
		rl.DrawCircleV(rl.NewVector2(px, py), 2.1+e*2.4, color.RGBA{r, g, b, a})
	}

	// 5. Подписи долей по 4 углам среза
	lobeLabelPos := [4]rl.Vector2{
		{X: bcx - 122, Y: bcy - 92},
		{X: bcx + 84, Y: bcy - 92},
		{X: bcx - 122, Y: bcy + 80},
		{X: bcx + 88, Y: bcy + 80},
	}
	for i := 0; i < 4; i++ {
		perc := 0
		if lobeCnt[i] > 0 {
			perc = int(lobeSum[i] / float32(lobeCnt[i]) * 100)
		}
		cL := ColMuted
		if perc > 30 {
			cL = colBrightCyan
		}
		cL.A = uint8(220 * alphaMul)
		lbl := fmt.Sprintf("%s %d%%", mriLobeShort[i], perc)
		if i == 1 || i == 3 {
			lw := rl.MeasureTextEx(m.Font, lbl, 9.5, 0.5).X
			rl.DrawTextEx(m.Font, lbl, rl.NewVector2(bcx+122-lw, lobeLabelPos[i].Y), 9.5, 0.5, cL)
		} else {
			rl.DrawTextEx(m.Font, lbl, lobeLabelPos[i], 9.5, 0.5, cL)
		}
	}

	// Подсказка наведённой доли / общий статус
	status := fmt.Sprintf("Активность: %d%% • клик по доле", int(m.TotalActivity()*100))
	cSt := ColMuted

	dx, dy := mouse.X-bcx, mouse.Y-bcy
	if (dx*dx)/(122*122)+(dy*dy)/(84*84) <= 1.0 {
		lobe := LobePerception
		switch {
		case dx >= 0 && dy < 0:
			lobe = LobeThought
		case dx < 0 && dy >= 0:
			lobe = LobeMemory
		case dx >= 0 && dy >= 0:
			lobe = LobeSystem
		}
		perc := 0
		if lobeCnt[lobe] > 0 {
			perc = int(lobeSum[lobe] / float32(lobeCnt[lobe]) * 100)
		}
		status = fmt.Sprintf("%s: %d%% (клик — импульс)", mriLobeNames[lobe], perc)
		cSt = colBrightCyan
	}
	drawHubStatus(m.Font, cx, cy+86, status, cSt, alphaMul)

	// 6. Кнопка диагностического импульса
	btn := m.testBtnRect(cx, cy)
	hot := rl.CheckCollisionPointRec(mouse, btn)
	bg := colInputBG
	border := ColBorder
	txtCol := ColText
	if hot {
		bg = colSatHover
		border = colBrightCyan
		txtCol = rl.White
	}
	bg.A = uint8(float32(bg.A) * alphaMul)
	border.A = uint8(225 * alphaMul)
	txtCol.A = uint8(255 * alphaMul)
	rl.DrawRectangleRounded(btn, 0.35, 6, bg)
	rl.DrawRectangleRoundedLinesEx(btn, 0.35, 6, 1, border)

	btnLbl := "ТЕСТ-ИМПУЛЬС"
	bw := rl.MeasureTextEx(m.Font, btnLbl, 10.5, 0.5).X
	rl.DrawTextEx(m.Font, btnLbl, rl.NewVector2(btn.X+(btn.Width-bw)/2, btn.Y+6.5), 10.5, 0.5, txtCol)
}

func drawEllipseOutline(cx, cy, rx, ry float32, col color.RGBA) {
	const segs = 48
	prev := rl.NewVector2(cx+rx, cy)
	for i := 1; i <= segs; i++ {
		a := float64(i) / float64(segs) * math.Pi * 2.0
		cur := rl.NewVector2(cx+rx*float32(math.Cos(a)), cy+ry*float32(math.Sin(a)))
		rl.DrawLineEx(prev, cur, 1.0, col)
		prev = cur
	}
}