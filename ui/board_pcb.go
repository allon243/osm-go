package ui

import (
	"math"
	"sort"

	rl "github.com/gen2brain/raylib-go/raylib"
)

const (
	pcbPinCount = 8

	pcbSideTop = iota
	pcbSideRight
	pcbSideBottom
	pcbSideLeft

	pcbDefaultStub   = float32(18.0) // Длина прямого вывода наружу от края карточки
	pcbCardClearance = float32(13.0) // Зазор от дорожки до краёв чужих карточек
	pcbChamferMax    = float32(14.0) // Максимальный размер фаски 45° на поворотах
	pcbBusGap        = float32(10.0) // Минимальный шаг между параллельными дорожками в шине
	pcbMaxPinPairs   = 16            // Сколько лучших пар пинов проверяем полной трассировкой
)

// pcbPin — контактная площадка (пин) на периметре карточки.
type pcbPin struct {
	side         int
	x, y         float32 // Центр площадки (в целых пикселях)
	nx, ny       float32 // Направление выхода наружу (единичный вектор)
	stubX, stubY float32 // Точка снаружи, откуда начинается трасса 0°/45°/90°
}

type pcbRect struct {
	minX, minY float32
	maxX, maxY float32
}

type pcbSeg struct {
	a, b rl.Vector2
}

func pcbSnap(v float32) float32 {
	return float32(math.Round(float64(v)))
}

// pcbCardPins раскладывает 8 площадок по периметру карточки (по 2 на каждую сторону).
func pcbCardPins(c BoardCard, stubLen float32) [pcbPinCount]pcbPin {
	cx := pcbSnap(c.X)
	cy := pcbSnap(c.Y)
	hw := pcbSnap(c.W * 0.5)
	hh := pcbSnap(c.H * 0.5)
	ox := pcbSnap(c.W * 0.24)
	oy := pcbSnap(c.H * 0.24)
	st := pcbSnap(stubLen)

	makePin := func(side int, x, y, nx, ny float32) pcbPin {
		return pcbPin{
			side:  side,
			x:     x,
			y:     y,
			nx:    nx,
			ny:    ny,
			stubX: x + nx*st,
			stubY: y + ny*st,
		}
	}

	return [pcbPinCount]pcbPin{
		// Верх (слева и справа от гвоздика)
		makePin(pcbSideTop, cx-ox, cy-hh, 0, -1),
		makePin(pcbSideTop, cx+ox, cy-hh, 0, -1),
		// Право
		makePin(pcbSideRight, cx+hw, cy-oy, 1, 0),
		makePin(pcbSideRight, cx+hw, cy+oy, 1, 0),
		// Низ
		makePin(pcbSideBottom, cx+ox, cy+hh, 0, 1),
		makePin(pcbSideBottom, cx-ox, cy+hh, 0, 1),
		// Лево
		makePin(pcbSideLeft, cx-hw, cy+oy, -1, 0),
		makePin(pcbSideLeft, cx-hw, cy-oy, -1, 0),
	}
}

type pcbPinCandidate struct {
	idxA, idxB int
	pA, pB     pcbPin
	baseScore  float32
}

// pickPCBPinCandidates возвращает топ пар пинов для полной проверки на пересечения и обход.
func pickPCBPinCandidates(ca, cb BoardCard, used map[string][pcbPinCount]int, stubLen float32, limit int) []pcbPinCandidate {
	pinsA := pcbCardPins(ca, stubLen)
	pinsB := pcbCardPins(cb, stubLen)
	usedA := used[ca.ID]
	usedB := used[cb.ID]

	cands := make([]pcbPinCandidate, 0, pcbPinCount*pcbPinCount)
	for i := 0; i < pcbPinCount; i++ {
		pa := pinsA[i]
		for j := 0; j < pcbPinCount; j++ {
			pb := pinsB[j]
			dx := pb.stubX - pa.stubX
			dy := pb.stubY - pa.stubY
			sc := float32(math.Hypot(float64(dx), float64(dy)))

			// Предпочитаем свободные площадки, чтобы линии не наслаивались на одном пине
			sc += float32(usedA[i]+usedB[j]) * 350.0

			// Мягкий штраф, если площадка смотрит в обратную сторону от цели
			if dx*pa.nx+dy*pa.ny < 0 {
				sc += 60.0
			}
			if (-dx)*pb.nx+(-dy)*pb.ny < 0 {
				sc += 60.0
			}

			cands = append(cands, pcbPinCandidate{
				idxA:      i,
				idxB:      j,
				pA:        pa,
				pB:        pb,
				baseScore: sc,
			})
		}
	}

	sort.Slice(cands, func(i, j int) bool {
		return cands[i].baseScore < cands[j].baseScore
	})
	if limit > 0 && len(cands) > limit {
		cands = cands[:limit]
	}
	return cands
}

func cardToPCBRect(c BoardCard, pad float32) pcbRect {
	hw := c.W*0.5 + pad
	hh := c.H*0.5 + pad
	return pcbRect{
		minX: c.X - hw,
		minY: c.Y - hh,
		maxX: c.X + hw,
		maxY: c.Y + hh,
	}
}

func (r pcbRect) intersects(o pcbRect) bool {
	return r.minX < o.maxX && r.maxX > o.minX && r.minY < o.maxY && r.maxY > o.minY
}

func pcbSegHitsRect(a, b rl.Vector2, r pcbRect) bool {
	dx := b.X - a.X
	dy := b.Y - a.Y
	tMin := float32(0)
	tMax := float32(1)

	checkAxis := func(p, d, lo, hi float32) bool {
		if float32(math.Abs(float64(d))) < 1e-4 {
			return p > lo && p < hi
		}
		t1 := (lo - p) / d
		t2 := (hi - p) / d
		if t1 > t2 {
			t1, t2 = t2, t1
		}
		if t1 > tMin {
			tMin = t1
		}
		if t2 < tMax {
			tMax = t2
		}
		return tMin < tMax
	}

	if !checkAxis(a.X, dx, r.minX, r.maxX) {
		return false
	}
	return checkAxis(a.Y, dy, r.minY, r.maxY)
}

func pcbSign(v float32) float32 {
	if v < 0 {
		return -1
	}
	return 1
}

// pcbSimplifyPath удаляет дубликаты точек и склеивает подряд идущие отрезки на одной прямой (0°/45°/90°).
func pcbSimplifyPath(pts []rl.Vector2) []rl.Vector2 {
	if len(pts) < 2 {
		return pts
	}
	dedup := make([]rl.Vector2, 0, len(pts))
	for _, p := range pts {
		p.X = pcbSnap(p.X)
		p.Y = pcbSnap(p.Y)
		if len(dedup) == 0 {
			dedup = append(dedup, p)
			continue
		}
		prev := dedup[len(dedup)-1]
		if prev.X != p.X || prev.Y != p.Y {
			dedup = append(dedup, p)
		}
	}
	if len(dedup) < 3 {
		return dedup
	}

	out := make([]rl.Vector2, 0, len(dedup))
	out = append(out, dedup[0])
	for i := 1; i < len(dedup)-1; i++ {
		a := out[len(out)-1]
		b := dedup[i]
		c := dedup[i+1]

		d1x, d1y := b.X-a.X, b.Y-a.Y
		d2x, d2y := c.X-b.X, c.Y-b.Y
		l1 := float32(math.Hypot(float64(d1x), float64(d1y)))
		l2 := float32(math.Hypot(float64(d2x), float64(d2y)))
		if l1 < 0.1 || l2 < 0.1 {
			continue
		}
		u1x, u1y := d1x/l1, d1y/l1
		u2x, u2y := d2x/l2, d2y/l2
		cross := float32(math.Abs(float64(u1x*u2y - u1y*u2x)))
		dot := u1x*u2x + u1y*u2y
		if cross < 0.005 && dot > 0.995 {
			continue
		}
		out = append(out, b)
	}
	out = append(out, dedup[len(dedup)-1])
	return out
}

// pcbChamferOrtho превращает каждый прямой угол (90°) в точную целочисленную фаску под 45° (|ΔX| == |ΔY|).
func pcbChamferOrtho(pts []rl.Vector2, maxChamfer float32) []rl.Vector2 {
	simp := pcbSimplifyPath(pts)
	if len(simp) < 3 {
		return simp
	}

	out := make([]rl.Vector2, 0, len(simp)*2)
	out = append(out, simp[0])

	for i := 1; i < len(simp)-1; i++ {
		a := simp[i-1]
		b := simp[i]
		c := simp[i+1]

		d1x, d1y := b.X-a.X, b.Y-a.Y
		d2x, d2y := c.X-b.X, c.Y-b.Y
		l1 := float32(math.Hypot(float64(d1x), float64(d1y)))
		l2 := float32(math.Hypot(float64(d2x), float64(d2y)))
		if l1 < 1.0 || l2 < 1.0 {
			continue
		}
		u1x, u1y := d1x/l1, d1y/l1
		u2x, u2y := d2x/l2, d2y/l2
		dot := u1x*u2x + u1y*u2y
		if math.Abs(float64(dot)) >= 0.02 {
			out = append(out, b)
			continue
		}

		ch := float32(math.Floor(float64(maxChamfer)))
		if h1 := float32(math.Floor(float64(l1 * 0.48))); h1 < ch {
			ch = h1
		}
		if h2 := float32(math.Floor(float64(l2 * 0.48))); h2 < ch {
			ch = h2
		}
		if ch < 1.0 {
			out = append(out, b)
			continue
		}

		out = append(out,
			rl.NewVector2(pcbSnap(b.X-u1x*ch), pcbSnap(b.Y-u1y*ch)),
			rl.NewVector2(pcbSnap(b.X+u2x*ch), pcbSnap(b.Y+u2y*ch)),
		)
	}

	out = append(out, simp[len(simp)-1])
	return pcbSimplifyPath(out)
}

func pcbIntervalsOverlap(a1, a2, b1, b2 float32) bool {
	if a1 > a2 {
		a1, a2 = a2, a1
	}
	if b1 > b2 {
		b1, b2 = b2, b1
	}
	return a1 < b2-1.0 && b1 < a2-1.0
}

func pcbSegDirKind(s pcbSeg) int {
	dx := float32(math.Abs(float64(s.b.X - s.a.X)))
	dy := float32(math.Abs(float64(s.b.Y - s.a.Y)))
	if dy < 0.6 {
		return 0 // горизонталь
	}
	if dx < 0.6 {
		return 1 // вертикаль
	}
	if math.Abs(float64(dx-dy)) <= 0.6 {
		if (s.b.X-s.a.X)*(s.b.Y-s.a.Y) >= 0 {
			return 2 // диагональ +45°
		}
		return 3 // диагональ -45°
	}
	return 4
}

func pcbSegsCrossProper(s1, s2 pcbSeg) bool {
	orient := func(p, q, r rl.Vector2) float32 {
		return (q.X-p.X)*(r.Y-p.Y) - (q.Y-p.Y)*(r.X-p.X)
	}
	o1 := orient(s1.a, s1.b, s2.a)
	o2 := orient(s1.a, s1.b, s2.b)
	o3 := orient(s2.a, s2.b, s1.a)
	o4 := orient(s2.a, s2.b, s1.b)
	return o1*o2 < -1.0 && o3*o4 < -1.0
}

func pcbPairBusPenalty(s1, s2 pcbSeg, busGap float32) float32 {
	k1 := pcbSegDirKind(s1)
	k2 := pcbSegDirKind(s2)

	if k1 == k2 && k1 <= 3 {
		var dist float32
		var overlap bool
		switch k1 {
		case 0:
			dist = float32(math.Abs(float64(s1.a.Y - s2.a.Y)))
			overlap = pcbIntervalsOverlap(s1.a.X, s1.b.X, s2.a.X, s2.b.X)
		case 1:
			dist = float32(math.Abs(float64(s1.a.X - s2.a.X)))
			overlap = pcbIntervalsOverlap(s1.a.Y, s1.b.Y, s2.a.Y, s2.b.Y)
		case 2:
			dist = float32(math.Abs(float64((s1.a.Y-s1.a.X)-(s2.a.Y-s2.a.X)))) / float32(math.Sqrt2)
			overlap = pcbIntervalsOverlap(s1.a.X+s1.a.Y, s1.b.X+s1.b.Y, s2.a.X+s2.a.Y, s2.b.X+s2.b.Y)
		case 3:
			dist = float32(math.Abs(float64((s1.a.X+s1.a.Y)-(s2.a.X+s2.a.Y)))) / float32(math.Sqrt2)
			overlap = pcbIntervalsOverlap(s1.a.X-s1.a.Y, s1.b.X-s1.b.Y, s2.a.X-s2.a.Y, s2.b.X-s2.b.Y)
		}
		if overlap {
			if dist < 4.0 {
				return 1200.0 // Жёсткий штраф за наложение параллельных линий
			}
			if dist < busGap {
				return 220.0 // Держим аккуратный параллельный зазор как на плате
			}
		}
		return 0
	}

	if pcbSegsCrossProper(s1, s2) {
		return 800.0 // Высокий штраф — заставляет искать другой пин или обход без пересечений
	}
	return 0
}

func pcbScoreCandidate(pts []rl.Vector2, pA, pB pcbPin, selfA, selfB pcbRect, obstacles []pcbRect, busSegs []pcbSeg, busGap float32) float32 {
	if len(pts) < 2 {
		return float32(math.MaxFloat32)
	}

	score := float32(0)
	n := len(pts)

	// 1. Запрещаем разворот первого/последнего отрезка назад в свою карточку
	fLen := float32(math.Hypot(float64(pts[1].X-pts[0].X), float64(pts[1].Y-pts[0].Y)))
	if fLen > 0.1 {
		dotA := ((pts[1].X-pts[0].X)/fLen)*pA.nx + ((pts[1].Y-pts[0].Y)/fLen)*pA.ny
		if dotA < 0.25 {
			score += 15000.0
		}
	}
	lLen := float32(math.Hypot(float64(pts[n-1].X-pts[n-2].X), float64(pts[n-1].Y-pts[n-2].Y)))
	if lLen > 0.1 {
		dotB := ((pts[n-1].X-pts[n-2].X)/lLen)*(-pB.nx) + ((pts[n-1].Y-pts[n-2].Y)/lLen)*(-pB.ny)
		if dotB < 0.25 {
			score += 15000.0
		}
	}
	if n >= 4 {
		outLen := float32(math.Hypot(float64(pts[2].X-pts[1].X), float64(pts[2].Y-pts[1].Y)))
		if outLen > 0.1 {
			dotOut := ((pts[2].X-pts[1].X)/outLen)*pA.nx + ((pts[2].Y-pts[1].Y)/outLen)*pA.ny
			if dotOut < -0.5 {
				score += 15000.0
			}
		}
		inLen := float32(math.Hypot(float64(pts[n-2].X-pts[n-3].X), float64(pts[n-2].Y-pts[n-3].Y)))
		if inLen > 0.1 {
			dotIn := ((pts[n-2].X-pts[n-3].X)/inLen)*(-pB.nx) + ((pts[n-2].Y-pts[n-3].Y)/inLen)*(-pB.ny)
			if dotIn < -0.5 {
				score += 15000.0
			}
		}
	}

	// 2. Длина, строгая проверка 0°/45°/90°, препятствия и соседние шины
	for i := 0; i < n-1; i++ {
		a, b := pts[i], pts[i+1]
		seg := pcbSeg{a: a, b: b}
		if pcbSegDirKind(seg) == 4 {
			score += 50000.0 // Полностью отсекаем любые произвольные углы
		}
		score += float32(math.Hypot(float64(b.X-a.X), float64(b.Y-a.Y)))

		for _, obs := range obstacles {
			if pcbSegHitsRect(a, b, obs) {
				score += 25000.0
			}
		}
		if i >= 1 && pcbSegHitsRect(a, b, selfA) {
			score += 15000.0
		}
		if i <= n-3 && pcbSegHitsRect(a, b, selfB) {
			score += 15000.0
		}
		for _, bs := range busSegs {
			score += pcbPairBusPenalty(seg, bs, busGap)
		}
	}

	// 3. Повороты: 45° — мягкий штраф, резкие углы — сильнее
	for i := 1; i < n-1; i++ {
		d1x, d1y := pts[i].X-pts[i-1].X, pts[i].Y-pts[i-1].Y
		d2x, d2y := pts[i+1].X-pts[i].X, pts[i+1].Y-pts[i].Y
		l1 := float32(math.Hypot(float64(d1x), float64(d1y)))
		l2 := float32(math.Hypot(float64(d2x), float64(d2y)))
		if l1 < 0.1 || l2 < 0.1 {
			continue
		}
		dot := (d1x*d2x + d1y*d2y) / (l1 * l2)
		if dot < 0.55 {
			score += 260.0
		} else {
			score += 18.0
		}
	}

	return score
}

// routePCBTrace подбирает самую чистую дорожку строго под 0°/45°/90° между pA и pB.
func routePCBTrace(ca, cb BoardCard, pA, pB pcbPin, allCards []BoardCard, busSegs []pcbSeg, scale float32) ([]rl.Vector2, float32) {
	clearance := pcbSnap(clampValFloat(pcbCardClearance*scale, 8, 22))
	chamfer := pcbSnap(clampValFloat(pcbChamferMax*scale, 6, 22))
	busGap := clampValFloat(pcbBusGap*scale, 6, 16)

	p0 := rl.NewVector2(pA.x, pA.y)
	sA := rl.NewVector2(pA.stubX, pA.stubY)
	sB := rl.NewVector2(pB.stubX, pB.stubY)
	p1 := rl.NewVector2(pB.x, pB.y)

	selfA := cardToPCBRect(ca, 2.0)
	selfB := cardToPCBRect(cb, 2.0)

	obstacles := make([]pcbRect, 0, len(allCards))
	gMinX := float32(math.Min(float64(sA.X), float64(sB.X)))
	gMinY := float32(math.Min(float64(sA.Y), float64(sB.Y)))
	gMaxX := float32(math.Max(float64(sA.X), float64(sB.X)))
	gMaxY := float32(math.Max(float64(sA.Y), float64(sB.Y)))

	for _, c := range allCards {
		if c.ID == ca.ID || c.ID == cb.ID {
			continue
		}
		r := cardToPCBRect(c, clearance)
		obstacles = append(obstacles, r)
		if r.minX < gMinX {
			gMinX = r.minX
		}
		if r.minY < gMinY {
			gMinY = r.minY
		}
		if r.maxX > gMaxX {
			gMaxX = r.maxX
		}
		if r.maxY > gMaxY {
			gMaxY = r.maxY
		}
	}

	searchBox := pcbRect{
		minX: float32(math.Min(float64(sA.X), float64(sB.X))) - 48,
		minY: float32(math.Min(float64(sA.Y), float64(sB.Y))) - 48,
		maxX: float32(math.Max(float64(sA.X), float64(sB.X))) + 48,
		maxY: float32(math.Max(float64(sA.Y), float64(sB.Y))) + 48,
	}

	var bestPts []rl.Vector2
	bestScore := float32(math.MaxFloat32)
	tryCandidate := func(pts []rl.Vector2) {
		simp := pcbSimplifyPath(pts)
		sc := pcbScoreCandidate(simp, pA, pB, selfA, selfB, obstacles, busSegs, busGap)
		if sc < bestScore {
			bestScore = sc
			bestPts = simp
		}
	}

	dx := sB.X - sA.X
	dy := sB.Y - sA.Y
	ax := float32(math.Abs(float64(dx)))
	ay := float32(math.Abs(float64(dy)))
	sx := pcbSign(dx)
	sy := pcbSign(dy)

	// 1. Прямой отрезок РАЗРЕШЁН только если sA и sB уже строго на 0°, 90° или ±45°
	if ax == 0 || ay == 0 || ax == ay {
		tryCandidate([]rl.Vector2{p0, sA, sB, p1})
	}

	// 2. Точные S-образные переходы под 45° в целых пикселях (|ΔX| == |ΔY|)
	laneOffsets := [...]float32{0, 12, -12, 24, -24, 36, -36}
	if ax > ay && ay >= 1 {
		d1 := pcbSnap(ay * 0.5)
		for _, off := range laneOffsets {
			mid := pcbSnap((sA.X+sB.X)*0.5 + pcbSnap(off*scale))
			x1 := mid - sx*d1
			if sx > 0 {
				x1 = clampValFloat(x1, sA.X, sB.X-ay)
			} else {
				x1 = clampValFloat(x1, sB.X+ay, sA.X)
			}
			x2 := x1 + sx*ay
			tryCandidate([]rl.Vector2{
				p0, sA,
				{X: x1, Y: sA.Y},
				{X: x2, Y: sB.Y},
				sB, p1,
			})
		}
	} else if ay > ax && ax >= 1 {
		d1 := pcbSnap(ax * 0.5)
		for _, off := range laneOffsets {
			mid := pcbSnap((sA.Y+sB.Y)*0.5 + pcbSnap(off*scale))
			y1 := mid - sy*d1
			if sy > 0 {
				y1 = clampValFloat(y1, sA.Y, sB.Y-ax)
			} else {
				y1 = clampValFloat(y1, sB.Y+ax, sA.Y)
			}
			y2 := y1 + sy*ax
			tryCandidate([]rl.Vector2{
				p0, sA,
				{X: sA.X, Y: y1},
				{X: sB.X, Y: y2},
				sB, p1,
			})
		}
	}

	// 3. Ортогональные L-повороты со скруглением фаской строго под 45°
	tryCandidate(pcbChamferOrtho([]rl.Vector2{p0, sA, {X: sB.X, Y: sA.Y}, sB, p1}, chamfer))
	tryCandidate(pcbChamferOrtho([]rl.Vector2{p0, sA, {X: sA.X, Y: sB.Y}, sB, p1}, chamfer))

	// 4. Обходные рельсы вокруг препятствий, собственных сторон и центров коридоров
	midY := pcbSnap((sA.Y + sB.Y) * 0.5)
	midX := pcbSnap((sA.X + sB.X) * 0.5)
	railsY := []float32{pcbSnap(gMinY - 12*scale), pcbSnap(gMaxY + 12*scale), midY}
	railsX := []float32{pcbSnap(gMinX - 12*scale), pcbSnap(gMaxX + 12*scale), midX}

	for _, obs := range obstacles {
		if !obs.intersects(searchBox) {
			continue
		}
		railsY = append(railsY, pcbSnap(obs.minY-4), pcbSnap(obs.maxY+4))
		railsX = append(railsX, pcbSnap(obs.minX-4), pcbSnap(obs.maxX+4))
	}
	railsY = append(railsY, pcbSnap(ca.Y-ca.H*0.5-clearance), pcbSnap(ca.Y+ca.H*0.5+clearance))
	railsX = append(railsX, pcbSnap(ca.X-ca.W*0.5-clearance), pcbSnap(ca.X+ca.W*0.5+clearance))

	railOffs := [...]float32{0, -12, 12, -24, 24}
	for _, ry := range railsY {
		for _, off := range railOffs {
			y := pcbSnap(ry + off*scale)
			tryCandidate(pcbChamferOrtho([]rl.Vector2{
				p0, sA,
				{X: sA.X, Y: y},
				{X: sB.X, Y: y},
				sB, p1,
			}, chamfer))
		}
	}
	for _, rx := range railsX {
		for _, off := range railOffs {
			x := pcbSnap(rx + off*scale)
			tryCandidate(pcbChamferOrtho([]rl.Vector2{
				p0, sA,
				{X: x, Y: sA.Y},
				{X: x, Y: sB.Y},
				sB, p1,
			}, chamfer))
		}
	}

	if len(bestPts) < 2 {
		return pcbChamferOrtho([]rl.Vector2{p0, sA, {X: sB.X, Y: sA.Y}, sB, p1}, chamfer), bestScore
	}
	return bestPts, bestScore
}

type pcbPinPair struct {
	fromID string
	toID   string
	idxA   int
	idxB   int
}

// assignPCBPinPairs закрепляет пары пинов и порядок прокладки в мировых координатах,
// чтобы при перемещении по доске и работе линзы дорожки не прыгали между контактами.
func assignPCBPinPairs(cards []BoardCard, manualLinks, autoLinks []BoardLink) ([]pcbPinPair, map[string][pcbPinCount]bool) {
	cardMap := make(map[string]BoardCard, len(cards))
	for _, c := range cards {
		cardMap[c.ID] = c
	}

	usedPins := make(map[string][pcbPinCount]int, len(cards))
	usedMask := make(map[string][pcbPinCount]bool, len(cards))
	busSegs := make([]pcbSeg, 0, (len(manualLinks)+len(autoLinks))*6)
	seenKeys := make(map[string]bool, len(manualLinks)+len(autoLinks))
	plan := make([]pcbPinPair, 0, len(manualLinks)+len(autoLinks))

	sortLinks := func(src []BoardLink) []BoardLink {
		cp := make([]BoardLink, len(src))
		copy(cp, src)
		sort.Slice(cp, func(i, j int) bool {
			ca1, ok1a := cardMap[cp[i].FromID]
			cb1, ok1b := cardMap[cp[i].ToID]
			ca2, ok2a := cardMap[cp[j].FromID]
			cb2, ok2b := cardMap[cp[j].ToID]
			d1 := float64(math.MaxFloat64)
			d2 := float64(math.MaxFloat64)
			if ok1a && ok1b {
				d1 = math.Hypot(float64(cb1.X-ca1.X), float64(cb1.Y-ca1.Y))
			}
			if ok2a && ok2b {
				d2 = math.Hypot(float64(cb2.X-ca2.X), float64(cb2.Y-ca2.Y))
			}
			if math.Abs(d1-d2) > 1.0 {
				return d1 < d2
			}
			return linkPairKey(cp[i].FromID, cp[i].ToID) < linkPairKey(cp[j].FromID, cp[j].ToID)
		})
		return cp
	}

	assignList := func(list []BoardLink) {
		sorted := sortLinks(list)
		for _, l := range sorted {
			ca, okA := cardMap[l.FromID]
			cb, okB := cardMap[l.ToID]
			if !okA || !okB {
				continue
			}
			key := linkPairKey(l.FromID, l.ToID)
			if seenKeys[key] {
				continue
			}

			cands := pickPCBPinCandidates(ca, cb, usedPins, pcbDefaultStub, pcbMaxPinPairs)
			bestTotal := float32(math.MaxFloat32)
			var bestPts []rl.Vector2
			var bestCand pcbPinCandidate

			for _, cand := range cands {
				pts, routeScore := routePCBTrace(ca, cb, cand.pA, cand.pB, cards, busSegs, 1.0)
				pinCost := float32(usedPins[ca.ID][cand.idxA]+usedPins[cb.ID][cand.idxB]) * 350.0
				total := routeScore + pinCost
				if total < bestTotal {
					bestTotal = total
					bestPts = pts
					bestCand = cand
				}
			}

			if len(bestPts) < 2 {
				continue
			}

			seenKeys[key] = true
			plan = append(plan, pcbPinPair{
				fromID: l.FromID,
				toID:   l.ToID,
				idxA:   bestCand.idxA,
				idxB:   bestCand.idxB,
			})

			ua := usedPins[ca.ID]
			ua[bestCand.idxA]++
			usedPins[ca.ID] = ua
			ma := usedMask[ca.ID]
			ma[bestCand.idxA] = true
			usedMask[ca.ID] = ma

			ub := usedPins[cb.ID]
			ub[bestCand.idxB]++
			usedPins[cb.ID] = ub
			mb := usedMask[cb.ID]
			mb[bestCand.idxB] = true
			usedMask[cb.ID] = mb

			for i := 0; i < len(bestPts)-1; i++ {
				busSegs = append(busSegs, pcbSeg{a: bestPts[i], b: bestPts[i+1]})
			}
		}
	}

	assignList(manualLinks)
	assignList(autoLinks)
	return plan, usedMask
}

// routePCBPathsForPlan прокладывает дорожки на экране строго между закреплёнными парами пинов.
func routePCBPathsForPlan(cards []BoardCard, plan []pcbPinPair, scale float32) map[string][]rl.Vector2 {
	cardMap := make(map[string]BoardCard, len(cards))
	for _, c := range cards {
		cardMap[c.ID] = c
	}

	stubLen := pcbSnap(clampValFloat(pcbDefaultStub*scale, 10, 24))
	busSegs := make([]pcbSeg, 0, len(plan)*6)
	result := make(map[string][]rl.Vector2, len(plan))

	for _, pair := range plan {
		ca, okA := cardMap[pair.fromID]
		cb, okB := cardMap[pair.toID]
		if !okA || !okB {
			continue
		}
		key := linkPairKey(pair.fromID, pair.toID)
		pinsA := pcbCardPins(ca, stubLen)
		pinsB := pcbCardPins(cb, stubLen)
		pts, _ := routePCBTrace(ca, cb, pinsA[pair.idxA], pinsB[pair.idxB], cards, busSegs, scale)
		result[key] = pts
		for i := 0; i < len(pts)-1; i++ {
			busSegs = append(busSegs, pcbSeg{a: pts[i], b: pts[i+1]})
		}
	}
	return result
}
