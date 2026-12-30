package media

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"osm/storage"
)

var (
	winmm              = syscall.NewLazyDLL("winmm.dll")
	procMCISendStringW = winmm.NewProc("mciSendStringW")
	dshowAudioRe       = regexp.MustCompile(`"([^"]+)"\s+\(audio\)`)
)

func mciSend(cmd string) error {
	ptr, err := syscall.UTF16PtrFromString(cmd)
	if err != nil {
		return err
	}
	ret, _, _ := procMCISendStringW.Call(uintptr(unsafe.Pointer(ptr)), 0, 0, 0)
	if ret != 0 {
		return fmt.Errorf("MCI error %d", ret)
	}
	return nil
}

func mciQueryInt(cmd string) int64 {
	ptr, err := syscall.UTF16PtrFromString(cmd)
	if err != nil {
		return 0
	}
	buf := make([]uint16, 64)
	ret, _, _ := procMCISendStringW.Call(
		uintptr(unsafe.Pointer(ptr)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
		0,
	)
	if ret != 0 {
		return 0
	}
	val, _ := strconv.ParseInt(strings.TrimSpace(syscall.UTF16ToString(buf)), 10, 64)
	return val
}

func findFFmpegBin() string {
	candidates := []string{
		filepath.Join("bin", "ffmpeg.exe"),
		"ffmpeg.exe",
	}
	if exePath, err := os.Executable(); err == nil {
		dir := filepath.Dir(exePath)
		candidates = append([]string{
			filepath.Join(dir, "bin", "ffmpeg.exe"),
			filepath.Join(dir, "ffmpeg.exe"),
		}, candidates...)
	}
	for _, p := range candidates {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	if p, err := exec.LookPath("ffmpeg"); err == nil {
		return p
	}
	return ""
}

// ListAudioDevices возвращает список микрофонов Windows через FFmpeg DirectShow
func ListAudioDevices() []string {
	ff := findFFmpegBin()
	if ff == "" {
		return nil
	}
	cmd := exec.Command(ff, "-hide_banner", "-list_devices", "true", "-f", "dshow", "-i", "dummy")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, _ := cmd.CombinedOutput()

	matches := dshowAudioRe.FindAllStringSubmatch(string(out), -1)
	var devices []string
	seen := make(map[string]bool)
	for _, m := range matches {
		if len(m) >= 2 && !seen[m[1]] {
			seen[m[1]] = true
			devices = append(devices, m[1])
		}
	}
	return devices
}

func normalizeAudioExt(ext string) string {
	e := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(ext, ".")))
	switch e {
	case "ogg", "opus":
		return "ogg"
	case "mp3":
		return "mp3"
	case "m4a", "aac":
		return "m4a"
	case "flac":
		return "flac"
	case "wma":
		return "wma"
	default:
		return "ogg"
	}
}

func IsVoiceAudioFile(path, fallbackExt string) bool {
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))
	if ext == "" {
		ext = strings.ToLower(strings.TrimPrefix(fallbackExt, "."))
	}
	switch ext {
	case "ogg", "opus", "wav", "mp3", "m4a", "flac", "aac", "wma":
		return true
	}
	return false
}

func clamp01f(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// --- Корешок настроек голоса (для будущего окна настроек) ---

type VoiceConfig struct {
	Format      string `json:"format"`       // По умолчанию: "ogg"
	BitrateKbps int    `json:"bitrate_kbps"` // 16, 24, 32, 48, 64, 96, 128
	SampleRate  int    `json:"sample_rate"`  // 16000, 22050, 44100, 48000
	Channels    int    `json:"channels"`     // 1 или 2
	InputDevice string `json:"input_device"` // Пусто = автовыбор первого микрофона
	AutoSend    bool   `json:"auto_send"`
}

func DefaultVoiceConfig() VoiceConfig {
	return VoiceConfig{
		Format:      "ogg",
		BitrateKbps: 24,
		SampleRate:  16000,
		Channels:    1,
		InputDevice: "",
		AutoSend:    true,
	}
}

func (cfg *VoiceConfig) Normalize() {
	cfg.Format = normalizeAudioExt(cfg.Format)
	if cfg.BitrateKbps <= 0 {
		if cfg.Format == "ogg" {
			cfg.BitrateKbps = 24
		} else {
			cfg.BitrateKbps = 64
		}
	}
	if cfg.SampleRate <= 0 {
		cfg.SampleRate = 16000
	}
	if cfg.Channels != 1 && cfg.Channels != 2 {
		cfg.Channels = 1
	}
}

func VoiceFormatOptions() []string  { return []string{"ogg", "mp3", "m4a", "flac", "wma"} }
func VoiceBitrateOptions() []int    { return []int{16, 24, 32, 48, 64, 96, 128} }
func VoiceSampleRateOptions() []int { return []int{16000, 22050, 44100, 48000} }

// --- Прямая запись голоса через FFmpeg ---

type VoiceRecorder struct {
	mu        sync.Mutex
	Recording bool
	StartTime time.Time
	Config    VoiceConfig

	outPath      string
	cachedDevice string
	cmd          *exec.Cmd
	stdin        io.WriteCloser
	cfgLoaded    bool
}

func (v *VoiceRecorder) configPath() string {
	return storage.ResolveOSMDataPath("voice_config.json")
}

func (v *VoiceRecorder) ensureConfigLoaded() {
	if v.cfgLoaded {
		v.Config.Normalize()
		return
	}
	v.cfgLoaded = true
	v.Config = DefaultVoiceConfig()
	if raw, err := os.ReadFile(v.configPath()); err == nil {
		var loaded VoiceConfig
		if json.Unmarshal(raw, &loaded) == nil {
			v.Config = loaded
		}
	}
	v.Config.Normalize()
}

func (v *VoiceRecorder) CurrentConfig() VoiceConfig {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.ensureConfigLoaded()
	return v.Config
}

func (v *VoiceRecorder) ApplyConfig(cfg VoiceConfig) {
	v.mu.Lock()
	defer v.mu.Unlock()
	cfg.Normalize()
	v.Config = cfg
	v.cfgLoaded = true
	v.cachedDevice = ""
	path := v.configPath()
	_ = os.MkdirAll(filepath.Dir(path), 0755)
	if raw, err := json.MarshalIndent(v.Config, "", "  "); err == nil {
		_ = os.WriteFile(path, raw, 0644)
	}
}

func (v *VoiceRecorder) resolveInputDevice() (string, error) {
	if dev := strings.TrimSpace(v.Config.InputDevice); dev != "" {
		return dev, nil
	}
	if v.cachedDevice != "" {
		return v.cachedDevice, nil
	}
	devs := ListAudioDevices()
	if len(devs) == 0 {
		return "", fmt.Errorf("микрофон не найден через FFmpeg (dshow)")
	}
	v.cachedDevice = devs[0]
	return v.cachedDevice, nil
}

func (v *VoiceRecorder) Start() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.Recording {
		return nil
	}
	v.ensureConfigLoaded()

	ff := findFFmpegBin()
	if ff == "" {
		return fmt.Errorf("не найден bin/ffmpeg.exe")
	}
	dev, err := v.resolveInputDevice()
	if err != nil {
		return err
	}

	dir := storage.ResolveOSMDataPath("voice_msgs")
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}

	cfg := v.Config
	v.outPath = filepath.Join(dir, fmt.Sprintf("voice_%d.%s", time.Now().UnixNano(), cfg.Format))

	args := []string{
		"-hide_banner", "-loglevel", "error",
		"-f", "dshow",
		"-i", "audio=" + dev,
		"-ac", strconv.Itoa(cfg.Channels),
		"-ar", strconv.Itoa(cfg.SampleRate),
	}
	switch cfg.Format {
	case "ogg":
		args = append(args, "-c:a", "libopus", "-b:a", fmt.Sprintf("%dk", cfg.BitrateKbps), "-application", "voip")
	case "mp3":
		args = append(args, "-c:a", "libmp3lame", "-b:a", fmt.Sprintf("%dk", cfg.BitrateKbps))
	case "m4a", "aac":
		args = append(args, "-c:a", "aac", "-b:a", fmt.Sprintf("%dk", cfg.BitrateKbps))
	case "flac":
		args = append(args, "-c:a", "flac")
	case "wma":
		args = append(args, "-c:a", "wmav2", "-b:a", fmt.Sprintf("%dk", cfg.BitrateKbps))
	}
	args = append(args, "-y", v.outPath)

	cmd := exec.Command(ff, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return fmt.Errorf("не удалось запустить FFmpeg: %w", err)
	}

	v.cmd = cmd
	v.stdin = stdin
	v.Recording = true
	v.StartTime = time.Now()
	return nil
}

func (v *VoiceRecorder) Stop() (string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if !v.Recording {
		return "", nil
	}
	v.Recording = false

	if v.cmd != nil {
		if v.stdin != nil {
			_, _ = v.stdin.Write([]byte("q\n"))
			_ = v.stdin.Close()
		}
		done := make(chan error, 1)
		go func() { done <- v.cmd.Wait() }()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			if v.cmd.Process != nil {
				_ = v.cmd.Process.Kill()
			}
			<-done
		}
		v.cmd = nil
		v.stdin = nil
	}

	info, err := os.Stat(v.outPath)
	if err != nil || info.Size() < 128 {
		_ = os.Remove(v.outPath)
		return "", fmt.Errorf("запись пустая или слишком короткая")
	}
	return v.outPath, nil
}

// --- Плеер голосовых сообщений в чате ---

type VoicePlayer struct {
	PlayingPath string
	Paused      bool
	tempWavPath string
	durationMs  int64
}

func (p *VoicePlayer) Stop() {
	_ = mciSend("stop osm_play")
	_ = mciSend("close osm_play")
	if p.tempWavPath != "" {
		_ = os.Remove(p.tempWavPath)
		p.tempWavPath = ""
	}
	p.PlayingPath = ""
	p.Paused = false
	p.durationMs = 0
}

func (p *VoicePlayer) Toggle(path string) {
	if path == "" {
		return
	}
	if strings.EqualFold(p.PlayingPath, path) {
		if p.Paused {
			if err := mciSend("resume osm_play"); err == nil {
				p.Paused = false
			}
		} else {
			if err := mciSend("pause osm_play"); err == nil {
				p.Paused = true
			}
		}
		return
	}

	p.Stop()

	playFile := path
	if !strings.EqualFold(filepath.Ext(path), ".wav") {
		ff := findFFmpegBin()
		if ff == "" {
			return
		}
		tmp := filepath.Join(os.TempDir(), fmt.Sprintf("osm_play_%d.wav", time.Now().UnixNano()))
		cmd := exec.Command(ff, "-hide_banner", "-loglevel", "error", "-i", path, "-ac", "1", "-ar", "22050", "-y", tmp)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		if err := cmd.Run(); err != nil {
			return
		}
		playFile = tmp
		p.tempWavPath = tmp
	}

	_ = mciSend("close osm_play")
	if err := mciSend(fmt.Sprintf(`open "%s" type waveaudio alias osm_play`, playFile)); err != nil {
		p.Stop()
		return
	}
	_ = mciSend("set osm_play time format ms")
	p.durationMs = mciQueryInt("status osm_play length")
	if err := mciSend("play osm_play"); err != nil {
		p.Stop()
		return
	}
	p.PlayingPath = path
	p.Paused = false
}

func (p *VoicePlayer) Progress(path string) (progress float32, totalSec int, active bool, paused bool) {
	if path == "" || !strings.EqualFold(p.PlayingPath, path) {
		return 0, 0, false, false
	}
	pos := mciQueryInt("status osm_play position")
	dur := p.durationMs
	if dur <= 0 {
		dur = mciQueryInt("status osm_play length")
		p.durationMs = dur
	}
	if dur > 0 && pos >= dur && !p.Paused {
		p.Stop()
		return 0, int(dur / 1000), false, false
	}
	if dur > 0 {
		progress = clamp01f(float32(pos) / float32(dur))
	}
	return progress, int(dur / 1000), true, p.Paused
}

func (p *VoicePlayer) Seek(path string, ratio float32) {
	if path == "" {
		return
	}
	ratio = clamp01f(ratio)
	if !strings.EqualFold(p.PlayingPath, path) {
		p.Toggle(path)
	}
	if p.durationMs <= 0 {
		p.durationMs = mciQueryInt("status osm_play length")
	}
	if p.durationMs <= 0 {
		return
	}
	targetMs := int64(float32(p.durationMs) * ratio)
	if p.Paused {
		_ = mciSend(fmt.Sprintf("seek osm_play to %d", targetMs))
	} else {
		_ = mciSend(fmt.Sprintf("play osm_play from %d", targetMs))
	}
}
