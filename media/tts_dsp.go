package media

import (
	"encoding/binary"
	"math"
	"os"
	"strings"
)

const (
	TTSEffectClean = "clean"
	TTSEffectAI    = "ai"
	TTSEffectDeep  = "deep"
	TTSEffectLight = "light"
	TTSEffectRadio = "radio"
)

func TTSEffectOptions() []string {
	return []string{
		TTSEffectClean,
		TTSEffectAI,
		TTSEffectDeep,
		TTSEffectLight,
		TTSEffectRadio,
	}
}

func TTSEffectLabel(effect string) string {
	switch normalizeTTSEffect(effect) {
	case TTSEffectAI:
		return "Синтетик"
	case TTSEffectDeep:
		return "Глубокий"
	case TTSEffectLight:
		return "Лёгкий"
	case TTSEffectRadio:
		return "Радио"
	default:
		return "Чистый"
	}
}

func TTSEffectHint(effect string) string {
	switch normalizeTTSEffect(effect) {
	case TTSEffectAI:
		return "Выраженный синтетический тембр ИИ с металлическим резонансом"
	case TTSEffectDeep:
		return "Низкий басистый тембр (−22%) с тёплым низом"
	case TTSEffectLight:
		return "Высокий звонкий тембр (+24%) с воздушным верхом"
	case TTSEffectRadio:
		return "Плотная рация / коммуникатор с перегрузом и лёгким шумом"
	default:
		return "Оригинальный голос модели без фильтров"
	}
}

func normalizeTTSEffect(effect string) string {
	switch strings.ToLower(strings.TrimSpace(effect)) {
	case TTSEffectAI:
		return TTSEffectAI
	case TTSEffectDeep:
		return TTSEffectDeep
	case TTSEffectLight:
		return TTSEffectLight
	case TTSEffectRadio:
		return TTSEffectRadio
	default:
		return TTSEffectClean
	}
}

// effectPitchFactor возвращает множитель высоты тона для тембра.
// При синтезе скорость делится на этот коэффициент, а после ресэмплинга темп речи остаётся прежним.
func effectPitchFactor(effect string) float32 {
	switch normalizeTTSEffect(effect) {
	case TTSEffectAI:
		return 1.09
	case TTSEffectDeep:
		return 0.78
	case TTSEffectLight:
		return 1.24
	default:
		return 1.0
	}
}

func computeSamplesRMS(samples []float32) float32 {
	if len(samples) == 0 {
		return 0
	}
	var sum float64
	for _, s := range samples {
		sum += float64(s) * float64(s)
	}
	return float32(math.Sqrt(sum / float64(len(samples))))
}

// processWavFile применяет выбранный тембр, выравнивание громкости и антиклик к WAV-файлу фразы.
func processWavFile(path string, vol float32, effect string) {
	effect = normalizeTTSEffect(effect)
	if vol <= 0.01 || vol > 1.0 {
		vol = 1.0
	}

	raw, err := os.ReadFile(path)
	if err != nil || len(raw) < 44 || string(raw[0:4]) != "RIFF" {
		return
	}

	sampleRate := 22050
	channels := 1
	var pcm []byte

	offset := 12
	for offset+8 <= len(raw) {
		id := string(raw[offset : offset+4])
		sz := int(binary.LittleEndian.Uint32(raw[offset+4 : offset+8]))
		dataStart := offset + 8
		dataEnd := dataStart + sz
		if dataEnd > len(raw) {
			dataEnd = len(raw)
		}
		switch id {
		case "fmt ":
			if sz >= 16 && dataStart+16 <= len(raw) {
				channels = int(binary.LittleEndian.Uint16(raw[dataStart+2 : dataStart+4]))
				sampleRate = int(binary.LittleEndian.Uint32(raw[dataStart+4 : dataStart+8]))
			}
		case "data":
			pcm = raw[dataStart:dataEnd]
		}
		offset = dataStart + sz
		if sz%2 == 1 {
			offset++
		}
	}

	if len(pcm) < 4 || sampleRate <= 0 || channels <= 0 {
		return
	}

	frameBytes := channels * 2
	totalFrames := len(pcm) / frameBytes
	if totalFrames < 4 {
		return
	}

	samples := make([]float32, totalFrames)
	for i := 0; i < totalFrames; i++ {
		off := i * frameBytes
		s := int16(binary.LittleEndian.Uint16(pcm[off : off+2]))
		samples[i] = float32(s) / 32768.0
	}
	origRMS := computeSamplesRMS(samples)

	// 1. Сдвиг высоты через линейный ресэмплинг
	pitch := effectPitchFactor(effect)
	if math.Abs(float64(pitch-1.0)) > 0.005 {
		outLen := int(float64(len(samples)) / float64(pitch))
		if outLen > 16 {
			res := make([]float32, outLen)
			maxIdx := len(samples) - 1
			for i := 0; i < outLen; i++ {
				pos := float64(i) * float64(pitch)
				idx := int(pos)
				if idx >= maxIdx {
					res[i] = samples[maxIdx]
					continue
				}
				frac := float32(pos - float64(idx))
				res[i] = samples[idx]*(1-frac) + samples[idx+1]*frac
			}
			samples = res
		}
	}

	// 2. Тембральная обработка
	switch effect {
	case TTSEffectAI:
		applyAIVoiceFilter(samples, sampleRate)
	case TTSEffectDeep:
		applyDeepVoiceFilter(samples, sampleRate)
	case TTSEffectLight:
		applyLightVoiceFilter(samples, sampleRate)
	case TTSEffectRadio:
		applyRadioFilter(samples, sampleRate)
	}

	// Выравниваем среднюю громкость обработанного сигнала к исходному, чтобы пресеты не скакали по громкости
	if effect != TTSEffectClean && origRMS > 0.005 {
		newRMS := computeSamplesRMS(samples)
		if newRMS > 0.005 {
			gain := origRMS / newRMS
			if gain < 0.65 {
				gain = 0.65
			} else if gain > 1.45 {
				gain = 1.45
			}
			for i := range samples {
				samples[i] = float32(math.Tanh(float64(samples[i]*gain) * 1.05))
			}
		}
	}

	// 3. Громкость и короткий fade-in / fade-out (4 мс) для чистых стыков фраз
	fadeN := sampleRate / 250
	if fadeN > len(samples)/4 {
		fadeN = len(samples) / 4
	}
	for i := range samples {
		v := samples[i] * vol
		if fadeN > 1 {
			if i < fadeN {
				v *= float32(i) / float32(fadeN)
			} else if rem := len(samples) - 1 - i; rem < fadeN {
				v *= float32(rem) / float32(fadeN)
			}
		}
		if v > 0.99 {
			v = 0.99
		} else if v < -0.99 {
			v = -0.99
		}
		samples[i] = v
	}

	_ = writeMonoPCM16Wav(path, samples, sampleRate)
}

func applyAIVoiceFilter(samples []float32, sampleRate int) {
	dt := 1.0 / float64(sampleRate)
	rcHP := 1.0 / (2.0 * math.Pi * 170.0)
	alphaHP := float32(rcHP / (rcHP + dt))
	rcAir := 1.0 / (2.0 * math.Pi * 2800.0)
	alphaAir := float32(rcAir / (rcAir + dt))

	// Резонансные задержки (металлический оттенок синтезатора)
	d1 := int(float64(sampleRate) * 0.0036)
	d2 := int(float64(sampleRate) * 0.0061)
	if d1 < 16 {
		d1 = 16
	}
	if d2 < 28 {
		d2 = 28
	}

	comb := make([]float32, len(samples))
	var prevIn, hpOut, prevCIn, airOut float32
	const ringFreq = 48.0

	for i, x := range samples {
		// 1. Убираем грудной низ
		hp := alphaHP * (hpOut + x - prevIn)
		prevIn = x
		hpOut = hp

		// 2. Рекурсивный металлический гребенчатый резонатор
		c := hp
		if i >= d1 {
			c += comb[i-d1] * 0.42
		}
		comb[i] = c

		wet := c
		if i >= d2 {
			wet -= comb[i-d2] * 0.26
		}
		mix := hp*0.52 + wet*0.48

		// 3. Лёгкая кольцевая модуляция для синтетического «перелива»
		mod := float32(0.82 + 0.18*math.Sin(2.0*math.Pi*ringFreq*float64(i)*dt))
		mix *= mod

		// 4. Подчёркиваем верхние частоты (чёткость ИИ-голоса)
		air := alphaAir * (airOut + mix - prevCIn)
		prevCIn = mix
		airOut = air
		samples[i] = float32(math.Tanh(float64(mix+air*0.55) * 1.18))
	}
}

func applyDeepVoiceFilter(samples []float32, sampleRate int) {
	dt := 1.0 / float64(sampleRate)
	rcLow := 1.0 / (2.0 * math.Pi * 240.0)
	alphaLow := float32(dt / (rcLow + dt))
	rcSoft := 1.0 / (2.0 * math.Pi * 4200.0)
	alphaSoft := float32(dt / (rcSoft + dt))

	var lowState, softState float32
	for i, x := range samples {
		lowState += alphaLow * (x - lowState)
		boosted := x + lowState*0.90
		softState += alphaSoft * (boosted - softState)
		warm := boosted*0.40 + softState*0.60
		samples[i] = float32(math.Tanh(float64(warm) * 1.28))
	}
}

func applyLightVoiceFilter(samples []float32, sampleRate int) {
	dt := 1.0 / float64(sampleRate)
	rcHP := 1.0 / (2.0 * math.Pi * 240.0)
	alphaHP := float32(rcHP / (rcHP + dt))
	rcAir := 1.0 / (2.0 * math.Pi * 2200.0)
	alphaAir := float32(rcAir / (rcAir + dt))

	var prevIn, hpOut, prevAirIn, airOut float32
	for i, x := range samples {
		hp := alphaHP * (hpOut + x - prevIn)
		prevIn = x
		hpOut = hp

		air := alphaAir * (airOut + hp - prevAirIn)
		prevAirIn = hp
		airOut = air

		samples[i] = float32(math.Tanh(float64(hp+air*0.72) * 1.08))
	}
}

func applyRadioFilter(samples []float32, sampleRate int) {
	dt := 1.0 / float64(sampleRate)
	rcHP := 1.0 / (2.0 * math.Pi * 480.0)
	alphaHP := float32(rcHP / (rcHP + dt))
	rcLP := 1.0 / (2.0 * math.Pi * 2300.0)
	alphaLP := float32(dt / (rcLP + dt))

	var pIn1, hp1, pIn2, hp2 float32
	var lp1, lp2 float32
	var env float32
	var rng uint32 = 0x12345679

	for i, x := range samples {
		// Двойной HPF + двойной LPF (крутой 12 дБ/окт полосовой фильтр рации)
		h1 := alphaHP * (hp1 + x - pIn1)
		pIn1 = x
		hp1 = h1

		h2 := alphaHP * (hp2 + h1 - pIn2)
		pIn2 = h1
		hp2 = h2

		lp1 += alphaLP * (h2 - lp1)
		lp2 += alphaLP * (lp1 - lp2)

		// Огибающая речи для тихого радиошума только в момент произнесения слов
		absX := float32(math.Abs(float64(lp2)))
		env = env*0.97 + absX*0.03

		rng = rng*1664525 + 1013904223
		noise := (float32((rng>>8)&0xFFFF)/32768.0 - 1.0) * env * 0.16

		// Плотный перегруз динамика рации
		driven := float32(math.Tanh(float64((lp2+noise)*3.2))) * 0.85
		samples[i] = driven
	}
}

func writeMonoPCM16Wav(path string, samples []float32, sampleRate int) error {
	dataSize := uint32(len(samples) * 2)
	buf := make([]byte, 44+dataSize)

	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], 36+dataSize)
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], 1) // PCM
	binary.LittleEndian.PutUint16(buf[22:24], 1) // Mono
	binary.LittleEndian.PutUint32(buf[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(buf[28:32], uint32(sampleRate*2))
	binary.LittleEndian.PutUint16(buf[32:34], 2)
	binary.LittleEndian.PutUint16(buf[34:36], 16)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], dataSize)

	off := 44
	for _, s := range samples {
		v := int32(math.Round(float64(s) * 32767.0))
		if v > 32767 {
			v = 32767
		} else if v < -32768 {
			v = -32768
		}
		binary.LittleEndian.PutUint16(buf[off:off+2], uint16(int16(v)))
		off += 2
	}
	return os.WriteFile(path, buf, 0644)
}
