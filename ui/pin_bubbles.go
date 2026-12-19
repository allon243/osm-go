package ui

import (
	"image/color"
	"math"
	"sort"
	"strings"
	"unicode"

	rl "github.com/gen2brain/raylib-go/raylib"
)

type PinHighlightSpan struct {
	Start      int
	End        int
	InPins     bool
	OnBoard    bool
	TargetText string
}

type PinBubbleHit struct {
	Rect rl.Rectangle
	Text string
}

type PinBubbleSeg struct {
	X1, X2 float32
	Y1, Y2 float32
}

func (s PinHighlightSpan) HintText() string {
	switch {
	case s.InPins && s.OnBoard:
		return "Пины + Доска • ПКМ"
	case s.OnBoard:
		return "На доске • ПКМ"
	case s.InPins:
		return "В пинах • ПКМ на доску"
	default:
		return ""
	}
}

func bubbleMinF(a, b float32) float32 {
	if a < b {
		return a
	}
	return b
}

func bubbleMaxF(a, b float32) float32 {
	if a > b {
		return a
	}
	return b
}

func runesEqualFold(a, b []rune) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func canMergePinGap(msg []rune, endA, startB int) bool {
	if startB <= endA {
		return true
	}
	if startB-endA > 3 {
		return false
	}
	nlCount := 0
	for i := endA; i < startB; i++ {
		if isWordRune(msg[i]) {
			return false
		}
		if msg[i] == '\n' {
			nlCount++
			if nlCount > 1 {
				return false
			}
		}
	}
	return true
}

// ComputePinSpans находит закреплённые фрагменты (из Пинов и Доски) внутри сообщения
// и сливает перекрывающиеся или соседние фрагменты в общие диапазоны.
func ComputePinSpans(msgRunes []rune, pinTexts, boardTexts []string, skipFull bool) []PinHighlightSpan {
	if len(msgRunes) == 0 || (len(pinTexts) == 0 && len(boardTexts) == 0) {
		return nil
	}

	lowMsg := make([]rune, len(msgRunes))
	for i, r := range msgRunes {
		lowMsg[i] = unicode.ToLower(r)
	}

	trimStart := 0
	for trimStart < len(lowMsg) && unicode.IsSpace(lowMsg[trimStart]) {
		trimStart++
	}
	trimEnd := len(lowMsg)
	for trimEnd > trimStart && unicode.IsSpace(lowMsg[trimEnd-1]) {
		trimEnd--
	}
	trimmedLowMsg := lowMsg[trimStart:trimEnd]

	var raw []PinHighlightSpan
	collect := func(list []string, inPins, onBoard bool) {
		for _, item := range list {
			sn := strings.TrimSpace(sanitizeInputText(item, true))
			if sn == "" {
				continue
			}
			snRunes := []rune(sn)
			if len(snRunes) < 2 || len(snRunes) > len(lowMsg) {
				continue
			}
			lowSn := make([]rune, len(snRunes))
			for i, r := range snRunes {
				lowSn[i] = unicode.ToLower(r)
			}
			if skipFull && runesEqualFold(trimmedLowMsg, lowSn) {
				continue
			}

			limit := len(lowMsg) - len(lowSn)
			for pos := 0; pos <= limit; {
				if lowMsg[pos] == lowSn[0] && runesEqualFold(lowMsg[pos:pos+len(lowSn)], lowSn) {
					raw = append(raw, PinHighlightSpan{
						Start:      pos,
						End:        pos + len(lowSn),
						InPins:     inPins,
						OnBoard:    onBoard,
						TargetText: strings.TrimSpace(item),
					})
					pos += len(lowSn)
				} else {
					pos++
				}
			}
		}
	}

	collect(pinTexts, true, false)
	collect(boardTexts, false, true)

	if len(raw) == 0 {
		return nil
	}

	sort.Slice(raw, func(i, j int) bool {
		if raw[i].Start != raw[j].Start {
			return raw[i].Start < raw[j].Start
		}
		return raw[i].End > raw[j].End
	})

	merged := make([]PinHighlightSpan, 0, len(raw))
	cur := raw[0]
	for i := 1; i < len(raw); i++ {
		nxt := raw[i]
		if canMergePinGap(msgRunes, cur.End, nxt.Start) {
			if nxt.End > cur.End {
				cur.End = nxt.End
			}
			if nxt.OnBoard && !cur.OnBoard && nxt.TargetText != "" {
				cur.TargetText = nxt.TargetText
			} else if cur.TargetText == "" {
				cur.TargetText = nxt.TargetText
			}
			cur.InPins = cur.InPins || nxt.InPins
			cur.OnBoard = cur.OnBoard || nxt.OnBoard
		} else {
			merged = append(merged, cur)
			cur = nxt
		}
	}
	merged = append(merged, cur)
	return merged
}

// DrawPinBubble рисует слитый «мыльный пузырик» с маркерной заливкой и общим сглаженным контуром.
func DrawPinBubble(segs []PinBubbleSeg, desiredR, borderThick float32, fillCol, borderCol color.RGBA) {
	if len(segs) == 0 {
		return
	}

	ordered := make([]PinBubbleSeg, len(segs))
	copy(ordered, segs)
	sort.SliceStable(ordered, func(i, j int) bool {
		return ordered[i].Y1 < ordered[j].Y1
	})

	// Разбиваем на связные группы (на случай разрыва по вертикали или отсутствия перекрытия по X)
	start := 0
	for i := 1; i <= len(ordered); i++ {
		split := i == len(ordered)
		if !split {
			prev := ordered[i-1]
			cur := ordered[i]
			vertGap := math.Abs(float64(cur.Y1 - prev.Y2))
			horizOverlap := bubbleMinF(prev.X2, cur.X2) - bubbleMaxF(prev.X1, cur.X1)
			if vertGap > 3.5 || horizOverlap <= 1.0 {
				split = true
			}
		}
		if split {
			drawConnectedBubbleGroup(ordered[start:i], desiredR, borderThick, fillCol, borderCol)
			start = i
		}
	}
}

func drawConnectedBubbleGroup(raw []PinBubbleSeg, desiredR, borderThick float32, fillCol, borderCol color.RGBA) {
	n := len(raw)
	if n == 0 {
		return
	}

	segs := make([]PinBubbleSeg, n)
	copy(segs, raw)
	for i := 1; i < n; i++ {
		segs[i].Y1 = segs[i-1].Y2
		if math.Abs(float64(segs[i].X1-segs[i-1].X1)) <= 2.0 && segs[i-1].X1 < segs[i].X2-4 {
			segs[i].X1 = segs[i-1].X1
		}
		if math.Abs(float64(segs[i].X2-segs[i-1].X2)) <= 2.0 && segs[i-1].X2 > segs[i].X1+4 {
			segs[i].X2 = segs[i-1].X2
		}
	}

	leftChain := buildBubbleSideChain(segs, false, desiredR)
	rightChain := buildBubbleSideChain(segs, true, desiredR)
	if len(leftChain) < 2 || len(rightChain) < 2 {
		return
	}

	// 1. Точная маркерная заливка без швов между строками (разбиение по Y-полосам)
	ys := make([]float32, 0, len(leftChain)+len(rightChain))
	for _, p := range leftChain {
		ys = append(ys, p.Y)
	}
	for _, p := range rightChain {
		ys = append(ys, p.Y)
	}
	sort.Slice(ys, func(i, j int) bool { return ys[i] < ys[j] })

	uniqY := ys[:0]
	for _, y := range ys {
		if len(uniqY) == 0 || y-uniqY[len(uniqY)-1] > 0.05 {
			uniqY = append(uniqY, y)
		}
	}

	for i := 0; i+1 < len(uniqY); i++ {
		yA, yB := uniqY[i], uniqY[i+1]
		if yB-yA <= 0.05 {
			continue
		}
		lxA, lxB, okL := evalMonotoneChain(leftChain, yA, yB)
		rxA, rxB, okR := evalMonotoneChain(rightChain, yA, yB)
		if !okL || !okR {
			continue
		}
		tl := rl.NewVector2(lxA, yA)
		bl := rl.NewVector2(lxB, yB)
		br := rl.NewVector2(rxB, yB)
		tr := rl.NewVector2(rxA, yA)
		rl.DrawTriangle(tl, bl, br, fillCol)
		rl.DrawTriangle(tl, br, tr, fillCol)
	}

	// 2. Единый внешний сглаженный контур пузырика
	rl.DrawLineEx(leftChain[0], rightChain[0], borderThick, borderCol)
	for i := 0; i+1 < len(rightChain); i++ {
		rl.DrawLineEx(rightChain[i], rightChain[i+1], borderThick, borderCol)
	}
	rl.DrawLineEx(rightChain[len(rightChain)-1], leftChain[len(leftChain)-1], borderThick, borderCol)
	for i := len(leftChain) - 1; i > 0; i-- {
		rl.DrawLineEx(leftChain[i], leftChain[i-1], borderThick, borderCol)
	}
}

func buildBubbleSideChain(segs []PinBubbleSeg, isRight bool, desiredR float32) []rl.Vector2 {
	xs := make([]float32, len(segs))
	for i, s := range segs {
		if isRight {
			xs[i] = s.X2
		} else {
			xs[i] = s.X1
		}
	}

	verts := make([]rl.Vector2, 0, len(segs)*2)
	verts = append(verts, rl.NewVector2(xs[0], segs[0].Y1))
	verts = append(verts, rl.NewVector2(xs[0], segs[0].Y2))
	for i := 1; i < len(segs); i++ {
		if math.Abs(float64(xs[i]-verts[len(verts)-1].X)) <= 1.5 {
			verts[len(verts)-1].Y = segs[i].Y2
		} else {
			verts = append(verts, rl.NewVector2(xs[i], segs[i].Y1))
			verts = append(verts, rl.NewVector2(xs[i], segs[i].Y2))
		}
	}

	var pBefore, pAfter rl.Vector2
	if isRight {
		pBefore = rl.NewVector2(segs[0].X1, segs[0].Y1)
		pAfter = rl.NewVector2(segs[len(segs)-1].X1, segs[len(segs)-1].Y2)
	} else {
		pBefore = rl.NewVector2(segs[0].X2, segs[0].Y1)
		pAfter = rl.NewVector2(segs[len(segs)-1].X2, segs[len(segs)-1].Y2)
	}

	out := make([]rl.Vector2, 0, len(verts)*5)
	for i, v := range verts {
		prev := pBefore
		if i > 0 {
			prev = verts[i-1]
		}
		next := pAfter
		if i+1 < len(verts) {
			next = verts[i+1]
		}

		dx1, dy1 := v.X-prev.X, v.Y-prev.Y
		d1 := float32(math.Hypot(float64(dx1), float64(dy1)))
		dx2, dy2 := next.X-v.X, next.Y-v.Y
		d2 := float32(math.Hypot(float64(dx2), float64(dy2)))

		r := desiredR
		if d1*0.45 < r {
			r = d1 * 0.45
		}
		if d2*0.45 < r {
			r = d2 * 0.45
		}
		if r < 0.4 || d1 < 0.01 || d2 < 0.01 {
			out = append(out, v)
			continue
		}

		pA := rl.NewVector2(v.X-(dx1/d1)*r, v.Y-(dy1/d1)*r)
		pB := rl.NewVector2(v.X+(dx2/d2)*r, v.Y+(dy2/d2)*r)
		const steps = 4
		for s := 0; s <= steps; s++ {
			t := float32(s) / float32(steps)
			u := 1.0 - t
			px := u*u*pA.X + 2*u*t*v.X + t*t*pB.X
			py := u*u*pA.Y + 2*u*t*v.Y + t*t*pB.Y
			out = append(out, rl.NewVector2(px, py))
		}
	}
	return out
}

func evalMonotoneChain(chain []rl.Vector2, yA, yB float32) (xA, xB float32, ok bool) {
	for i := 0; i+1 < len(chain); i++ {
		p0 := chain[i]
		p1 := chain[i+1]
		dy := p1.Y - p0.Y
		if dy <= 1e-4 {
			continue
		}
		if p0.Y <= yA+1e-3 && p1.Y >= yB-1e-3 {
			tA := clamp01f((yA - p0.Y) / dy)
			tB := clamp01f((yB - p0.Y) / dy)
			return p0.X + (p1.X-p0.X)*tA, p0.X + (p1.X-p0.X)*tB, true
		}
	}
	return 0, 0, false
}