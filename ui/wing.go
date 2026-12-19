package ui

import (
	"image"
	"image/color"
	"math"

	rl "github.com/gen2brain/raylib-go/raylib"
)

const (
	wingTexSize = 200
	wingOriginX = 110.0 // Смещение центра (center_x, center_y) внутри текстуры
	wingOriginY = 85.0
)

type vec2 struct {
	x, y float64
}

func cubicBezier(p0, p1, p2, p3 vec2, t float64) vec2 {
	u := 1.0 - t
	tt, uu := t*t, u*u
	uuu, ttt := uu*u, tt*t
	return vec2{
		x: uuu*p0.x + 3*uu*t*p1.x + 3*u*tt*p2.x + ttt*p3.x,
		y: uuu*p0.y + 3*uu*t*p1.y + 3*u*tt*p2.y + ttt*p3.y,
	}
}

func pointInPolygon(x, y float64, poly []vec2) bool {
	inside := false
	j := len(poly) - 1
	for i := 0; i < len(poly); i++ {
		yi, yj := poly[i].y, poly[j].y
		xi, xj := poly[i].x, poly[j].x
		if ((yi > y) != (yj > y)) && (x < (xj-xi)*(y-yi)/(yj-yi)+xi) {
			inside = !inside
		}
		j = i
	}
	return inside
}

func distToSegment(px, py float64, a, b vec2) float64 {
	dx, dy := b.x-a.x, b.y-a.y
	lenSq := dx*dx + dy*dy
	if lenSq == 0 {
		return math.Hypot(px-a.x, py-a.y)
	}
	t := ((px-a.x)*dx + (py-a.y)*dy) / lenSq
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	return math.Hypot(px-(a.x+t*dx), py-(a.y+t*dy))
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// BuildWingTexture генерирует точную копию крыла V10 с градиентом и сглаживанием
func BuildWingTexture() rl.Texture2D {
	const steps = 64
	poly := make([]vec2, 0, steps*2)

	// Точные контрольные точки из avatar.py (относительно center_x, center_y)
	p0 := vec2{20, -10}
	c1, c2, p1 := vec2{-50, -60}, vec2{-90, 20}, vec2{-30, 70}
	c3, c4 := vec2{-10, 50}, vec2{30, 30}

	for i := 0; i < steps; i++ {
		poly = append(poly, cubicBezier(p0, c1, c2, p1, float64(i)/steps))
	}
	for i := 0; i < steps; i++ {
		poly = append(poly, cubicBezier(p1, c3, c4, p0, float64(i)/steps))
	}

	img := image.NewNRGBA(image.Rect(0, 0, wingTexSize, wingTexSize))

	// Вектор линейного градиента: от (-90, -60) к (20, 70)
	gx0, gy0 := -90.0, -60.0
	gdx, gdy := 110.0, 130.0
	gLenSq := gdx*gdx + gdy*gdy

	for py := 0; py < wingTexSize; py++ {
		y := float64(py) - wingOriginY
		if y < -55 || y > 78 {
			continue
		}
		for px := 0; px < wingTexSize; px++ {
			x := float64(px) - wingOriginX
			if x < -85 || x > 32 {
				continue
			}

			minD := math.MaxFloat64
			for i := 0; i < len(poly); i++ {
				j := (i + 1) % len(poly)
				if d := distToSegment(x, y, poly[i], poly[j]); d < minD {
					minD = d
				}
			}

			inside := pointInPolygon(x, y, poly)
			if !inside && minD > 2.0 {
				continue
			}

			// Сглаживание границы заливки и 2px обводки
			var fillA float64
			if inside {
				fillA = clamp01(minD + 0.5)
			} else {
				fillA = clamp01(0.5 - minD)
			}
			strokeA := clamp01(1.5 - minD)

			// Линейный градиент #F1F5F9 -> #94A3B8
			gt := clamp01(((x-gx0)*gdx + (y-gy0)*gdy) / gLenSq)
			fr := 241.0 + (148.0-241.0)*gt
			fg := 245.0 + (163.0-245.0)*gt
			fb := 249.0 + (184.0-249.0)*gt

			// Композитинг обводки #CBD5E1 поверх заливки
			sr, sg, sb := 203.0, 213.0, 225.0
			outA := strokeA + fillA*(1.0-strokeA)
			if outA <= 0.001 {
				continue
			}
			outR := (sr*strokeA + fr*fillA*(1.0-strokeA)) / outA
			outG := (sg*strokeA + fg*fillA*(1.0-strokeA)) / outA
			outB := (sb*strokeA + fb*fillA*(1.0-strokeA)) / outA

			img.SetNRGBA(px, py, color.NRGBA{
				R: uint8(outR),
				G: uint8(outG),
				B: uint8(outB),
				A: uint8(outA * 255.0),
			})
		}
	}

	rlImg := rl.NewImageFromImage(img)
	tex := rl.LoadTextureFromImage(rlImg)
	rl.UnloadImage(rlImg)
	rl.SetTextureFilter(tex, rl.FilterBilinear)
	return tex
}