package ui

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strconv"
	"strings"
	"time"

	"osm/storage"

	rl "github.com/gen2brain/raylib-go/raylib"
)

const domeSkyFragShader = `#version 330
in vec2 fragTexCoord;
in vec4 fragColor;
uniform sampler2D texture0;
uniform vec4 colDiffuse;

uniform float uScreenH;
uniform vec2 uCenter;
uniform float uRadius;
uniform vec4 uZenith;
uniform vec4 uHorizon;
uniform float uAlpha;

out vec4 finalColor;

void main() {
	vec2 p = vec2(gl_FragCoord.x, uScreenH - gl_FragCoord.y) - uCenter;
	float dist = length(p);
	float maskArc = 1.0 - smoothstep(uRadius - 1.5, uRadius + 0.5, dist);
	float maskHor = 1.0 - smoothstep(-1.0, 0.5, p.y);
	float mask = maskArc * maskHor;
	if (mask <= 0.001) discard;

	float h = clamp(-p.y / max(uRadius, 1.0), 0.0, 1.0);
	float t = pow(h, 0.78);
	vec3 rgb = mix(uHorizon.rgb, uZenith.rgb, t);
	finalColor = vec4(rgb, uAlpha * mask);
}
`

const domeMaskFragShader = `#version 330
in vec2 fragTexCoord;
in vec4 fragColor;
uniform sampler2D texture0;
uniform vec4 colDiffuse;

uniform float uScreenH;
uniform vec2 uCenter;
uniform float uRadius;

out vec4 finalColor;

void main() {
	vec4 texel = texture(texture0, fragTexCoord);
	vec4 col = texel * colDiffuse * fragColor;
	vec2 p = vec2(gl_FragCoord.x, uScreenH - gl_FragCoord.y) - uCenter;
	float dist = length(p);
	float maskArc = 1.0 - smoothstep(uRadius - 1.6, uRadius + 0.4, dist);
	float maskHor = 1.0 - smoothstep(-1.1, 0.4, p.y);
	col.a *= maskArc * maskHor;
	if (col.a <= 0.001) discard;
	finalColor = col;
}
`

type calStar struct {
	baseAngle float64 // Радианы [0..2π), плавно поворачивается с диском
	radius    float32 // 0.12 .. 0.94
	size      float32
	life      float32
	maxLife   float32
	phase     float64
}

type calCloud struct {
	x       float32
	yNorm   float32
	w       float32
	h       float32
	speed   float32
	variant int // 0=перистое, 1=кучевое, 2=грозовое/слоистое
}

type calBird struct {
	x     float32
	yNorm float32
	speed float32
	phase float64
	size  float32
}

type calPrecip struct {
	x, y  float32
	speed float32
	size  float32
	phase float64
	hail  bool
}

type calWindGust struct {
	x, yNorm float32
	length   float32
	speed    float32
	alpha    float32
}

type CalendarModule struct {
	Font    rl.Font
	Plans   *storage.PlanStore
	Weather *storage.WeatherService

	// Выбранная дата/месяц
	viewYear     int
	viewMonth    time.Month
	selectedDate time.Time

	// Небесный диск: 0..180 = день (06:00..24:00), 180..360 = ночь (00:00..06:00)
	liveMode       bool
	diskAngle      float64
	starRotDeg     float64
	diskVel        float64
	draggingDisk   bool
	dragPrevMouseA float64
	dragPrevMouseX float32

	// Ручной ввод времени (клик по часам в центре купола)
	timeEditActive bool
	timeInput      *TextInput

	// Переключение нижней рамки: календарь дней <-> список планов дня
	dayViewOpen        bool
	dayListScroll      ListScrollbar
	planInput          *TextInput
	planFocused        bool
	planInputAnim      float32
	editingPlanID      string
	editingPlanMinute  int
	editingTimeTouched bool

	// Процедурные частицы неба
	rng     uint32
	stars   []calStar
	clouds  []calCloud
	birds   []calBird
	precips []calPrecip
	gusts   []calWindGust

	// Шейдеры маски и гладкого неба + текстуры облаков и точной Луны
	skyShader     rl.Shader
	locSkyScrH    int32
	locSkyCenter  int32
	locSkyRadius  int32
	locSkyZenith  int32
	locSkyHorizon int32
	locSkyAlpha   int32

	maskShader    rl.Shader
	locMaskScrH   int32
	locMaskCenter int32
	locMaskRadius int32

	cloudTex     [3]rl.Texture2D
	sunTex       rl.Texture2D
	moonTex      rl.Texture2D
	moonTexPhase float64

	hoverPlanFrameItems []storage.PlanItem
	hoverPlanFramePos   rl.Vector2
	hoverPlanItems      []storage.PlanItem
	hoverPlanPos        rl.Vector2
	hoverPlanKey        string
	hoverPlanSince      float64
	hoverPlanAlpha      float32

	hoveredHint string
	statusText  string
	statusUntil float64

	OnBackToMemory func()
	OnPlansChanged func()
	Actions        *ActionBus
}

var calMonthShort = [13]string{
	"", "ЯНВ", "ФЕВ", "МАР", "АПР", "МАЙ", "ИЮН",
	"ИЮЛ", "АВГ", "СЕН", "ОКТ", "НОЯ", "ДЕК",
}

var calWeekdayShort = [7]string{"ПН", "ВТ", "СР", "ЧТ", "ПТ", "СБ", "ВС"}

func NewCalendarModule(font rl.Font, plans *storage.PlanStore, weather *storage.WeatherService) *CalendarModule {
	now := time.Now()
	planIn := NewTextInput()
	planIn.Multiline = true

	m := &CalendarModule{
		Font:          font,
		Plans:         plans,
		Weather:       weather,
		viewYear:      now.Year(),
		viewMonth:     now.Month(),
		selectedDate:  time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()),
		liveMode:      true,
		timeInput:     NewTextInput(),
		planInput:     planIn,
		planInputAnim: 24,
		rng:           uint32(now.UnixNano()) | 1,
		moonTexPhase:  -1,
	}
	m.diskAngle = minuteToDiskAngle(now.Hour()*60 + now.Minute())
	m.initSkyParticles()
	m.initDomeResources()
	if m.Weather != nil {
		m.Weather.RefreshAsync(CurrentAppSettings().Calendar.WeatherCity, false)
	}
	return m
}

func (m *CalendarModule) nextRand01() float32 {
	if m.rng == 0 {
		m.rng = uint32(time.Now().UnixNano()) | 1
	}
	m.rng = m.rng*1664525 + 1013904223
	return float32((m.rng>>8)&0xFFFF) / 65535.0
}

func (m *CalendarModule) initDomeResources() {
	if sh := rl.LoadShaderFromMemory("", domeSkyFragShader); sh.ID != 0 {
		m.skyShader = sh
		m.locSkyScrH = rl.GetShaderLocation(sh, "uScreenH")
		m.locSkyCenter = rl.GetShaderLocation(sh, "uCenter")
		m.locSkyRadius = rl.GetShaderLocation(sh, "uRadius")
		m.locSkyZenith = rl.GetShaderLocation(sh, "uZenith")
		m.locSkyHorizon = rl.GetShaderLocation(sh, "uHorizon")
		m.locSkyAlpha = rl.GetShaderLocation(sh, "uAlpha")
	}
	if sh := rl.LoadShaderFromMemory("", domeMaskFragShader); sh.ID != 0 {
		m.maskShader = sh
		m.locMaskScrH = rl.GetShaderLocation(sh, "uScreenH")
		m.locMaskCenter = rl.GetShaderLocation(sh, "uCenter")
		m.locMaskRadius = rl.GetShaderLocation(sh, "uRadius")
	}
	for i := 0; i < 3; i++ {
		m.cloudTex[i] = buildCloudSDFTexture(i)
	}
	m.sunTex = buildSunTexture()
	m.ensureMoonTexture(moonPhase01(m.selectedDate))
}

func (m *CalendarModule) CloseResources() {
	if m.skyShader.ID != 0 {
		rl.UnloadShader(m.skyShader)
		m.skyShader = rl.Shader{}
	}
	if m.maskShader.ID != 0 {
		rl.UnloadShader(m.maskShader)
		m.maskShader = rl.Shader{}
	}
	for i := range m.cloudTex {
		if m.cloudTex[i].ID != 0 {
			rl.UnloadTexture(m.cloudTex[i])
			m.cloudTex[i] = rl.Texture2D{}
		}
	}
	if m.sunTex.ID != 0 {
		rl.UnloadTexture(m.sunTex)
		m.sunTex = rl.Texture2D{}
	}
	if m.moonTex.ID != 0 {
		rl.UnloadTexture(m.moonTex)
		m.moonTex = rl.Texture2D{}
	}
}

func smoothstep64(edge0, edge1, x float64) float64 {
	if edge1 == edge0 {
		if x < edge0 {
			return 0
		}
		return 1
	}
	t := (x - edge0) / (edge1 - edge0)
	if t < 0 {
		t = 0
	} else if t > 1 {
		t = 1
	}
	return t * t * (3 - 2*t)
}

func sdSegment2D(px, py, ax, ay, bx, by float64) float64 {
	pax, pay := px-ax, py-ay
	bax, bay := bx-ax, by-ay
	den := bax*bax + bay*bay
	h := 0.0
	if den > 1e-6 {
		h = (pax*bax + pay*bay) / den
		if h < 0 {
			h = 0
		} else if h > 1 {
			h = 1
		}
	}
	dx, dy := pax-bax*h, pay-bay*h
	return math.Hypot(dx, dy)
}

// buildCloudSDFTexture создаёт монолитную текстуру облака без внутренних стыков и просветов.
func buildCloudSDFTexture(variant int) rl.Texture2D {
	const w, h = 96, 44
	img := image.NewRGBA(image.Rect(0, 0, w, h))

	for py := 0; py < h; py++ {
		for px := 0; px < w; px++ {
			x := (float64(px)+0.5)/float64(w)*2.0 - 1.0 // -1 .. +1
			y := (float64(py)+0.5)/float64(h)*2.0 - 1.0 // -1 .. +1

			var d float64
			var shade float64
			switch variant {
			case 0: // Лёгкие перистые (вытянутые мягкие полоски)
				d1 := sdSegment2D(x, y*2.1, -0.78, 0.05, 0.72, -0.18) - 0.22
				d2 := sdSegment2D(x, y*2.1, -0.35, -0.45, 0.55, -0.52) - 0.16
				d = math.Min(d1, d2)
				shade = 0.96 - (y+1.0)*0.06

			case 1: // Пушистое кучевое облако с ровным основанием
				c1 := math.Hypot((x+0.42)*1.05, (y-0.12)*1.55) - 0.36
				c2 := math.Hypot((x+0.12)*0.95, (y+0.26)*1.45) - 0.46
				c3 := math.Hypot((x-0.24)*0.95, (y+0.12)*1.50) - 0.40
				c4 := math.Hypot((x-0.50)*1.05, (y-0.18)*1.60) - 0.30
				base := sdSegment2D(x, y*1.55, -0.52, 0.34, 0.52, 0.34) - 0.24
				d = math.Min(math.Min(math.Min(c1, c2), math.Min(c3, c4)), base)
				// Ровная мягкая нижняя грань
				if y > 0.44 {
					d = math.Max(d, (y-0.44)*1.6)
				}
				shade = 1.0 - smoothstep64(-0.45, 0.55, y)*0.16

			default: // Плотная широкая гряда / грозовая туча
				c1 := math.Hypot((x+0.62)*1.0, (y-0.08)*1.55) - 0.34
				c2 := math.Hypot((x+0.28)*0.9, (y+0.26)*1.40) - 0.46
				c3 := math.Hypot((x-0.08)*0.85, (y+0.34)*1.38) - 0.50
				c4 := math.Hypot((x-0.42)*0.92, (y+0.16)*1.48) - 0.40
				c5 := math.Hypot((x-0.68)*1.05, (y-0.10)*1.60) - 0.30
				base := sdSegment2D(x, y*1.5, -0.72, 0.34, 0.72, 0.34) - 0.25
				d = math.Min(math.Min(math.Min(c1, c2), math.Min(c3, c4)), math.Min(c5, base))
				if y > 0.48 {
					d = math.Max(d, (y-0.48)*1.7)
				}
				shade = 0.96 - smoothstep64(-0.55, 0.55, y)*0.30
			}

			soft := 0.11
			if variant == 0 {
				soft = 0.22
			}
			a := 1.0 - smoothstep64(-0.02, soft, d)
			if a <= 0.002 {
				continue
			}
			v := uint8(math.Round(clampValF(shade*255.0, 120, 255)))
			img.SetRGBA(px, py, color.RGBA{R: v, G: v, B: v, A: uint8(math.Round(a * 255.0))})
		}
	}

	rlImg := rl.NewImageFromImage(img)
	tex := rl.LoadTextureFromImage(rlImg)
	rl.UnloadImage(rlImg)
	rl.SetTextureFilter(tex, rl.FilterBilinear)
	return tex
}

// buildSunTexture строит 96x96 текстуру Солнца с 3D-потемнением к краю, мягкой грануляцией и плавной короной.
func buildSunTexture() rl.Texture2D {
	const sz = 96
	const center = 47.5
	const rad = 21.0
	img := image.NewRGBA(image.Rect(0, 0, sz, sz))

	for py := 0; py < sz; py++ {
		for px := 0; px < sz; px++ {
			nx := (float64(px) + 0.5 - center) / rad
			ny := (float64(py) + 0.5 - center) / rad
			r2 := nx*nx + ny*ny
			r := math.Sqrt(r2)
			if r > 2.25 {
				continue
			}

			ang := math.Atan2(ny, nx)
			rayWave := 0.84 + 0.16*(0.5+0.5*math.Sin(ang*8.0+0.35))*(0.65+0.35*math.Cos(ang*5.0-1.1))
			outerFade := 1.0 - smoothstep64(1.65, 2.22, r)
			corona := math.Exp(-math.Max(0, r-0.84)*2.45) * outerFade * rayWave
			innerBloom := math.Exp(-math.Max(0, r-0.94)*5.4) * outerFade
			glowA := clampValF(corona*0.50+innerBloom*0.36, 0, 1)

			// Цвет короны: тёплое золото у края, мягкий янтарь снаружи
			gT := smoothstep64(0.95, 1.85, r)
			glowR := 255.0
			glowG := 224.0 - gT*66.0
			glowB := 142.0 - gT*74.0

			discMask := 1.0 - smoothstep64(0.93, 1.03, r)
			var outR, outG, outB, outA float64

			if discMask > 0.002 {
				mu := 0.0
				if r2 < 1.0 {
					mu = math.Sqrt(1.0 - r2)
				}
				ld := math.Pow(mu, 0.48)
				// Лёгкая солнечная грануляция (живая фактура поверхности)
				gran := math.Sin(nx*8.8+math.Cos(ny*7.9)*1.3) * math.Cos(ny*9.2-math.Sin(nx*7.4)*1.2)
				ldTex := clampValF(ld+gran*0.045*(0.3+0.7*mu), 0, 1)

				// От оранжево-золотого края к раскалённому кремово-белому ядру
				var dR, dG, dB float64
				if ldTex < 0.55 {
					k := ldTex / 0.55
					dR = 246.0 + k*9.0
					dG = 148.0 + k*74.0
					dB = 58.0 + k*74.0
				} else {
					k := (ldTex - 0.55) / 0.45
					dR = 255.0
					dG = 222.0 + k*31.0
					dB = 132.0 + k*106.0
				}

				outA = discMask + glowA*(1.0-discMask)
				if outA > 1e-4 {
					outR = (dR*discMask + glowR*glowA*(1.0-discMask)) / outA
					outG = (dG*discMask + glowG*glowA*(1.0-discMask)) / outA
					outB = (dB*discMask + glowB*glowA*(1.0-discMask)) / outA
				}
			} else {
				outR, outG, outB, outA = glowR, glowG, glowB, glowA
			}

			if outA <= 0.002 {
				continue
			}
			img.SetRGBA(px, py, color.RGBA{
				R: uint8(clampValF(math.Round(outR), 0, 255)),
				G: uint8(clampValF(math.Round(outG), 0, 255)),
				B: uint8(clampValF(math.Round(outB), 0, 255)),
				A: uint8(clampValF(math.Round(outA*255.0), 0, 255)),
			})
		}
	}

	rlImg := rl.NewImageFromImage(img)
	tex := rl.LoadTextureFromImage(rlImg)
	rl.UnloadImage(rlImg)
	rl.SetTextureFilter(tex, rl.FilterBilinear)
	return tex
}

// ensureMoonTexture строит 96x96 точную 3D-фазу Луны со встроенным мягким ореолом без резкого кольца.
func (m *CalendarModule) ensureMoonTexture(phase float64) {
	if m.moonTex.ID != 0 && math.Abs(phase-m.moonTexPhase) < 0.004 {
		return
	}
	if m.moonTex.ID != 0 {
		rl.UnloadTexture(m.moonTex)
		m.moonTex = rl.Texture2D{}
	}

	const sz = 96
	const center = 47.5
	const rad = 21.0
	img := image.NewRGBA(image.Rect(0, 0, sz, sz))

	ang := phase * 2.0 * math.Pi
	lx := math.Sin(ang)
	ly := -0.10
	lz := -math.Cos(ang)
	lLen := math.Sqrt(lx*lx + ly*ly + lz*lz)
	lx, ly, lz = lx/lLen, ly/lLen, lz/lLen

	illumFrac := 0.5 * (1.0 - math.Cos(ang)) // 0 = новолуние, 1 = полнолуние
	haloStrength := 0.14 + 0.24*illumFrac

	type craterSpec struct{ cx, cy, cr, depth float64 }
	craters := []craterSpec{
		{-0.30, -0.22, 0.22, 0.16},
		{0.26, 0.18, 0.18, 0.14},
		{-0.08, 0.34, 0.15, 0.11},
		{0.34, -0.28, 0.12, 0.12},
	}

	for py := 0; py < sz; py++ {
		for px := 0; px < sz; px++ {
			nx := (float64(px) + 0.5 - center) / rad
			ny := (float64(py) + 0.5 - center) / rad
			r2 := nx*nx + ny*ny
			r := math.Sqrt(r2)
			if r > 2.15 {
				continue
			}

			outerFade := 1.0 - smoothstep64(1.45, 2.12, r)
			glowA := math.Exp(-math.Max(0, r-0.92)*2.9) * outerFade * haloStrength
			glowR, glowG, glowB := 184.0, 214.0, 255.0

			edgeA := 1.0 - smoothstep64(0.94, 1.03, r)
			var outR, outG, outB, outA float64

			if edgeA > 0.002 {
				nz := 0.0
				if r2 < 1.0 {
					nz = math.Sqrt(1.0 - r2)
				}
				ndotl := nx*lx + ny*ly + nz*lz
				lit := smoothstep64(-0.07, 0.15, ndotl)

				albedo := 1.0
				for _, cr := range craters {
					d := math.Hypot(nx-cr.cx, ny-cr.cy) / cr.cr
					if d < 1.0 {
						albedo -= cr.depth * (1.0 - d*d)
					}
				}

				darkR, darkG, darkB := 42.0*albedo, 58.0*albedo, 92.0*albedo
				litR, litG, litB := 240.0*albedo, 246.0*albedo, 255.0*albedo

				dR := darkR + (litR-darkR)*lit
				dG := darkG + (litG-darkG)*lit
				dB := darkB + (litB-darkB)*lit
				dA := edgeA * (0.58 + 0.42*lit)

				outA = dA + glowA*(1.0-dA)
				if outA > 1e-4 {
					outR = (dR*dA + glowR*glowA*(1.0-dA)) / outA
					outG = (dG*dA + glowG*glowA*(1.0-dA)) / outA
					outB = (dB*dA + glowB*glowA*(1.0-dA)) / outA
				}
			} else {
				outR, outG, outB, outA = glowR, glowG, glowB, glowA
			}

			if outA <= 0.002 {
				continue
			}
			img.SetRGBA(px, py, color.RGBA{
				R: uint8(clampValF(math.Round(outR), 0, 255)),
				G: uint8(clampValF(math.Round(outG), 0, 255)),
				B: uint8(clampValF(math.Round(outB), 0, 255)),
				A: uint8(clampValF(math.Round(outA*255.0), 0, 255)),
			})
		}
	}

	rlImg := rl.NewImageFromImage(img)
	m.moonTex = rl.LoadTextureFromImage(rlImg)
	rl.UnloadImage(rlImg)
	rl.SetTextureFilter(m.moonTex, rl.FilterBilinear)
	m.moonTexPhase = phase
}

func (m *CalendarModule) respawnStar(st *calStar, randomAge bool) {
	st.baseAngle = float64(m.nextRand01()) * math.Pi * 2.0
	st.radius = 0.14 + float32(math.Sqrt(float64(m.nextRand01())))*0.80
	st.size = 0.75 + m.nextRand01()*1.05
	st.maxLife = 7.0 + m.nextRand01()*9.0
	if randomAge {
		st.life = m.nextRand01() * st.maxLife
	} else {
		st.life = 0
	}
	st.phase = float64(m.nextRand01()) * math.Pi * 2.0
}

func (m *CalendarModule) initSkyParticles() {
	m.stars = make([]calStar, 56)
	for i := range m.stars {
		m.respawnStar(&m.stars[i], true)
	}

	m.clouds = make([]calCloud, 7)
	for i := range m.clouds {
		m.clouds[i] = calCloud{
			x:       -1.35 + float32(i)*0.40 + m.nextRand01()*0.18,
			yNorm:   -0.24 - m.nextRand01()*0.56,
			w:       32 + m.nextRand01()*26,
			h:       15 + m.nextRand01()*10,
			speed:   0.025 + m.nextRand01()*0.03,
			variant: i % 3,
		}
	}

	m.birds = make([]calBird, 3)
	for i := range m.birds {
		m.birds[i] = calBird{
			x:     -1.2 + float32(i)*0.8 + m.nextRand01()*0.2,
			yNorm: -0.35 - m.nextRand01()*0.42,
			speed: 0.12 + m.nextRand01()*0.07,
			phase: float64(m.nextRand01()) * math.Pi * 2,
			size:  2.8 + m.nextRand01()*1.5,
		}
	}

	m.precips = make([]calPrecip, 52)
	for i := range m.precips {
		m.precips[i] = calPrecip{
			x:     m.nextRand01()*2.4 - 1.2,
			y:     -m.nextRand01(),
			speed: 0.45 + m.nextRand01()*0.55,
			size:  1.1 + m.nextRand01()*1.2,
			phase: float64(m.nextRand01()) * math.Pi * 2,
			hail:  i%3 == 0,
		}
	}

	m.gusts = make([]calWindGust, 6)
	for i := range m.gusts {
		m.gusts[i] = calWindGust{
			x:      -1.3 + float32(i)*0.45,
			yNorm:  -0.14 - m.nextRand01()*0.68,
			length: 22 + m.nextRand01()*28,
			speed:  0.42 + m.nextRand01()*0.35,
			alpha:  0.35 + m.nextRand01()*0.45,
		}
	}
}

func (m *CalendarModule) setStatus(msg string, sec float64) {
	m.statusText = msg
	m.statusUntil = rl.GetTime() + sec
}

func (m *CalendarModule) RefreshWeather(city string, force bool) {
	if m.Weather != nil {
		m.Weather.RefreshAsync(city, force)
	}
}

func (m *CalendarModule) Unfocus() {
	m.draggingDisk = false
	m.timeEditActive = false
	m.planFocused = false
	m.editingPlanID = ""
	m.dayListScroll.Dragging = false
	m.planInput.CancelDrag()
	m.timeInput.CancelDrag()
}

func (m *CalendarModule) IsInteracting() bool {
	return m.draggingDisk ||
		m.dayListScroll.Dragging ||
		m.planInput.IsDragging() ||
		m.timeInput.IsDragging()
}

func (m *CalendarModule) HandleEscape() bool {
	if m.timeEditActive {
		m.timeEditActive = false
		return true
	}
	if m.editingPlanID != "" {
		m.editingPlanID = ""
		m.planInput.Clear()
		m.planFocused = false
		m.setStatus("Редактирование отменено", 1.6)
		return true
	}
	if m.planFocused {
		m.planFocused = false
		return true
	}
	if m.dayViewOpen {
		m.dayViewOpen = false
		m.dayListScroll.Offset = 0
		return true
	}
	return false
}

func (m *CalendarModule) OpenDate(dateStr string, minute int) {
	d, err := time.ParseInLocation("2006-01-02", dateStr, time.Local)
	if err != nil {
		return
	}
	m.selectedDate = d
	m.viewYear = d.Year()
	m.viewMonth = d.Month()
	m.liveMode = false
	m.diskAngle = minuteToDiskAngle(minute)
	m.diskVel = 0
	m.editingPlanID = ""
	m.dayViewOpen = true
	m.dayListScroll.Offset = 0
}

func (m *CalendarModule) syncToNow() {
	now := time.Now()
	m.liveMode = true
	m.diskVel = 0
	m.diskAngle = minuteToDiskAngle(now.Hour()*60 + now.Minute())
	m.selectedDate = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	m.viewYear = now.Year()
	m.viewMonth = now.Month()
	if m.Weather != nil {
		m.Weather.RefreshAsync(CurrentAppSettings().Calendar.WeatherCity, false)
	}
}

// --- Математика диска времени (день 06:00..24:00 = 0..180°, ночь 00:00..06:00 = 180..360°) ---

func normAngle360(deg float64) float64 {
	deg = math.Mod(deg, 360.0)
	if deg < 0 {
		deg += 360.0
	}
	return deg
}

func minuteToDiskAngle(minute int) float64 {
	if minute < 0 {
		minute = 0
	} else if minute > 1439 {
		minute = 1439
	}
	if minute >= 360 {
		return (float64(minute-360) / 1080.0) * 180.0
	}
	return 180.0 + (float64(minute)/360.0)*180.0
}

func diskAngleToMinute(deg float64) int {
	a := normAngle360(deg)
	if a < 180.0 {
		min := 360 + int(math.Round((a/180.0)*1080.0))
		if min > 1439 {
			min = 1439
		}
		return min
	}
	min := int(math.Round(((a - 180.0) / 180.0) * 360.0))
	if min < 0 {
		min = 0
	} else if min > 359 {
		min = 359
	}
	return min
}

func (m *CalendarModule) selectedDateKey() string {
	return m.selectedDate.Format("2006-01-02")
}

func (m *CalendarModule) selectedMinute() int {
	return diskAngleToMinute(m.diskAngle)
}

func (m *CalendarModule) advanceDiskAngle(deltaDeg float64) {
	if math.Abs(deltaDeg) < 1e-6 {
		return
	}
	prev := normAngle360(m.diskAngle)
	nextRaw := prev + deltaDeg

	if prev < 180.0 && nextRaw >= 180.0 {
		m.selectedDate = m.selectedDate.AddDate(0, 0, 1)
		m.viewYear = m.selectedDate.Year()
		m.viewMonth = m.selectedDate.Month()
	} else if prev >= 180.0 && nextRaw < 180.0 {
		m.selectedDate = m.selectedDate.AddDate(0, 0, -1)
		m.viewYear = m.selectedDate.Year()
		m.viewMonth = m.selectedDate.Month()
	}
	m.diskAngle = normAngle360(nextRaw)
	m.starRotDeg = normAngle360(m.starRotDeg + deltaDeg*0.45)
}

func moonPhase01(t time.Time) float64 {
	ref := time.Date(2000, 1, 6, 18, 14, 0, 0, time.UTC)
	days := t.UTC().Sub(ref).Hours() / 24.0
	const synodic = 29.53058867
	p := math.Mod(days/synodic, 1.0)
	if p < 0 {
		p += 1.0
	}
	return p
}

func seasonForMonth(mon time.Month) int {
	switch mon {
	case time.December, time.January, time.February:
		return 0
	case time.March, time.April, time.May:
		return 1
	case time.June, time.July, time.August:
		return 2
	default:
		return 3
	}
}

func parseTimeText(raw string) (int, bool) {
	s := strings.TrimSpace(raw)
	s = strings.NewReplacer(".", ":", "-", ":", " ", ":").Replace(s)
	parts := strings.Split(s, ":")
	if len(parts) == 1 && len(parts[0]) == 4 {
		parts = []string{parts[0][:2], parts[0][2:]}
	}
	if len(parts) != 2 {
		return 0, false
	}
	hh, e1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	mm, e2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if e1 != nil || e2 != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return 0, false
	}
	return hh*60 + mm, true
}

func uiModuleToScreen(x, y float32) (float32, float32) {
	if !uiScaleActive || uiScaleFactor == 1.0 || uiScaleFactor <= 0 {
		return x, y
	}
	return uiScaleOriginX + (x-uiScaleOriginX)*uiScaleFactor,
		uiScaleOriginY + (y-uiScaleOriginY)*uiScaleFactor
}

func uiModuleScale() float32 {
	if !uiScaleActive || uiScaleFactor <= 0 {
		return 1.0
	}
	return uiScaleFactor
}

// --- Геометрия внутри шестигранника ---

func (m *CalendarModule) backBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-108, cy-116, 56, 19)
}
func (m *CalendarModule) prevMonthRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-48, cy-116, 16, 19)
}
func (m *CalendarModule) monthLblRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-30, cy-116, 68, 19)
}
func (m *CalendarModule) nextMonthRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+40, cy-116, 16, 19)
}
func (m *CalendarModule) nowBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+60, cy-116, 48, 19)
}
func (m *CalendarModule) domeGeom(cx, cy float32) (center rl.Vector2, r float32) {
	return rl.NewVector2(cx, cy-10), 79.0
}
func (m *CalendarModule) timeReadoutRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-32, cy-44, 64, 19)
}
func (m *CalendarModule) lowerBoxRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-114, cy-6, 228, 112)
}

// celestialDiskPositions возвращает позиции Солнца и Луны на одном непрерывном 360°-диске.
func (m *CalendarModule) celestialDiskPositions(domeC rl.Vector2, domeR float32) (sunPos, moonPos rl.Vector2) {
	orbitR := domeR - 14.0
	sunRad := math.Pi + (normAngle360(m.diskAngle)/180.0)*math.Pi
	moonRad := sunRad + math.Pi
	sunPos = rl.NewVector2(
		domeC.X+orbitR*float32(math.Cos(sunRad)),
		domeC.Y+orbitR*float32(math.Sin(sunRad)),
	)
	moonPos = rl.NewVector2(
		domeC.X+orbitR*float32(math.Cos(moonRad)),
		domeC.Y+orbitR*float32(math.Sin(moonRad)),
	)
	return sunPos, moonPos
}

// --- Физика диска и анимации неба ---

func (m *CalendarModule) stepPhysics(dt float32) {
	if dt > 0.05 {
		dt = 0.05
	}

	if m.liveMode && !m.draggingDisk && !m.timeEditActive {
		now := time.Now()
		newA := minuteToDiskAngle(now.Hour()*60 + now.Minute())
		diff := math.Mod(newA-m.diskAngle+540.0, 360.0) - 180.0
		m.starRotDeg = normAngle360(m.starRotDeg + diff*0.45)
		m.diskAngle = newA
		m.diskVel = 0
	}

	// Инерция и магнитные мёртвые зоны у горизонта (0° = 06:00, 180° = 00:00)
	if !m.draggingDisk && !m.liveMode {
		inertia := CurrentAppSettings().Calendar.DiskInertia
		damping := 9.5 - float64(inertia)*7.8
		if damping < 1.2 {
			damping = 1.2
		}

		if math.Abs(m.diskVel) > 1.2 {
			m.advanceDiskAngle(m.diskVel * float64(dt))
			m.diskVel *= math.Exp(-damping * float64(dt))
		} else {
			m.diskVel = 0
			a := normAngle360(m.diskAngle)
			const deadZone = 7.5
			var target float64
			pull := false
			switch {
			case a < deadZone:
				target = 0.15 // 06:00 — полувосход Солнца / полузакат Луны
				pull = true
			case a > 360.0-deadZone:
				target = 359.85 // 05:59 — прямо у кромки
				pull = true
			case math.Abs(a-180.0) < deadZone:
				if a < 180.0 {
					target = 179.85 // 23:59 — полузакат Солнца / полувосход Луны
				} else {
					target = 180.15 // 00:00 — начало ночи
				}
				pull = true
			}
			if pull {
				diff := target - a
				var step float64
				if math.Abs(diff) < 0.06 {
					step = diff
					m.diskAngle = normAngle360(target)
				} else {
					step = diff * float64(clamp01f(dt*10.0))
					m.diskAngle = normAngle360(a + step)
				}
				m.starRotDeg = normAngle360(m.starRotDeg + step*0.45)
			}
		}
	}

	// Спокойная жизнь и случайное перерождение звёзд
	for i := range m.stars {
		m.stars[i].life += dt
		if m.stars[i].life >= m.stars[i].maxLife {
			m.respawnStar(&m.stars[i], false)
		}
	}

	// Ветер и погода управляют скоростью облаков и осадков
	wKind := storage.WeatherPartlyCloudy
	windKmh := 8.0
	wIntensity := float32(0.5)
	if m.Weather != nil {
		if snap := m.Weather.Current(); snap.Ready {
			wKind = snap.Kind
			if snap.WindKmh > 0 {
				windKmh = snap.WindKmh
			}
			wIntensity = snap.Intensity
		}
	}
	windFactor := clampValFloat(float32(windKmh/14.0), 0.35, 3.6)

	for i := range m.clouds {
		m.clouds[i].x += m.clouds[i].speed * windFactor * dt
		if m.clouds[i].x > 1.55 {
			m.clouds[i].x = -1.55
			m.clouds[i].yNorm = -0.22 - m.nextRand01()*0.56
		}
	}
	for i := range m.birds {
		m.birds[i].x += m.birds[i].speed * dt
		if m.birds[i].x > 1.35 {
			m.birds[i].x = -1.35
			m.birds[i].yNorm = -0.34 - m.nextRand01()*0.44
		}
	}
	for i := range m.gusts {
		m.gusts[i].x += m.gusts[i].speed * (0.7 + windFactor*0.55) * dt
		if m.gusts[i].x > 1.45 {
			m.gusts[i].x = -1.45
			m.gusts[i].yNorm = -0.14 - m.nextRand01()*0.66
		}
	}

	windDrift := float32(windKmh/38.0) * 0.55
	for i := range m.precips {
		pr := &m.precips[i]
		switch {
		case wKind == storage.WeatherSnow:
			pr.y += pr.speed * (0.24 + wIntensity*0.16) * dt
			pr.x += (windDrift*0.55 + float32(math.Sin(rl.GetTime()*1.6+pr.phase))*0.07) * dt
		case wKind == storage.WeatherHail || (wKind == storage.WeatherStorm && pr.hail):
			pr.y += pr.speed * 1.95 * dt
			pr.x += windDrift * 0.75 * dt
		default: // Дождь / морось / гроза
			pr.y += pr.speed * (1.15 + wIntensity*0.75) * dt
			pr.x += windDrift * 0.85 * dt
		}
		if pr.y > 0.06 {
			pr.y = -1.04
			pr.x = m.nextRand01()*2.4 - 1.2
		}
		if pr.x > 1.35 {
			pr.x -= 2.7
		} else if pr.x < -1.35 {
			pr.x += 2.7
		}
	}

	// Плавная высота многострочного поля ввода плана
	targetInH := float32(22)
	if m.dayViewOpen && m.planFocused && len(m.planInput.Text) > 0 {
		desired := m.planInput.DesiredHeight(m.Font, 180, 9.2, 16, 46) + 6
		if desired > targetInH {
			targetInH = desired
		}
	}
	k := clamp01f(dt * 14.0)
	m.planInputAnim += (targetInH - m.planInputAnim) * k
	if math.Abs(float64(targetInH-m.planInputAnim)) < 0.25 {
		m.planInputAnim = targetInH
	}
}

func (m *CalendarModule) submitPlanInput() {
	if m.Plans == nil {
		return
	}
	txt := strings.TrimSpace(m.planInput.String())
	if txt == "" {
		return
	}
	if m.editingPlanID != "" {
		saveMin := m.editingPlanMinute
		if m.editingTimeTouched {
			saveMin = m.selectedMinute()
		}
		if m.Plans.Update(m.editingPlanID, saveMin, txt) {
			m.editingPlanID = ""
			m.editingTimeTouched = false
			m.planInput.Clear()
			m.setStatus(fmt.Sprintf("План обновлён (%02d:%02d)", saveMin/60, saveMin%60), 2.2)
			if m.OnPlansChanged != nil {
				m.OnPlansChanged()
			}
		}
		return
	}
	min := m.selectedMinute()
	if item, ok := m.Plans.Add(m.selectedDateKey(), min, txt); ok {
		m.planInput.Clear()
		m.setStatus(fmt.Sprintf("План добавлен на %s", item.TimeString()), 2.2)
		if m.OnPlansChanged != nil {
			m.OnPlansChanged()
		}
	}
}

func (m *CalendarModule) startEditPlan(p storage.PlanItem) {
	m.editingPlanID = p.ID
	m.editingPlanMinute = p.Minute
	m.editingTimeTouched = false
	m.planInput.SetText(p.Text)
	m.planFocused = true
	m.setStatus("Правка текста (покрутите диск, если нужно сменить время)", 3.0)
}

func (m *CalendarModule) commitTimeEdit() {
	if !m.timeEditActive {
		return
	}
	m.timeEditActive = false
	if min, ok := parseTimeText(m.timeInput.String()); ok {
		m.liveMode = false
		m.diskVel = 0
		m.diskAngle = minuteToDiskAngle(min)
		if m.editingPlanID != "" {
			m.editingTimeTouched = true
		}
		m.setStatus(fmt.Sprintf("Время: %02d:%02d", min/60, min%60), 1.8)
	} else {
		m.setStatus("Формат времени: ЧЧ:ММ (например 14:30)", 2.2)
	}
}

// --- Обработка ввода ---

func (m *CalendarModule) Update(cx, cy float32) bool {
	dt := rl.GetFrameTime()
	m.stepPhysics(dt)

	mouse := uiMousePos()
	domeC, domeR := m.domeGeom(cx, cy)
	timeR := m.timeReadoutRect(cx, cy)
	box := m.lowerBoxRect(cx, cy)

	// 1. Активное вращение диска солнца/луны
	if m.draggingDisk {
		if rl.IsMouseButtonDown(rl.MouseButtonLeft) {
			dx := mouse.X - domeC.X
			dy := mouse.Y - domeC.Y
			dist := float32(math.Hypot(float64(dx), float64(dy)))
			var deltaDeg float64
			if dist >= 10 {
				curA := math.Atan2(float64(dy), float64(dx)) * 180.0 / math.Pi
				deltaDeg = curA - m.dragPrevMouseA
				for deltaDeg > 180.0 {
					deltaDeg -= 360.0
				}
				for deltaDeg < -180.0 {
					deltaDeg += 360.0
				}
				m.dragPrevMouseA = curA
			} else {
				deltaDeg = float64(mouse.X-m.dragPrevMouseX) * 1.1
			}
			m.dragPrevMouseX = mouse.X
			m.advanceDiskAngle(deltaDeg)
			if dt > 0.001 {
				instVel := deltaDeg / float64(dt)
				if instVel > 540 {
					instVel = 540
				} else if instVel < -540 {
					instVel = -540
				}
				m.diskVel = m.diskVel*0.55 + instVel*0.45
			}
			return true
		}
		m.draggingDisk = false
		return true
	}

	// 2. Ручной ввод времени (ЧЧ:ММ)
	if m.timeEditActive {
		if m.timeInput.HandleMouse(rl.NewRectangle(timeR.X+4, timeR.Y, timeR.Width-8, timeR.Height), m.Font, 12.2) {
			return true
		}
		if m.timeInput.UpdateKeyboard(true) {
			m.commitTimeEdit()
			return true
		}
		if rl.IsMouseButtonPressed(rl.MouseButtonLeft) && !rl.CheckCollisionPointRec(mouse, timeR) {
			m.commitTimeEdit()
		}
	}

	// 3. Нижняя панель: режим планов дня
	if m.dayViewOpen {
		inH := m.planInputAnim
		if inH < 22 {
			inH = 22
		}
		inBar := rl.NewRectangle(box.X+4, box.Y+box.Height-inH-4, box.Width-32, inH)
		sendBtn := rl.NewRectangle(inBar.X+inBar.Width+3, inBar.Y+inBar.Height-22, 21, 22)
		inArea := rl.NewRectangle(inBar.X+4, inBar.Y+3, inBar.Width-8, inBar.Height-6)

		listVP := rl.NewRectangle(box.X+4, box.Y+22, box.Width-14, maxFloat(16, inBar.Y-(box.Y+25)))
		listTrack := rl.NewRectangle(box.X+box.Width-7, listVP.Y+1, 3.5, maxFloat(12, listVP.Height-2))

		plans := m.Plans.PlansForDate(m.selectedDateKey())
		const planRowH = float32(20)
		const planGap = float32(3)
		totalH := float32(0)
		if len(plans) > 0 {
			totalH = float32(len(plans))*planRowH + float32(len(plans)-1)*planGap
		}

		inList := rl.CheckCollisionPointRec(mouse, listVP) ||
			rl.CheckCollisionPointRec(mouse, rl.NewRectangle(listTrack.X-5, listTrack.Y, listTrack.Width+10, listTrack.Height))
		if m.dayListScroll.Update(listTrack, listVP.Height, totalH, inList) {
			return true
		}

		isMulti := inH > 26 || (m.planFocused && len(m.planInput.Text) > 0) || m.planInput.IsDragging()
		if isMulti {
			if m.planInput.HandleMouseMultiline(inArea, m.Font, 9.2) {
				if rl.IsMouseButtonPressed(rl.MouseButtonLeft) && rl.CheckCollisionPointRec(mouse, inArea) {
					m.planFocused = true
				}
				return true
			}
		} else if m.planInput.HandleMouse(inArea, m.Font, 9.2) {
			m.planFocused = true
			return true
		}

		if m.planInput.UpdateKeyboard(m.planFocused) {
			m.submitPlanInput()
			return true
		}

		if rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
			backCalR := rl.NewRectangle(box.X+4, box.Y+3, 72, 16)
			switch {
			case rl.CheckCollisionPointRec(mouse, backCalR):
				m.planFocused = false
				m.editingPlanID = ""
				m.dayViewOpen = false
				m.dayListScroll.Offset = 0
				return true

			case rl.CheckCollisionPointRec(mouse, sendBtn):
				m.submitPlanInput()
				m.planFocused = true
				return true

			case rl.CheckCollisionPointRec(mouse, inBar):
				m.planFocused = true
				return true

			case rl.CheckCollisionPointRec(mouse, listVP):
				m.planFocused = false
				y := listVP.Y - m.dayListScroll.Offset
				for _, p := range plans {
					row := rl.NewRectangle(listVP.X, y, listVP.Width, planRowH)
					if rl.CheckCollisionPointRec(mouse, row) {
						chkR := rl.NewRectangle(row.X+2, row.Y+2, 16, 16)
						timeColR := rl.NewRectangle(row.X+20, row.Y+2, 33, 16)
						editR := rl.NewRectangle(row.X+row.Width-36, row.Y+2, 16, 16)
						delR := rl.NewRectangle(row.X+row.Width-18, row.Y+2, 16, 16)
						switch {
						case rl.CheckCollisionPointRec(mouse, chkR):
							m.Plans.ToggleDone(p.ID)
							if m.OnPlansChanged != nil {
								m.OnPlansChanged()
							}
						case rl.CheckCollisionPointRec(mouse, editR):
							if m.editingPlanID == p.ID {
								m.editingPlanID = ""
								m.editingTimeTouched = false
								m.planInput.Clear()
							} else {
								m.startEditPlan(p)
							}
						case rl.CheckCollisionPointRec(mouse, delR):
							if m.editingPlanID == p.ID {
								m.editingPlanID = ""
								m.editingTimeTouched = false
								m.planInput.Clear()
							}
							m.Plans.Delete(p.ID)
							m.setStatus("План удалён", 1.8)
							if m.OnPlansChanged != nil {
								m.OnPlansChanged()
							}
						case rl.CheckCollisionPointRec(mouse, timeColR):
							m.liveMode = false
							m.diskVel = 0
							m.diskAngle = minuteToDiskAngle(p.Minute)
							m.setStatus("Показано время: "+p.TimeString(), 1.6)
						}
						return true
					}
					y += planRowH + planGap
				}
				return true
			}
		}
	}

	// 4. Колесо мыши над полусферой крутит время
	distDome := float32(math.Hypot(float64(mouse.X-domeC.X), float64(mouse.Y-domeC.Y)))
	inDome := distDome <= domeR+8 && mouse.Y <= domeC.Y+6
	if inDome && !m.timeEditActive {
		if wheel := rl.GetMouseWheelMove(); wheel != 0 {
			m.liveMode = false
			m.diskVel = 0
			if m.editingPlanID != "" {
				m.editingTimeTouched = true
			}
			stepDeg := float64(wheel) * 4.5
			if normAngle360(m.diskAngle) >= 180.0 {
				stepDeg = float64(wheel) * 7.5
			}
			m.advanceDiskAngle(stepDeg)
			return true
		}
	}

	if !rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
		return false
	}

	m.planFocused = false

	// 5. Верхний ряд кнопок
	switch {
	case rl.CheckCollisionPointRec(mouse, m.backBtnRect(cx, cy)):
		if m.OnBackToMemory != nil {
			m.OnBackToMemory()
		}
		return true

	case rl.CheckCollisionPointRec(mouse, m.prevMonthRect(cx, cy)):
		m.shiftMonth(-1)
		return true

	case rl.CheckCollisionPointRec(mouse, m.nextMonthRect(cx, cy)):
		m.shiftMonth(1)
		return true

	case rl.CheckCollisionPointRec(mouse, m.monthLblRect(cx, cy)):
		now := time.Now()
		m.viewYear = now.Year()
		m.viewMonth = now.Month()
		m.dayViewOpen = false
		m.editingPlanID = ""
		return true

	case rl.CheckCollisionPointRec(mouse, m.nowBtnRect(cx, cy)):
		m.syncToNow()
		m.Actions.Record("cal.open_today", "", "Открыть планы на сегодня", false)
		m.setStatus("Синхронизировано с текущим временем", 1.8)
		return true

	case rl.CheckCollisionPointRec(mouse, timeR):
		m.timeEditActive = true
		min := m.selectedMinute()
		m.timeInput.SetText(fmt.Sprintf("%02d:%02d", min/60, min%60))
		m.timeInput.SelectAll()
		return true
	}

	// 6. Захват солнца/луны или дуги полусферы для вращения диска
	if inDome {
		m.liveMode = false
		m.draggingDisk = true
		m.diskVel = 0
		if m.editingPlanID != "" {
			m.editingTimeTouched = true
		}
		m.dragPrevMouseX = mouse.X
		m.dragPrevMouseA = math.Atan2(float64(mouse.Y-domeC.Y), float64(mouse.X-domeC.X)) * 180.0 / math.Pi
		return true
	}

	// 7. Клик по дню в сетке календаря
	if !m.dayViewOpen && rl.CheckCollisionPointRec(mouse, box) {
		if day, ok := m.hitCalendarDay(box, mouse); ok {
			m.selectedDate = time.Date(m.viewYear, m.viewMonth, day, 0, 0, 0, 0, time.Local)
			m.editingPlanID = ""
			m.dayViewOpen = true
			m.dayListScroll.Offset = 0
			m.planFocused = true
			return true
		}
	}

	return false
}

func (m *CalendarModule) shiftMonth(delta int) {
	d := time.Date(m.viewYear, m.viewMonth, 1, 0, 0, 0, 0, time.Local).AddDate(0, delta, 0)
	m.viewYear = d.Year()
	m.viewMonth = d.Month()
}

func (m *CalendarModule) monthGridLayout(box rl.Rectangle) (firstWeekday int, daysInMonth int, gridTop, cellW, cellH float32) {
	first := time.Date(m.viewYear, m.viewMonth, 1, 0, 0, 0, 0, time.Local)
	wd := int(first.Weekday()) - 1
	if wd < 0 {
		wd = 6
	}
	nextMon := first.AddDate(0, 1, 0)
	daysInMonth = int(nextMon.Sub(first).Hours() / 24.0)
	if daysInMonth < 28 || daysInMonth > 31 {
		daysInMonth = 30
	}
	gridTop = box.Y + 19
	cellW = (box.Width - 10) / 7.0
	cellH = (box.Height - 23) / 6.0
	return wd, daysInMonth, gridTop, cellW, cellH
}

func (m *CalendarModule) hitCalendarDay(box rl.Rectangle, mouse rl.Vector2) (int, bool) {
	wd, days, gridTop, cellW, cellH := m.monthGridLayout(box)
	if mouse.Y < gridTop {
		return 0, false
	}
	for day := 1; day <= days; day++ {
		slot := wd + day - 1
		col := slot % 7
		row := slot / 7
		r := rl.NewRectangle(box.X+5+float32(col)*cellW+1, gridTop+float32(row)*cellH+1, cellW-2, cellH-2)
		if rl.CheckCollisionPointRec(mouse, r) {
			return day, true
		}
	}
	return 0, false
}

// --- Отрисовка ---

func (m *CalendarModule) Draw(cx, cy float32, alphaMul float32) {
	mouse := uiMousePos()
	m.hoveredHint = ""
	m.hoverPlanFrameItems = m.hoverPlanFrameItems[:0]
	m.hoverPlanFramePos = rl.Vector2{}

	title := "КАЛЕНДАРЬ • ПЛАНЫ"
	tw := rl.MeasureTextEx(m.Font, title, 12.2, 0.5).X
	cTitle := ColBorder
	cTitle.A = uint8(255 * alphaMul)
	rl.DrawTextEx(m.Font, title, rl.NewVector2(cx-tw*0.5, cy-136), 12.2, 0.5, cTitle)

	backR := m.backBtnRect(cx, cy)
	prevR := m.prevMonthRect(cx, cy)
	monR := m.monthLblRect(cx, cy)
	nextR := m.nextMonthRect(cx, cy)
	nowR := m.nowBtnRect(cx, cy)

	drawHubBtn(m.Font, backR, "< ПАМЯТЬ", 8.0, false, false, mouse, alphaMul)
	drawHubBtn(m.Font, prevR, "<", 8.8, false, false, mouse, alphaMul)
	monLbl := fmt.Sprintf("%s %d", calMonthShort[m.viewMonth], m.viewYear)
	drawHubBtn(m.Font, monR, monLbl, 8.2, false, false, mouse, alphaMul)
	drawHubBtn(m.Font, nextR, ">", 8.8, false, false, mouse, alphaMul)
	drawHubBtn(m.Font, nowR, "СЕЙЧАС", 7.8, m.liveMode, false, mouse, alphaMul)

	switch {
	case rl.CheckCollisionPointRec(mouse, backR):
		m.hoveredHint = "Вернуться в модуль ПАМЯТЬ"
	case rl.CheckCollisionPointRec(mouse, prevR):
		m.hoveredHint = "Предыдущий месяц"
	case rl.CheckCollisionPointRec(mouse, nextR):
		m.hoveredHint = "Следующий месяц"
	case rl.CheckCollisionPointRec(mouse, monR):
		m.hoveredHint = "Перейти к текущему месяцу"
	case rl.CheckCollisionPointRec(mouse, nowR):
		m.hoveredHint = "Вернуть реальное время и сегодняшнюю дату"
	}

	m.drawCelestialDome(cx, cy, mouse, alphaMul)

	if m.dayViewOpen {
		m.drawDayPlansBox(cx, cy, mouse, alphaMul)
	} else {
		m.drawCalendarGridBox(cx, cy, mouse, alphaMul)
	}

	status := "Тяните Солнце/Луну • клик по дню — планы"
	cSt := ColMuted
	switch {
	case rl.GetTime() < m.statusUntil && m.statusText != "":
		status = m.statusText
		cSt = colBrightCyan
	case m.hoveredHint != "":
		status = m.hoveredHint
		cSt = ColText
	}
	drawHubStatus(m.Font, cx, cy+115, status, cSt, alphaMul)
	m.updateAndDrawPlanTooltip(cx, cy, alphaMul)
}

type skyKeyframe struct {
	deg     float64
	zenith  color.RGBA
	horizon color.RGBA
	sunTint color.RGBA
	night   float32
}

func (m *CalendarModule) skyColorsForMoment(season int, weatherKind string) (zenith, horizon, sunTint color.RGBA, nightFactor float32) {
	a := normAngle360(m.diskAngle)

	var dayZ, dayH color.RGBA
	switch season {
	case 0: // Зима
		dayZ = color.RGBA{22, 66, 124, 255}
		dayH = color.RGBA{112, 166, 214, 255}
	case 1: // Весна
		dayZ = color.RGBA{18, 92, 158, 255}
		dayH = color.RGBA{108, 194, 224, 255}
	case 2: // Лето
		dayZ = color.RGBA{16, 86, 174, 255}
		dayH = color.RGBA{92, 182, 238, 255}
	default: // Осень
		dayZ = color.RGBA{34, 74, 126, 255}
		dayH = color.RGBA{164, 148, 124, 255}
	}

	// Единый замкнутый цикл 0°..360° — нулевые скачки на 06:00 (0°/360°) и 00:00 (180°)
	keys := []skyKeyframe{
		{0, color.RGBA{26, 28, 62, 255}, color.RGBA{158, 86, 76, 255}, color.RGBA{255, 192, 146, 255}, 0.56},
		{20, color.RGBA{34, 58, 114, 255}, color.RGBA{218, 138, 92, 255}, color.RGBA{255, 228, 188, 255}, 0.16},
		{46, dayZ, dayH, color.RGBA{255, 252, 244, 255}, 0.0},
		{116, dayZ, dayH, color.RGBA{255, 248, 234, 255}, 0.0},
		{148, color.RGBA{46, 36, 82, 255}, color.RGBA{204, 102, 76, 255}, color.RGBA{255, 202, 152, 255}, 0.24},
		{170, color.RGBA{18, 24, 54, 255}, color.RGBA{76, 48, 76, 255}, color.RGBA{255, 174, 132, 255}, 0.72},
		{186, color.RGBA{9, 15, 36, 255}, color.RGBA{26, 36, 70, 255}, color.RGBA{255, 170, 130, 255}, 0.94},
		{270, color.RGBA{5, 10, 26, 255}, color.RGBA{16, 26, 56, 255}, color.RGBA{255, 182, 138, 255}, 1.0},
		{328, color.RGBA{11, 17, 42, 255}, color.RGBA{52, 42, 72, 255}, color.RGBA{255, 186, 142, 255}, 0.88},
		{348, color.RGBA{19, 23, 54, 255}, color.RGBA{108, 66, 76, 255}, color.RGBA{255, 190, 144, 255}, 0.72},
	}

	n := len(keys)
	idxA := n - 1
	for i := 0; i < n; i++ {
		if a >= keys[i].deg {
			idxA = i
		} else {
			break
		}
	}
	idxB := (idxA + 1) % n
	kA, kB := keys[idxA], keys[idxB]
	span := kB.deg - kA.deg
	if span <= 0 {
		span += 360.0
	}
	rel := a - kA.deg
	if rel < 0 {
		rel += 360.0
	}
	t := float32(smoothstep64(0, 1, rel/span))

	zenith = mixColor(kA.zenith, kB.zenith, t)
	horizon = mixColor(kA.horizon, kB.horizon, t)
	sunTint = mixColor(kA.sunTint, kB.sunTint, t)
	nightFactor = kA.night + (kB.night-kA.night)*t

	// Погодное приглушение одинаково плавно работает и днём, и ночью
	dimScale := float32(1.0) - nightFactor*0.45
	switch weatherKind {
	case storage.WeatherCloudy, storage.WeatherFog:
		zenith = mixColor(zenith, color.RGBA{42, 54, 72, 255}, 0.38*dimScale)
		horizon = mixColor(horizon, color.RGBA{82, 96, 118, 255}, 0.36*dimScale)
	case storage.WeatherRain, storage.WeatherSnow, storage.WeatherHail:
		zenith = mixColor(zenith, color.RGBA{30, 42, 62, 255}, 0.52*dimScale)
		horizon = mixColor(horizon, color.RGBA{66, 80, 102, 255}, 0.48*dimScale)
	case storage.WeatherStorm:
		zenith = mixColor(zenith, color.RGBA{16, 22, 40, 255}, 0.68*dimScale)
		horizon = mixColor(horizon, color.RGBA{40, 50, 74, 255}, 0.62*dimScale)
	}
	return
}

func rgbDistSq(a, b color.RGBA) int {
	dr := int(a.R) - int(b.R)
	dg := int(a.G) - int(b.G)
	db := int(a.B) - int(b.B)
	return dr*dr + dg*dg + db*db
}

// calendarWeekendColors даёт изумрудный акцент для СБ/ВС,
// а на зелёных темах автоматически сдвигает его в контрастный циан.
func calendarWeekendColors() (base, bright, text color.RGBA) {
	emerald := color.RGBA{16, 185, 129, 255}
	if rgbDistSq(ColBorder, emerald) < 9000 || rgbDistSq(colBrightCyan, emerald) < 9000 {
		return color.RGBA{14, 165, 233, 255}, color.RGBA{56, 189, 248, 255}, color.RGBA{186, 230, 253, 255}
	}
	return emerald, color.RGBA{52, 211, 153, 255}, color.RGBA{167, 243, 208, 255}
}

// calendarPlanAccent даёт янтарный акцент для меток планов,
// а на янтарных темах автоматически сдвигает его в контрастный циан.
func calendarPlanAccent() (base, bright color.RGBA) {
	amber := color.RGBA{245, 158, 11, 255}
	if rgbDistSq(ColBorder, amber) < 9500 || rgbDistSq(colBrightCyan, amber) < 9500 {
		return color.RGBA{14, 165, 233, 255}, color.RGBA{56, 189, 248, 255}
	}
	return colShredAmber, colShredAmberBright
}

func (m *CalendarModule) drawCelestialDome(cx, cy float32, mouse rl.Vector2, alphaMul float32) {
	domeC, domeR := m.domeGeom(cx, cy)
	now := rl.GetTime()
	season := seasonForMonth(m.selectedDate.Month())
	m.ensureMoonTexture(moonPhase01(m.selectedDate))

	var snap storage.WeatherSnapshot
	wKind := storage.WeatherPartlyCloudy
	wIntensity := float32(0.5)
	windKmh := 8.0
	if m.Weather != nil {
		snap = m.Weather.Current()
		if snap.Ready {
			wKind = snap.Kind
			wIntensity = snap.Intensity
			windKmh = snap.WindKmh
		}
	}

	zenith, horizon, sunCol, nightFactor := m.skyColorsForMoment(season, wKind)
	scrCX, scrCY := uiModuleToScreen(domeC.X, domeC.Y)
	scrR := domeR * uiModuleScale()
	scrH := float32(rl.GetScreenHeight())

	// 1. Идеально гладкое небо внутри полусферы (шейдер)
	if m.skyShader.ID != 0 {
		rl.SetShaderValue(m.skyShader, m.locSkyScrH, []float32{scrH}, rl.ShaderUniformFloat)
		rl.SetShaderValue(m.skyShader, m.locSkyCenter, []float32{scrCX, scrCY}, rl.ShaderUniformVec2)
		rl.SetShaderValue(m.skyShader, m.locSkyRadius, []float32{scrR}, rl.ShaderUniformFloat)
		rl.SetShaderValue(m.skyShader, m.locSkyZenith, []float32{
			float32(zenith.R) / 255.0, float32(zenith.G) / 255.0, float32(zenith.B) / 255.0, 1.0,
		}, rl.ShaderUniformVec4)
		rl.SetShaderValue(m.skyShader, m.locSkyHorizon, []float32{
			float32(horizon.R) / 255.0, float32(horizon.G) / 255.0, float32(horizon.B) / 255.0, 1.0,
		}, rl.ShaderUniformVec4)
		rl.SetShaderValue(m.skyShader, m.locSkyAlpha, []float32{0.92 * alphaMul}, rl.ShaderUniformFloat)

		rl.BeginShaderMode(m.skyShader)
		rl.DrawRectangleV(rl.NewVector2(domeC.X-domeR-2, domeC.Y-domeR-2), rl.NewVector2(domeR*2+4, domeR+4), rl.White)
		rl.EndShaderMode()
	}

	// 2. Все элементы неба рисуются строго под GPU-маской полусферы (ровная обрезка по дуге и горизонту)
	if m.maskShader.ID != 0 {
		rl.SetShaderValue(m.maskShader, m.locMaskScrH, []float32{scrH}, rl.ShaderUniformFloat)
		rl.SetShaderValue(m.maskShader, m.locMaskCenter, []float32{scrCX, scrCY}, rl.ShaderUniformVec2)
		rl.SetShaderValue(m.maskShader, m.locMaskRadius, []float32{scrR}, rl.ShaderUniformFloat)
		rl.BeginShaderMode(m.maskShader)
	}

	// 2а. Звёзды: вращаются вслед за диском без скачков, медленно дышат и перерождаются
	if nightFactor > 0.06 {
		rotRad := m.starRotDeg * math.Pi / 180.0
		for _, st := range m.stars {
			ang := st.baseAngle + rotRad
			px := domeC.X + float32(math.Cos(ang))*st.radius*(domeR-3)
			py := domeC.Y + float32(math.Sin(ang))*st.radius*(domeR-3)
			if py > domeC.Y+2 {
				continue
			}
			lifeT := st.life / maxFloat(st.maxLife, 1)
			env := float32(math.Sin(float64(lifeT) * math.Pi)) // 0 -> 1 -> 0 плавное появление и угасание
			breath := float32(0.75 + 0.25*math.Sin(now*1.1+st.phase))
			sc := color.RGBA{230, 242, 255, uint8(235 * nightFactor * env * breath * alphaMul)}
			rl.DrawCircleV(rl.NewVector2(px, py), st.size, sc)
		}
	}

	// 2б. Пунктирная дуга орбиты
	orbitR := domeR - 14.0
	for s := 0; s < 24; s += 2 {
		a0 := math.Pi + math.Pi*float64(s)/24.0
		a1 := math.Pi + math.Pi*float64(s+1)/24.0
		p0 := rl.NewVector2(domeC.X+orbitR*float32(math.Cos(a0)), domeC.Y+orbitR*float32(math.Sin(a0)))
		p1 := rl.NewVector2(domeC.X+orbitR*float32(math.Cos(a1)), domeC.Y+orbitR*float32(math.Sin(a1)))
		oCol := ColText
		oCol.A = uint8(52 * alphaMul)
		rl.DrawLineEx(p0, p1, 1.0, oCol)
	}

	// 2в. Маячки планов на дуге орбиты (с отступом от горизонта и подсказкой при наведении)
	if m.Plans != nil {
		curIsDay := normAngle360(m.diskAngle) < 180.0
		for _, p := range m.Plans.PlansForDate(m.selectedDateKey()) {
			pa := minuteToDiskAngle(p.Minute)
			pIsDay := pa < 180.0
			if pIsDay != curIsDay {
				continue
			}
			localT := pa / 180.0
			if !pIsDay {
				localT = (pa - 180.0) / 180.0
			}
			// Не даём метке у самого края (05:59 / 06:00 / 00:00) обрезаться линией горизонта
			if localT < 0.045 {
				localT = 0.045
			} else if localT > 0.955 {
				localT = 0.955
			}
			rad := math.Pi * (1.0 + localT)
			pt := rl.NewVector2(domeC.X+orbitR*float32(math.Cos(rad)), domeC.Y+orbitR*float32(math.Sin(rad)))
			hot := math.Hypot(float64(mouse.X-pt.X), float64(mouse.Y-pt.Y)) <= 8.0

			_, planBright := calendarPlanAccent()
			tc := planBright
			if p.Done {
				tc = ColMuted
			}
			glow := tc
			glow.A = uint8(68 * alphaMul)
			if hot {
				glow.A = uint8(130 * alphaMul)
			}
			rl.DrawCircleV(pt, 5.2, glow)

			tc.A = uint8(245 * alphaMul)
			rOuter := float32(3.0)
			if hot {
				rOuter = 3.8
			}
			rl.DrawCircleV(pt, rOuter, tc)
			dotHole := ColBG
			dotHole.A = uint8(240 * alphaMul)
			rl.DrawCircleV(pt, 1.3, dotHole)

			if hot {
				ringC := rl.White
				ringC.A = uint8(215 * alphaMul)
				rl.DrawCircleLines(int32(pt.X), int32(pt.Y), rOuter+1.8, ringC)
				m.hoverPlanFrameItems = append(m.hoverPlanFrameItems, p)
				m.hoverPlanFramePos = pt
				if m.hoverPlanAlpha < 0.2 {
					m.hoveredHint = "Удерживайте курсор — просмотр плана"
				}
			}
		}
	}

	// 2г. ОБА светила (Солнце и Луна) всегда на едином диске — маска скрывает нижнюю половину
	sunPos, moonPos := m.celestialDiskPositions(domeC, domeR)
	sunHot := m.draggingDisk || math.Hypot(float64(mouse.X-sunPos.X), float64(mouse.Y-sunPos.Y)) <= 15
	moonHot := m.draggingDisk || math.Hypot(float64(mouse.X-moonPos.X), float64(mouse.Y-moonPos.Y)) <= 15

	// Солнце (процедурная 3D-фотосфера + мягкая вращающаяся корона)
	if sunPos.Y <= domeC.Y+24 && m.sunTex.ID != 0 {
		sunR := float32(9.2)
		if sunHot {
			sunR = 10.2
		}
		drawSz := sunR * (96.0 / 21.0)
		src := rl.NewRectangle(0, 0, float32(m.sunTex.Width), float32(m.sunTex.Height))
		dst := rl.NewRectangle(sunPos.X, sunPos.Y, drawSz, drawSz)
		origin := rl.NewVector2(drawSz*0.5, drawSz*0.5)
		tint := sunCol
		tint.A = uint8(255 * alphaMul)
		rl.DrawTexturePro(m.sunTex, src, dst, origin, float32(math.Mod(now*7.0, 360.0)), tint)
	}

	// Луна (точная 3D-фаза со встроенным мягким ореолом)
	if moonPos.Y <= domeC.Y+24 && m.moonTex.ID != 0 {
		moonR := float32(9.2)
		if moonHot {
			moonR = 10.2
		}
		drawSz := moonR * (96.0 / 21.0)
		src := rl.NewRectangle(0, 0, float32(m.moonTex.Width), float32(m.moonTex.Height))
		dst := rl.NewRectangle(moonPos.X, moonPos.Y, drawSz, drawSz)
		origin := rl.NewVector2(drawSz*0.5, drawSz*0.5)
		rl.DrawTexturePro(m.moonTex, src, dst, origin, 0, color.RGBA{255, 255, 255, uint8(252 * alphaMul)})
	}

	// 2д. Птицы днём (при незимней и нештормовой погоде)
	if nightFactor < 0.25 && season != 0 && (wKind == storage.WeatherClear || wKind == storage.WeatherPartlyCloudy) {
		for _, bd := range m.birds {
			bx := domeC.X + bd.x*domeR
			by := domeC.Y + bd.yNorm*domeR
			flap := float32(math.Sin(now*8.0+bd.phase)) * bd.size * 0.55
			bCol := color.RGBA{22, 34, 54, uint8(175 * (1.0 - nightFactor) * alphaMul)}
			rl.DrawLineEx(rl.NewVector2(bx-bd.size, by-flap), rl.NewVector2(bx, by+1.0), 1.1, bCol)
			rl.DrawLineEx(rl.NewVector2(bx, by+1.0), rl.NewVector2(bx+bd.size, by-flap), 1.1, bCol)
		}
	}

	// 2е. Монолитные SDF-облака разных типов под погоду (плавно вплывают и обрезаются маской)
	cloudLimit := 2
	cloudVariant := 1
	cloudTint := mixColor(color.RGBA{235, 244, 255, 255}, color.RGBA{112, 134, 174, 255}, nightFactor)
	cloudTint.A = uint8((150.0 - 20.0*nightFactor) * alphaMul)
	cloudScale := float32(1.0)
	switch wKind {
	case storage.WeatherClear:
		cloudLimit = 1
		cloudVariant = 0
		cloudTint.A = uint8(75 * alphaMul)
	case storage.WeatherPartlyCloudy:
		if wIntensity <= 0.35 {
			cloudLimit = 3
			cloudVariant = 0 // Малообл. — лёгкие перистые
		} else {
			cloudLimit = 4
			cloudVariant = 1 // Облачно — кучевые
		}
	case storage.WeatherCloudy:
		cloudLimit = 6
		cloudVariant = 2 // Пасмурно — плотная гряда
		cloudScale = 1.18
		cloudTint = mixColor(cloudTint, color.RGBA{148, 163, 184, 255}, 0.48)
		cloudTint.A = uint8(185 * alphaMul)
	case storage.WeatherFog:
		cloudLimit = 4
		cloudVariant = 0
		cloudScale = 1.25
		cloudTint = color.RGBA{182, 198, 218, uint8(120 * alphaMul)}
	case storage.WeatherRain, storage.WeatherSnow, storage.WeatherHail:
		cloudLimit = 6
		cloudVariant = 2
		cloudScale = 1.22
		cloudTint = color.RGBA{118, 134, 160, uint8(205 * alphaMul)}
	case storage.WeatherStorm:
		cloudLimit = 7
		cloudVariant = 2
		cloudScale = 1.28
		cloudTint = color.RGBA{76, 88, 114, uint8(225 * alphaMul)}
	}

	for i := 0; i < cloudLimit && i < len(m.clouds); i++ {
		cl := m.clouds[i]
		vIdx := cloudVariant
		if wKind == storage.WeatherPartlyCloudy && i == 0 {
			vIdx = 0
		}
		tex := m.cloudTex[vIdx]
		if tex.ID == 0 {
			continue
		}
		cw := cl.w * cloudScale
		ch := cl.h * cloudScale
		px := domeC.X + cl.x*domeR
		py := domeC.Y + cl.yNorm*domeR
		if vIdx == 2 {
			py = domeC.Y + (cl.yNorm*0.75-0.18)*domeR // Низкая плотная гряда
		}
		src := rl.NewRectangle(0, 0, float32(tex.Width), float32(tex.Height))
		dst := rl.NewRectangle(px-cw*0.5, py-ch*0.5, cw, ch)
		rl.DrawTexturePro(tex, src, dst, rl.Vector2{}, 0, cloudTint)
	}

	// 2ж. Порывы ветра (при ощутимом ветре >= 18 км/ч)
	if windKmh >= 18.0 {
		windStr := clamp01f(float32((windKmh - 16.0) / 30.0))
		for _, g := range m.gusts {
			gx := domeC.X + g.x*domeR
			gy := domeC.Y + g.yNorm*domeR
			gc := color.RGBA{214, 234, 255, uint8(110 * windStr * g.alpha * alphaMul)}
			rl.DrawLineEx(rl.NewVector2(gx-g.length*0.5, gy), rl.NewVector2(gx+g.length*0.5, gy+1.5), 1.0, gc)
		}
	}

	// 2з. Осадки разной силы: дождь, снег, град и вспышка грозы
	if wKind == storage.WeatherRain || wKind == storage.WeatherSnow || wKind == storage.WeatherHail || wKind == storage.WeatherStorm {
		activePrecips := int(16 + wIntensity*36)
		if activePrecips > len(m.precips) {
			activePrecips = len(m.precips)
		}
		slantX := float32(windKmh/26.0) * 3.0
		for i := 0; i < activePrecips; i++ {
			pr := m.precips[i]
			px := domeC.X + pr.x*domeR
			py := domeC.Y + pr.y*domeR
			switch {
			case wKind == storage.WeatherSnow:
				rl.DrawCircleV(rl.NewVector2(px, py), pr.size, color.RGBA{240, 248, 255, uint8(210 * alphaMul)})
			case wKind == storage.WeatherHail || (snap.HasHail && pr.hail):
				// Крупные белые ледяные градины
				hCol := color.RGBA{226, 242, 255, uint8(235 * alphaMul)}
				rl.DrawCircleV(rl.NewVector2(px, py), pr.size+0.7, hCol)
				rl.DrawLineEx(rl.NewVector2(px-slantX*0.4, py-3.5), rl.NewVector2(px, py), 1.0, color.RGBA{186, 224, 255, uint8(140 * alphaMul)})
			default:
				dropLen := 4.5 + wIntensity*4.0
				rCol := color.RGBA{158, 214, 255, uint8((120 + wIntensity*80) * alphaMul)}
				rl.DrawLineEx(rl.NewVector2(px, py), rl.NewVector2(px+slantX, py+dropLen), 1.0, rCol)
			}
		}
		if wKind == storage.WeatherStorm && math.Mod(now, 4.7) < 0.08 {
			rl.DrawRectangleV(rl.NewVector2(domeC.X-domeR, domeC.Y-domeR), rl.NewVector2(domeR*2, domeR), color.RGBA{224, 240, 255, uint8(72 * alphaMul)})
		}
	}

	// 2и. Слоистый туман у горизонта
	if wKind == storage.WeatherFog {
		fogTex := m.cloudTex[0]
		if fogTex.ID != 0 {
			for k := 0; k < 4; k++ {
				fx := domeC.X + float32(math.Sin(now*0.25+float64(k)*1.7))*28.0
				fy := domeC.Y - 8.0 - float32(k)*8.5
				src := rl.NewRectangle(0, 0, float32(fogTex.Width), float32(fogTex.Height))
				dst := rl.NewRectangle(fx-76, fy-12, 152, 24)
				rl.DrawTexturePro(fogTex, src, dst, rl.Vector2{}, 0, color.RGBA{204, 218, 236, uint8(115 * alphaMul)})
			}
		}
	}

	if m.maskShader.ID != 0 {
		rl.EndShaderMode()
	}

	// 3. Чёткий контур полусферы и линия горизонта поверх маски
	brd := ColBorder
	if m.draggingDisk {
		brd = colBrightCyan
	}
	brd.A = uint8(225 * alphaMul)
	drawArcOutline(domeC.X, domeC.Y, domeR, math.Pi, math.Pi*2.0, 36, 1.35, brd)
	rl.DrawLineEx(rl.NewVector2(cx-112, domeC.Y), rl.NewVector2(cx+112, domeC.Y), 1.35, brd)

	isDay := normAngle360(m.diskAngle) < 180.0
	lMark, rMark := "06", "24"
	if !isDay {
		lMark, rMark = "00", "06"
	}
	cMk := ColMuted
	cMk.A = uint8(210 * alphaMul)
	rl.DrawTextEx(m.Font, lMark, rl.NewVector2(domeC.X-domeR-14, domeC.Y-10), 7.6, 0.2, cMk)
	rl.DrawTextEx(m.Font, rMark, rl.NewVector2(domeC.X+domeR+4, domeC.Y-10), 7.6, 0.2, cMk)

	// 4. Две строки по центру у горизонта: Время (без смещения при редактировании) + Погода
	timeR := m.timeReadoutRect(cx, cy)
	if m.timeEditActive {
		inBG := colInputBG
		inBG.A = uint8(245 * alphaMul)
		rl.DrawRectangleRounded(timeR, 0.3, 6, inBG)
		rl.DrawRectangleRoundedLinesEx(timeR, 0.3, 6, 1.1, colBrightCyan)
		m.timeInput.Draw(rl.NewRectangle(timeR.X+4, timeR.Y, timeR.Width-8, timeR.Height), m.Font, 12.2, "12:00", true, alphaMul)
	} else {
		min := m.selectedMinute()
		tStr := fmt.Sprintf("%02d:%02d", min/60, min%60)
		const tFS = float32(13.0)
		tw := rl.MeasureTextEx(m.Font, tStr, tFS, 0.5).X
		ty := timeR.Y + (timeR.Height-tFS)*0.5
		tHot := rl.CheckCollisionPointRec(mouse, timeR)
		if tHot {
			hBG := colInputBG
			hBG.A = uint8(175 * alphaMul)
			rl.DrawRectangleRounded(timeR, 0.35, 6, hBG)
			m.hoveredHint = "Клик — ввести точное время (ЧЧ:ММ)"
		}
		rl.DrawTextEx(m.Font, tStr, rl.NewVector2(cx-tw*0.5+1, ty+1), tFS, 0.5, color.RGBA{2, 6, 23, uint8(190 * alphaMul)})
		tCol := rl.White
		if tHot {
			tCol = colBrightCyan
		}
		tCol.A = uint8(250 * alphaMul)
		rl.DrawTextEx(m.Font, tStr, rl.NewVector2(cx-tw*0.5, ty), tFS, 0.5, tCol)
	}

	wStr := "Погода..."
	if snap.Ready {
		wStr = snap.FormatShort()
	} else if m.Weather != nil && m.Weather.LastError() != "" {
		wStr = "Погода: оффлайн"
	}
	fitW := truncateToWidth(m.Font, wStr, 8.4, 0.3, 126)
	ww := rl.MeasureTextEx(m.Font, fitW, 8.4, 0.3).X
	rl.DrawTextEx(m.Font, fitW, rl.NewVector2(cx-ww*0.5+1, cy-21), 8.4, 0.3, color.RGBA{2, 6, 23, uint8(185 * alphaMul)})
	wCol := ColText
	wCol.A = uint8(235 * alphaMul)
	rl.DrawTextEx(m.Font, fitW, rl.NewVector2(cx-ww*0.5, cy-22), 8.4, 0.3, wCol)

	if !m.timeEditActive && m.hoveredHint == "" && math.Hypot(float64(mouse.X-domeC.X), float64(mouse.Y-domeC.Y)) <= float64(domeR+4) && mouse.Y <= domeC.Y+4 {
		extra := ""
		if snap.Ready {
			if snap.City != "" {
				extra += " • " + snap.City
			}
			if snap.WindKmh >= 1 {
				extra += fmt.Sprintf(" • ветер %.0f км/ч", math.Round(snap.WindKmh))
			}
		}
		m.hoveredHint = "Тяните Солнце/Луну или колесо" + extra
	}
}

func (m *CalendarModule) drawCalendarGridBox(cx, cy float32, mouse rl.Vector2, alphaMul float32) {
	box := m.lowerBoxRect(cx, cy)
	bg := colInputBG
	bg.A = uint8(238 * alphaMul)
	brd := ColBorder
	brd.A = uint8(210 * alphaMul)
	rl.DrawRectangleRounded(box, 0.12, 6, bg)
	rl.DrawRectangleRoundedLinesEx(box, 0.12, 6, 1.1, brd)

	wd, days, gridTop, cellW, cellH := m.monthGridLayout(box)

	sepC := ColLine
	sepC.A = uint8(190 * alphaMul)
	rl.DrawLineEx(rl.NewVector2(box.X+4, gridTop-2), rl.NewVector2(box.X+box.Width-4, gridTop-2), 1.0, sepC)
	weekendGreen, weekendBright, weekendText := calendarWeekendColors()
	_, planBright := calendarPlanAccent()

	for i := 0; i < 7; i++ {
		colX := box.X + 5 + float32(i)*cellW
		if i >= 5 {
			hdrFill := color.RGBA{weekendGreen.R, weekendGreen.G, weekendGreen.B, uint8(34 * alphaMul)}
			rl.DrawRectangleRounded(rl.NewRectangle(colX+1.5, box.Y+3, cellW-3, gridTop-box.Y-6), 0.3, 4, hdrFill)
		}
		if i > 0 {
			rl.DrawLineEx(rl.NewVector2(colX, box.Y+3), rl.NewVector2(colX, gridTop-3), 1.0, sepC)
		}
		lbl := calWeekdayShort[i]
		lw := rl.MeasureTextEx(m.Font, lbl, 8.2, 0.3).X
		cW := ColMuted
		if i >= 5 {
			cW = weekendBright
		}
		cW.A = uint8(240 * alphaMul)
		rl.DrawTextEx(m.Font, lbl, rl.NewVector2(colX+(cellW-lw)*0.5, box.Y+5), 8.2, 0.3, cW)
	}

	var monthCounts map[int][2]int
	if m.Plans != nil {
		monthCounts = m.Plans.MonthDayCounts(m.viewYear, m.viewMonth)
	}

	now := time.Now()
	todayY, todayM, todayD := now.Year(), now.Month(), now.Day()
	selY, selM, selD := m.selectedDate.Year(), m.selectedDate.Month(), m.selectedDate.Day()

	for day := 1; day <= days; day++ {
		slot := wd + day - 1
		col := slot % 7
		row := slot / 7
		r := rl.NewRectangle(box.X+5+float32(col)*cellW+1, gridTop+float32(row)*cellH+1, cellW-2, cellH-2)

		isToday := m.viewYear == todayY && m.viewMonth == todayM && day == todayD
		isSel := m.viewYear == selY && m.viewMonth == selM && day == selD
		isWeekend := col >= 5
		hot := rl.CheckCollisionPointRec(mouse, r)
		cnt := monthCounts[day]

		cBG := mixColor(colInputBG, ColBG, 0.45)
		cBG.A = uint8(205 * alphaMul)
		cBrd := ColLine
		cBrd.A = uint8(130 * alphaMul)
		cTxt := ColText
		if isWeekend {
			cBG = mixColor(colInputBG, weekendGreen, 0.16)
			cBG.A = uint8(215 * alphaMul)
			cBrd = weekendGreen
			cBrd.A = uint8(175 * alphaMul)
			cTxt = weekendText
		}

		if isSel {
			cBG = colSatActive
			cBG.A = uint8(240 * alphaMul)
			cBrd = colBrightCyan
			cBrd.A = uint8(245 * alphaMul)
			cTxt = rl.White
		} else if hot {
			if isWeekend {
				cBG = mixColor(colSatHover, weekendGreen, 0.24)
				cBG.A = uint8(235 * alphaMul)
				cBrd = weekendBright
				cBrd.A = uint8(240 * alphaMul)
			} else {
				cBG = colSatHover
				cBG.A = uint8(235 * alphaMul)
				cBrd = ColBorder
				cBrd.A = uint8(220 * alphaMul)
			}
			cTxt = rl.White
		} else if isToday {
			cBrd = colBrightCyan
			cBrd.A = uint8(230 * alphaMul)
		}

		rl.DrawRectangleRounded(r, 0.25, 4, cBG)
		rl.DrawRectangleRoundedLinesEx(r, 0.25, 4, 0.9, cBrd)

		dStr := strconv.Itoa(day)
		dw := rl.MeasureTextEx(m.Font, dStr, 8.6, 0.2).X
		cTxt.A = uint8(245 * alphaMul)
		rl.DrawTextEx(m.Font, dStr, rl.NewVector2(r.X+(r.Width-dw)*0.5, r.Y+(r.Height-8.6)*0.5), 8.6, 0.2, cTxt)

		if cnt[0] > 0 {
			dotC := planBright
			if cnt[1] == 0 {
				dotC = ColMuted
			}
			dotC.A = uint8(240 * alphaMul)
			rl.DrawCircleV(rl.NewVector2(r.X+r.Width-4, r.Y+4), 2.0, dotC)
		}

		if hot {
			if cnt[0] > 0 {
				m.hoveredHint = fmt.Sprintf("%02d.%02d: планов %d (акт. %d) • клик — открыть", day, int(m.viewMonth), cnt[0], cnt[1])
			} else {
				m.hoveredHint = fmt.Sprintf("%02d.%02d • клик — добавить план на этот день", day, int(m.viewMonth))
			}
		}
	}
}

func (m *CalendarModule) drawDayPlansBox(cx, cy float32, mouse rl.Vector2, alphaMul float32) {
	box := m.lowerBoxRect(cx, cy)
	bg := colInputBG
	bg.A = uint8(242 * alphaMul)
	brd := colBrightCyan
	brd.A = uint8(220 * alphaMul)
	rl.DrawRectangleRounded(box, 0.12, 6, bg)
	rl.DrawRectangleRoundedLinesEx(box, 0.12, 6, 1.1, brd)

	plans := m.Plans.PlansForDate(m.selectedDateKey())

	backCalR := rl.NewRectangle(box.X+4, box.Y+3, 72, 16)
	drawHubBtn(m.Font, backCalR, "< КАЛЕНД.", 7.8, false, false, mouse, alphaMul)
	if rl.CheckCollisionPointRec(mouse, backCalR) {
		m.hoveredHint = "Вернуться к сетке дней (Esc)"
	}

	hdr := fmt.Sprintf("%02d %s • ПЛАНЫ (%d)", m.selectedDate.Day(), calMonthShort[m.selectedDate.Month()], len(plans))
	hw := rl.MeasureTextEx(m.Font, hdr, 8.6, 0.35).X
	cHdr := colBrightCyan
	cHdr.A = uint8(240 * alphaMul)
	rl.DrawTextEx(m.Font, hdr, rl.NewVector2(box.X+80+(box.Width-84-hw)*0.5, box.Y+7), 8.6, 0.35, cHdr)

	sepC := ColLine
	sepC.A = uint8(185 * alphaMul)
	rl.DrawLineEx(rl.NewVector2(box.X+4, box.Y+21), rl.NewVector2(box.X+box.Width-4, box.Y+21), 1.0, sepC)

	inH := m.planInputAnim
	if inH < 22 {
		inH = 22
	}
	inBar := rl.NewRectangle(box.X+4, box.Y+box.Height-inH-4, box.Width-32, inH)
	sendBtn := rl.NewRectangle(inBar.X+inBar.Width+3, inBar.Y+inBar.Height-22, 21, 22)
	inArea := rl.NewRectangle(inBar.X+4, inBar.Y+3, inBar.Width-8, inBar.Height-6)

	listVP := rl.NewRectangle(box.X+4, box.Y+23, box.Width-14, maxFloat(14, inBar.Y-(box.Y+26)))
	listTrack := rl.NewRectangle(box.X+box.Width-7, listVP.Y+1, 3.5, maxFloat(10, listVP.Height-2))

	const planRowH = float32(20)
	const planGap = float32(3)
	totalH := float32(0)
	if len(plans) > 0 {
		totalH = float32(len(plans))*planRowH + float32(len(plans)-1)*planGap
	}

	uiBeginScissor(int32(listVP.X), int32(listVP.Y), int32(listVP.Width), int32(listVP.Height))
	if len(plans) == 0 {
		msg := "На этот день планов нет"
		mw := rl.MeasureTextEx(m.Font, msg, 8.8, 0.35).X
		cM := ColMuted
		cM.A = uint8(195 * alphaMul)
		rl.DrawTextEx(m.Font, msg, rl.NewVector2(listVP.X+(listVP.Width-mw)*0.5, listVP.Y+(listVP.Height-8.8)*0.5), 8.8, 0.35, cM)
	} else {
		inVP := rl.CheckCollisionPointRec(mouse, listVP)
		y := listVP.Y - m.dayListScroll.Offset
		for _, p := range plans {
			row := rl.NewRectangle(listVP.X, y, listVP.Width, planRowH)
			if row.Y+row.Height >= listVP.Y-2 && row.Y <= listVP.Y+listVP.Height+2 {
				_, planBright := calendarPlanAccent()
				editing := m.editingPlanID == p.ID
				hot := inVP && rl.CheckCollisionPointRec(mouse, row)
				rBG := mixColor(colInputBG, ColBG, 0.45)
				rBG.A = uint8(215 * alphaMul)
				rBrd := ColLine
				if editing {
					rBG = colSatActive
					rBG.A = uint8(235 * alphaMul)
					rBrd = planBright
				} else if hot {
					rBG = colSatHover
					rBG.A = uint8(230 * alphaMul)
					rBrd = ColBorder
				}
				rBrd.A = uint8(215 * alphaMul)
				rl.DrawRectangleRounded(row, 0.25, 4, rBG)
				rl.DrawRectangleRoundedLinesEx(row, 0.25, 4, 0.9, rBrd)

				chkR := rl.NewRectangle(row.X+2, row.Y+2, 16, 16)
				editR := rl.NewRectangle(row.X+row.Width-36, row.Y+2, 16, 16)
				delR := rl.NewRectangle(row.X+row.Width-18, row.Y+2, 16, 16)

				drawHubBtn(m.Font, chkR, "", 8.0, p.Done, false, mouse, alphaMul)
				if p.Done {
					cOk := rl.White
					cOk.A = uint8(245 * alphaMul)
					drawSettingsCheckIcon(chkR.X+chkR.Width*0.5, chkR.Y+chkR.Height*0.5, 7.2, cOk)
				}

				tCol := colBrightCyan
				if p.Done {
					tCol = ColMuted
				} else if editing {
					tCol = planBright
				}
				tCol.A = uint8(240 * alphaMul)
				rl.DrawTextEx(m.Font, p.TimeString(), rl.NewVector2(row.X+21, row.Y+5.5), 8.4, 0.25, tCol)

				cleanTxt := strings.ReplaceAll(p.Text, "\n", " ")
				fitTxt := truncateToWidth(m.Font, cleanTxt, 8.6, 0.25, row.Width-93)
				txtCol := ColText
				if p.Done {
					txtCol = ColMuted
				} else if editing {
					txtCol = rl.White
				}
				txtCol.A = uint8(235 * alphaMul)
				rl.DrawTextEx(m.Font, fitTxt, rl.NewVector2(row.X+54, row.Y+5.3), 8.6, 0.25, txtCol)

				editHot := inVP && rl.CheckCollisionPointRec(mouse, editR)
				delHot := inVP && rl.CheckCollisionPointRec(mouse, delR)
				drawHubBtn(m.Font, editR, "И", 7.6, editing, false, mouse, alphaMul)
				drawHubBtn(m.Font, delR, "×", 8.8, false, delHot, mouse, alphaMul)

				if hot {
					switch {
					case rl.CheckCollisionPointRec(mouse, chkR):
						m.hoveredHint = "Отметить план выполненным"
					case editHot:
						if editing {
							m.hoveredHint = "Отменить редактирование плана"
						} else {
							m.hoveredHint = "Редактировать текст и время плана"
						}
					case delHot:
						m.hoveredHint = "Удалить план"
					default:
						m.hoveredHint = fmt.Sprintf("[%s] %s", p.TimeString(), cleanTxt)
					}
				}
			}
			y += planRowH + planGap
		}
	}
	rl.EndScissorMode()
	m.dayListScroll.Draw(listTrack, listVP.Height, totalH, alphaMul)

	// Нижнее поле ввода/редактирования плана + кнопка отправки (треугольник ▶ или ✓ при правке)
	_, planEditBrd := calendarPlanAccent()
	inBG := colInputBG
	inBG.A = uint8(242 * alphaMul)
	inBrd := ColBorder
	if m.editingPlanID != "" {
		inBrd = planEditBrd
	} else if m.planFocused {
		inBrd = colBrightCyan
	}
	inBrd.A = uint8(235 * alphaMul)
	rl.DrawRectangleRounded(inBar, 0.22, 6, inBG)
	rl.DrawRectangleRoundedLinesEx(inBar, 0.22, 6, 1.0, inBrd)

	saveMin := m.selectedMinute()
	if m.editingPlanID != "" && !m.editingTimeTouched {
		saveMin = m.editingPlanMinute
	}
	ph := fmt.Sprintf("План на %02d:%02d...", saveMin/60, saveMin%60)
	if m.editingPlanID != "" {
		ph = fmt.Sprintf("Изменить план (%02d:%02d)...", saveMin/60, saveMin%60)
	}
	if inH > 26 || (m.planFocused && len(m.planInput.Text) > 0) || m.planInput.IsDragging() {
		m.planInput.DrawMultiline(inArea, m.Font, 9.2, ph, m.planFocused, alphaMul)
	} else {
		m.planInput.Draw(inArea, m.Font, 9.2, ph, m.planFocused, alphaMul)
	}

	hasTxt := strings.TrimSpace(m.planInput.String()) != ""
	drawHubBtn(m.Font, sendBtn, "", 9.0, hasTxt, false, mouse, alphaMul)
	icCol := ColBorder
	if hasTxt || rl.CheckCollisionPointRec(mouse, sendBtn) {
		icCol = rl.White
	}
	icCol.A = uint8(245 * alphaMul)
	sx := sendBtn.X + sendBtn.Width*0.5
	sy := sendBtn.Y + sendBtn.Height*0.5
	if m.editingPlanID != "" {
		drawSettingsCheckIcon(sx, sy, 8.2, icCol)
	} else {
		// Чистый треугольник ▶, как в чате и хабе
		rl.DrawTriangle(
			rl.NewVector2(sx-3.8, sy-4.6),
			rl.NewVector2(sx-3.8, sy+4.6),
			rl.NewVector2(sx+4.8, sy),
			icCol,
		)
	}

	if rl.CheckCollisionPointRec(mouse, sendBtn) {
		if m.editingPlanID != "" {
			m.hoveredHint = fmt.Sprintf("Сохранить изменения на %02d:%02d (Enter)", saveMin/60, saveMin%60)
		} else {
			m.hoveredHint = fmt.Sprintf("Добавить план на %02d:%02d (Enter)", m.selectedMinute()/60, m.selectedMinute()%60)
		}
	} else if rl.CheckCollisionPointRec(mouse, inBar) {
		if m.editingPlanID != "" {
			m.hoveredHint = "Правка плана (Enter — сохранить, Esc — отмена)"
		} else {
			m.hoveredHint = "Введите план (Shift+Enter — перенос, Enter — добавить)"
		}
	}
}

func (m *CalendarModule) updateAndDrawPlanTooltip(cx, cy, alphaMul float32) {
	dt := rl.GetFrameTime()
	if dt > 0.05 {
		dt = 0.05
	}
	now := rl.GetTime()

	if len(m.hoverPlanFrameItems) > 0 && !m.draggingDisk {
		var kb strings.Builder
		for _, p := range m.hoverPlanFrameItems {
			kb.WriteString(p.ID)
			kb.WriteByte('|')
		}
		key := kb.String()
		if key != m.hoverPlanKey {
			m.hoverPlanKey = key
			m.hoverPlanSince = now
		}
		m.hoverPlanItems = append(m.hoverPlanItems[:0], m.hoverPlanFrameItems...)
		m.hoverPlanPos = m.hoverPlanFramePos

		if now-m.hoverPlanSince >= 0.42 {
			m.hoverPlanAlpha = clamp01f(m.hoverPlanAlpha + dt*7.5)
		} else {
			m.hoverPlanAlpha = clamp01f(m.hoverPlanAlpha - dt*8.0)
		}
	} else {
		m.hoverPlanKey = ""
		m.hoverPlanAlpha = clamp01f(m.hoverPlanAlpha - dt*9.0)
	}

	if m.hoverPlanAlpha <= 0.01 || len(m.hoverPlanItems) == 0 {
		return
	}
	m.drawPlanHoverTooltip(cx, cy, alphaMul*m.hoverPlanAlpha)
}

func (m *CalendarModule) drawPlanHoverTooltip(cx, cy, a float32) {
	const (
		maxTipW = float32(198)
		padX    = float32(7)
		padY    = float32(5)
		hdrFS   = float32(8.6)
		txtFS   = float32(9.0)
		lineH   = float32(11.4)
	)

	type tipBlock struct {
		timeStr string
		done    bool
		lines   []string
	}

	showCount := len(m.hoverPlanItems)
	extraCount := 0
	if showCount > 3 {
		extraCount = showCount - 3
		showCount = 3
	}

	maxTextW := maxTipW - padX*2
	blocks := make([]tipBlock, 0, showCount)
	contentW := float32(92)
	totalH := padY * 2

	for i := 0; i < showCount; i++ {
		p := m.hoverPlanItems[i]
		clean := strings.TrimSpace(strings.ReplaceAll(p.Text, "\r", ""))
		wrapped := wrapInputRunesFast(m.Font, []rune(clean), maxTextW, txtFS)
		var lines []string
		for _, wl := range wrapped {
			lines = append(lines, wl.text)
			if len(lines) >= 3 {
				if len(wrapped) > 3 {
					lines[2] = truncateToWidth(m.Font, lines[2]+"...", txtFS, 0.3, maxTextW)
				}
				break
			}
		}
		if len(lines) == 0 {
			lines = []string{clean}
		}

		hdrTxt := p.TimeString()
		if p.Done {
			hdrTxt += " • Выполнено"
		}
		if w := rl.MeasureTextEx(m.Font, hdrTxt, hdrFS, 0.3).X; w > contentW {
			contentW = w
		}
		for _, ln := range lines {
			if w := rl.MeasureTextEx(m.Font, ln, txtFS, 0.3).X; w > contentW {
				contentW = w
			}
		}

		if i > 0 {
			totalH += 5
		}
		totalH += 11 + float32(len(lines))*lineH
		blocks = append(blocks, tipBlock{timeStr: p.TimeString(), done: p.Done, lines: lines})
	}
	if extraCount > 0 {
		totalH += 11
	}

	if contentW > maxTextW {
		contentW = maxTextW
	}
	tipW := contentW + padX*2
	tipX := clampValFloat(m.hoverPlanPos.X-tipW*0.5, cx-112, cx+112-tipW)

	// Ставим карточку под маячком поверх купола/календаря; если не влезает снизу — над ним
	below := true
	tipY := m.hoverPlanPos.Y + 11
	if tipY+totalH > cy+104 {
		tipY = m.hoverPlanPos.Y - totalH - 10
		below = false
	}
	tipY = clampValFloat(tipY, cy-112, cy+104-totalH)
	tipR := rl.NewRectangle(tipX, tipY, tipW, totalH)

	// Тень и подложка
	shC := color.RGBA{2, 6, 18, uint8(175 * a)}
	rl.DrawRectangleRounded(rl.NewRectangle(tipR.X-2, tipR.Y-1, tipR.Width+4, tipR.Height+4), 0.18, 6, shC)

	planBase, planBright := calendarPlanAccent()
	_, doneBright, _ := calendarWeekendColors()

	bg := ColBG
	bg.A = uint8(248 * a)
	brd := planBase
	brd.A = uint8(235 * a)
	rl.DrawRectangleRounded(tipR, 0.18, 6, bg)
	rl.DrawRectangleRoundedLinesEx(tipR, 0.18, 6, 1.1, brd)

	// Маленький указатель в сторону маячка
	px := clampValFloat(m.hoverPlanPos.X, tipR.X+10, tipR.X+tipR.Width-10)
	if below {
		rl.DrawTriangle(
			rl.NewVector2(px, tipR.Y-4.5),
			rl.NewVector2(px-4.5, tipR.Y+0.5),
			rl.NewVector2(px+4.5, tipR.Y+0.5),
			brd,
		)
	} else {
		rl.DrawTriangle(
			rl.NewVector2(px-4.5, tipR.Y+tipR.Height-0.5),
			rl.NewVector2(px, tipR.Y+tipR.Height+4.5),
			rl.NewVector2(px+4.5, tipR.Y+tipR.Height-0.5),
			brd,
		)
	}

	y := tipR.Y + padY
	for i, blk := range blocks {
		if i > 0 {
			sepC := ColLine
			sepC.A = uint8(165 * a)
			rl.DrawLineEx(rl.NewVector2(tipR.X+padX, y+1), rl.NewVector2(tipR.X+tipR.Width-padX, y+1), 0.9, sepC)
			y += 5
		}

		cTime := planBright
		if blk.done {
			cTime = doneBright
		}
		cTime.A = uint8(245 * a)
		rl.DrawTextEx(m.Font, blk.timeStr, rl.NewVector2(tipR.X+padX, y), hdrFS, 0.3, cTime)

		if blk.done {
			tw := rl.MeasureTextEx(m.Font, blk.timeStr+" ", hdrFS, 0.3).X
			cDone := color.RGBA{doneBright.R, doneBright.G, doneBright.B, uint8(220 * a)}
			rl.DrawTextEx(m.Font, "• Выполнено", rl.NewVector2(tipR.X+padX+tw, y), hdrFS, 0.3, cDone)
		}
		y += 11

		cTxt := ColText
		if blk.done {
			cTxt = ColMuted
		}
		cTxt.A = uint8(242 * a)
		for _, ln := range blk.lines {
			rl.DrawTextEx(m.Font, ln, rl.NewVector2(tipR.X+padX, y), txtFS, 0.3, cTxt)
			y += lineH
		}
	}

	if extraCount > 0 {
		cEx := ColMuted
		cEx.A = uint8(220 * a)
		rl.DrawTextEx(m.Font, fmt.Sprintf("+ ещё %d план(а)", extraCount), rl.NewVector2(tipR.X+padX, y), 8.2, 0.3, cEx)
	}
}
