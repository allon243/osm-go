package ui

import (
	"fmt"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"time"

	rl "github.com/gen2brain/raylib-go/raylib"
)

const (
	capModeShot   = 0
	capModeRegion = 1
	capModeWindow = 2

	capDragNone   = 0
	capDragMove   = 1
	capDragNew    = 2
	capDragResize = 3

	capEdgeLeft   = 1 << 0
	capEdgeRight  = 1 << 1
	capEdgeTop    = 1 << 2
	capEdgeBottom = 1 << 3

	capMinSize = float32(36.0)
)

type ScreenCapture struct {
	Font   rl.Font
	Active bool
	Rect   rl.Rectangle

	mode       int
	dragMode   int
	resizeMask int
	dragAnchor rl.Vector2
	startRect  rl.Rectangle

	waitFrames   int
	onDone       func(imgPath string, w, h int)
	onRegionDone func(reg RecordRegion)
	onWindowDone func(win WindowInfo)

	windows       []WindowInfo
	hoveredWinIdx int
}

func NewScreenCapture(font rl.Font) *ScreenCapture {
	return &ScreenCapture{
		Font:          font,
		hoveredWinIdx: -1,
	}
}

func (c *ScreenCapture) Start(screenW, screenH float32, onDone func(imgPath string, w, h int)) {
	c.Active = true
	c.mode = capModeShot
	c.waitFrames = 0
	c.dragMode = capDragNone
	c.resizeMask = 0
	c.onDone = onDone
	c.onRegionDone = nil
	c.onWindowDone = nil

	w := float32(440)
	h := float32(280)
	if w > screenW-80 {
		w = screenW - 80
	}
	if h > screenH-120 {
		h = screenH - 120
	}
	c.Rect = rl.NewRectangle((screenW-w)*0.5, (screenH-h)*0.5, w, h)
}

func (c *ScreenCapture) StartFullScreen(screenW, screenH float32, onDone func(imgPath string, w, h int)) {
	c.Active = true
	c.mode = capModeShot
	c.dragMode = capDragNone
	c.resizeMask = 0
	c.onDone = onDone
	c.onRegionDone = nil
	c.onWindowDone = nil
	c.Rect = rl.NewRectangle(0, 0, screenW, screenH)
	c.waitFrames = 2
}

// StartRegion открывает рамку выбора области записи (возвращает координаты без сохранения PNG).
func (c *ScreenCapture) StartRegion(screenW, screenH float32, initial RecordRegion, onDone func(RecordRegion)) {
	c.Active = true
	c.mode = capModeRegion
	c.waitFrames = 0
	c.dragMode = capDragNone
	c.resizeMask = 0
	c.onDone = nil
	c.onRegionDone = onDone
	c.onWindowDone = nil

	if initial.IsArea() && initial.W >= int(capMinSize) && initial.H >= int(capMinSize) {
		x := clampValFloat(float32(initial.X), 0, maxFloat(0, screenW-capMinSize))
		y := clampValFloat(float32(initial.Y), 0, maxFloat(0, screenH-capMinSize))
		w := clampValFloat(float32(initial.W), capMinSize, screenW-x)
		h := clampValFloat(float32(initial.H), capMinSize, screenH-y)
		c.Rect = rl.NewRectangle(x, y, w, h)
		return
	}

	w := float32(640)
	h := float32(360)
	if w > screenW-80 {
		w = screenW - 80
	}
	if h > screenH-120 {
		h = screenH - 120
	}
	c.Rect = rl.NewRectangle((screenW-w)*0.5, (screenH-h)*0.5, w, h)
}

// StartWindowPick открывает выбор окна наведением и кликом ЛКМ по рабочему столу.
func (c *ScreenCapture) StartWindowPick(screenW, screenH float32, onDone func(WindowInfo)) {
	c.Active = true
	c.mode = capModeWindow
	c.waitFrames = 0
	c.dragMode = capDragNone
	c.resizeMask = 0
	c.onDone = nil
	c.onRegionDone = nil
	c.onWindowDone = onDone
	c.windows = ListOpenWindows()
	c.hoveredWinIdx = -1
}

func (c *ScreenCapture) Cancel() {
	c.Active = false
	c.waitFrames = 0
	c.dragMode = capDragNone
	c.onDone = nil
	c.onRegionDone = nil
	c.onWindowDone = nil
	c.windows = nil
	c.hoveredWinIdx = -1
}

// IsHidingOverlay возвращает true в момент чистого снимка рабочего стола (2 кадра прозрачности)
func (c *ScreenCapture) IsHidingOverlay() bool {
	return c.Active && c.mode == capModeShot && c.waitFrames > 0
}

func (c *ScreenCapture) controlsRect(screenW, screenH float32) (bar, shootBtn, cancelBtn rl.Rectangle) {
	barW := float32(256)
	barH := float32(32)
	bx := clampValFloat(c.Rect.X+(c.Rect.Width-barW)*0.5, 10, screenW-barW-10)
	by := c.Rect.Y + c.Rect.Height + 10
	if by+barH > screenH-10 {
		by = c.Rect.Y - barH - 10
	}
	if by < 10 {
		by = 10
	}
	bar = rl.NewRectangle(bx, by, barW, barH)
	shootBtn = rl.NewRectangle(bx+96, by+5, 80, 22)
	cancelBtn = rl.NewRectangle(bx+180, by+5, 68, 22)
	return
}

func (c *ScreenCapture) detectResizeMask(mouse rl.Vector2) int {
	const pad = float32(10)
	r := c.Rect
	if mouse.X < r.X-pad || mouse.X > r.X+r.Width+pad || mouse.Y < r.Y-pad || mouse.Y > r.Y+r.Height+pad {
		return 0
	}
	mask := 0
	if mouse.X >= r.X-pad && mouse.X <= r.X+pad {
		mask |= capEdgeLeft
	} else if mouse.X >= r.X+r.Width-pad && mouse.X <= r.X+r.Width+pad {
		mask |= capEdgeRight
	}
	if mouse.Y >= r.Y-pad && mouse.Y <= r.Y+pad {
		mask |= capEdgeTop
	} else if mouse.Y >= r.Y+r.Height-pad && mouse.Y <= r.Y+r.Height+pad {
		mask |= capEdgeBottom
	}
	return mask
}

func (c *ScreenCapture) triggerCapture() {
	c.dragMode = capDragNone
	if c.mode == capModeRegion {
		reg := RecordRegion{
			X: int(c.Rect.X),
			Y: int(c.Rect.Y),
			W: int(c.Rect.Width) &^ 1,
			H: int(c.Rect.Height) &^ 1,
		}
		if reg.W < 16 {
			reg.W = 16
		}
		if reg.H < 16 {
			reg.H = 16
		}
		cb := c.onRegionDone
		c.Cancel()
		if cb != nil {
			cb(reg)
		}
		return
	}
	c.waitFrames = 2
}

func (c *ScreenCapture) performCapture() {
	x := int(c.Rect.X)
	y := int(c.Rect.Y)
	w := int(c.Rect.Width)
	h := int(c.Rect.Height)
	cb := c.onDone

	c.Cancel()

	img, err := CaptureScreenRectRGBA(x, y, w, h)
	if err != nil {
		return
	}

	shotsDir := resolveOSMDataPath("board_shots")
	if err := os.MkdirAll(shotsDir, 0755); err != nil {
		return
	}
	filePath := filepath.Join(shotsDir, fmt.Sprintf("shot_%d.png", time.Now().UnixNano()))
	f, err := os.Create(filePath)
	if err != nil {
		return
	}
	err = png.Encode(f, img)
	_ = f.Close()
	if err != nil {
		return
	}

	if cb != nil {
		cb(filePath, img.Bounds().Dx(), img.Bounds().Dy())
	}
}

func (c *ScreenCapture) updateWindowPick() {
	if rl.IsKeyPressed(rl.KeyEscape) || rl.IsMouseButtonPressed(rl.MouseButtonRight) {
		c.Cancel()
		return
	}

	mouse := uiMousePos()
	c.hoveredWinIdx = -1
	for i, w := range c.windows {
		if mouse.X >= float32(w.X) && mouse.X <= float32(w.X+w.W) &&
			mouse.Y >= float32(w.Y) && mouse.Y <= float32(w.Y+w.H) {
			c.hoveredWinIdx = i
			break
		}
	}

	if rl.IsMouseButtonPressed(rl.MouseButtonLeft) && c.hoveredWinIdx >= 0 {
		chosen := c.windows[c.hoveredWinIdx]
		cb := c.onWindowDone
		c.Cancel()
		if cb != nil {
			cb(chosen)
		}
	}
}

func (c *ScreenCapture) Update(screenW, screenH float32) {
	if !c.Active {
		return
	}

	if c.mode == capModeWindow {
		c.updateWindowPick()
		return
	}

	// Ждём 2 прозрачных кадра, чтобы DWM успел очистить оверлей с экрана перед BitBlt
	if c.waitFrames > 0 {
		c.waitFrames--
		if c.waitFrames == 0 {
			c.performCapture()
		}
		return
	}

	if rl.IsKeyPressed(rl.KeyEscape) {
		c.Cancel()
		return
	}
	if rl.IsKeyPressed(rl.KeyEnter) || rl.IsKeyPressed(rl.KeyKpEnter) || rl.IsKeyPressed(rl.KeySpace) {
		c.triggerCapture()
		return
	}

	mouse := uiMousePos()
	bar, shootBtn, cancelBtn := c.controlsRect(screenW, screenH)

	if c.dragMode != capDragNone {
		if rl.IsMouseButtonDown(rl.MouseButtonLeft) {
			switch c.dragMode {
			case capDragMove:
				nx := clampValFloat(mouse.X-c.dragAnchor.X, 0, screenW-c.Rect.Width)
				ny := clampValFloat(mouse.Y-c.dragAnchor.Y, 0, screenH-c.Rect.Height)
				c.Rect.X = nx
				c.Rect.Y = ny

			case capDragNew:
				x1 := clampValFloat(minFloat(c.dragAnchor.X, mouse.X), 0, screenW)
				y1 := clampValFloat(minFloat(c.dragAnchor.Y, mouse.Y), 0, screenH)
				x2 := clampValFloat(maxFloat(c.dragAnchor.X, mouse.X), 0, screenW)
				y2 := clampValFloat(maxFloat(c.dragAnchor.Y, mouse.Y), 0, screenH)
				if x2-x1 >= capMinSize && y2-y1 >= capMinSize {
					c.Rect = rl.NewRectangle(x1, y1, x2-x1, y2-y1)
				}

			case capDragResize:
				left := c.startRect.X
				top := c.startRect.Y
				right := c.startRect.X + c.startRect.Width
				bottom := c.startRect.Y + c.startRect.Height

				if c.resizeMask&capEdgeLeft != 0 {
					left = clampValFloat(mouse.X, 0, right-capMinSize)
				}
				if c.resizeMask&capEdgeRight != 0 {
					right = clampValFloat(mouse.X, left+capMinSize, screenW)
				}
				if c.resizeMask&capEdgeTop != 0 {
					top = clampValFloat(mouse.Y, 0, bottom-capMinSize)
				}
				if c.resizeMask&capEdgeBottom != 0 {
					bottom = clampValFloat(mouse.Y, top+capMinSize, screenH)
				}
				c.Rect = rl.NewRectangle(left, top, right-left, bottom-top)
			}
			return
		}
		c.dragMode = capDragNone
		c.resizeMask = 0
		return
	}

	if rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
		if rl.CheckCollisionPointRec(mouse, shootBtn) {
			c.triggerCapture()
			return
		}
		if rl.CheckCollisionPointRec(mouse, cancelBtn) {
			c.Cancel()
			return
		}
		if rl.CheckCollisionPointRec(mouse, bar) {
			return
		}

		// 1. Тянем за любую грань или угол рамки (как окно Windows)
		if mask := c.detectResizeMask(mouse); mask != 0 {
			c.dragMode = capDragResize
			c.resizeMask = mask
			c.startRect = c.Rect
			return
		}

		// 2. Тянем за внутреннюю область — перемещаем рамку
		if rl.CheckCollisionPointRec(mouse, c.Rect) {
			c.dragMode = capDragMove
			c.dragAnchor = rl.NewVector2(mouse.X-c.Rect.X, mouse.Y-c.Rect.Y)
			return
		}

		// 3. Тянем за пределами рамки — рисуем новую область
		c.dragMode = capDragNew
		c.dragAnchor = mouse
	}
}

func (c *ScreenCapture) drawWindowPick(screenW, screenH float32) {
	scrim := color.RGBA{2, 6, 23, 130}

	if c.hoveredWinIdx >= 0 && c.hoveredWinIdx < len(c.windows) {
		w := c.windows[c.hoveredWinIdx]
		x1 := clampValFloat(float32(w.X), 0, screenW)
		y1 := clampValFloat(float32(w.Y), 0, screenH)
		x2 := clampValFloat(float32(w.X+w.W), 0, screenW)
		y2 := clampValFloat(float32(w.Y+w.H), 0, screenH)
		r := rl.NewRectangle(x1, y1, maxFloat(0, x2-x1), maxFloat(0, y2-y1))

		rl.DrawRectangleRec(rl.NewRectangle(0, 0, screenW, r.Y), scrim)
		rl.DrawRectangleRec(rl.NewRectangle(0, r.Y+r.Height, screenW, screenH-(r.Y+r.Height)), scrim)
		rl.DrawRectangleRec(rl.NewRectangle(0, r.Y, r.X, r.Height), scrim)
		rl.DrawRectangleRec(rl.NewRectangle(r.X+r.Width, r.Y, screenW-(r.X+r.Width), r.Height), scrim)

		rl.DrawRectangleLinesEx(r, 2.2, colBrightCyan)

		label := fmt.Sprintf("%s  •  %dx%d", w.Title, w.W, w.H)
		label = truncateToWidth(c.Font, label, 11.5, 0.5, minFloat(screenW-40, 480))
		lw := rl.MeasureTextEx(c.Font, label, 11.5, 0.5).X
		pillW := lw + 20
		pillH := float32(24)
		px := clampValFloat(r.X+8, 10, screenW-pillW-10)
		py := r.Y - pillH - 6
		if py < 44 {
			py = r.Y + 8
		}
		py = clampValFloat(py, 44, screenH-pillH-10)
		pill := rl.NewRectangle(px, py, pillW, pillH)
		rl.DrawRectangleRounded(pill, 0.4, 8, ColBG)
		rl.DrawRectangleRoundedLinesEx(pill, 0.4, 8, 1.2, colBrightCyan)
		rl.DrawTextEx(c.Font, label, rl.NewVector2(px+10, py+6), 11.5, 0.5, colBrightCyan)
	} else {
		rl.DrawRectangleRec(rl.NewRectangle(0, 0, screenW, screenH), color.RGBA{2, 6, 23, 95})
	}

	hint := "Наведите на нужное окно и кликните ЛКМ • ПКМ или Esc — отмена"
	hw := rl.MeasureTextEx(c.Font, hint, 11, 0.5).X
	hPill := rl.NewRectangle((screenW-hw)*0.5-12, 12, hw+24, 24)
	rl.DrawRectangleRounded(hPill, 0.45, 8, ColBG)
	rl.DrawRectangleRoundedLinesEx(hPill, 0.45, 8, 1, ColBorder)
	rl.DrawTextEx(c.Font, hint, rl.NewVector2((screenW-hw)*0.5, 18.5), 11, 0.5, ColText)
}

func (c *ScreenCapture) Draw(screenW, screenH float32) {
	if !c.Active || c.IsHidingOverlay() {
		return
	}

	if c.mode == capModeWindow {
		c.drawWindowPick(screenW, screenH)
		return
	}

	r := c.Rect
	mouse := uiMousePos()
	scrim := color.RGBA{2, 6, 23, 145}

	// 4 затемнённых блока вокруг чистой области вырезки
	rl.DrawRectangleRec(rl.NewRectangle(0, 0, screenW, r.Y), scrim)
	rl.DrawRectangleRec(rl.NewRectangle(0, r.Y+r.Height, screenW, screenH-(r.Y+r.Height)), scrim)
	rl.DrawRectangleRec(rl.NewRectangle(0, r.Y, r.X, r.Height), scrim)
	rl.DrawRectangleRec(rl.NewRectangle(r.X+r.Width, r.Y, screenW-(r.X+r.Width), r.Height), scrim)

	// Неоновая рамка области
	rl.DrawRectangleLinesEx(r, 1.8, colBrightCyan)

	// Подсветка граней и углов при наведении
	hoverMask := c.resizeMask
	if c.dragMode == capDragNone {
		hoverMask = c.detectResizeMask(mouse)
	}

	// 4 угловых маркера и 4 боковых ползунка
	handles := []struct {
		x, y float32
		mask int
	}{
		{r.X, r.Y, capEdgeLeft | capEdgeTop},
		{r.X + r.Width, r.Y, capEdgeRight | capEdgeTop},
		{r.X, r.Y + r.Height, capEdgeLeft | capEdgeBottom},
		{r.X + r.Width, r.Y + r.Height, capEdgeRight | capEdgeBottom},
		{r.X + r.Width*0.5, r.Y, capEdgeTop},
		{r.X + r.Width*0.5, r.Y + r.Height, capEdgeBottom},
		{r.X, r.Y + r.Height*0.5, capEdgeLeft},
		{r.X + r.Width, r.Y + r.Height*0.5, capEdgeRight},
	}

	for _, hd := range handles {
		hot := hoverMask == hd.mask && hoverMask != 0
		sz := float32(7)
		col := ColBorder
		if hot {
			sz = 9.5
			col = rl.White
		}
		hRect := rl.NewRectangle(hd.x-sz*0.5, hd.y-sz*0.5, sz, sz)
		rl.DrawRectangleRec(hRect, ColBG)
		rl.DrawRectangleLinesEx(hRect, 1.4, col)
	}

	// Верхняя подсказка
	hint := "Тяните за центр или грани/углы • Enter — снять • Esc — отмена"
	btnLbl := "СНЯТЬ"
	if c.mode == capModeRegion {
		hint = "Тяните за центр или грани/углы • Enter — выбрать область • Esc — отмена"
		btnLbl = "ВЫБРАТЬ"
	}
	hw := rl.MeasureTextEx(c.Font, hint, 11, 0.5).X
	hPill := rl.NewRectangle((screenW-hw)*0.5-12, 12, hw+24, 24)
	rl.DrawRectangleRounded(hPill, 0.45, 8, ColBG)
	rl.DrawRectangleRoundedLinesEx(hPill, 0.45, 8, 1, ColBorder)
	rl.DrawTextEx(c.Font, hint, rl.NewVector2((screenW-hw)*0.5, 18.5), 11, 0.5, ColText)

	// Плавающая панель управления под рамкой
	bar, shootBtn, cancelBtn := c.controlsRect(screenW, screenH)
	rl.DrawRectangleRounded(bar, 0.4, 8, ColBG)
	rl.DrawRectangleRoundedLinesEx(bar, 0.4, 8, 1.2, ColBorder)

	dimText := fmt.Sprintf("%dx%d", int(r.Width)&^1, int(r.Height)&^1)
	rl.DrawTextEx(c.Font, dimText, rl.NewVector2(bar.X+12, bar.Y+10), 11.5, 0.5, colBrightCyan)

	drawHubBtn(c.Font, shootBtn, btnLbl, 10.2, true, false, mouse, 1.0)
	drawHubBtn(c.Font, cancelBtn, "ОТМЕНА", 10, false, rl.CheckCollisionPointRec(mouse, cancelBtn), mouse, 1.0)
}