package ui

import (
	"image/color"
	"math"
	"math/rand"

	rl "github.com/gen2brain/raylib-go/raylib"
)

const (
	holoShapeHexHollow = iota
	holoShapeHexFill
	holoShapeDiamond
	holoShapeDash
	holoShapeSpark
	holoShapeCross
	holoShapePixel
	holoShapeTri
	holoShapeCorner
	holoShapeArc
	holoShapeCount
)

type holoParticle struct {
	t         float32 // 0 (у источника) .. 1 (у целевого окна)
	lat       float32 // -0.9 .. +0.9 поперёк конуса
	speed     float32 // скорость пролёта (долей луча в секунду)
	driftAmp  float32
	driftFreq float32
	phase     float32
	rot       float32
	rotSpeed  float32
	size      float32
	bright    float32
	shape     int
	flicker   bool
}

// HoloBeam — единый голографический проектор ОСМ (двухслойный конус, скан-волна и микс частиц).
type HoloBeam struct {
	particles  []holoParticle
	spawnAccum float32
	wavePhase  float32
}

func (b *HoloBeam) Reset() {
	b.particles = b.particles[:0]
	b.spawnAccum = 0
}

func (b *HoloBeam) spawnOne(burst bool) {
	if len(b.particles) >= 68 {
		return
	}
	spd := 0.55 + rand.Float32()*0.75
	if burst {
		spd *= 1.45
	}
	shape := rand.Intn(holoShapeCount)
	b.particles = append(b.particles, holoParticle{
		t:         0.02 + rand.Float32()*0.06,
		lat:       (rand.Float32()*2.0 - 1.0) * 0.88,
		speed:     spd,
		driftAmp:  0.02 + rand.Float32()*0.075,
		driftFreq: 3.0 + rand.Float32()*4.5,
		phase:     rand.Float32() * float32(math.Pi*2.0),
		rot:       rand.Float32() * float32(math.Pi*2.0),
		rotSpeed:  (rand.Float32()*2.0 - 1.0) * 2.8,
		size:      0.72 + rand.Float32()*0.65,
		bright:    0.65 + rand.Float32()*0.35,
		shape:     shape,
		flicker:   shape == holoShapePixel || shape == holoShapeSpark,
	})
}

// Update двигает частицы и скан-волну. density ~0.5 для подсказок/голограмм, ~1.2–1.5 для вспышек.
func (b *HoloBeam) Update(dt float32, emitting bool, density float32) {
	if dt <= 0 {
		return
	}
	if dt > 0.05 {
		dt = 0.05
	}

	b.wavePhase += dt * 1.15
	if b.wavePhase > 1000 {
		b.wavePhase -= 1000
	}

	if emitting && density > 0 {
		burst := density >= 1.0
		rate := 32.0 * density
		b.spawnAccum += dt * rate
		spawned := 0
		for b.spawnAccum >= 1.0 && spawned < 6 {
			b.spawnAccum -= 1.0
			b.spawnOne(burst)
			spawned++
		}
	}

	alive := b.particles[:0]
	for _, p := range b.particles {
		p.t += p.speed * dt
		p.rot += p.rotSpeed * dt
		if p.t < 1.0 {
			alive = append(alive, p)
		}
	}
	b.particles = alive
}

// Draw рисует двухслойный объёмный конус, скан-волну и микс частиц от src к грани [edgeA..edgeB].
func (b *HoloBeam) Draw(src, edgeA, edgeB rl.Vector2, accent color.RGBA, intensity float32, burst bool) {
	intensity = clamp01f(intensity)
	if intensity <= 0.01 {
		return
	}

	mid := rl.NewVector2((edgeA.X+edgeB.X)*0.5, (edgeA.Y+edgeB.Y)*0.5)
	dist := float32(math.Hypot(float64(mid.X-src.X), float64(mid.Y-src.Y)))
	edgeW := float32(math.Hypot(float64(edgeB.X-edgeA.X), float64(edgeB.Y-edgeA.Y)))
	if dist < 4 || edgeW < 2 {
		return
	}

	// Единичный вектор поперёк целевой грани
	tx := (edgeB.X - edgeA.X) / edgeW
	ty := (edgeB.Y - edgeA.Y) / edgeW

	outerPeak := float32(108.0)
	corePeak := float32(95.0)
	if burst {
		outerPeak = 155.0
		corePeak = 125.0
	}

	// 1. Внешний мягкий объёмный конус (без жёстких боковых линий)
	const outerSlices = 24
	for i := 0; i < outerSlices; i++ {
		t0 := float32(i) / float32(outerSlices)
		t1 := float32(i+1) / float32(outerSlices)
		tMid := (t0 + t1) * 0.5

		a0 := lerpVec2(src, edgeA, t0)
		b0 := lerpVec2(src, edgeB, t0)
		a1 := lerpVec2(src, edgeA, t1)
		b1 := lerpVec2(src, edgeB, t1)

		falloff := float32(math.Pow(float64(1.0-tMid*0.86), 1.35))
		alpha := uint8(clampValFloat(outerPeak*intensity*falloff, 0, 255))
		if alpha == 0 {
			continue
		}
		col := color.RGBA{accent.R, accent.G, accent.B, alpha}
		drawTriAutoCCW(a0, a1, b1, col)
		if i > 0 {
			drawTriAutoCCW(a0, b1, b0, col)
		}
	}

	// 2. Внутреннее более яркое ядро проектора
	coreA := lerpVec2(edgeA, edgeB, 0.25)
	coreB := lerpVec2(edgeA, edgeB, 0.75)
	coreRGB := mixColorWithWhite(accent, 0.32)
	const coreSlices = 14
	for i := 0; i < coreSlices; i++ {
		t0 := float32(i) / float32(coreSlices)
		t1 := float32(i+1) / float32(coreSlices)
		tMid := (t0 + t1) * 0.5

		a0 := lerpVec2(src, coreA, t0)
		b0 := lerpVec2(src, coreB, t0)
		a1 := lerpVec2(src, coreA, t1)
		b1 := lerpVec2(src, coreB, t1)

		falloff := float32(math.Pow(float64(1.0-tMid*0.92), 1.6))
		alpha := uint8(clampValFloat(corePeak*intensity*falloff, 0, 255))
		if alpha == 0 {
			continue
		}
		col := color.RGBA{coreRGB.R, coreRGB.G, coreRGB.B, alpha}
		drawTriAutoCCW(a0, a1, b1, col)
		if i > 0 {
			drawTriAutoCCW(a0, b1, b0, col)
		}
	}

	// 3. Мягкий блик линзы у точки выхода луча
	lensCol := mixColorWithWhite(accent, 0.55)
	rl.DrawCircleV(src, 5.5, color.RGBA{accent.R, accent.G, accent.B, uint8(65 * intensity)})
	rl.DrawCircleV(src, 2.4, color.RGBA{lensCol.R, lensCol.G, lensCol.B, uint8(135 * intensity)})

	// 4. Бегущие поперечные скан-волны
	waveCount := 1
	if burst {
		waveCount = 2
	}
	for w := 0; w < waveCount; w++ {
		wt := float32(math.Mod(float64(b.wavePhase)+float64(w)*0.5, 1.0))
		if wt < 0.06 || wt > 0.94 {
			continue
		}
		env := float32(math.Sin(float64(wt) * math.Pi))
		wAlpha := uint8(clampValFloat(105.0*intensity*env, 0, 255))
		if wAlpha < 3 {
			continue
		}
		wa := lerpVec2(src, edgeA, wt)
		wb := lerpVec2(src, edgeB, wt)
		// Слегка отступаем от самых краёв, чтобы волна таяла по бокам
		p1 := lerpVec2(wa, wb, 0.08)
		p2 := lerpVec2(wa, wb, 0.92)
		rl.DrawLineEx(p1, p2, 1.4, color.RGBA{lensCol.R, lensCol.G, lensCol.B, wAlpha})
	}

	// 5. Микс частиц всех форм внутри конуса
	pScale := clampValFloat(dist/145.0, 0.58, 1.15)
	now := float32(rl.GetTime())
	pTint := mixColorWithWhite(accent, 0.45)

	for _, p := range b.particles {
		fadeIn := clamp01f(p.t / 0.16)
		fadeOut := clamp01f((1.0 - p.t) / 0.22)
		alphaF := fadeIn * fadeOut * p.bright * intensity
		if p.flicker {
			alphaF *= 0.65 + 0.35*float32(math.Sin(float64(now*14.0+p.phase)))
		}
		a := uint8(clampValFloat(alphaF*235.0, 0, 255))
		if a < 6 {
			continue
		}

		lat := p.lat + float32(math.Sin(float64(p.t*p.driftFreq+p.phase)))*p.driftAmp
		if lat < -0.92 {
			lat = -0.92
		} else if lat > 0.92 {
			lat = 0.92
		}
		u := (lat + 1.0) * 0.5
		endPt := lerpVec2(edgeA, edgeB, u)
		pos := lerpVec2(src, endPt, p.t)

		// Локальное направление луча в точке частицы
		rdx := endPt.X - src.X
		rdy := endPt.Y - src.Y
		rLen := float32(math.Hypot(float64(rdx), float64(rdy)))
		if rLen < 1 {
			continue
		}
		dx, dy := rdx/rLen, rdy/rLen

		sz := p.size * pScale * (0.55 + 0.55*float32(math.Sin(float64(p.t)*math.Pi)))
		col := color.RGBA{pTint.R, pTint.G, pTint.B, a}
		glowCol := color.RGBA{accent.R, accent.G, accent.B, uint8(float32(a) * 0.45)}

		drawHoloParticleShape(p.shape, pos, dx, dy, tx, ty, sz, p.rot, col, glowCol)
	}
}

func drawHoloParticleShape(shape int, pos rl.Vector2, dx, dy, tx, ty, sz, rot float32, col, glow color.RGBA) {
	switch shape {
	case holoShapeHexHollow:
		r := 3.6 * sz
		drawMiniHex(pos.X, pos.Y, r, rot, col, false)

	case holoShapeHexFill:
		r := 2.9 * sz
		drawMiniHex(pos.X, pos.Y, r, rot, col, true)

	case holoShapeDiamond:
		r := 3.4 * sz
		ca, sa := float32(math.Cos(float64(rot))), float32(math.Sin(float64(rot)))
		v0 := rl.NewVector2(pos.X+ca*r, pos.Y+sa*r)
		v1 := rl.NewVector2(pos.X-sa*r*0.62, pos.Y+ca*r*0.62)
		v2 := rl.NewVector2(pos.X-ca*r, pos.Y-sa*r)
		v3 := rl.NewVector2(pos.X+sa*r*0.62, pos.Y-ca*r*0.62)
		drawTriAutoCCW(v0, v1, v2, col)
		drawTriAutoCCW(v0, v2, v3, col)

	case holoShapeDash:
		halfL := 5.5 * sz
		p1 := rl.NewVector2(pos.X-dx*halfL, pos.Y-dy*halfL)
		p2 := rl.NewVector2(pos.X+dx*halfL, pos.Y+dy*halfL)
		rl.DrawLineEx(p1, p2, 1.5*sz, col)

	case holoShapeSpark:
		rl.DrawCircleV(pos, 2.8*sz, glow)
		rl.DrawCircleV(pos, 1.35*sz, col)

	case holoShapeCross:
		r := 3.0 * sz
		rl.DrawLineEx(rl.NewVector2(pos.X-r, pos.Y), rl.NewVector2(pos.X+r, pos.Y), 1.15, col)
		rl.DrawLineEx(rl.NewVector2(pos.X, pos.Y-r), rl.NewVector2(pos.X, pos.Y+r), 1.15, col)

	case holoShapePixel:
		s := 2.8 * sz
		rl.DrawRectangleV(rl.NewVector2(pos.X-s*0.5, pos.Y-s*0.5), rl.NewVector2(s, s), col)

	case holoShapeTri:
		r := 3.4 * sz
		nx, ny := -dy, dx
		tip := rl.NewVector2(pos.X+dx*r, pos.Y+dy*r)
		bl := rl.NewVector2(pos.X-dx*r*0.75+nx*r*0.7, pos.Y-dy*r*0.75+ny*r*0.7)
		br := rl.NewVector2(pos.X-dx*r*0.75-nx*r*0.7, pos.Y-dy*r*0.75-ny*r*0.7)
		drawTriAutoCCW(tip, bl, br, col)

	case holoShapeCorner:
		r := 3.4 * sz
		ca, sa := float32(math.Cos(float64(rot))), float32(math.Sin(float64(rot)))
		corner := pos
		arm1 := rl.NewVector2(pos.X+ca*r, pos.Y+sa*r)
		arm2 := rl.NewVector2(pos.X-sa*r, pos.Y+ca*r)
		rl.DrawLineEx(arm1, corner, 1.2, col)
		rl.DrawLineEx(corner, arm2, 1.2, col)

	case holoShapeArc:
		halfW := 5.0 * sz
		p1 := rl.NewVector2(pos.X-tx*halfW, pos.Y-ty*halfW)
		p2 := rl.NewVector2(pos.X+tx*halfW, pos.Y+ty*halfW)
		rl.DrawLineEx(p1, p2, 1.25, col)
	}
}

func drawMiniHex(cx, cy, r, rot float32, col color.RGBA, filled bool) {
	var pts [6]rl.Vector2
	for i := 0; i < 6; i++ {
		a := float64(rot) + float64(i)*math.Pi/3.0
		pts[i] = rl.NewVector2(cx+r*float32(math.Cos(a)), cy+r*float32(math.Sin(a)))
	}
	if filled {
		center := rl.NewVector2(cx, cy)
		for i := 0; i < 6; i++ {
			drawTriAutoCCW(center, pts[i], pts[(i+1)%6], col)
		}
		return
	}
	for i := 0; i < 6; i++ {
		rl.DrawLineEx(pts[i], pts[(i+1)%6], 1.1, col)
	}
}

func mixColorWithWhite(c color.RGBA, t float32) color.RGBA {
	t = clamp01f(t)
	return color.RGBA{
		R: uint8(float32(c.R) + (255.0-float32(c.R))*t),
		G: uint8(float32(c.G) + (255.0-float32(c.G))*t),
		B: uint8(float32(c.B) + (255.0-float32(c.B))*t),
		A: c.A,
	}
}

func lerpVec2(a, b rl.Vector2, t float32) rl.Vector2 {
	return rl.NewVector2(a.X+(b.X-a.X)*t, a.Y+(b.Y-a.Y)*t)
}

func drawTriAutoCCW(p1, p2, p3 rl.Vector2, col color.RGBA) {
	cross := (p2.X-p1.X)*(p3.Y-p1.Y) - (p2.Y-p1.Y)*(p3.X-p1.X)
	if cross > 0 {
		rl.DrawTriangle(p1, p3, p2, col)
	} else {
		rl.DrawTriangle(p1, p2, p3, col)
	}
}
