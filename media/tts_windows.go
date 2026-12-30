package media

/*
#include <windows.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include "sherpa_c_api.h"

typedef const SherpaOnnxOfflineTts* (*fn_CreateOfflineTts)(const SherpaOnnxOfflineTtsConfig*);
typedef void (*fn_DestroyOfflineTts)(const SherpaOnnxOfflineTts*);
typedef const SherpaOnnxGeneratedAudio* (*fn_Generate)(const SherpaOnnxOfflineTts*, const char*, int32_t, float);
typedef void (*fn_DestroyAudio)(const SherpaOnnxGeneratedAudio*);
typedef int32_t (*fn_WriteWave)(const float*, int32_t, int32_t, const char*);

static HMODULE g_sherpaDll = NULL;
static fn_CreateOfflineTts p_CreateOfflineTts = NULL;
static fn_DestroyOfflineTts p_DestroyOfflineTts = NULL;
static fn_Generate p_Generate = NULL;
static fn_DestroyAudio p_DestroyAudio = NULL;
static fn_WriteWave p_WriteWave = NULL;

static int sherpaLoadDLL(const char* dllPath) {
	if (g_sherpaDll != NULL) {
		return 1;
	}
	g_sherpaDll = LoadLibraryExA(dllPath, NULL, LOAD_WITH_ALTERED_SEARCH_PATH);
	if (!g_sherpaDll) {
		return 0;
	}
	p_CreateOfflineTts = (fn_CreateOfflineTts)GetProcAddress(g_sherpaDll, "SherpaOnnxCreateOfflineTts");
	p_DestroyOfflineTts = (fn_DestroyOfflineTts)GetProcAddress(g_sherpaDll, "SherpaOnnxDestroyOfflineTts");
	p_Generate = (fn_Generate)GetProcAddress(g_sherpaDll, "SherpaOnnxOfflineTtsGenerate");
	p_DestroyAudio = (fn_DestroyAudio)GetProcAddress(g_sherpaDll, "SherpaOnnxDestroyOfflineTtsGeneratedAudio");
	p_WriteWave = (fn_WriteWave)GetProcAddress(g_sherpaDll, "SherpaOnnxWriteWave");
	if (!p_CreateOfflineTts || !p_DestroyOfflineTts || !p_Generate || !p_DestroyAudio || !p_WriteWave) {
		FreeLibrary(g_sherpaDll);
		g_sherpaDll = NULL;
		return 0;
	}
	return 1;
}

static const SherpaOnnxOfflineTts* sherpaCreateTts(const char* model, const char* tokens, const char* dataDir) {
	if (!p_CreateOfflineTts) return NULL;
	SherpaOnnxOfflineTtsConfig cfg;
	memset(&cfg, 0, sizeof(cfg));
	cfg.model.vits.model = model;
	cfg.model.vits.tokens = tokens;
	cfg.model.vits.data_dir = dataDir;
	cfg.model.vits.length_scale = 1.0f;
	cfg.model.num_threads = 2;
	cfg.model.provider = "cpu";
	return p_CreateOfflineTts(&cfg);
}

static void sherpaDestroyTts(const SherpaOnnxOfflineTts* tts) {
	if (p_DestroyOfflineTts && tts) {
		p_DestroyOfflineTts(tts);
	}
}

static int sherpaSynthToWav(const SherpaOnnxOfflineTts* tts, const char* text, float speed, const char* outWav) {
	if (!p_Generate || !p_DestroyAudio || !p_WriteWave || !tts) return 0;
	const SherpaOnnxGeneratedAudio* audio = p_Generate(tts, text, 0, speed);
	if (!audio) return 0;
	int ok = 0;
	if (audio->samples && audio->n > 0) {
		ok = p_WriteWave(audio->samples, audio->n, audio->sample_rate, outWav);
	}
	p_DestroyAudio(audio);
	return ok;
}
*/
import "C"

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"osm/storage"
)

var (
	reCodeBlock = regexp.MustCompile("(?s)```.*?```")
	reURL       = regexp.MustCompile(`https?://\S+`)
	reBadChars  = regexp.MustCompile(`[^\p{L}\p{N}\s.,!?-]`)
	reMultiPunc = regexp.MustCompile(`[.,!?]{2,}`)
	reSpaces    = regexp.MustCompile(`\s+`)

	ttsWinmmDLL    = syscall.NewLazyDLL("winmm.dll")
	ttsMCISendStrW = ttsWinmmDLL.NewProc("mciSendStringW")
)

func ttsMCIQuery(cmd string, wantReply bool) (string, error) {
	cmdPtr, err := syscall.UTF16PtrFromString(cmd)
	if err != nil {
		return "", err
	}
	var buf [128]uint16
	var bufPtr uintptr
	var bufLen uintptr
	if wantReply {
		bufPtr = uintptr(unsafe.Pointer(&buf[0]))
		bufLen = uintptr(len(buf))
	}
	r1, _, _ := ttsMCISendStrW.Call(
		uintptr(unsafe.Pointer(cmdPtr)),
		bufPtr,
		bufLen,
		0,
	)
	if r1 != 0 {
		return "", fmt.Errorf("mci error %d", r1)
	}
	if wantReply {
		return syscall.UTF16ToString(buf[:]), nil
	}
	return "", nil
}

// --- Корешок настроек озвучки ---

type TTSConfig struct {
	Enabled     bool    `json:"enabled"`          // Вкл/выкл озвучку
	Model       string  `json:"model"`            // Имя папки модели в bin/sherpa/models/
	LengthScale float32 `json:"length_scale"`     // Скорость: 1.0 норма, 0.85 быстрее, 1.15 медленнее
	Volume      float32 `json:"volume,omitempty"` // Громкость: 0.05..1.0 (1.0 = 100%)
}

func DefaultTTSConfig() TTSConfig {
	return TTSConfig{
		Enabled:     true,
		Model:       "vits-piper-ru_RU-irina-medium",
		LengthScale: 1.0,
		Volume:      1.0,
	}
}

func (c *TTSConfig) Normalize() {
	if strings.TrimSpace(c.Model) == "" {
		c.Model = "vits-piper-ru_RU-irina-medium"
	}
	if c.LengthScale < 0.5 || c.LengthScale > 2.0 {
		c.LengthScale = 1.0
	}
	if c.Volume <= 0.01 || c.Volume > 1.0 {
		c.Volume = 1.0
	}
}

func findSherpaDir() string {
	candidates := []string{
		filepath.Join("bin", "sherpa"),
	}
	if exePath, err := os.Executable(); err == nil {
		candidates = append([]string{
			filepath.Join(filepath.Dir(exePath), "bin", "sherpa"),
		}, candidates...)
	}
	for _, dir := range candidates {
		if _, err := os.Stat(filepath.Join(dir, "sherpa-onnx-c-api.dll")); err == nil {
			if abs, err := filepath.Abs(dir); err == nil {
				return abs
			}
			return dir
		}
	}
	return ""
}

func findOnnxInDir(modelDir string) string {
	entries, err := os.ReadDir(modelDir)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".onnx") {
			return e.Name()
		}
	}
	return ""
}

// ListTTSModels возвращает список папок моделей в bin/sherpa/models
func ListTTSModels() []string {
	dir := findSherpaDir()
	if dir == "" {
		return nil
	}
	entries, err := os.ReadDir(filepath.Join(dir, "models"))
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		mDir := filepath.Join(dir, "models", e.Name())
		if findOnnxInDir(mDir) != "" {
			if _, err := os.Stat(filepath.Join(mDir, "tokens.txt")); err == nil {
				out = append(out, e.Name())
			}
		}
	}
	return out
}

// --- Движок озвучки sherpa-onnx ---

type mciCmdReq struct {
	cmd       string
	wantReply bool
	resp      chan error
	reply     chan string
}

type TTSPlayer struct {
	mu            sync.Mutex
	synthMu       sync.Mutex
	mciOnce       sync.Once
	mciCh         chan mciCmdReq
	Config        TTSConfig
	cfgLoaded     bool
	genID         int64
	playingMsgIdx int
	synthesizing  bool
	tempWav       string
	ttsHandle     *C.SherpaOnnxOfflineTts
	loadedModel   string
	envLevels     []float32
	playStartedAt time.Time
	playDurSec    float64
}

func (t *TTSPlayer) execMCI(cmd string) error {
	_, err := t.execMCIWithReply(cmd, false)
	return err
}

func (t *TTSPlayer) execMCIWithReply(cmd string, wantReply bool) (string, error) {
	t.mciOnce.Do(func() {
		t.playingMsgIdx = -1
		t.mciCh = make(chan mciCmdReq, 16)
		go func() {
			runtime.LockOSThread()
			for req := range t.mciCh {
				out, err := ttsMCIQuery(req.cmd, req.wantReply)
				if req.reply != nil {
					req.reply <- out
				}
				if req.resp != nil {
					req.resp <- err
				}
			}
		}()
	})
	req := mciCmdReq{
		cmd:       cmd,
		wantReply: wantReply,
		resp:      make(chan error, 1),
	}
	if wantReply {
		req.reply = make(chan string, 1)
	}
	t.mciCh <- req
	err := <-req.resp
	if wantReply {
		return <-req.reply, err
	}
	return "", err
}

func (t *TTSPlayer) configPath() string {
	return storage.ResolveOSMDataPath("tts_config.json")
}

func (t *TTSPlayer) ensureConfigLoaded() {
	if t.cfgLoaded {
		t.Config.Normalize()
		return
	}
	t.cfgLoaded = true
	t.Config = DefaultTTSConfig()
	if raw, err := os.ReadFile(t.configPath()); err == nil {
		var loaded TTSConfig
		if json.Unmarshal(raw, &loaded) == nil {
			t.Config = loaded
		}
	}
	t.Config.Normalize()
}

func (t *TTSPlayer) CurrentConfig() TTSConfig {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.ensureConfigLoaded()
	return t.Config
}

func (t *TTSPlayer) ApplyConfig(cfg TTSConfig) {
	t.mu.Lock()
	defer t.mu.Unlock()
	cfg.Normalize()
	t.Config = cfg
	t.cfgLoaded = true
	path := t.configPath()
	_ = os.MkdirAll(filepath.Dir(path), 0755)
	if raw, err := json.MarshalIndent(t.Config, "", "  "); err == nil {
		_ = os.WriteFile(path, raw, 0644)
	}
}

func (t *TTSPlayer) IsEnabled() bool {
	return t.CurrentConfig().Enabled
}

func (t *TTSPlayer) Toggle() bool {
	cfg := t.CurrentConfig()
	cfg.Enabled = !cfg.Enabled
	t.ApplyConfig(cfg)
	if !cfg.Enabled {
		t.Stop()
	}
	return cfg.Enabled
}

func (t *TTSPlayer) Stop() {
	t.mu.Lock()
	t.envLevels = nil
	t.playStartedAt = time.Time{}
	t.playDurSec = 0
	t.genID++
	t.playingMsgIdx = -1
	t.synthesizing = false
	oldWav := t.tempWav
	t.tempWav = ""
	t.envLevels = nil
	t.playStartedAt = time.Time{}
	t.playDurSec = 0
	t.mu.Unlock()

	_ = t.execMCI("stop osm_tts")
	_ = t.execMCI("close osm_tts")
	if oldWav != "" {
		_ = os.Remove(oldWav)
	}
}

func (t *TTSPlayer) IsPlayingMessage(msgIdx int) bool {
	t.mu.Lock()
	active := t.playingMsgIdx == msgIdx
	synth := t.synthesizing
	t.mu.Unlock()
	if !active {
		return false
	}
	if synth {
		return true
	}
	mode, err := t.execMCIWithReply("status osm_tts mode", true)
	if err != nil || strings.TrimSpace(mode) != "playing" {
		t.mu.Lock()
		if t.playingMsgIdx == msgIdx && !t.synthesizing {
			t.playingMsgIdx = -1
		}
		t.mu.Unlock()
		return false
	}
	return true
}

func (t *TTSPlayer) ensureEngine(sherpaDir, modelFolder string) (*C.SherpaOnnxOfflineTts, error) {
	if t.ttsHandle != nil && t.loadedModel == modelFolder {
		return t.ttsHandle, nil
	}

	dllPath := filepath.Join(sherpaDir, "sherpa-onnx-c-api.dll")
	cDll := C.CString(dllPath)
	ok := C.sherpaLoadDLL(cDll)
	C.free(unsafe.Pointer(cDll))
	if ok == 0 {
		return nil, fmt.Errorf("не удалось загрузить %s", dllPath)
	}

	modelDir := filepath.Join(sherpaDir, "models", modelFolder)
	onnxFile := findOnnxInDir(modelDir)
	if onnxFile == "" {
		return nil, fmt.Errorf("не найден .onnx в %s", modelDir)
	}

	if t.ttsHandle != nil {
		C.sherpaDestroyTts(t.ttsHandle)
		t.ttsHandle = nil
		t.loadedModel = ""
	}

	cModel := C.CString(filepath.Join(modelDir, onnxFile))
	cTokens := C.CString(filepath.Join(modelDir, "tokens.txt"))
	cDataDir := C.CString(filepath.Join(modelDir, "espeak-ng-data"))
	defer C.free(unsafe.Pointer(cModel))
	defer C.free(unsafe.Pointer(cTokens))
	defer C.free(unsafe.Pointer(cDataDir))

	handle := C.sherpaCreateTts(cModel, cTokens, cDataDir)
	if handle == nil {
		return nil, fmt.Errorf("SherpaOnnxCreateOfflineTts вернул NULL для %s", modelFolder)
	}
	t.ttsHandle = handle
	t.loadedModel = modelFolder
	return handle, nil
}

func (t *TTSPlayer) Speak(text string) {
	t.speakInternal(-1, text, false)
}

func (t *TTSPlayer) SpeakMessage(msgIdx int, text string) {
	t.speakInternal(msgIdx, text, true)
}

func (t *TTSPlayer) speakInternal(msgIdx int, text string, force bool) {
	t.mu.Lock()
	t.ensureConfigLoaded()
	cfg := t.Config
	if !force && !cfg.Enabled {
		t.mu.Unlock()
		return
	}
	t.genID++
	myID := t.genID
	t.playingMsgIdx = msgIdx
	t.synthesizing = true
	oldWav := t.tempWav
	t.tempWav = ""
	t.mu.Unlock()

	_ = t.execMCI("stop osm_tts")
	if oldWav != "" {
		_ = os.Remove(oldWav)
	}

	clean := cleanTextForTTS(text)
	if clean == "" {
		t.mu.Lock()
		if t.genID == myID {
			t.playingMsgIdx = -1
			t.synthesizing = false
		}
		t.mu.Unlock()
		return
	}

	go func() {
		t.synthMu.Lock()
		defer t.synthMu.Unlock()

		failReset := func() {
			t.mu.Lock()
			if t.genID == myID {
				t.playingMsgIdx = -1
				t.synthesizing = false
			}
			t.mu.Unlock()
		}

		t.mu.Lock()
		if t.genID != myID {
			t.mu.Unlock()
			return
		}
		t.mu.Unlock()

		sherpaDir := findSherpaDir()
		if sherpaDir == "" {
			fmt.Println("[TTS] не найдена папка bin/sherpa с sherpa-onnx-c-api.dll")
			failReset()
			return
		}

		modelFolder := cfg.Model
		if findOnnxInDir(filepath.Join(sherpaDir, "models", modelFolder)) == "" {
			models := ListTTSModels()
			if len(models) == 0 {
				fmt.Println("[TTS] не найдены модели в bin/sherpa/models")
				failReset()
				return
			}
			modelFolder = models[0]
		}

		handle, err := t.ensureEngine(sherpaDir, modelFolder)
		if err != nil {
			fmt.Printf("[TTS] ошибка инициализации: %v\n", err)
			failReset()
			return
		}

		speed := float32(1.0)
		if cfg.LengthScale > 0 {
			speed = 1.0 / cfg.LengthScale
		}

		tmpWav := filepath.Join(sherpaDir, fmt.Sprintf("tts_%d.wav", time.Now().UnixNano()))
		cText := C.CString(clean)
		cWav := C.CString(tmpWav)
		ok := C.sherpaSynthToWav(handle, cText, C.float(speed), cWav)
		C.free(unsafe.Pointer(cText))
		C.free(unsafe.Pointer(cWav))

		if ok == 0 {
			fmt.Println("[TTS] ошибка синтеза речи")
			_ = os.Remove(tmpWav)
			failReset()
			return
		}

		if cfg.Volume > 0 && cfg.Volume < 0.995 {
			scaleWavFileVolume(tmpWav, cfg.Volume)
		}

		t.mu.Lock()
		if t.genID != myID {
			t.mu.Unlock()
			_ = os.Remove(tmpWav)
			return
		}
		t.tempWav = tmpWav
		t.mu.Unlock()

		_ = t.execMCI("close osm_tts")
		if err := t.execMCI(fmt.Sprintf(`open "%s" type waveaudio alias osm_tts`, tmpWav)); err != nil {
			fmt.Printf("[TTS] ошибка MCI open: %v\n", err)
			failReset()
			return
		}
		levels, durSec := computeWavEnvelope(tmpWav, 25)
		errPlay := t.execMCI("play osm_tts")

		t.mu.Lock()
		if t.genID == myID {
			t.synthesizing = false
			if errPlay != nil {
				fmt.Printf("[TTS] ошибка MCI play: %v\n", errPlay)
				t.playingMsgIdx = -1
			} else {
				t.envLevels = levels
				t.playDurSec = durSec
				t.playStartedAt = time.Now()
			}
		}
		t.mu.Unlock()

		t.mu.Lock()
		if t.genID == myID {
			t.synthesizing = false
			if errPlay != nil {
				fmt.Printf("[TTS] ошибка MCI play: %v\n", errPlay)
				t.playingMsgIdx = -1
			}
		}
		t.mu.Unlock()
	}()
}

func cleanTextForTTS(s string) string {
	s = reCodeBlock.ReplaceAllString(s, ", код в чате, ")
	s = reURL.ReplaceAllString(s, ", ссылка, ")

	replacer := strings.NewReplacer(
		"\n", ". ",
		"—", ", ",
		"–", ", ",
		" - ", ", ",
		":", ", ",
		";", ", ",
		"(", ", ",
		")", ", ",
		"•", ", ",
	)
	s = replacer.Replace(s)

	s = reBadChars.ReplaceAllString(s, " ")
	s = reMultiPunc.ReplaceAllString(s, ".")
	s = reSpaces.ReplaceAllString(s, " ")
	s = strings.TrimSpace(s)

	runes := []rune(s)
	if len(runes) > 900 {
		s = string(runes[:900])
	}
	return s
}

// SpeechPulse возвращает текущий уровень громкости озвучки (0..1) в ритм речи.
func (t *TTSPlayer) SpeechPulse() (level float32, speaking bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.synthesizing || t.playStartedAt.IsZero() || len(t.envLevels) == 0 || t.playDurSec <= 0 {
		return 0, false
	}

	elapsed := time.Since(t.playStartedAt).Seconds()
	if elapsed < 0 {
		return 0, true
	}
	if elapsed >= t.playDurSec+0.08 {
		t.envLevels = nil
		t.playStartedAt = time.Time{}
		t.playDurSec = 0
		return 0, false
	}

	pos := elapsed * 25.0
	idx := int(pos)
	if idx >= len(t.envLevels) {
		return 0, true
	}
	v0 := t.envLevels[idx]
	v1 := v0
	if idx+1 < len(t.envLevels) {
		v1 = t.envLevels[idx+1]
	}
	frac := float32(pos - float64(idx))
	return v0 + (v1-v0)*frac, true
}

func computeWavEnvelope(path string, binsPerSec int) ([]float32, float64) {
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) < 44 || string(raw[0:4]) != "RIFF" {
		return nil, 0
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

	if len(pcm) < 4 || sampleRate <= 0 || channels <= 0 || binsPerSec <= 0 {
		return nil, 0
	}

	frameBytes := channels * 2
	totalFrames := len(pcm) / frameBytes
	if totalFrames == 0 {
		return nil, 0
	}
	durSec := float64(totalFrames) / float64(sampleRate)

	framesPerBin := sampleRate / binsPerSec
	if framesPerBin < 1 {
		framesPerBin = 1
	}

	numBins := (totalFrames + framesPerBin - 1) / framesPerBin
	levels := make([]float32, numBins)
	var peak float32

	for b := 0; b < numBins; b++ {
		fStart := b * framesPerBin
		fEnd := fStart + framesPerBin
		if fEnd > totalFrames {
			fEnd = totalFrames
		}
		var sumSq float64
		count := 0
		for f := fStart; f < fEnd; f++ {
			off := f * frameBytes
			s := int16(binary.LittleEndian.Uint16(pcm[off : off+2]))
			norm := float64(s) / 32768.0
			sumSq += norm * norm
			count++
		}
		if count > 0 {
			rms := float32(math.Sqrt(sumSq / float64(count)))
			levels[b] = rms
			if rms > peak {
				peak = rms
			}
		}
	}

	if peak < 0.08 {
		peak = 0.08
	}
	for i, v := range levels {
		n := clamp01f(v / peak)
		levels[i] = float32(math.Sqrt(float64(n)))
	}
	return levels, durSec
}

func scaleWavFileVolume(path string, vol float32) {
	if vol >= 0.995 {
		return
	}
	if vol < 0.05 {
		vol = 0.05
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) < 44 || string(raw[0:4]) != "RIFF" {
		return
	}
	offset := 12
	modified := false
	for offset+8 <= len(raw) {
		id := string(raw[offset : offset+4])
		sz := int(binary.LittleEndian.Uint32(raw[offset+4 : offset+8]))
		dataStart := offset + 8
		dataEnd := dataStart + sz
		if dataEnd > len(raw) {
			dataEnd = len(raw)
		}
		if id == "data" {
			for i := dataStart; i+1 < dataEnd; i += 2 {
				s := int16(binary.LittleEndian.Uint16(raw[i : i+2]))
				scaled := float32(s) * vol
				if scaled > 32767 {
					scaled = 32767
				} else if scaled < -32768 {
					scaled = -32768
				}
				binary.LittleEndian.PutUint16(raw[i:i+2], uint16(int16(scaled)))
			}
			modified = true
			break
		}
		offset = dataStart + sz
		if sz%2 == 1 {
			offset++
		}
	}
	if modified {
		_ = os.WriteFile(path, raw, 0644)
	}
}
