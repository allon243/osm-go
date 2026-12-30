package ui

import (
	"encoding/json"
	"fmt"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	rl "github.com/gen2brain/raylib-go/raylib"
	"github.com/go-ole/go-ole"
	"github.com/shirou/gopsutil/v3/cpu"
	"github.com/shirou/gopsutil/v3/disk"
	"github.com/shirou/gopsutil/v3/host"
	"github.com/shirou/gopsutil/v3/mem"
	"github.com/shirou/gopsutil/v3/net"
	"github.com/shirou/gopsutil/v3/process"
)

const (
	monSortCPU = iota
	monSortGPU
	monSortIGPU
	monSortVRAM
	monSortRAM

	monHistCap = 60 // ~60 секунд живых спарклайнов (шаг 1 сек)
)

type DiskInfo struct {
	Label   string // "C:" / "D:"
	FreeGB  float64
	TotalGB float64
	UsedPct float64
}

type ProcessInfo struct {
	PID         int32
	Name        string // Системное имя (msedge.exe)
	DisplayName string // Название из Диспетчера задач (Microsoft Edge)
	RAMMB       float64
	CPUPerc     float64
	GPUPerc     float64
	IGPUPerc    float64
	VRAMMB      float64
}

type ProcessGroup struct {
	Key           string
	Name          string
	DisplayName   string
	TotalRAMMB    float64
	TotalCPUPerc  float64
	TotalGPUPerc  float64
	TotalIGPUPerc float64
	TotalVRAMMB   float64
	Pinned        bool
	Items         []ProcessInfo
}

type cachedProc struct {
	proc        *process.Process
	name        string
	displayName string
	prevTicks   uint64
	hasTicks    bool
	prevSample  time.Time
}

type MonitorModule struct {
	Font rl.Font

	mu         sync.RWMutex
	cpuPerc    float64
	ramPerc    float64
	ramUsedGB  float64
	ramTotalGB float64
	thermal    ThermalSnapshot
	gpuSnap    gpuTotalSnapshot
	gpuProcs   map[int32]gpuProcStat
	procs      []ProcessInfo

	// История для мини-спарклайнов (~60 сек)
	cpuHist  []float32
	gpuHist  []float32
	vramHist []float32
	ramHist  []float32

	// Диски, сеть, аптайм, батарея
	disks          []DiskInfo
	netDownBps     float64
	netUpBps       float64
	netPeakDownBps float64
	netHasSample   bool
	uptimeSec      uint64
	battery        BatteryStatus

	// Порог тревоги
	alertLevel    int // 0 = норма, 1 = внимание (янтарный), 2 = тревога (красный)
	alertReason   string
	critStreak    int
	lastAlertFire time.Time

	sortMode        int
	sortModeAtomic  atomic.Int32
	lastDrawNano    atomic.Int64
	lastHubVisNano  atomic.Int64
	needPDHFallback atomic.Bool

	// Закреплённые процессы и перетаскивание порядка (только главный поток UI)
	pinnedKeys   []string
	pinsPath     string
	pinPressKey  string
	pinPressY    float32
	pinPressName string
	pinDragging  bool
	pinDropIdx   int

	// Поиск / фильтр процессов (только главный поток UI)
	searchOpen    bool
	searchFocused bool
	searchInput   *TextInput

	expandedKey string
	expandAnim  map[string]float32
	scrollY     float32
	scrollDrag  bool
	scrollGrabY float32
	scrollHover bool

	refreshCh        chan struct{}
	fastRefreshCh    chan struct{}
	thermalRefreshCh chan struct{}
	gpuRefreshCh     chan struct{}
	metaRefreshCh    chan struct{}
	refreshSpin      float32 // 1..0 плавный оборот стрелок на 360°

	confirmPID   int32
	confirmGroup string
	confirmUntil float64
	statusText   string
	statusUntil  float64

	running atomic.Bool

	OnAskProcess    func(procLabel string)
	OnAnalyzeSystem func(report string)
	OnAlert         func(reason string)
	OnTick          func(cpuPerc float64)
}

func NewMonitorModule(font rl.Font) *MonitorModule {
	m := &MonitorModule{
		Font:             font,
		sortMode:         monSortCPU,
		gpuProcs:         make(map[int32]gpuProcStat),
		cpuHist:          make([]float32, 0, monHistCap),
		gpuHist:          make([]float32, 0, monHistCap),
		vramHist:         make([]float32, 0, monHistCap),
		ramHist:          make([]float32, 0, monHistCap),
		pinsPath:         resolveOSMDataPath("monitor_pins.json"),
		pinDropIdx:       -1,
		searchInput:      NewTextInput(),
		expandAnim:       make(map[string]float32),
		refreshCh:        make(chan struct{}, 1),
		fastRefreshCh:    make(chan struct{}, 1),
		thermalRefreshCh: make(chan struct{}, 1),
		gpuRefreshCh:     make(chan struct{}, 1),
		metaRefreshCh:    make(chan struct{}, 1),
	}
	m.sortModeAtomic.Store(monSortCPU)
	m.loadPins()
	m.Start()
	return m
}

func (m *MonitorModule) Start() {
	if m.running.Swap(true) {
		return
	}
	go m.pollFastLoop()
	go m.pollProcessLoop()
	go m.pollThermalLoop()
	go m.pollGPULoop()
	go m.pollMetaLoop()
}

func (m *MonitorModule) Stop() {
	m.running.Store(false)
}

func (m *MonitorModule) Unfocus() {
	m.scrollDrag = false
	m.searchFocused = false
	m.pinPressKey = ""
	m.pinDragging = false
	m.pinDropIdx = -1
}

func (m *MonitorModule) IsInteracting() bool {
	return m.scrollDrag || m.searchInput.IsDragging() || m.pinPressKey != ""
}

// --- Сохранение и управление закреплёнными процессами ---

func (m *MonitorModule) loadPins() {
	raw, err := os.ReadFile(m.pinsPath)
	if err != nil {
		return
	}
	var keys []string
	if json.Unmarshal(raw, &keys) != nil {
		return
	}
	seen := make(map[string]bool, len(keys))
	clean := make([]string, 0, len(keys))
	for _, k := range keys {
		low := strings.ToLower(strings.TrimSpace(k))
		if low != "" && !seen[low] {
			seen[low] = true
			clean = append(clean, low)
		}
	}
	m.pinnedKeys = clean
}

func (m *MonitorModule) savePins() {
	if m.pinsPath == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(m.pinsPath), 0755); err != nil {
		return
	}
	if raw, err := json.MarshalIndent(m.pinnedKeys, "", "  "); err == nil {
		_ = os.WriteFile(m.pinsPath, raw, 0644)
	}
}

func (m *MonitorModule) addPin(key, displayName string) {
	low := strings.ToLower(strings.TrimSpace(key))
	if low == "" {
		return
	}
	for _, k := range m.pinnedKeys {
		if k == low {
			return
		}
	}
	m.pinnedKeys = append(m.pinnedKeys, low)
	m.savePins()
	m.setStatus("Закреплено: "+truncateRunes(displayName, 16), 1.8)
}

func (m *MonitorModule) removePin(key, displayName string) {
	low := strings.ToLower(strings.TrimSpace(key))
	next := make([]string, 0, len(m.pinnedKeys))
	removed := false
	for _, k := range m.pinnedKeys {
		if k == low {
			removed = true
			continue
		}
		next = append(next, k)
	}
	if !removed {
		return
	}
	m.pinnedKeys = next
	m.savePins()
	m.setStatus("Откреплено: "+truncateRunes(displayName, 16), 1.8)
}

func (m *MonitorModule) reorderPinned(fromKey string, visiblePinned []string, dropIdx int) {
	fromVis := -1
	for i, k := range visiblePinned {
		if k == fromKey {
			fromVis = i
			break
		}
	}
	if fromVis < 0 || dropIdx < 0 || dropIdx > len(visiblePinned) {
		return
	}
	if dropIdx == fromVis || dropIdx == fromVis+1 {
		return
	}

	without := make([]string, 0, len(m.pinnedKeys))
	for _, k := range m.pinnedKeys {
		if k != fromKey {
			without = append(without, k)
		}
	}

	insertAt := len(without)
	if dropIdx < len(visiblePinned) {
		targetKey := visiblePinned[dropIdx]
		for i, k := range without {
			if k == targetKey {
				insertAt = i
				break
			}
		}
	} else if len(visiblePinned) > 0 {
		lastVis := visiblePinned[len(visiblePinned)-1]
		for i, k := range without {
			if k == lastVis {
				insertAt = i + 1
				break
			}
		}
	}

	next := make([]string, 0, len(without)+1)
	next = append(next, without[:insertAt]...)
	next = append(next, fromKey)
	next = append(next, without[insertAt:]...)

	m.pinnedKeys = next
	m.savePins()
	m.setStatus("Порядок закреплённых обновлён", 1.8)
}

func (m *MonitorModule) Summary() (cpuPerc, ramPerc float64) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.cpuPerc, m.ramPerc
}

func (m *MonitorModule) AlertState() (active bool, reason string, level int) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.alertLevel >= 1, m.alertReason, m.alertLevel
}

func (m *MonitorModule) ThermalSummary() ThermalSnapshot {
	now := time.Now().UnixNano()
	prev := m.lastHubVisNano.Swap(now)
	if prev == 0 || now-prev > int64(3*time.Second) {
		select {
		case m.thermalRefreshCh <- struct{}{}:
		default:
		}
		select {
		case m.metaRefreshCh <- struct{}{}:
		default:
		}
	}

	m.mu.RLock()
	th := m.thermal
	gs := m.gpuSnap
	m.mu.RUnlock()

	return mergeThermalWithPDH(th, gs, now)
}

func mergeThermalWithPDH(th ThermalSnapshot, gs gpuTotalSnapshot, now int64) ThermalSnapshot {
	freshPDH := gs.HasPDH && gs.UpdatedNano > 0 && now-gs.UpdatedNano <= int64(10*time.Second)
	if !th.HasGPULoad && freshPDH && gs.HasDGPUAdapter {
		th.GPULoad = gs.DGPULoad
		th.HasGPULoad = true
	}
	if th.GPUName == "" && gs.DGPUName != "" {
		th.GPUName = gs.DGPUName
	}
	if th.GPUMemTotalGB <= 0 && gs.VRAMTotalGB > 0 {
		th.GPUMemTotalGB = gs.VRAMTotalGB
		if freshPDH {
			th.GPUMemUsedGB = gs.VRAMUsedGB
		}
	}
	if freshPDH && gs.HasIGPUAdapter {
		th.IGPULoad = gs.IGPULoad
		th.HasIGPULoad = true
	}
	if th.IGPUName == "" && gs.IGPUName != "" {
		th.IGPUName = gs.IGPUName
	}
	return th
}

func (m *MonitorModule) wakeGPULoop() {
	select {
	case m.gpuRefreshCh <- struct{}{}:
	default:
	}
}

func (m *MonitorModule) setSortMode(mode int) {
	if m.sortMode == mode {
		return
	}
	m.sortMode = mode
	m.sortModeAtomic.Store(int32(mode))
	if mode == monSortGPU || mode == monSortIGPU || mode == monSortVRAM {
		m.wakeGPULoop()
	}
}

// ForceRefresh немедленно запускает пересчёт всех показателей МОН
func (m *MonitorModule) ForceRefresh() {
	m.refreshSpin = 1.0
	select {
	case m.refreshCh <- struct{}{}:
	default:
	}
	select {
	case m.fastRefreshCh <- struct{}{}:
	default:
	}
	select {
	case m.thermalRefreshCh <- struct{}{}:
	default:
	}
	select {
	case m.metaRefreshCh <- struct{}{}:
	default:
	}
	m.wakeGPULoop()
	m.setStatus("Обновлено "+time.Now().Format("15:04:05"), 1.8)
}

func (m *MonitorModule) isMonScreenActive() bool {
	last := m.lastDrawNano.Load()
	return last > 0 && time.Now().UnixNano()-last <= int64(1800*time.Millisecond)
}

func (m *MonitorModule) isHubRecentlyVisible() bool {
	last := m.lastHubVisNano.Load()
	return last > 0 && time.Now().UnixNano()-last <= int64(3*time.Second)
}

func appendHist(dst []float32, val float32, maxLen int) []float32 {
	if val < 0 {
		val = 0
	} else if val > 100 {
		val = 100
	}
	dst = append(dst, val)
	if len(dst) > maxLen {
		copy(dst, dst[len(dst)-maxLen:])
		dst = dst[:maxLen]
	}
	return dst
}

// evalAlertsLocked рассчитывает текущий уровень нагрева/памяти. Вызывать под m.mu.Lock().
func (m *MonitorModule) evalAlertsLocked(nowNano int64) (fireReason string) {
	th := mergeThermalWithPDH(m.thermal, m.gpuSnap, nowNano)
	vramPerc := 0.0
	if th.GPUMemTotalGB > 0 {
		vramPerc = (th.GPUMemUsedGB / th.GPUMemTotalGB) * 100.0
	}

	rawLvl := 0
	reason := ""
	setCandidate := func(lvl int, msg string) {
		if lvl > rawLvl {
			rawLvl = lvl
			reason = msg
		}
	}

	if th.HasCPUTemp {
		switch {
		case th.CPUTempC >= 85:
			setCandidate(2, fmt.Sprintf("Перегрев ЦП %.0f°C", math.Round(th.CPUTempC)))
		case th.CPUTempC >= 75:
			setCandidate(1, fmt.Sprintf("ЦП %.0f°C", math.Round(th.CPUTempC)))
		}
	}
	if th.HasGPUTemp {
		switch {
		case th.GPUTempC >= 85:
			setCandidate(2, fmt.Sprintf("Перегрев GPU %.0f°C", math.Round(th.GPUTempC)))
		case th.GPUTempC >= 75:
			setCandidate(1, fmt.Sprintf("GPU %.0f°C", math.Round(th.GPUTempC)))
		}
	}
	if m.ramPerc >= 92 {
		setCandidate(2, fmt.Sprintf("ОЗУ %.0f%%!", m.ramPerc))
	} else if m.ramPerc >= 85 {
		setCandidate(1, fmt.Sprintf("ОЗУ %.0f%%", m.ramPerc))
	}
	if vramPerc >= 92 {
		setCandidate(2, fmt.Sprintf("VRAM %.0f%%!", vramPerc))
	} else if vramPerc >= 85 {
		setCandidate(1, fmt.Sprintf("VRAM %.0f%%", vramPerc))
	}

	if rawLvl >= 2 {
		m.critStreak++
		if m.critStreak >= 2 {
			m.alertLevel = 2
			m.alertReason = reason
			if time.Since(m.lastAlertFire) >= 6*time.Second {
				m.lastAlertFire = time.Now()
				return reason
			}
		} else {
			m.alertLevel = 1
			m.alertReason = reason
		}
		return ""
	}

	m.critStreak = 0
	m.alertLevel = rawLvl
	m.alertReason = reason
	return ""
}

// pollFastLoop обновляет общие CPU/RAM и наполняет буферы спарклайнов каждую секунду
func (m *MonitorModule) pollFastLoop() {
	sample := func(dur time.Duration) {
		cpuVal := 0.0
		if vals, err := cpu.Percent(dur, false); err == nil && len(vals) > 0 {
			cpuVal = vals[0]
		}
		ramPerc, ramUsedGB, ramTotalGB := 0.0, 0.0, 0.0
		if vm, err := mem.VirtualMemory(); err == nil {
			ramPerc = vm.UsedPercent
			ramUsedGB = float64(vm.Used) / (1024 * 1024 * 1024)
			ramTotalGB = float64(vm.Total) / (1024 * 1024 * 1024)
		}

		nowNano := time.Now().UnixNano()
		m.mu.Lock()
		m.cpuPerc = cpuVal
		m.ramPerc = ramPerc
		m.ramUsedGB = ramUsedGB
		m.ramTotalGB = ramTotalGB

		th := mergeThermalWithPDH(m.thermal, m.gpuSnap, nowNano)
		gpuVal := 0.0
		if th.HasGPULoad {
			gpuVal = th.GPULoad
		}
		vramVal := 0.0
		if th.GPUMemTotalGB > 0 {
			vramVal = (th.GPUMemUsedGB / th.GPUMemTotalGB) * 100.0
		}
		m.cpuHist = appendHist(m.cpuHist, float32(cpuVal), monHistCap)
		m.gpuHist = appendHist(m.gpuHist, float32(gpuVal), monHistCap)
		m.vramHist = appendHist(m.vramHist, float32(vramVal), monHistCap)
		m.ramHist = appendHist(m.ramHist, float32(ramPerc), monHistCap)

		fireReason := m.evalAlertsLocked(nowNano)
		m.mu.Unlock()

		if fireReason != "" && m.OnAlert != nil {
			m.OnAlert(fireReason)
		}
		if m.OnTick != nil {
			m.OnTick(cpuVal)
		}
	}

	sample(300 * time.Millisecond)

	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	for m.running.Load() {
		select {
		case <-ticker.C:
			sample(500 * time.Millisecond)
		case <-m.fastRefreshCh:
			sample(200 * time.Millisecond)
		}
	}
}

// pollThermalLoop читает температуры ЦП и GPU (NVML + WMI).
// nvidia-smi запускается ТОЛЬКО если NVML не загрузился (код 999 на живом NVML передаётся в PDH без пробуждения GPU).
func (m *MonitorModule) pollThermalLoop() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	comOK := false
	if err := ole.CoInitializeEx(0, ole.COINIT_MULTITHREADED); err == nil {
		comOK = true
		defer ole.CoUninitialize()
	}

	nvml := newNVMLReader()
	defer nvml.Close()

	var wmiReader *wmiThermalReader
	if comOK {
		wmiReader = newWMIThermalReader()
		defer wmiReader.Close()
	}

	smiFails := 0

	sample := func() {
		var snap ThermalSnapshot

		gotTemp, gotLoad := nvml.Read(&snap)
		if !nvml.IsReady() && (!gotTemp || !gotLoad) && smiFails < 3 {
			sTemp, sLoad := readNvidiaSMIFallback(&snap)
			if sTemp {
				gotTemp = true
			}
			if sLoad {
				gotLoad = true
				smiFails = 0
			} else if !gotLoad {
				smiFails++
			}
		}

		if wmiReader != nil {
			wmiReader.Read(&snap, !gotTemp || !gotLoad)
		}

		needPDH := !snap.HasGPULoad
		prevNeed := m.needPDHFallback.Swap(needPDH)
		if needPDH && !prevNeed && m.isMonScreenActive() {
			m.wakeGPULoop()
		}

		nowNano := time.Now().UnixNano()
		m.mu.Lock()
		m.thermal = snap
		fireReason := m.evalAlertsLocked(nowNano)
		m.mu.Unlock()

		if fireReason != "" && m.OnAlert != nil {
			m.OnAlert(fireReason)
		}
	}

	sample()

	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	for m.running.Load() {
		select {
		case <-ticker.C:
			if m.isHubRecentlyVisible() {
				sample()
			}
		case <-m.thermalRefreshCh:
			smiFails = 0
			sample()
		}
	}
}

// pollMetaLoop собирает диски (раз в 30 сек), сеть (раз в 2 сек при открытом хабе), аптайм и батарею.
func (m *MonitorModule) pollMetaLoop() {
	var (
		prevRx   uint64
		prevTx   uint64
		prevNetT time.Time
		lastDisk time.Time
	)

	readNetTotals := func() (rx, tx uint64, ok bool) {
		list, err := net.IOCounters(true)
		if err != nil {
			return 0, 0, false
		}
		for _, st := range list {
			nm := strings.ToLower(st.Name)
			if strings.Contains(nm, "loopback") || strings.Contains(nm, "pseudo") {
				continue
			}
			rx += st.BytesRecv
			tx += st.BytesSent
		}
		return rx, tx, true
	}

	sampleDisks := func() {
		parts, err := disk.Partitions(false)
		if err != nil {
			return
		}
		seen := make(map[string]bool)
		var out []DiskInfo
		const gb = 1024.0 * 1024.0 * 1024.0

		for _, p := range parts {
			mp := strings.TrimSpace(p.Mountpoint)
			if mp == "" {
				continue
			}
			lbl := strings.ToUpper(strings.TrimRight(mp, `\/`))
			if lbl == "" || seen[lbl] {
				continue
			}
			u, err := disk.Usage(lbl + `\`)
			if err != nil || u == nil || u.Total == 0 {
				continue
			}
			seen[lbl] = true
			out = append(out, DiskInfo{
				Label:   lbl,
				FreeGB:  float64(u.Free) / gb,
				TotalGB: float64(u.Total) / gb,
				UsedPct: u.UsedPercent,
			})
		}

		sort.Slice(out, func(i, j int) bool {
			return out[i].Label < out[j].Label
		})

		m.mu.Lock()
		m.disks = out
		m.mu.Unlock()
	}

	sampleNetAndSys := func(forceDisk bool) {
		now := time.Now()
		rx, tx, netOK := readNetTotals()
		var downBps, upBps float64
		hasRate := false
		if netOK {
			if !prevNetT.IsZero() {
				dt := now.Sub(prevNetT).Seconds()
				if dt >= 0.4 && rx >= prevRx && tx >= prevTx {
					downBps = float64(rx-prevRx) / dt
					upBps = float64(tx-prevTx) / dt
					hasRate = true
				}
			}
			prevRx = rx
			prevTx = tx
			prevNetT = now
		}

		up, _ := host.Uptime()
		bat := GetBatteryStatusWin()

		m.mu.Lock()
		if hasRate {
			m.netDownBps = downBps
			m.netUpBps = upBps
			m.netHasSample = true
			if downBps > m.netPeakDownBps {
				m.netPeakDownBps = downBps
			}
		}
		if up > 0 {
			m.uptimeSec = up
		}
		m.battery = bat
		m.mu.Unlock()

		if forceDisk || lastDisk.IsZero() || now.Sub(lastDisk) >= 30*time.Second {
			lastDisk = now
			sampleDisks()
		}
	}

	sampleNetAndSys(true)

	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	for m.running.Load() {
		select {
		case <-ticker.C:
			if m.isHubRecentlyVisible() {
				sampleNetAndSys(false)
			} else {
				prevNetT = time.Time{}
			}
		case <-m.metaRefreshCh:
			sampleNetAndSys(true)
		}
	}
}

// pollGPULoop — умный опрос Windows PDH для dGPU, iGPU и VRAM.
// Работает ТОЛЬКО пока открыт экран МОН и либо выбран режим GPU/iGPU/VRAM, либо NVML не отдал % загрузки GPU.
func (m *MonitorModule) pollGPULoop() {
	var reader *pdhGPUReader
	defer func() {
		if reader != nil {
			reader.Close()
		}
	}()

	wasPaused := true
	var lastInitFail time.Time

	shouldRun := func() bool {
		if !m.isMonScreenActive() {
			return false
		}
		mode := int(m.sortModeAtomic.Load())
		if mode == monSortGPU || mode == monSortIGPU || mode == monSortVRAM {
			return true
		}
		return m.needPDHFallback.Load()
	}

	interruptibleSleep := func(d time.Duration) {
		timer := time.NewTimer(d)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-m.gpuRefreshCh:
		}
	}

	for m.running.Load() {
		if !shouldRun() {
			wasPaused = true
			interruptibleSleep(750 * time.Millisecond)
			continue
		}

		if reader == nil {
			if !lastInitFail.IsZero() && time.Since(lastInitFail) < 10*time.Second {
				interruptibleSleep(1 * time.Second)
				continue
			}
			reader = newPDHGPUReader()
			if !reader.IsReady() {
				reader.Close()
				reader = nil
				lastInitFail = time.Now()
				interruptibleSleep(2 * time.Second)
				continue
			}
		}

		if wasPaused {
			wasPaused = false
			if reader.CollectBaseline() {
				time.Sleep(400 * time.Millisecond)
				if !m.running.Load() {
					return
				}
			}
		}

		procs, snap, ok := reader.Collect()
		if ok {
			snap.UpdatedNano = time.Now().UnixNano()
			m.mu.Lock()
			m.gpuProcs = procs
			m.gpuSnap = snap
			fireReason := m.evalAlertsLocked(snap.UpdatedNano)
			m.mu.Unlock()

			if fireReason != "" && m.OnAlert != nil {
				m.OnAlert(fireReason)
			}
		}

		interruptibleSleep(2 * time.Second)
	}
}

// pollProcessLoop каждую секунду (или сразу по кнопке) читает Private Working Set и CPU% процессов
func (m *MonitorModule) pollProcessLoop() {
	procCache := make(map[int32]*cachedProc)
	descCache := make(map[string]string)
	numCPU := float64(runtime.NumCPU())
	if numCPU < 1 {
		numCPU = 1
	}

	scanOnce := func() {
		now := time.Now()
		var list []ProcessInfo

		if plist, err := process.Processes(); err == nil {
			seen := make(map[int32]bool, len(plist))
			for _, p := range plist {
				if p.Pid == 0 || p.Pid == 4 {
					continue
				}
				seen[p.Pid] = true

				entry, ok := procCache[p.Pid]
				if !ok {
					name, err := p.Name()
					if err != nil || name == "" {
						continue
					}
					desc := ""
					if exePath, err := p.Exe(); err == nil && exePath != "" {
						if d, cached := descCache[exePath]; cached {
							desc = d
						} else {
							desc = GetExeDescription(exePath)
							descCache[exePath] = desc
						}
					}
					entry = &cachedProc{
						proc:        p,
						name:        name,
						displayName: desc,
					}
					procCache[p.Pid] = entry
				}

				ramMB := 0.0
				cpuPerc := 0.0

				if privMB, ticks, winOK := GetProcessMetricsWin(p.Pid); winOK {
					ramMB = privMB
					if entry.hasTicks {
						elapsedTicks := float64(now.Sub(entry.prevSample).Nanoseconds()) / 100.0
						if elapsedTicks > 1000 && ticks >= entry.prevTicks {
							delta := float64(ticks - entry.prevTicks)
							cpuPerc = (delta / elapsedTicks / numCPU) * 100.0
						}
					}
					entry.prevTicks = ticks
					entry.prevSample = now
					entry.hasTicks = true
				} else {
					if mi, err := entry.proc.MemoryInfo(); err == nil && mi != nil {
						ramMB = float64(mi.RSS) / (1024 * 1024)
					}
					if c, err := entry.proc.CPUPercent(); err == nil {
						cpuPerc = c / numCPU
					}
				}

				if cpuPerc < 0 {
					cpuPerc = 0
				} else if cpuPerc > 100 {
					cpuPerc = 100
				}

				list = append(list, ProcessInfo{
					PID:         p.Pid,
					Name:        entry.name,
					DisplayName: entry.displayName,
					RAMMB:       ramMB,
					CPUPerc:     cpuPerc,
				})
			}

			for pid := range procCache {
				if !seen[pid] {
					delete(procCache, pid)
				}
			}
		}

		m.mu.Lock()
		m.procs = list
		m.mu.Unlock()
	}

	scanOnce()
	time.Sleep(350 * time.Millisecond)
	scanOnce()

	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	for m.running.Load() {
		select {
		case <-ticker.C:
			scanOnce()
		case <-m.refreshCh:
			scanOnce()
		}
	}
}

func (m *MonitorModule) topGroups(limit int, filter string) []ProcessGroup {
	m.mu.RLock()
	cp := make([]ProcessInfo, len(m.procs))
	copy(cp, m.procs)
	gmap := m.gpuProcs
	for i := range cp {
		if gp, ok := gmap[cp[i].PID]; ok {
			cp[i].GPUPerc = gp.DGPU
			cp[i].IGPUPerc = gp.IGPU
			cp[i].VRAMMB = gp.VRAMMB
		}
	}
	m.mu.RUnlock()

	q := strings.ToLower(strings.TrimSpace(filter))
	pinOrder := make(map[string]int, len(m.pinnedKeys))
	for i, k := range m.pinnedKeys {
		pinOrder[k] = i
	}

	byKey := make(map[string]*ProcessGroup)
	for _, p := range cp {
		key := strings.ToLower(p.Name)
		g, ok := byKey[key]
		if !ok {
			_, isPin := pinOrder[key]
			g = &ProcessGroup{
				Key:         key,
				Name:        p.Name,
				DisplayName: p.DisplayName,
				Pinned:      isPin,
			}
			byKey[key] = g
		}
		if g.DisplayName == "" && p.DisplayName != "" {
			g.DisplayName = p.DisplayName
		}
		g.TotalRAMMB += p.RAMMB
		g.TotalCPUPerc += p.CPUPerc
		g.TotalGPUPerc += p.GPUPerc
		g.TotalIGPUPerc += p.IGPUPerc
		g.TotalVRAMMB += p.VRAMMB
		g.Items = append(g.Items, p)
	}

	mode := m.sortMode
	pinnedGroups := make([]ProcessGroup, 0, len(m.pinnedKeys))
	normalGroups := make([]ProcessGroup, 0, len(byKey))

	for _, g := range byKey {
		if q != "" {
			matched := strings.Contains(strings.ToLower(g.Name), q) ||
				strings.Contains(strings.ToLower(g.DisplayName), q)
			if !matched {
				for _, it := range g.Items {
					if strings.Contains(fmt.Sprint(it.PID), q) {
						matched = true
						break
					}
				}
			}
			if !matched {
				continue
			}
		}

		if g.TotalCPUPerc > 100 {
			g.TotalCPUPerc = 100
		}
		if g.TotalGPUPerc > 100 {
			g.TotalGPUPerc = 100
		}
		if g.TotalIGPUPerc > 100 {
			g.TotalIGPUPerc = 100
		}
		sort.Slice(g.Items, func(i, j int) bool {
			a, b := g.Items[i], g.Items[j]
			switch mode {
			case monSortCPU:
				if a.CPUPerc != b.CPUPerc {
					return a.CPUPerc > b.CPUPerc
				}
			case monSortGPU:
				if a.GPUPerc != b.GPUPerc {
					return a.GPUPerc > b.GPUPerc
				}
				if a.VRAMMB != b.VRAMMB {
					return a.VRAMMB > b.VRAMMB
				}
			case monSortIGPU:
				if a.IGPUPerc != b.IGPUPerc {
					return a.IGPUPerc > b.IGPUPerc
				}
			case monSortVRAM:
				if a.VRAMMB != b.VRAMMB {
					return a.VRAMMB > b.VRAMMB
				}
				if a.GPUPerc != b.GPUPerc {
					return a.GPUPerc > b.GPUPerc
				}
			}
			if a.RAMMB != b.RAMMB {
				return a.RAMMB > b.RAMMB
			}
			return a.PID < b.PID
		})

		if g.Pinned {
			pinnedGroups = append(pinnedGroups, *g)
		} else {
			normalGroups = append(normalGroups, *g)
		}
	}

	sort.Slice(pinnedGroups, func(i, j int) bool {
		return pinOrder[pinnedGroups[i].Key] < pinOrder[pinnedGroups[j].Key]
	})

	sort.Slice(normalGroups, func(i, j int) bool {
		a, b := normalGroups[i], normalGroups[j]
		switch mode {
		case monSortCPU:
			if a.TotalCPUPerc != b.TotalCPUPerc {
				return a.TotalCPUPerc > b.TotalCPUPerc
			}
		case monSortGPU:
			if a.TotalGPUPerc != b.TotalGPUPerc {
				return a.TotalGPUPerc > b.TotalGPUPerc
			}
			if a.TotalVRAMMB != b.TotalVRAMMB {
				return a.TotalVRAMMB > b.TotalVRAMMB
			}
		case monSortIGPU:
			if a.TotalIGPUPerc != b.TotalIGPUPerc {
				return a.TotalIGPUPerc > b.TotalIGPUPerc
			}
		case monSortVRAM:
			if a.TotalVRAMMB != b.TotalVRAMMB {
				return a.TotalVRAMMB > b.TotalVRAMMB
			}
			if a.TotalGPUPerc != b.TotalGPUPerc {
				return a.TotalGPUPerc > b.TotalGPUPerc
			}
		}
		return a.TotalRAMMB > b.TotalRAMMB
	})

	normalLimit := limit - len(pinnedGroups)
	if normalLimit < 6 {
		normalLimit = 6
	}
	if len(normalGroups) > normalLimit {
		if m.expandedKey != "" {
			inPinned := false
			for _, g := range pinnedGroups {
				if g.Key == m.expandedKey {
					inPinned = true
					break
				}
			}
			if !inPinned {
				found := false
				for i := 0; i < normalLimit; i++ {
					if normalGroups[i].Key == m.expandedKey {
						found = true
						break
					}
				}
				if !found {
					for i := normalLimit; i < len(normalGroups); i++ {
						if normalGroups[i].Key == m.expandedKey {
							normalGroups[normalLimit-1] = normalGroups[i]
							break
						}
					}
				}
			}
		}
		normalGroups = normalGroups[:normalLimit]
	}

	out := make([]ProcessGroup, 0, len(pinnedGroups)+len(normalGroups))
	out = append(out, pinnedGroups...)
	out = append(out, normalGroups...)
	return out
}

func (m *MonitorModule) buildAnalysisReport() string {
	now := time.Now().UnixNano()
	m.mu.RLock()
	cpuP := m.cpuPerc
	ramP := m.ramPerc
	ramUsed := m.ramUsedGB
	ramTotal := m.ramTotalGB
	th := mergeThermalWithPDH(m.thermal, m.gpuSnap, now)
	gs := m.gpuSnap
	disks := append([]DiskInfo(nil), m.disks...)
	rx := m.netDownBps
	tx := m.netUpBps
	up := m.uptimeSec
	bat := m.battery
	m.mu.RUnlock()

	var sb strings.Builder
	sb.WriteString("Проанализируй состояние моего ПК на текущий момент (есть ли перегрев, узкие места или лишние фоновые процессы):\n")
	if th.HasCPUTemp {
		sb.WriteString(fmt.Sprintf("- CPU: %.1f%%, %.0f°C (%s, %d потоков)\n", cpuP, math.Round(th.CPUTempC), th.CPUTempSource, runtime.NumCPU()))
	} else {
		sb.WriteString(fmt.Sprintf("- CPU: %.1f%% (%d потоков)\n", cpuP, runtime.NumCPU()))
	}
	if nm := shortGPUName(th.GPUName); nm != "" || th.HasGPUTemp || th.HasGPULoad {
		if nm == "" {
			nm = "GPU"
		}
		gParts := []string{nm}
		if th.HasGPULoad {
			gParts = append(gParts, fmt.Sprintf("%.0f%%", th.GPULoad))
		}
		if th.HasGPUTemp {
			gParts = append(gParts, fmt.Sprintf("%.0f°C", math.Round(th.GPUTempC)))
		}
		if th.GPUMemTotalGB > 0 {
			gParts = append(gParts, fmt.Sprintf("VRAM %.1f/%.1f ГБ", th.GPUMemUsedGB, th.GPUMemTotalGB))
		}
		sb.WriteString("- dGPU: " + strings.Join(gParts, ", ") + "\n")
	}
	if th.HasIGPULoad {
		inm := shortGPUName(th.IGPUName)
		if inm == "" {
			inm = "iGPU"
		}
		sb.WriteString(fmt.Sprintf("- iGPU (%s): %.0f%%\n", inm, th.IGPULoad))
	}
	sb.WriteString(fmt.Sprintf("- RAM: %.1f / %.1f ГБ (%.0f%%)\n", ramUsed, ramTotal, ramP))
	if len(disks) > 0 {
		dParts := make([]string, 0, len(disks))
		for _, d := range disks {
			dParts = append(dParts, fmt.Sprintf("%s %.1f/%.0f ГБ свободно", d.Label, d.FreeGB, d.TotalGB))
		}
		sb.WriteString("- Диски: " + strings.Join(dParts, "; ") + "\n")
	}
	sb.WriteString(fmt.Sprintf("- Сеть: ↓%s/с ↑%s/с\n", formatBytesRate(rx), formatBytesRate(tx)))
	if up > 0 {
		sb.WriteString("- Аптайм: " + formatUptime(up) + "\n")
	}
	if bat.Present {
		st := "батарея"
		if bat.Charging {
			st = "заряжается"
		} else if bat.OnAC {
			st = "от сети"
		}
		sb.WriteString(fmt.Sprintf("- Питание: %d%% (%s)\n", bat.Percent, st))
	}

	top := m.topGroups(5, "")
	if len(top) > 0 {
		sb.WriteString("- Топ процессов:\n")
		for _, g := range top {
			line := fmt.Sprintf("  * %s (%d): CPU %.1f%%, RAM %.0f МБ", g.Name, len(g.Items), g.TotalCPUPerc, g.TotalRAMMB)
			if gs.HasPDH && (g.TotalGPUPerc > 0.05 || g.TotalIGPUPerc > 0.05 || g.TotalVRAMMB > 0.5) {
				line += fmt.Sprintf(", GPU %.1f%%, iGPU %.1f%%, VRAM %.0f МБ", g.TotalGPUPerc, g.TotalIGPUPerc, g.TotalVRAMMB)
			}
			sb.WriteString(line + "\n")
		}
	}
	return strings.TrimSpace(sb.String())
}

func (m *MonitorModule) setStatus(msg string, sec float64) {
	m.statusText = msg
	m.statusUntil = rl.GetTime() + sec
}

func (m *MonitorModule) killProcess(pid int32, name string) {
	p, err := process.NewProcess(pid)
	if err != nil {
		m.setStatus("Процесс уже закрыт", 2.0)
		return
	}
	if err := p.Kill(); err != nil {
		m.setStatus("Нет прав закрыть PID "+fmt.Sprint(pid), 2.5)
		return
	}
	m.setStatus(fmt.Sprintf("Завершён PID %d (%s)", pid, truncateRunes(name, 12)), 2.5)
	m.ForceRefresh()
}

func (m *MonitorModule) killGroup(g ProcessGroup) {
	killed, failed := 0, 0
	for _, item := range g.Items {
		p, err := process.NewProcess(item.PID)
		if err != nil {
			continue
		}
		if err := p.Kill(); err != nil {
			failed++
		} else {
			killed++
		}
	}
	switch {
	case killed > 0 && failed == 0:
		m.setStatus(fmt.Sprintf("Закрыто: %s (%d)", truncateRunes(g.Name, 14), killed), 2.5)
	case killed > 0:
		m.setStatus(fmt.Sprintf("Закрыто %d, нет прав: %d", killed, failed), 2.8)
	default:
		m.setStatus("Нет прав закрыть "+truncateRunes(g.Name, 14), 2.5)
	}
	m.ForceRefresh()
}

// --- Геометрия ---

const (
	monGroupRowH = float32(27)
	monChildRowH = float32(21)
	monRowGap    = float32(4)
	monPinSepAdd = float32(5)
	monDrawerPad = float32(5)
)

func gapBeforeRow(i int, prevPinned, curPinned bool) float32 {
	if i == 0 {
		return 0
	}
	if prevPinned && !curPinned {
		return monRowGap + monPinSepAdd
	}
	return monRowGap
}

func (m *MonitorModule) headerHoverRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-64, cy-142, 128, 18)
}
func (m *MonitorModule) metricCardRect(cx, cy float32, idx int) rl.Rectangle {
	// 4 карточки по 53px с зазором 4px (h=35, чуть больше воздуха над нижней полоской)
	return rl.NewRectangle(cx-112+float32(idx)*57, cy-115, 53, 35)
}
func (m *MonitorModule) sortBtnRect(cx, cy float32, mode int) rl.Rectangle {
	y := cy - 76
	const h = float32(18)
	switch mode {
	case monSortCPU:
		return rl.NewRectangle(cx-124, y, 34, h)
	case monSortGPU:
		return rl.NewRectangle(cx-87, y, 34, h)
	case monSortIGPU:
		return rl.NewRectangle(cx-50, y, 38, h)
	case monSortVRAM:
		return rl.NewRectangle(cx-9, y, 39, h)
	default: // monSortRAM
		return rl.NewRectangle(cx+33, y, 34, h)
	}
}
func (m *MonitorModule) searchBoxRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-124, cy-76, 191, 18)
}
func (m *MonitorModule) searchBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+72, cy-76, 22, 18)
}
func (m *MonitorModule) analyzeBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+97, cy-76, 27, 18)
}
func (m *MonitorModule) listViewportRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-124, cy-54, 240, 117)
}
func (m *MonitorModule) scrollTrackRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx+120, cy-52, 4, 113)
}
func (m *MonitorModule) telemetryStripRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-120, cy+65, 240, 15)
}
func (m *MonitorModule) refreshBtnRect(cx, cy float32) rl.Rectangle {
	return rl.NewRectangle(cx-13, cy+104, 26, 26)
}
func (m *MonitorModule) arrowHitRect(row rl.Rectangle) rl.Rectangle {
	return rl.NewRectangle(row.X, row.Y, 20, monGroupRowH)
}
func (m *MonitorModule) askBtnRect(row rl.Rectangle) rl.Rectangle {
	return rl.NewRectangle(row.X+row.Width-50, row.Y+4, 21, 19)
}
func (m *MonitorModule) killBtnRect(row rl.Rectangle) rl.Rectangle {
	return rl.NewRectangle(row.X+row.Width-26, row.Y+4, 22, 19)
}
func (m *MonitorModule) subKillBtnRect(sub rl.Rectangle) rl.Rectangle {
	return rl.NewRectangle(sub.X+sub.Width-26, sub.Y+2, 22, 17)
}

func (m *MonitorModule) groupDrawerHeight(g ProcessGroup) float32 {
	if len(g.Items) <= 1 {
		return 0
	}
	anim := m.expandAnim[g.Key]
	if anim <= 0.005 {
		return 0
	}
	fullH := float32(len(g.Items))*monChildRowH + monDrawerPad
	return fullH * easeOutCubic(anim)
}

func (m *MonitorModule) calcTotalListHeight(groups []ProcessGroup) float32 {
	total := float32(0)
	for i, g := range groups {
		prevPinned := i > 0 && groups[i-1].Pinned
		total += gapBeforeRow(i, prevPinned, g.Pinned)
		total += monGroupRowH + m.groupDrawerHeight(g)
	}
	return total
}

func (m *MonitorModule) scrollThumbRect(track rl.Rectangle, viewH, totalH float32) (rl.Rectangle, float32) {
	maxScroll := totalH - viewH
	if maxScroll <= 1 {
		return rl.Rectangle{}, 0
	}
	thumbH := track.Height * (viewH / totalH)
	if thumbH < 22 {
		thumbH = 22
	}
	if thumbH > track.Height {
		thumbH = track.Height
	}
	travel := track.Height - thumbH
	if travel < 1 {
		return track, maxScroll
	}
	ratio := clamp01f(m.scrollY / maxScroll)
	return rl.NewRectangle(track.X, track.Y+travel*ratio, track.Width, thumbH), maxScroll
}

func (m *MonitorModule) stepAnimations(dt float32, groups []ProcessGroup) {
	if m.refreshSpin > 0 {
		m.refreshSpin -= dt * 1.9
		if m.refreshSpin < 0 {
			m.refreshSpin = 0
		}
	}

	active := make(map[string]bool, len(groups))
	for _, g := range groups {
		if len(g.Items) > 1 {
			active[g.Key] = true
		}
	}
	if m.expandedKey != "" && !active[m.expandedKey] {
		m.expandedKey = ""
	}

	speed := dt * 8.5
	for _, g := range groups {
		if len(g.Items) <= 1 {
			delete(m.expandAnim, g.Key)
			continue
		}
		cur := m.expandAnim[g.Key]
		if g.Key == m.expandedKey {
			cur += speed
			if cur > 1 {
				cur = 1
			}
			m.expandAnim[g.Key] = cur
		} else if cur > 0 {
			cur -= speed * 1.15
			if cur <= 0.005 {
				delete(m.expandAnim, g.Key)
			} else {
				m.expandAnim[g.Key] = cur
			}
		}
	}

	for k := range m.expandAnim {
		if !active[k] {
			delete(m.expandAnim, k)
		}
	}
}

func (m *MonitorModule) currentListLimit() int {
	if m.searchOpen && strings.TrimSpace(m.searchInput.String()) != "" {
		return 24
	}
	return 12
}

func (m *MonitorModule) Update(cx, cy float32) (consumed bool) {
	dt := rl.GetFrameTime()
	if (m.confirmPID != 0 || m.confirmGroup != "") && rl.GetTime() > m.confirmUntil {
		m.confirmPID = 0
		m.confirmGroup = ""
	}

	filter := ""
	if m.searchOpen {
		filter = m.searchInput.String()
	}
	groups := m.topGroups(m.currentListLimit(), filter)
	m.stepAnimations(dt, groups)

	mouse := uiMousePos()
	vp := m.listViewportRect(cx, cy)
	track := m.scrollTrackRect(cx, cy)
	totalH := m.calcTotalListHeight(groups)
	thumb, maxScroll := m.scrollThumbRect(track, vp.Height, totalH)

	// 1. Активное нажатие / перетаскивание закреплённой строки (до всех остальных обработчиков)
	if m.pinPressKey != "" {
		visiblePinned := make([]string, 0, len(groups))
		for _, g := range groups {
			if g.Pinned {
				visiblePinned = append(visiblePinned, g.Key)
			}
		}

		if rl.IsMouseButtonDown(rl.MouseButtonLeft) {
			if !m.pinDragging && math.Abs(float64(mouse.Y-m.pinPressY)) > 5 {
				m.pinDragging = true
			}
			if m.pinDragging {
				// Лёгкая автопрокрутка у верхнего/нижнего края списка
				if maxScroll > 0 {
					if mouse.Y < vp.Y+14 {
						m.scrollY = clampValFloat(m.scrollY-160*dt, 0, maxScroll)
					} else if mouse.Y > vp.Y+vp.Height-14 {
						m.scrollY = clampValFloat(m.scrollY+160*dt, 0, maxScroll)
					}
				}
				dropIdx := 0
				y := vp.Y - m.scrollY
				for i, g := range groups {
					if !g.Pinned {
						break
					}
					y += gapBeforeRow(i, i > 0, true)
					cardH := monGroupRowH + m.groupDrawerHeight(g)
					if mouse.Y >= y+cardH*0.5 {
						dropIdx++
					}
					y += cardH
				}
				m.pinDropIdx = dropIdx
			}
			return true
		}

		// Отпустили кнопку мыши: либо переставляем порядок, либо снимаем закрепление (короткий клик)
		key := m.pinPressKey
		name := m.pinPressName
		wasDrag := m.pinDragging
		dropIdx := m.pinDropIdx
		m.pinPressKey = ""
		m.pinDragging = false
		m.pinDropIdx = -1

		if wasDrag {
			m.reorderPinned(key, visiblePinned, dropIdx)
		} else {
			m.removePin(key, name)
		}
		return true
	}

	// 2. Ввод в строке поиска (если открыта)
	if m.searchOpen {
		sBox := m.searchBoxRect(cx, cy)
		if m.searchInput.HandleMouse(sBox, m.Font, 9.0) {
			m.searchFocused = true
			return true
		}
		if m.searchFocused && rl.IsKeyPressed(rl.KeyEscape) {
			m.searchInput.Clear()
			m.searchOpen = false
			m.searchFocused = false
			m.scrollY = 0
			return true
		}
		prev := m.searchInput.String()
		submitted := m.searchInput.UpdateKeyboard(m.searchFocused)
		if m.searchInput.String() != prev {
			m.scrollY = 0
		}
		if submitted {
			m.searchFocused = false
			if strings.TrimSpace(m.searchInput.String()) == "" {
				m.searchOpen = false
			}
		}
	}

	if maxScroll <= 0 {
		m.scrollY = 0
		m.scrollDrag = false
		m.scrollHover = false
	} else {
		if m.scrollY < 0 {
			m.scrollY = 0
		}
		if m.scrollY > maxScroll {
			m.scrollY = maxScroll
		}
	}

	// 3. Прокрутка колесом мыши и перетаскиваемый ползунок
	if maxScroll > 0 {
		if rl.CheckCollisionPointRec(mouse, vp) || rl.CheckCollisionPointRec(mouse, rl.NewRectangle(track.X-6, track.Y, track.Width+12, track.Height)) {
			if wheel := rl.GetMouseWheelMove(); wheel != 0 {
				m.scrollY -= wheel * 26
				if m.scrollY < 0 {
					m.scrollY = 0
				}
				if m.scrollY > maxScroll {
					m.scrollY = maxScroll
				}
				thumb, _ = m.scrollThumbRect(track, vp.Height, totalH)
			}
		}

		hitTrack := rl.NewRectangle(track.X-6, track.Y-3, track.Width+12, track.Height+6)
		hitThumb := rl.NewRectangle(thumb.X-6, thumb.Y-3, thumb.Width+12, thumb.Height+6)
		m.scrollHover = m.scrollDrag || rl.CheckCollisionPointRec(mouse, hitTrack)

		if rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
			if rl.CheckCollisionPointRec(mouse, hitThumb) {
				m.scrollDrag = true
				m.scrollGrabY = mouse.Y - thumb.Y
				m.searchFocused = false
				return true
			}
			if rl.CheckCollisionPointRec(mouse, hitTrack) {
				m.scrollDrag = true
				m.scrollGrabY = thumb.Height * 0.5
				m.searchFocused = false
				return true
			}
		}
		if m.scrollDrag {
			if rl.IsMouseButtonDown(rl.MouseButtonLeft) {
				travel := track.Height - thumb.Height
				if travel > 0 {
					ratio := clamp01f((mouse.Y - m.scrollGrabY - track.Y) / travel)
					m.scrollY = ratio * maxScroll
				}
				return true
			}
			m.scrollDrag = false
		}
	}

	if !rl.IsMouseButtonPressed(rl.MouseButtonLeft) {
		return false
	}

	if m.searchFocused && (!m.searchOpen || !rl.CheckCollisionPointRec(mouse, m.searchBoxRect(cx, cy))) {
		m.searchFocused = false
	}

	// 4. Кнопка принудительного обновления данных
	if rl.CheckCollisionPointRec(mouse, m.refreshBtnRect(cx, cy)) {
		m.ForceRefresh()
		return true
	}

	// 5. Кнопка «Анализ ПК» (ИИ)
	if rl.CheckCollisionPointRec(mouse, m.analyzeBtnRect(cx, cy)) {
		report := m.buildAnalysisReport()
		if m.OnAnalyzeSystem != nil {
			m.OnAnalyzeSystem(report)
			m.setStatus("Анализ ПК отправлен в чат", 2.2)
		} else {
			SetClipboardTextWin(report)
			m.setStatus("Сводка скопирована в буфер", 2.4)
		}
		return true
	}

	// 6. Кнопка Поиск / Закрыть поиск
	if rl.CheckCollisionPointRec(mouse, m.searchBtnRect(cx, cy)) {
		if m.searchOpen {
			m.searchInput.Clear()
			m.searchOpen = false
			m.searchFocused = false
		} else {
			m.searchOpen = true
			m.searchFocused = true
		}
		m.scrollY = 0
		return true
	}

	// 7. Клик по 4 карточкам телеметрии переключает сортировку
	cardSortMap := [4]int{monSortCPU, monSortGPU, monSortVRAM, monSortRAM}
	for i := 0; i < 4; i++ {
		if rl.CheckCollisionPointRec(mouse, m.metricCardRect(cx, cy, i)) {
			m.setSortMode(cardSortMap[i])
			return true
		}
	}

	// 8. Переключатели сортировки (когда поиск закрыт)
	if !m.searchOpen {
		for _, mode := range []int{monSortCPU, monSortGPU, monSortIGPU, monSortVRAM, monSortRAM} {
			if rl.CheckCollisionPointRec(mouse, m.sortBtnRect(cx, cy, mode)) {
				m.setSortMode(mode)
				return true
			}
		}
	}

	// 9. Клики внутри списка групп и раскрытых подпроцессов
	if !rl.CheckCollisionPointRec(mouse, vp) {
		m.confirmPID = 0
		m.confirmGroup = ""
		return false
	}

	y := vp.Y - m.scrollY
	for i, g := range groups {
		prevPinned := i > 0 && groups[i-1].Pinned
		y += gapBeforeRow(i, prevPinned, g.Pinned)
		row := rl.NewRectangle(vp.X, y, vp.Width, monGroupRowH)
		drawerH := m.groupDrawerHeight(g)

		if rl.CheckCollisionPointRec(mouse, row) {
			if rl.CheckCollisionPointRec(mouse, m.askBtnRect(row)) {
				if m.OnAskProcess != nil {
					label := g.Name
					if hasDistinctGroupName(g) {
						label = fmt.Sprintf("%s (%s)", g.DisplayName, g.Name)
					}
					m.OnAskProcess(label)
				}
				return true
			}

			if rl.CheckCollisionPointRec(mouse, m.killBtnRect(row)) {
				if len(g.Items) == 1 {
					p := g.Items[0]
					if m.confirmPID == p.PID && rl.GetTime() <= m.confirmUntil {
						m.confirmPID = 0
						m.killProcess(p.PID, p.Name)
					} else {
						m.confirmGroup = ""
						m.confirmPID = p.PID
						m.confirmUntil = rl.GetTime() + 3.0
						m.setStatus("Ещё раз ОК: "+truncateRunes(p.Name, 16), 3.0)
					}
				} else {
					if m.confirmGroup == g.Key && rl.GetTime() <= m.confirmUntil {
						m.confirmGroup = ""
						m.killGroup(g)
					} else {
						m.confirmPID = 0
						m.confirmGroup = g.Key
						m.confirmUntil = rl.GetTime() + 3.0
						m.setStatus(fmt.Sprintf("Ещё раз ОК: все (%d)", len(g.Items)), 3.0)
					}
				}
				return true
			}

			// Стрелка ▼ / ▲ слева всегда отвечает за раскрытие групп с несколькими PID
			if len(g.Items) > 1 && rl.CheckCollisionPointRec(mouse, m.arrowHitRect(row)) {
				if m.expandedKey == g.Key {
					m.expandedKey = ""
				} else {
					m.expandedKey = g.Key
				}
				return true
			}

			// Клик по телу строки: закрепить вверху или начать клик/перетаскивание закреплённой
			if g.Pinned {
				m.pinPressKey = g.Key
				m.pinPressY = mouse.Y
				m.pinPressName = g.Name
				m.pinDragging = false
				m.pinDropIdx = i
			} else {
				m.addPin(g.Key, g.Name)
			}
			return true
		}

		if drawerH > 6 {
			drawerRect := rl.NewRectangle(vp.X, row.Y+monGroupRowH, vp.Width, drawerH)
			if rl.CheckCollisionPointRec(mouse, drawerRect) {
				subY := row.Y + monGroupRowH + 3
				for _, item := range g.Items {
					subRect := rl.NewRectangle(vp.X, subY, vp.Width, monChildRowH)
					if subY+monChildRowH <= drawerRect.Y+drawerRect.Height+2 && rl.CheckCollisionPointRec(mouse, subRect) {
						if rl.CheckCollisionPointRec(mouse, m.subKillBtnRect(subRect)) {
							if m.confirmPID == item.PID && rl.GetTime() <= m.confirmUntil {
								m.confirmPID = 0
								m.killProcess(item.PID, item.Name)
							} else {
								m.confirmGroup = ""
								m.confirmPID = item.PID
								m.confirmUntil = rl.GetTime() + 3.0
								m.setStatus(fmt.Sprintf("Ещё раз ОК: PID %d", item.PID), 3.0)
							}
						}
						return true
					}
					subY += monChildRowH
				}
				return true
			}
		}

		y += monGroupRowH + drawerH
	}

	m.confirmPID = 0
	m.confirmGroup = ""
	return false
}

func tempAccentColor(c float64) color.RGBA {
	switch {
	case c >= 80:
		return colCloseRed
	case c >= 65:
		return color.RGBA{245, 158, 11, 255} // Янтарный
	default:
		return colBrightCyan
	}
}

func (m *MonitorModule) formatGroupMetric(g ProcessGroup, gs gpuTotalSnapshot) string {
	switch m.sortMode {
	case monSortCPU:
		return fmt.Sprintf("%.1f%%", g.TotalCPUPerc)
	case monSortGPU:
		if !gs.HasPDH {
			return "..."
		}
		if !gs.HasDGPUAdapter {
			return "—"
		}
		return fmt.Sprintf("%.1f%%", g.TotalGPUPerc)
	case monSortIGPU:
		if !gs.HasPDH {
			return "..."
		}
		if !gs.HasIGPUAdapter {
			return "—"
		}
		return fmt.Sprintf("%.1f%%", g.TotalIGPUPerc)
	case monSortVRAM:
		if !gs.HasPDH {
			return "..."
		}
		return fmt.Sprintf("%d МБ", int(math.Round(g.TotalVRAMMB)))
	default: // monSortRAM
		return fmt.Sprintf("%d МБ", int(math.Round(g.TotalRAMMB)))
	}
}

func (m *MonitorModule) formatItemMetric(item ProcessInfo, gs gpuTotalSnapshot) string {
	switch m.sortMode {
	case monSortCPU:
		return fmt.Sprintf("%.1f%%", item.CPUPerc)
	case monSortGPU:
		if !gs.HasPDH {
			return "..."
		}
		if !gs.HasDGPUAdapter {
			return "—"
		}
		return fmt.Sprintf("%.1f%%", item.GPUPerc)
	case monSortIGPU:
		if !gs.HasPDH {
			return "..."
		}
		if !gs.HasIGPUAdapter {
			return "—"
		}
		return fmt.Sprintf("%.1f%%", item.IGPUPerc)
	case monSortVRAM:
		if !gs.HasPDH {
			return "..."
		}
		return fmt.Sprintf("%.0f МБ", item.VRAMMB)
	default: // monSortRAM
		return fmt.Sprintf("%.0f МБ", item.RAMMB)
	}
}

func formatVRAMCompact(used, total float64) string {
	if total >= 10 {
		return fmt.Sprintf("%.0f/%.0fГ", used, total)
	}
	if total > 0 {
		return fmt.Sprintf("%.1f/%.0fГ", used, total)
	}
	if used > 0 {
		return fmt.Sprintf("%.1fГ", used)
	}
	return "—"
}

func formatRAMCompact(used, total float64) string {
	if total >= 100 {
		return fmt.Sprintf("%.0f/%.0fГ", used, total)
	}
	if used >= 10 {
		return fmt.Sprintf("%.1f/%.0f", used, total)
	}
	return fmt.Sprintf("%.1f/%.0fГ", used, total)
}

func formatBytesRate(bps float64) string {
	switch {
	case bps < 1024:
		return fmt.Sprintf("%.0fБ", bps)
	case bps < 1024*1024:
		return fmt.Sprintf("%.0fК", bps/1024.0)
	default:
		return fmt.Sprintf("%.1fМ", bps/(1024.0*1024.0))
	}
}

func formatDiskGB(gb float64) string {
	if gb < 10 {
		return fmt.Sprintf("%.1fГ", gb)
	}
	return fmt.Sprintf("%.0fГ", gb)
}

func formatUptime(sec uint64) string {
	days := sec / 86400
	hrs := (sec % 86400) / 3600
	mins := (sec % 3600) / 60
	switch {
	case days > 0:
		return fmt.Sprintf("%dд %dч %dм", days, hrs, mins)
	case hrs > 0:
		return fmt.Sprintf("%dч %dм", hrs, mins)
	default:
		return fmt.Sprintf("%dм", mins)
	}
}

func (m *MonitorModule) formatGroupSummary(g ProcessGroup, gs gpuTotalSnapshot) string {
	prefix := ""
	if g.Pinned {
		prefix = "[ЗАКР] "
	}
	base := fmt.Sprintf("%s%s [%d]: C:%.1f%% R:%.0fМ", prefix, g.Name, len(g.Items), g.TotalCPUPerc, g.TotalRAMMB)
	if gs.HasPDH {
		if g.TotalVRAMMB > 0.5 || g.TotalGPUPerc > 0.05 {
			base += fmt.Sprintf(" G:%.1f%% V:%.0fМ", g.TotalGPUPerc, g.TotalVRAMMB)
		}
		if g.TotalIGPUPerc > 0.05 {
			base += fmt.Sprintf(" iG:%.1f%%", g.TotalIGPUPerc)
		}
	}
	return base
}

func (m *MonitorModule) Draw(cx, cy float32, alphaMul float32) {
	now := time.Now().UnixNano()
	prevDraw := m.lastDrawNano.Swap(now)
	m.lastHubVisNano.Store(now)
	if (prevDraw == 0 || now-prevDraw > int64(1800*time.Millisecond)) &&
		(m.sortMode == monSortGPU || m.sortMode == monSortIGPU || m.sortMode == monSortVRAM || m.needPDHFallback.Load()) {
		m.wakeGPULoop()
	}

	mouse := uiMousePos()

	m.mu.RLock()
	cpuP := m.cpuPerc
	ramP := m.ramPerc
	ramUsed := m.ramUsedGB
	ramTotal := m.ramTotalGB
	th := mergeThermalWithPDH(m.thermal, m.gpuSnap, now)
	gs := m.gpuSnap
	cpuHist := append([]float32(nil), m.cpuHist...)
	gpuHist := append([]float32(nil), m.gpuHist...)
	vramHist := append([]float32(nil), m.vramHist...)
	ramHist := append([]float32(nil), m.ramHist...)
	disks := append([]DiskInfo(nil), m.disks...)
	netDown := m.netDownBps
	netUp := m.netUpBps
	netPeak := m.netPeakDownBps
	netReady := m.netHasSample
	uptime := m.uptimeSec
	bat := m.battery
	alertLvl := m.alertLevel
	alertMsg := m.alertReason
	m.mu.RUnlock()

	// 1. Заголовок (с индикацией тревоги при перегреве/нехватке памяти)
	title := "МОН • СИСТЕМА"
	cTitle := ColBorder
	if alertLvl == 2 {
		pulse := float32(0.55 + 0.45*math.Sin(rl.GetTime()*7.0))
		cTitle = colCloseRed
		cTitle.A = uint8((165 + 90*pulse) * alphaMul)
	} else if alertLvl == 1 {
		cTitle = color.RGBA{245, 158, 11, uint8(255 * alphaMul)}
	} else {
		cTitle.A = uint8(255 * alphaMul)
	}
	tw := rl.MeasureTextEx(m.Font, title, 12.2, 0.5).X
	rl.DrawTextEx(m.Font, title, rl.NewVector2(cx-tw/2, cy-139), 12.2, 0.5, cTitle)

	// 2. Четыре карточки (CPU | GPU | VRAM | RAM) с 60-сек спарклайнами и 3-й строкой
	cpuR := m.metricCardRect(cx, cy, 0)
	gpuR := m.metricCardRect(cx, cy, 1)
	vramR := m.metricCardRect(cx, cy, 2)
	ramR := m.metricCardRect(cx, cy, 3)

	cpuSub := "—°C"
	cpuSubCol := ColMuted
	cpuWarn := cpuP >= 85
	if th.HasCPUTemp {
		cpuSub = fmt.Sprintf("%.0f°C", math.Round(th.CPUTempC))
		cpuSubCol = tempAccentColor(th.CPUTempC)
		if th.CPUTempC >= 80 {
			cpuWarn = true
		}
	}
	cpuLine3 := ""
	if th.HasIGPULoad {
		cpuLine3 = fmt.Sprintf("iG:%.0f%%", th.IGPULoad)
	}
	m.drawMetricCard(cpuR, "CPU", fmt.Sprintf("%.0f%%", cpuP), cpuSub, cpuSubCol, cpuLine3, cpuP, cpuWarn, m.sortMode == monSortCPU, rl.CheckCollisionPointRec(mouse, cpuR), cpuHist, alphaMul)

	gpuVal := "—"
	gpuPerc := 0.0
	if th.HasGPULoad {
		gpuVal = fmt.Sprintf("%.0f%%", th.GPULoad)
		gpuPerc = th.GPULoad
	} else if th.HasGPUTemp {
		gpuPerc = clampValF(th.GPUTempC, 0, 100)
	}
	gpuSub := "—°C"
	gpuSubCol := ColMuted
	gpuWarn := th.HasGPULoad && th.GPULoad >= 85
	if th.HasGPUTemp {
		gpuSub = fmt.Sprintf("%.0f°C", math.Round(th.GPUTempC))
		gpuSubCol = tempAccentColor(th.GPUTempC)
		if th.GPUTempC >= 80 {
			gpuWarn = true
		}
	}
	gpuLine3 := ""
	if th.GPUMemTotalGB > 0 {
		gpuLine3 = formatVRAMCompact(th.GPUMemUsedGB, th.GPUMemTotalGB)
	}
	m.drawMetricCard(gpuR, "GPU", gpuVal, gpuSub, gpuSubCol, gpuLine3, gpuPerc, gpuWarn, m.sortMode == monSortGPU, rl.CheckCollisionPointRec(mouse, gpuR), gpuHist, alphaMul)

	vramPerc := 0.0
	vramVal := "—"
	if th.GPUMemTotalGB > 0 {
		vramPerc = (th.GPUMemUsedGB / th.GPUMemTotalGB) * 100.0
		vramVal = fmt.Sprintf("%.0f%%", vramPerc)
	}
	vramSub := formatVRAMCompact(th.GPUMemUsedGB, th.GPUMemTotalGB)
	m.drawMetricCard(vramR, "VRAM", vramVal, vramSub, ColMuted, "", vramPerc, vramPerc >= 90, m.sortMode == monSortVRAM, rl.CheckCollisionPointRec(mouse, vramR), vramHist, alphaMul)

	ramSub := formatRAMCompact(ramUsed, ramTotal)
	ramLine3 := fmt.Sprintf("св:%.1fГ", maxFloat(0, float32(ramTotal-ramUsed)))
	m.drawMetricCard(ramR, "RAM", fmt.Sprintf("%.0f%%", ramP), ramSub, ColMuted, ramLine3, ramP, ramP >= 85, m.sortMode == monSortRAM, rl.CheckCollisionPointRec(mouse, ramR), ramHist, alphaMul)

	// 3. Панель сортировки (или строка поиска) + кнопки 🔍 и ИИ
	hoveredSort := -1
	filter := ""
	if m.searchOpen {
		filter = m.searchInput.String()
		sBox := m.searchBoxRect(cx, cy)
		bg := colInputBG
		bg.A = uint8(245 * alphaMul)
		brd := ColBorder
		if m.searchFocused {
			brd = colBrightCyan
		}
		brd.A = uint8(235 * alphaMul)
		rl.DrawRectangleRounded(sBox, 0.3, 6, bg)
		rl.DrawRectangleRoundedLinesEx(sBox, 0.3, 6, 1, brd)
		m.searchInput.Draw(rl.NewRectangle(sBox.X+5, sBox.Y+2, sBox.Width-10, sBox.Height-4), m.Font, 9.0, "Поиск имени или PID...", m.searchFocused, alphaMul)
	} else {
		btnSpecs := []struct {
			mode  int
			label string
		}{
			{monSortCPU, "CPU"},
			{monSortGPU, "GPU"},
			{monSortIGPU, "iGPU"},
			{monSortVRAM, "VRAM"},
			{monSortRAM, "RAM"},
		}
		for _, spec := range btnSpecs {
			r := m.sortBtnRect(cx, cy, spec.mode)
			if rl.CheckCollisionPointRec(mouse, r) {
				hoveredSort = spec.mode
			}
			m.drawMiniBtnFS(r, spec.label, 8.6, m.sortMode == spec.mode, false, mouse, alphaMul)
		}
	}

	sBtn := m.searchBtnRect(cx, cy)
	aiBtn := m.analyzeBtnRect(cx, cy)
	if m.searchOpen {
		m.drawMiniBtnFS(sBtn, "X", 8.8, true, false, mouse, alphaMul)
	} else {
		m.drawMiniBtnFS(sBtn, "", 8.8, false, false, mouse, alphaMul)
		icCol := ColText
		if rl.CheckCollisionPointRec(mouse, sBtn) {
			icCol = rl.White
		}
		icCol.A = uint8(245 * alphaMul)
		drawSearchIcon(sBtn.X+sBtn.Width*0.5, sBtn.Y+sBtn.Height*0.5, 4.4, icCol)
	}
	m.drawMiniBtnFS(aiBtn, "ИИ", 8.6, false, false, mouse, alphaMul)

	// 4. Список групп с закреплением, линией перетаскивания и плавным раскрытием
	groups := m.topGroups(m.currentListLimit(), filter)
	vp := m.listViewportRect(cx, cy)
	totalH := m.calcTotalListHeight(groups)
	hoveredFull := ""

	uiBeginScissor(int32(vp.X)-1, int32(vp.Y)-1, int32(vp.Width)+2, int32(vp.Height)+2)

	if len(groups) == 0 && strings.TrimSpace(filter) != "" {
		msg := "Ничего не найдено"
		mw := rl.MeasureTextEx(m.Font, msg, 10.0, 0.4).X
		cE := ColMuted
		cE.A = uint8(190 * alphaMul)
		rl.DrawTextEx(m.Font, msg, rl.NewVector2(vp.X+(vp.Width-mw)*0.5, vp.Y+46), 10.0, 0.4, cE)
	}

	pinSlots := make([]float32, 0, len(m.pinnedKeys)+1)
	y := vp.Y - m.scrollY

	for i, g := range groups {
		prevPinned := i > 0 && groups[i-1].Pinned
		if prevPinned && !g.Pinned {
			// Разделительная полоса между закреплёнными и остальными процессами
			sepY := y + (monRowGap+monPinSepAdd)*0.5
			sepCol := colBrightCyan
			sepCol.A = uint8(95 * alphaMul)
			rl.DrawLineEx(rl.NewVector2(vp.X+8, sepY), rl.NewVector2(vp.X+vp.Width-8, sepY), 1.0, sepCol)
		}
		y += gapBeforeRow(i, prevPinned, g.Pinned)

		drawerH := m.groupDrawerHeight(g)
		cardH := monGroupRowH + drawerH

		if g.Pinned {
			if i == 0 {
				pinSlots = append(pinSlots, y+0.5)
			}
			pinSlots = append(pinSlots, y+cardH+monRowGap*0.5)
		}

		card := rl.NewRectangle(vp.X, y, vp.Width, cardH)
		row := rl.NewRectangle(vp.X, y, vp.Width, monGroupRowH)

		if card.Y+card.Height < vp.Y-4 || card.Y > vp.Y+vp.Height+4 {
			y += cardH
			continue
		}

		isExpanded := drawerH > 1.0
		isDragged := m.pinDragging && m.pinPressKey == g.Key
		inViewport := rl.CheckCollisionPointRec(mouse, vp)
		isRowHover := !m.pinDragging && inViewport && rl.CheckCollisionPointRec(mouse, row)
		isArrowHover := len(g.Items) > 1 && isRowHover && rl.CheckCollisionPointRec(mouse, m.arrowHitRect(row))

		if isRowHover {
			if isArrowHover {
				hoveredFull = "Клик по ▼: развернуть/свернуть подпроцессы"
			} else {
				hoveredFull = m.formatGroupSummary(g, gs)
			}
		}

		cardBG := colInputBG
		borderCol := ColLine
		borderAlpha := float32(165)
		if isDragged {
			cardBG = color.RGBA{18, 52, 84, 255}
			borderCol = colBrightCyan
			borderAlpha = 255
		} else if g.Pinned {
			cardBG = color.RGBA{11, 32, 54, 255}
			borderCol = ColBorder
			borderAlpha = 215
			if isRowHover || isExpanded {
				cardBG = color.RGBA{16, 44, 72, 255}
				borderCol = colBrightCyan
				borderAlpha = 240
			}
		} else if isExpanded {
			cardBG = ColBG
			borderCol = ColBorder
			borderAlpha = 235
		} else if isRowHover {
			cardBG = colSatHover
			borderCol = ColBorder
			borderAlpha = 195
		}
		cardBG.A = uint8(float32(cardBG.A) * alphaMul)
		borderCol.A = uint8(borderAlpha * alphaMul)

		roundness := float32(12.0) / minFloat(card.Width, card.Height)
		if roundness > 0.35 {
			roundness = 0.35
		}
		rl.DrawRectangleRounded(card, roundness, 6, cardBG)
		rl.DrawRectangleRoundedLinesEx(card, roundness, 6, 1, borderCol)

		// Акцентная полоска слева для закреплённых процессов
		if g.Pinned {
			barCol := colBrightCyan
			barCol.A = uint8(235 * alphaMul)
			rl.DrawRectangleRounded(rl.NewRectangle(card.X+1.5, card.Y+5, 2.5, cardH-10), 0.9, 4, barCol)
		}

		// Стрелка ▼ / ▲ (для групп) или кнопка-пин / точка (для одиночного процесса)
		ax, ay := row.X+11, row.Y+monGroupRowH*0.5
		if len(g.Items) > 1 {
			arrCol := ColBorder
			if isArrowHover || isExpanded {
				arrCol = colBrightCyan
			}
			arrCol.A = uint8(245 * alphaMul)
			if m.expandedKey == g.Key {
				rl.DrawTriangle(rl.NewVector2(ax, ay-3.5), rl.NewVector2(ax-4.2, ay+2.5), rl.NewVector2(ax+4.2, ay+2.5), arrCol)
			} else {
				rl.DrawTriangle(rl.NewVector2(ax-4.2, ay-2.5), rl.NewVector2(ax, ay+3.5), rl.NewVector2(ax+4.2, ay-2.5), arrCol)
			}
		} else if g.Pinned {
			pCol := colBrightCyan
			pCol.A = uint8(245 * alphaMul)
			drawMiniPinIcon(ax+1, ay, pCol)
		} else {
			dotCol := ColLine
			dotCol.A = uint8(210 * alphaMul)
			rl.DrawCircleV(rl.NewVector2(ax, ay), 2.0, dotCol)
		}

		nameX := row.X + 20
		if g.Pinned && len(g.Items) > 1 {
			pCol := colBrightCyan
			pCol.A = uint8(240 * alphaMul)
			drawMiniPinIcon(row.X+23.5, ay, pCol)
			nameX = row.X + 31
		}

		metric := m.formatGroupMetric(g, gs)
		mw := rl.MeasureTextEx(m.Font, metric, 10, 0.5).X
		cMet := ColBorder
		cMet.A = uint8(235 * alphaMul)
		rl.DrawTextEx(m.Font, metric, rl.NewVector2(row.X+row.Width-55-mw, row.Y+8.5), 10, 0.5, cMet)

		cName := ColText
		cName.A = uint8(240 * alphaMul)
		cSys := ColMuted
		cSys.A = uint8(195 * alphaMul)

		countSuffix := ""
		cw := float32(0)
		if len(g.Items) > 1 {
			countSuffix = fmt.Sprintf(" (%d)", len(g.Items))
			cw = rl.MeasureTextEx(m.Font, countSuffix, 10.0, 0.4).X
		}
		maxNameW := row.Width - 55 - mw - (nameX - row.X) - 6
		if maxNameW < 36 {
			maxNameW = 36
		}

		if hasDistinctGroupName(g) {
			topLbl := truncateToWidth(m.Font, g.DisplayName, 10.0, 0.4, maxNameW-cw) + countSuffix
			rl.DrawTextEx(m.Font, topLbl, rl.NewVector2(nameX, row.Y+3), 10.0, 0.4, cName)
			sysLbl := truncateToWidth(m.Font, g.Name, 8.4, 0.35, maxNameW)
			rl.DrawTextEx(m.Font, sysLbl, rl.NewVector2(nameX, row.Y+15), 8.4, 0.35, cSys)
		} else {
			topLbl := truncateToWidth(m.Font, g.Name, 10.2, 0.4, maxNameW-cw) + countSuffix
			rl.DrawTextEx(m.Font, topLbl, rl.NewVector2(nameX, row.Y+8), 10.2, 0.4, cName)
		}

		m.drawMiniBtn(m.askBtnRect(row), "?", false, false, mouse, alphaMul)
		confirmingGroup := false
		if len(g.Items) == 1 {
			confirmingGroup = (m.confirmPID == g.Items[0].PID && rl.GetTime() <= m.confirmUntil)
		} else {
			confirmingGroup = (m.confirmGroup == g.Key && rl.GetTime() <= m.confirmUntil)
		}
		killLbl := "X"
		if confirmingGroup {
			killLbl = "ОК"
		}
		m.drawMiniBtn(m.killBtnRect(row), killLbl, false, confirmingGroup, mouse, alphaMul)

		if isExpanded {
			sepCol := ColLine
			sepCol.A = uint8(210 * alphaMul)
			rl.DrawLine(int32(card.X+6), int32(row.Y+monGroupRowH), int32(card.X+card.Width-6), int32(row.Y+monGroupRowH), sepCol)

			clipTop := maxFloat(vp.Y, row.Y+monGroupRowH+1)
			clipBot := minFloat(vp.Y+vp.Height, card.Y+card.Height-1)
			if clipBot > clipTop+1 {
				uiBeginScissor(int32(vp.X)+1, int32(clipTop), int32(vp.Width)-2, int32(clipBot-clipTop))

				subY := row.Y + monGroupRowH + 3
				for idx, item := range g.Items {
					subRect := rl.NewRectangle(vp.X, subY, vp.Width, monChildRowH)
					if subY+monChildRowH >= clipTop && subY <= clipBot {
						subMet := m.formatItemMetric(item, gs)
						subHover := !m.pinDragging && inViewport && rl.CheckCollisionPointRec(mouse, subRect) && mouse.Y >= clipTop && mouse.Y <= clipBot
						if subHover {
							rl.DrawRectangleRec(rl.NewRectangle(card.X+4, subY, card.Width-8, monChildRowH-1), color.RGBA{18, 44, 72, uint8(255 * alphaMul)})
							hoveredFull = fmt.Sprintf("%s • PID %d (%s)", item.Name, item.PID, subMet)
						}

						treeCol := ColLine
						treeCol.A = uint8(180 * alphaMul)
						rl.DrawLine(int32(card.X+11), int32(subY), int32(card.X+11), int32(subY+monChildRowH*0.5), treeCol)
						rl.DrawLine(int32(card.X+11), int32(subY+monChildRowH*0.5), int32(card.X+18), int32(subY+monChildRowH*0.5), treeCol)

						pidLbl := fmt.Sprintf("#%-2d PID %d", idx+1, item.PID)
						cPid := ColText
						cPid.A = uint8(205 * alphaMul)
						rl.DrawTextEx(m.Font, pidLbl, rl.NewVector2(card.X+22, subY+5), 9.5, 0.5, cPid)

						smw := rl.MeasureTextEx(m.Font, subMet, 9.5, 0.5).X
						cSM := ColMuted
						cSM.A = uint8(230 * alphaMul)
						rl.DrawTextEx(m.Font, subMet, rl.NewVector2(subRect.X+subRect.Width-55-smw, subY+5), 9.5, 0.5, cSM)

						confSub := (m.confirmPID == item.PID && rl.GetTime() <= m.confirmUntil)
						sLbl := "X"
						if confSub {
							sLbl = "ОК"
						}
						m.drawMiniBtn(m.subKillBtnRect(subRect), sLbl, false, confSub, mouse, alphaMul)
					}
					subY += monChildRowH
				}

				uiBeginScissor(int32(vp.X)-1, int32(vp.Y)-1, int32(vp.Width)+2, int32(vp.Height)+2)
			}
		}

		y += cardH
	}

	// Тонкая голубая линия вставки при перетаскивании закреплённой строки
	if m.pinDragging && m.pinDropIdx >= 0 && m.pinDropIdx < len(pinSlots) {
		ly := pinSlots[m.pinDropIdx]
		if ly >= vp.Y && ly <= vp.Y+vp.Height {
			lineCol := colBrightCyan
			lineCol.A = uint8(220 * alphaMul)
			x1 := vp.X + 10
			x2 := vp.X + vp.Width - 10
			rl.DrawLineEx(rl.NewVector2(x1, ly), rl.NewVector2(x2, ly), 1.2, lineCol)
			rl.DrawCircleV(rl.NewVector2(x1, ly), 1.5, lineCol)
			rl.DrawCircleV(rl.NewVector2(x2, ly), 1.5, lineCol)
		}
	}

	rl.EndScissorMode()

	// 5. Ползунок прокрутки
	track := m.scrollTrackRect(cx, cy)
	if thumb, maxScroll := m.scrollThumbRect(track, vp.Height, totalH); maxScroll > 0 {
		tCol := ColLine
		tCol.A = uint8(130 * alphaMul)
		rl.DrawRectangleRounded(track, 0.8, 4, tCol)

		bCol := ColBorder
		if m.scrollDrag {
			bCol = rl.White
		} else if m.scrollHover {
			bCol = colBrightCyan
		}
		bCol.A = uint8(230 * alphaMul)
		rl.DrawRectangleRounded(thumb, 0.8, 4, bCol)
	}

	// 6. Компактная полоса Сети и Дисков
	stripRect := m.telemetryStripRect(cx, cy)
	m.drawTelemetryStrip(cx, stripRect.Y+2, netDown, netUp, netReady, disks, alphaMul)

	// 7. Строка статуса
	refRect := m.refreshBtnRect(cx, cy)
	refHover := rl.CheckCollisionPointRec(mouse, refRect)

	status := m.defaultStatusLine(th, gs, ramUsed, ramTotal, alertLvl, alertMsg)
	cSt := ColMuted
	if alertLvl == 2 {
		cSt = colCloseRed
	} else if alertLvl == 1 {
		cSt = color.RGBA{245, 158, 11, 255}
	}

	switch {
	case m.pinDragging:
		status = "Перестановка: " + truncateRunes(m.pinPressName, 18)
		cSt = colBrightCyan
	case rl.GetTime() < m.statusUntil && m.statusText != "":
		status = m.statusText
		cSt = colBrightCyan
	case refHover:
		status = "Обновить все датчики сейчас"
		cSt = colBrightCyan
	case rl.CheckCollisionPointRec(mouse, m.headerHoverRect(cx, cy)):
		status = m.formatHeaderMeta(uptime, bat)
		cSt = ColText
	case rl.CheckCollisionPointRec(mouse, sBtn):
		if m.searchOpen {
			status = "Сбросить и закрыть поиск"
		} else {
			status = "Поиск процесса по имени или PID"
		}
		cSt = ColText
	case rl.CheckCollisionPointRec(mouse, aiBtn):
		status = "Отправить сводку ПК на анализ ИИ"
		cSt = ColText
	case hoveredSort >= 0:
		status = m.sortHoverHint(hoveredSort, th, gs)
		cSt = ColText
	case rl.CheckCollisionPointRec(mouse, cpuR):
		parts := []string{fmt.Sprintf("ЦП %.1f%%", cpuP)}
		if th.HasCPUTemp {
			parts = append(parts, fmt.Sprintf("%.0f°C (%s)", math.Round(th.CPUTempC), th.CPUTempSource))
		}
		parts = append(parts, fmt.Sprintf("%d пот.", runtime.NumCPU()))
		if th.HasIGPULoad {
			parts = append(parts, fmt.Sprintf("iGPU %.0f%%", th.IGPULoad))
		}
		status = strings.Join(parts, " • ")
		cSt = ColText
	case rl.CheckCollisionPointRec(mouse, gpuR):
		gName := shortGPUName(th.GPUName)
		if gName == "" {
			gName = "GPU"
		}
		parts := []string{gName}
		if th.HasGPULoad {
			parts = append(parts, fmt.Sprintf("%.0f%%", th.GPULoad))
		}
		if th.HasGPUTemp {
			parts = append(parts, fmt.Sprintf("%.0f°C", math.Round(th.GPUTempC)))
		}
		if th.GPUMemTotalGB > 0 {
			parts = append(parts, fmt.Sprintf("%.1f/%.0fГ VRAM", th.GPUMemUsedGB, th.GPUMemTotalGB))
		}
		status = strings.Join(parts, " • ")
		cSt = ColText
	case rl.CheckCollisionPointRec(mouse, vramR):
		if th.GPUMemTotalGB > 0 {
			status = fmt.Sprintf("VRAM: %.2f / %.1f ГБ (%.0f%%)", th.GPUMemUsedGB, th.GPUMemTotalGB, vramPerc)
		} else if !gs.HasPDH {
			status = "VRAM: ожидание данных PDH..."
		} else {
			status = fmt.Sprintf("VRAM: %.1f ГБ (выделенная)", gs.VRAMUsedGB)
		}
		cSt = ColText
	case rl.CheckCollisionPointRec(mouse, ramR):
		status = fmt.Sprintf("ОЗУ: %.1f / %.1f ГБ (%.0f%%)", ramUsed, ramTotal, ramP)
		cSt = ColText
	case rl.CheckCollisionPointRec(mouse, stripRect):
		status = m.formatStripHover(netPeak, disks)
		cSt = ColText
	case hoveredFull != "":
		status = hoveredFull
		cSt = ColText
	}
	drawHubStatus(m.Font, cx, cy+85, status, cSt, alphaMul)

	// 8. Кнопка обновления с двумя закольцованными стрелками
	m.drawRefreshButton(refRect, refHover, alphaMul)
}

func (m *MonitorModule) formatHeaderMeta(uptime uint64, bat BatteryStatus) string {
	parts := make([]string, 0, 2)
	if uptime > 0 {
		parts = append(parts, "Аптайм "+formatUptime(uptime))
	}
	if bat.Present {
		switch {
		case bat.Charging:
			parts = append(parts, fmt.Sprintf("Бат %d%% (заряд)", bat.Percent))
		case bat.OnAC:
			parts = append(parts, fmt.Sprintf("Бат %d%% (сеть)", bat.Percent))
		case bat.LifeMin > 0:
			parts = append(parts, fmt.Sprintf("Бат %d%% (~%dч%dм)", bat.Percent, bat.LifeMin/60, bat.LifeMin%60))
		default:
			parts = append(parts, fmt.Sprintf("Бат %d%%", bat.Percent))
		}
	} else {
		parts = append(parts, "Питание: сеть")
	}
	return strings.Join(parts, " • ")
}

func (m *MonitorModule) formatStripHover(peakDown float64, disks []DiskInfo) string {
	var parts []string
	if len(disks) > 0 {
		for _, d := range disks {
			parts = append(parts, fmt.Sprintf("%s %.0f/%.0fГ", d.Label, d.FreeGB, d.TotalGB))
		}
	}
	if peakDown > 1024 {
		parts = append(parts, "Пик ↓"+formatBytesRate(peakDown)+"/с")
	}
	if len(parts) == 0 {
		return "Сеть и диски обновляются"
	}
	return strings.Join(parts, " • ")
}

func (m *MonitorModule) drawTelemetryStrip(cx, y float32, downBps, upBps float64, netReady bool, disks []DiskInfo, alphaMul float32) {
	type seg struct {
		text string
		col  color.RGBA
	}
	const fs = float32(8.3)
	const sp = float32(0.25)

	segs := make([]seg, 0, 8)
	if netReady {
		segs = append(segs, seg{text: "↓" + formatBytesRate(downBps), col: colBrightCyan})
		segs = append(segs, seg{text: " ↑" + formatBytesRate(upBps), col: ColMuted})
	} else {
		segs = append(segs, seg{text: "↓— ↑—", col: ColMuted})
	}

	totalW := float32(0)
	for _, sg := range segs {
		totalW += rl.MeasureTextEx(m.Font, sg.text, fs, sp).X
	}

	for i, d := range disks {
		if i >= 3 {
			break
		}
		prefix := " • "
		if i > 0 {
			prefix = " "
		}
		txt := fmt.Sprintf("%s%s%s", prefix, d.Label, formatDiskGB(d.FreeGB))
		w := rl.MeasureTextEx(m.Font, txt, fs, sp).X
		if i > 0 && totalW+w > 234 {
			break
		}
		col := ColText
		freeGB := d.FreeGB
		freePct := 100.0 - d.UsedPct
		switch {
		case freeGB < 5 || freePct < 5:
			col = colCloseRed
		case freeGB < 15 || freePct < 12:
			col = color.RGBA{245, 158, 11, 255}
		}
		segs = append(segs, seg{text: txt, col: col})
		totalW += w
	}

	x := cx - totalW*0.5
	for _, sg := range segs {
		c := sg.col
		c.A = uint8(225 * alphaMul)
		rl.DrawTextEx(m.Font, sg.text, rl.NewVector2(x, y), fs, sp, c)
		x += rl.MeasureTextEx(m.Font, sg.text, fs, sp).X
	}
}

func (m *MonitorModule) defaultStatusLine(th ThermalSnapshot, gs gpuTotalSnapshot, ramUsed, ramTotal float64, alertLvl int, alertMsg string) string {
	if alertLvl == 2 && alertMsg != "" {
		return "⚠ " + alertMsg
	}

	switch m.sortMode {
	case monSortIGPU:
		if !gs.HasPDH {
			return "iGPU: запуск опроса PDH..."
		}
		if !gs.HasIGPUAdapter {
			return "iGPU: видеочип ЦП не обнаружен"
		}
		nm := shortGPUName(gs.IGPUName)
		if nm == "" {
			nm = "iGPU"
		}
		return fmt.Sprintf("%s: %.0f%%", nm, gs.IGPULoad)

	case monSortVRAM:
		if th.GPUMemTotalGB > 0 {
			return fmt.Sprintf("VRAM: %.1f / %.1f ГБ", th.GPUMemUsedGB, th.GPUMemTotalGB)
		}
		if !gs.HasPDH {
			return "VRAM: запуск опроса PDH..."
		}
		return fmt.Sprintf("VRAM: %.1f ГБ (выделенная)", gs.VRAMUsedGB)

	case monSortGPU:
		nm := shortGPUName(th.GPUName)
		if nm == "" {
			nm = "GPU"
		}
		if th.HasGPULoad && th.HasGPUTemp {
			return fmt.Sprintf("%s: %.0f%% • %.0f°C", nm, th.GPULoad, math.Round(th.GPUTempC))
		}
		if !gs.HasPDH {
			return nm + ": запуск опроса PDH..."
		}
	}

	if th.HasCPUTemp || th.HasGPUTemp {
		parts := make([]string, 0, 2)
		if th.HasCPUTemp {
			parts = append(parts, fmt.Sprintf("ЦП %.0f°C", math.Round(th.CPUTempC)))
		}
		if th.HasGPUTemp {
			parts = append(parts, fmt.Sprintf("GPU %.0f°C", math.Round(th.GPUTempC)))
		}
		return strings.Join(parts, " • ")
	}
	return fmt.Sprintf("ОЗУ: %.1f/%.1f ГБ", ramUsed, ramTotal)
}

func (m *MonitorModule) sortHoverHint(mode int, th ThermalSnapshot, gs gpuTotalSnapshot) string {
	switch mode {
	case monSortCPU:
		return "Процессор (CPU %)"
	case monSortGPU:
		if nm := shortGPUName(th.GPUName); nm != "" {
			return "Видеокарта: " + nm
		}
		return "Дискретная видеокарта (GPU %)"
	case monSortIGPU:
		if nm := shortGPUName(gs.IGPUName); nm != "" {
			return "Видеочип ЦП: " + nm
		}
		return "Видеочип в процессоре (iGPU %)"
	case monSortVRAM:
		return "Выделенная видеопамять (VRAM МБ)"
	default:
		return "Оперативная память (RAM МБ)"
	}
}

func drawTriCCW(a, b, c rl.Vector2, col color.RGBA) {
	if (b.X-a.X)*(c.Y-a.Y)-(b.Y-a.Y)*(c.X-a.X) > 0 {
		rl.DrawTriangle(a, c, b, col)
	} else {
		rl.DrawTriangle(a, b, c, col)
	}
}

func drawSparkline(box rl.Rectangle, samples []float32, col color.RGBA, alphaMul float32) {
	n := len(samples)
	if n < 2 || box.Width <= 4 || box.Height <= 4 {
		return
	}
	fillCol := col
	fillCol.A = uint8(34 * alphaMul)
	lineCol := col
	lineCol.A = uint8(115 * alphaMul)

	stepX := box.Width / float32(monHistCap-1)
	startIdx := monHistCap - n
	baseY := box.Y + box.Height

	prev := rl.NewVector2(
		box.X+float32(startIdx)*stepX,
		baseY-(clamp01f(samples[0]/100.0))*box.Height,
	)
	for i := 1; i < n; i++ {
		cur := rl.NewVector2(
			box.X+float32(startIdx+i)*stepX,
			baseY-(clamp01f(samples[i]/100.0))*box.Height,
		)
		b0 := rl.NewVector2(prev.X, baseY)
		b1 := rl.NewVector2(cur.X, baseY)
		drawTriCCW(prev, b0, b1, fillCol)
		drawTriCCW(prev, b1, cur, fillCol)
		rl.DrawLineEx(prev, cur, 1.0, lineCol)
		prev = cur
	}
}

func (m *MonitorModule) drawMetricCard(
	rect rl.Rectangle,
	name, val, sub string,
	subCol color.RGBA,
	line3 string,
	perc float64,
	warn, selected, hovered bool,
	hist []float32,
	alphaMul float32,
) {
	bg := colInputBG
	if selected {
		bg = color.RGBA{12, 34, 58, 255}
	} else if hovered {
		bg = colSatHover
	}
	bg.A = uint8(float32(bg.A) * alphaMul)
	rl.DrawRectangleRounded(rect, 0.22, 6, bg)

	sparkCol := ColBorder
	if warn {
		sparkCol = colCloseRed
	}
	drawSparkline(rl.NewRectangle(rect.X+2, rect.Y+10, rect.Width-4, rect.Height-15), hist, sparkCol, alphaMul)

	border := ColBorder
	if warn {
		border = colCloseRed
	} else if selected || hovered {
		border = colBrightCyan
	}
	border.A = uint8(220 * alphaMul)
	rl.DrawRectangleRoundedLinesEx(rect, 0.22, 6, 1, border)

	cName := ColText
	cName.A = uint8(242 * alphaMul)
	rl.DrawTextEx(m.Font, name, rl.NewVector2(rect.X+3.5, rect.Y+2.5), 7.8, 0.15, cName)

	vw := rl.MeasureTextEx(m.Font, val, 7.8, 0.15).X
	cVal := ColBorder
	if warn {
		cVal = colCloseRed
	}
	cVal.A = uint8(248 * alphaMul)
	rl.DrawTextEx(m.Font, val, rl.NewVector2(rect.X+rect.Width-vw-3.5, rect.Y+2.5), 7.8, 0.15, cVal)

	sw := rl.MeasureTextEx(m.Font, sub, 7.8, 0.15).X
	subCol.A = uint8(240 * alphaMul)
	rl.DrawTextEx(m.Font, sub, rl.NewVector2(rect.X+(rect.Width-sw)*0.5, rect.Y+11.5), 7.8, 0.15, subCol)

	if line3 != "" {
		l3w := rl.MeasureTextEx(m.Font, line3, 6.8, 0.15).X
		c3 := ColMuted
		c3.A = uint8(210 * alphaMul)
		rl.DrawTextEx(m.Font, line3, rl.NewVector2(rect.X+(rect.Width-l3w)*0.5, rect.Y+20.5), 6.8, 0.15, c3)
	}

	track := rl.NewRectangle(rect.X+4, rect.Y+rect.Height-4.2, rect.Width-8, 2.4)
	cTr := ColLine
	cTr.A = uint8(170 * alphaMul)
	rl.DrawRectangleRounded(track, 0.8, 4, cTr)

	ratio := clamp01f(float32(perc / 100.0))
	if w := track.Width * ratio; w > 1 {
		rl.DrawRectangleRounded(rl.NewRectangle(track.X, track.Y, w, track.Height), 0.8, 4, border)
	}
}

func drawMiniPinIcon(cx, cy float32, col color.RGBA) {
	rl.DrawLineEx(rl.NewVector2(cx-2.6, cy-3.2), rl.NewVector2(cx+2.6, cy-3.2), 1.5, col)
	rl.DrawLineEx(rl.NewVector2(cx, cy-3.2), rl.NewVector2(cx, cy+0.3), 2.1, col)
	rl.DrawLineEx(rl.NewVector2(cx-3.1, cy+0.6), rl.NewVector2(cx+3.1, cy+0.6), 1.4, col)
	rl.DrawLineEx(rl.NewVector2(cx, cy+0.6), rl.NewVector2(cx, cy+3.9), 1.2, col)
}

func (m *MonitorModule) drawRefreshButton(rect rl.Rectangle, hovered bool, alphaMul float32) {
	bg := colInputBG
	border := ColBorder
	iconCol := ColBorder

	if m.refreshSpin > 0.01 {
		bg = colSatActive
		border = colBrightCyan
		iconCol = rl.White
	} else if hovered {
		bg = colSatHover
		border = colBrightCyan
		iconCol = rl.White
	}

	bg.A = uint8(float32(bg.A) * alphaMul)
	border.A = uint8(230 * alphaMul)
	iconCol.A = uint8(255 * alphaMul)

	rl.DrawRectangleRounded(rect, 0.5, 10, bg)
	rl.DrawRectangleRoundedLinesEx(rect, 0.5, 10, 1.2, border)

	spinProg := easeOutCubic(1.0 - m.refreshSpin)
	rot := float64(spinProg) * math.Pi * 2.0
	if m.refreshSpin <= 0.001 {
		rot = 0
	}

	icx := rect.X + rect.Width*0.5
	icy := rect.Y + rect.Height*0.5
	drawLoopedArrowsIcon(icx, icy, 7.2, rot, iconCol)
}

func drawSearchIcon(cx, cy, r float32, col color.RGBA) {
	ringCenter := rl.NewVector2(cx-1.0, cy-1.0)
	rl.DrawRing(ringCenter, r*0.52, r*0.86, 0, 360, 16, col)
	rl.DrawLineEx(
		rl.NewVector2(ringCenter.X+r*0.56, ringCenter.Y+r*0.56),
		rl.NewVector2(ringCenter.X+r*1.15, ringCenter.Y+r*1.15),
		1.5,
		col,
	)
}

func drawLoopedArrowsIcon(cx, cy, r float32, baseAngle float64, col color.RGBA) {
	const (
		gap  = 0.42
		segs = 14
	)

	for half := 0; half < 2; half++ {
		startA := baseAngle + float64(half)*math.Pi + gap
		endA := baseAngle + float64(half+1)*math.Pi - gap

		prev := rl.NewVector2(
			cx+r*float32(math.Cos(startA)),
			cy+r*float32(math.Sin(startA)),
		)
		for i := 1; i <= segs; i++ {
			a := startA + (endA-startA)*float64(i)/float64(segs)
			cur := rl.NewVector2(
				cx+r*float32(math.Cos(a)),
				cy+r*float32(math.Sin(a)),
			)
			rl.DrawLineEx(prev, cur, 1.7, col)
			prev = cur
		}

		tx := -float32(math.Sin(endA))
		ty := float32(math.Cos(endA))
		nx := float32(math.Cos(endA))
		ny := float32(math.Sin(endA))

		p := rl.NewVector2(cx+r*nx, cy+r*ny)
		tip := rl.NewVector2(p.X+tx*2.3, p.Y+ty*2.3)
		outer := rl.NewVector2(p.X-tx*2.6+nx*2.7, p.Y-ty*2.6+ny*2.7)
		inner := rl.NewVector2(p.X-tx*2.6-nx*2.7, p.Y-ty*2.6-ny*2.7)

		rl.DrawTriangle(tip, outer, inner, col)
	}
}

func (m *MonitorModule) drawMiniBtn(rect rl.Rectangle, label string, active, danger bool, mouse rl.Vector2, alphaMul float32) {
	m.drawMiniBtnFS(rect, label, 9.5, active, danger, mouse, alphaMul)
}

func (m *MonitorModule) drawMiniBtnFS(rect rl.Rectangle, label string, fontSize float32, active, danger bool, mouse rl.Vector2, alphaMul float32) {
	hovered := rl.CheckCollisionPointRec(mouse, rect)
	bg := colInputBG
	border := ColBorder
	txtCol := ColText

	switch {
	case danger:
		bg = color.RGBA{127, 29, 29, 255}
		border = colCloseRed
		txtCol = rl.White
	case active:
		bg = colSatActive
		border = colBrightCyan
		txtCol = rl.White
	case hovered:
		bg = colSatHover
		border = colBrightCyan
		txtCol = rl.White
	}

	bg.A = uint8(float32(bg.A) * alphaMul)
	border.A = uint8(220 * alphaMul)
	txtCol.A = uint8(255 * alphaMul)

	rl.DrawRectangleRounded(rect, 0.3, 6, bg)
	rl.DrawRectangleRoundedLinesEx(rect, 0.3, 6, 1, border)

	if label == "" {
		return
	}
	tw := rl.MeasureTextEx(m.Font, label, fontSize, 0.35).X
	rl.DrawTextEx(m.Font, label, rl.NewVector2(rect.X+(rect.Width-tw)/2, rect.Y+(rect.Height-fontSize)*0.5), fontSize, 0.35, txtCol)
}

func hasDistinctGroupName(g ProcessGroup) bool {
	if g.DisplayName == "" {
		return false
	}
	cleanSys := strings.TrimSuffix(strings.TrimSuffix(g.Name, ".exe"), ".EXE")
	return !strings.EqualFold(g.DisplayName, g.Name) && !strings.EqualFold(g.DisplayName, cleanSys)
}

func truncateRunes(s string, max int) string {
	rs := []rune(s)
	if len(rs) <= max {
		return s
	}
	if max <= 2 {
		return string(rs[:max])
	}
	return string(rs[:max-2]) + ".."
}

func maxFloat(a, b float32) float32 {
	if a > b {
		return a
	}
	return b
}
