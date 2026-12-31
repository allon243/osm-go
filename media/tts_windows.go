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

static const SherpaOnnxOfflineTts* sherpaCreateTts(const char* model, const char* tokens, const char* dataDir, int numThreads) {
	if (!p_CreateOfflineTts) return NULL;
	if (numThreads < 1) numThreads = 2;
	SherpaOnnxOfflineTtsConfig cfg;
	memset(&cfg, 0, sizeof(cfg));
	cfg.model.vits.model = model;
	cfg.model.vits.tokens = tokens;
	cfg.model.vits.data_dir = dataDir;
	cfg.model.vits.length_scale = 1.0f;
	cfg.model.num_threads = numThreads;
	cfg.model.provider = "cpu";
	return p_CreateOfflineTts(&cfg);
}

static void sherpaDestroyTts(const SherpaOnnxOfflineTts* tts) {
	if (p_DestroyOfflineTts && tts) {
		p_DestroyOfflineTts(tts);
	}
}

static int sherpaSynthToWav(const SherpaOnnxOfflineTts* tts, const char* text, int32_t sid, float speed, const char* outWav) {
	if (!p_Generate || !p_DestroyAudio || !p_WriteWave || !tts) return 0;
	const SherpaOnnxGeneratedAudio* audio = p_Generate(tts, text, sid, speed);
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
	"unicode"
	"unsafe"

	"osm/storage"
)

var (
	reCodeBlock = regexp.MustCompile("(?s)```.*?```")
	reURL       = regexp.MustCompile(`https?://\S+`)
	reBadChars  = regexp.MustCompile(`[^\p{L}\p{N}\s.,!?…:;—–-]`)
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

// --- Настройки озвучки ---

type TTSConfig struct {
	Enabled     bool    `json:"enabled"`          // Вкл/выкл озвучку
	Model       string  `json:"model"`            // Имя папки модели в bin/sherpa/models/
	LengthScale float32 `json:"length_scale"`     // Скорость: 1.0 норма, 0.85 быстрее, 1.15 медленнее
	Volume      float32 `json:"volume,omitempty"` // Громкость: 0.05..1.0 (1.0 = 100%)
	Effect      string  `json:"effect,omitempty"` // Тембр: clean, ai, deep, light, radio
}

func DefaultTTSConfig() TTSConfig {
	return TTSConfig{
		Enabled:     true,
		Model:       "vits-piper-ru_RU-irina-medium",
		LengthScale: 1.0,
		Volume:      1.0,
		Effect:      TTSEffectClean,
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
	c.Effect = normalizeTTSEffect(c.Effect)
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

// ListTTSModels возвращает список установленных папок моделей в bin/sherpa/models.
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

func cleanupStaleTTSWavs(sherpaDir string) {
	if sherpaDir == "" {
		return
	}
	entries, err := os.ReadDir(sherpaDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), "tts_") && strings.HasSuffix(e.Name(), ".wav") {
			_ = os.Remove(filepath.Join(sherpaDir, e.Name()))
		}
	}
}

// --- Движок озвучки sherpa-onnx с пофразовым конвейером ---

type mciCmdReq struct {
	cmd       string
	wantReply bool
	resp      chan error
	reply     chan string
}

type ttsChunk struct {
	wavPath string
	levels  []float32
	durSec  float64
}

type TTSPlayer struct {
	mu            sync.Mutex
	synthMu       sync.Mutex
	mciOnce       sync.Once
	mciCh         chan mciCmdReq
	Config        TTSConfig
	cfgLoaded     bool
	genID         int64
	stopCh        chan struct{}
	playing       bool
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
	prevModel := t.Config.Model
	cfg.Normalize()
	t.Config = cfg
	t.cfgLoaded = true
	path := t.configPath()
	t.mu.Unlock()

	_ = os.MkdirAll(filepath.Dir(path), 0755)
	if raw, err := json.MarshalIndent(cfg, "", "  "); err == nil {
		_ = os.WriteFile(path, raw, 0644)
	}
	if cfg.Model != prevModel && cfg.Enabled {
		t.WarmupAsync()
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
	} else {
		t.WarmupAsync()
	}
	return cfg.Enabled
}

// DeleteModel останавливает озвучку, выгружает модель из памяти и удаляет её папку с диска.
func (t *TTSPlayer) DeleteModel(id string) (nextModel string, err error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return "", fmt.Errorf("пустой ID модели")
	}

	t.Stop()

	t.synthMu.Lock()
	if t.ttsHandle != nil && t.loadedModel == id {
		C.sherpaDestroyTts(t.ttsHandle)
		t.ttsHandle = nil
		t.loadedModel = ""
	}
	err = DeleteTTSModel(id)
	t.synthMu.Unlock()
	if err != nil {
		return t.CurrentConfig().Model, err
	}

	cfg := t.CurrentConfig()
	if cfg.Model == id {
		remaining := ListTTSModels()
		if len(remaining) > 0 {
			cfg.Model = remaining[0]
		} else {
			cfg.Model = ""
		}
		t.ApplyConfig(cfg)
	}
	return cfg.Model, nil
}

// WarmupAsync заранее загружает ONNX-модель в память в фоне, убирая задержку на первом ответе.
func (t *TTSPlayer) WarmupAsync() {
	cfg := t.CurrentConfig()
	go func() {
		sherpaDir := findSherpaDir()
		if sherpaDir == "" {
			return
		}
		cleanupStaleTTSWavs(sherpaDir)
		modelFolder := resolveModelFolder(sherpaDir, cfg.Model)
		if modelFolder == "" {
			return
		}
		t.synthMu.Lock()
		defer t.synthMu.Unlock()
		if _, err := t.ensureEngine(sherpaDir, modelFolder); err != nil {
			fmt.Printf("[TTS] ошибка прогрева (%s): %v\n", modelFolder, err)
		} else {
			fmt.Printf("OSM TTS: модель прогрета -> %s\n", modelFolder)
		}
	}()
}

func (t *TTSPlayer) isGenActive(myID int64) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.genID == myID
}

func (t *TTSPlayer) Stop() {
	t.mu.Lock()
	if t.stopCh != nil {
		close(t.stopCh)
		t.stopCh = nil
	}
	t.genID++
	t.playing = false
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
	defer t.mu.Unlock()
	return t.playing && t.playingMsgIdx == msgIdx
}

func (t *TTSPlayer) IsSpeaking() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.playing
}

func resolveModelFolder(sherpaDir, requested string) string {
	if requested != "" && findOnnxInDir(filepath.Join(sherpaDir, "models", requested)) != "" {
		return requested
	}
	models := ListTTSModels()
	if len(models) == 0 {
		return ""
	}
	return models[0]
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

	threads := runtime.NumCPU()
	if threads > 4 {
		threads = 4
	}
	if threads < 2 {
		threads = 2
	}

	cModel := C.CString(filepath.Join(modelDir, onnxFile))
	cTokens := C.CString(filepath.Join(modelDir, "tokens.txt"))
	cDataDir := C.CString(filepath.Join(modelDir, "espeak-ng-data"))
	defer C.free(unsafe.Pointer(cModel))
	defer C.free(unsafe.Pointer(cTokens))
	defer C.free(unsafe.Pointer(cDataDir))

	handle := C.sherpaCreateTts(cModel, cTokens, cDataDir, C.int(threads))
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
	if t.stopCh != nil {
		close(t.stopCh)
	}
	myStopCh := make(chan struct{})
	t.stopCh = myStopCh
	t.genID++
	myID := t.genID
	t.playing = true
	t.playingMsgIdx = msgIdx
	t.synthesizing = true
	t.envLevels = nil
	t.playStartedAt = time.Time{}
	t.playDurSec = 0
	oldWav := t.tempWav
	t.tempWav = ""
	t.mu.Unlock()

	_ = t.execMCI("stop osm_tts")
	_ = t.execMCI("close osm_tts")
	if oldWav != "" {
		_ = os.Remove(oldWav)
	}

	clean := cleanTextForTTS(text)
	chunks := splitTextForStreamingTTS(clean)
	if len(chunks) == 0 {
		t.finishGen(myID)
		return
	}

	chunkCh := make(chan ttsChunk, 2)

	// 1. Поставщик: синтезирует фразы по очереди, пока предыдущая уже звучит
	go func() {
		defer close(chunkCh)

		t.synthMu.Lock()
		defer t.synthMu.Unlock()

		if !t.isGenActive(myID) {
			return
		}

		sherpaDir := findSherpaDir()
		if sherpaDir == "" {
			fmt.Println("[TTS] не найдена папка bin/sherpa с sherpa-onnx-c-api.dll")
			return
		}
		modelFolder := resolveModelFolder(sherpaDir, cfg.Model)
		if modelFolder == "" {
			fmt.Println("[TTS] не найдены модели в bin/sherpa/models")
			return
		}
		handle, err := t.ensureEngine(sherpaDir, modelFolder)
		if err != nil {
			fmt.Printf("[TTS] ошибка инициализации: %v\n", err)
			return
		}

		baseSpeed := float32(1.0)
		if cfg.LengthScale > 0 {
			baseSpeed = 1.0 / cfg.LengthScale
		}
		// Компенсируем сдвиг высоты, чтобы итоговый темп речи не ускорялся и не замедлялся
		pitch := effectPitchFactor(cfg.Effect)
		synthSpeed := baseSpeed / pitch
		if synthSpeed < 0.45 {
			synthSpeed = 0.45
		} else if synthSpeed > 2.2 {
			synthSpeed = 2.2
		}

		for i, part := range chunks {
			if !t.isGenActive(myID) {
				return
			}
			tmpWav := filepath.Join(sherpaDir, fmt.Sprintf("tts_%d_%d.wav", myID, i))
			cText := C.CString(part)
			cWav := C.CString(tmpWav)
			ok := C.sherpaSynthToWav(handle, cText, 0, C.float(synthSpeed), cWav)
			C.free(unsafe.Pointer(cText))
			C.free(unsafe.Pointer(cWav))

			if ok == 0 {
				_ = os.Remove(tmpWav)
				continue
			}
			if !t.isGenActive(myID) {
				_ = os.Remove(tmpWav)
				return
			}

			processWavFile(tmpWav, cfg.Volume, cfg.Effect)
			levels, durSec := computeWavEnvelope(tmpWav, 25)

			select {
			case chunkCh <- ttsChunk{wavPath: tmpWav, levels: levels, durSec: durSec}:
			case <-myStopCh:
				_ = os.Remove(tmpWav)
				return
			}
		}
	}()

	// 2. Плеер: сразу запускает первую готовую фразу и бесшовно подхватывает следующие
	go func() {
		defer t.finishGen(myID)

		for ch := range chunkCh {
			if !t.isGenActive(myID) {
				_ = os.Remove(ch.wavPath)
				continue
			}

			t.mu.Lock()
			if t.genID != myID {
				t.mu.Unlock()
				_ = os.Remove(ch.wavPath)
				return
			}
			t.tempWav = ch.wavPath
			t.mu.Unlock()

			_ = t.execMCI("close osm_tts")
			if err := t.execMCI(fmt.Sprintf(`open "%s" type waveaudio alias osm_tts`, ch.wavPath)); err != nil {
				fmt.Printf("[TTS] ошибка MCI open: %v\n", err)
				_ = os.Remove(ch.wavPath)
				continue
			}
			if !t.isGenActive(myID) {
				_ = t.execMCI("close osm_tts")
				_ = os.Remove(ch.wavPath)
				return
			}

			if err := t.execMCI("play osm_tts"); err != nil {
				fmt.Printf("[TTS] ошибка MCI play: %v\n", err)
				_ = t.execMCI("close osm_tts")
				_ = os.Remove(ch.wavPath)
				continue
			}

			t.mu.Lock()
			if t.genID != myID {
				t.mu.Unlock()
				_ = t.execMCI("stop osm_tts")
				_ = t.execMCI("close osm_tts")
				_ = os.Remove(ch.wavPath)
				return
			}
			t.synthesizing = false
			t.envLevels = ch.levels
			t.playDurSec = ch.durSec
			t.playStartedAt = time.Now()
			t.mu.Unlock()

			// Ждём завершения фразы или досрочной отмены через Stop()
			waitDeadline := time.Now().Add(time.Duration((ch.durSec + 2.0) * float64(time.Second)))
			ticker := time.NewTicker(30 * time.Millisecond)
			aborted := false
		waitLoop:
			for {
				select {
				case <-myStopCh:
					aborted = true
					break waitLoop
				case <-ticker.C:
					if time.Now().After(waitDeadline) {
						break waitLoop
					}
					mode, err := t.execMCIWithReply("status osm_tts mode", true)
					if err != nil || strings.TrimSpace(mode) != "playing" {
						break waitLoop
					}
				}
			}
			ticker.Stop()

			if !aborted && t.isGenActive(myID) {
				_ = t.execMCI("close osm_tts")
			}
			_ = os.Remove(ch.wavPath)

			t.mu.Lock()
			if t.genID == myID {
				if t.tempWav == ch.wavPath {
					t.tempWav = ""
				}
				t.envLevels = nil
				t.playStartedAt = time.Time{}
				t.playDurSec = 0
			}
			t.mu.Unlock()

			if aborted {
				return
			}
		}
	}()
}

func (t *TTSPlayer) finishGen(myID int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.genID != myID {
		return
	}
	t.playing = false
	t.playingMsgIdx = -1
	t.synthesizing = false
	t.envLevels = nil
	t.playStartedAt = time.Time{}
	t.playDurSec = 0
}

func cleanTextForTTS(s string) string {
	s = reCodeBlock.ReplaceAllString(s, ", код в чате, ")
	s = reURL.ReplaceAllString(s, ", ссылка, ")

	replacer := strings.NewReplacer(
		"\r\n", ". ",
		"\n", ". ",
		"—", ", ",
		"–", ", ",
		" - ", ", ",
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
	if len(runes) > 1400 {
		s = string(runes[:1400])
	}
	return s
}

// splitTextForStreamingTTS делит текст на фразы: первая делается короче для мгновенного старта,
// остальные объединяются в ровные фрагменты по предложениям.
func splitTextForStreamingTTS(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	runes := []rune(s)
	n := len(runes)

	// 1. Разбиваем на предложения (не режем десятичные дроби вроде 1.25)
	var sentences []string
	start := 0
	for i := 0; i < n; i++ {
		r := runes[i]
		isEnd := r == '!' || r == '?' || r == '…'
		if r == '.' {
			if i+1 == n || unicode.IsSpace(runes[i+1]) {
				isEnd = true
			}
		}
		if isEnd {
			for i+1 < n && (runes[i+1] == '.' || runes[i+1] == '!' || runes[i+1] == '?') {
				i++
			}
			part := strings.TrimSpace(string(runes[start : i+1]))
			if part != "" {
				sentences = append(sentences, part)
			}
			start = i + 1
		}
	}
	if start < n {
		if tail := strings.TrimSpace(string(runes[start:])); tail != "" {
			sentences = append(sentences, tail)
		}
	}
	if len(sentences) == 0 {
		return nil
	}

	// 2. Если самое первое предложение длинное — отделяем первую клаузу (35..100 симв.) ради быстрого старта
	firstRunes := []rune(sentences[0])
	if len(firstRunes) > 95 {
		cut := findClauseSplit(firstRunes, 35, 100)
		if cut > 0 && cut < len(firstRunes)-15 {
			head := strings.TrimSpace(string(firstRunes[:cut]))
			rest := strings.TrimSpace(string(firstRunes[cut:]))
			if head != "" && rest != "" {
				sentences = append([]string{head, rest}, sentences[1:]...)
			}
		}
	}

	// 3. Собираем финальные чанки (первый не склеиваем, остальные до ~190 символов)
	var chunks []string
	for idx, sent := range sentences {
		subParts := splitLongSentence(sent, 210)
		for _, p := range subParts {
			if idx == 0 && len(chunks) == 0 {
				chunks = append(chunks, p)
				continue
			}
			if len(chunks) >= 2 {
				last := chunks[len(chunks)-1]
				if len([]rune(last))+len([]rune(p))+1 <= 190 {
					chunks[len(chunks)-1] = last + " " + p
					continue
				}
			}
			chunks = append(chunks, p)
		}
	}
	return chunks
}

func findClauseSplit(runes []rune, minPos, maxPos int) int {
	if maxPos > len(runes) {
		maxPos = len(runes)
	}
	for i := minPos; i < maxPos; i++ {
		if runes[i] == ',' || runes[i] == ':' {
			return i + 1
		}
	}
	for i := maxPos - 1; i >= minPos; i-- {
		if unicode.IsSpace(runes[i]) {
			return i
		}
	}
	return 0
}

func splitLongSentence(sent string, maxRunes int) []string {
	rs := []rune(strings.TrimSpace(sent))
	if len(rs) <= maxRunes {
		if len(rs) == 0 {
			return nil
		}
		return []string{string(rs)}
	}
	var out []string
	for len(rs) > maxRunes {
		cut := findClauseSplit(rs, maxRunes/2, maxRunes)
		if cut <= 0 {
			cut = maxRunes
		}
		if part := strings.TrimSpace(string(rs[:cut])); part != "" {
			out = append(out, part)
		}
		rs = []rune(strings.TrimSpace(string(rs[cut:])))
	}
	if len(rs) > 0 {
		out = append(out, string(rs))
	}
	return out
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
