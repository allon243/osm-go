package winapi

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"
)

type ThermalSnapshot struct {
	CPUTempC      float64
	HasCPUTemp    bool
	CPUTempSource string

	GPUTempC      float64
	HasGPUTemp    bool
	GPULoad       float64
	HasGPULoad    bool
	GPUMemUsedGB  float64
	GPUMemTotalGB float64
	GPUName       string

	IGPULoad    float64
	HasIGPULoad bool
	IGPUName    string
}

// --- Батарея и питание ноутбука (WinAPI GetSystemPowerStatus) ---

type systemPowerStatus struct {
	ACLineStatus        byte
	BatteryFlag         byte
	BatteryLifePercent  byte
	SystemStatusFlag    byte
	BatteryLifeTime     uint32
	BatteryFullLifeTime uint32
}

type BatteryStatus struct {
	Present  bool
	Charging bool
	OnAC     bool
	Percent  int
	LifeMin  int // -1 если время работы неизвестно или питание от сети
}

var procGetSystemPowerStatus = kernel32.NewProc("GetSystemPowerStatus")

func GetBatteryStatusWin() BatteryStatus {
	out := BatteryStatus{LifeMin: -1}
	if procGetSystemPowerStatus.Find() != nil {
		return out
	}
	var sps systemPowerStatus
	ret, _, _ := procGetSystemPowerStatus.Call(uintptr(unsafe.Pointer(&sps)))
	if ret == 0 {
		return out
	}
	out.OnAC = sps.ACLineStatus == 1
	if sps.BatteryFlag == 128 || sps.BatteryFlag == 255 {
		return out
	}
	out.Present = true
	out.Charging = (sps.BatteryFlag & 8) != 0
	if sps.BatteryLifePercent <= 100 {
		out.Percent = int(sps.BatteryLifePercent)
	}
	if sps.BatteryLifeTime != 0xFFFFFFFF && !out.OnAC {
		out.LifeMin = int(sps.BatteryLifeTime / 60)
	}
	return out
}

// --- NVIDIA NVML (нативное чтение без запуска консольных процессов) ---

type nvmlUtilization struct {
	GPU    uint32
	Memory uint32
}

type nvmlMemory struct {
	Total uint64
	Free  uint64
	Used  uint64
}

type NVMLReader struct {
	ready         bool
	utilFailed    bool
	utilErrLogged bool
	dll           *syscall.LazyDLL
	pInit         *syscall.LazyProc
	pShutdown     *syscall.LazyProc
	pCount        *syscall.LazyProc
	pHandle       *syscall.LazyProc
	pTemp         *syscall.LazyProc
	pUtil         *syscall.LazyProc
	pMem          *syscall.LazyProc
	pName         *syscall.LazyProc
	device        uintptr
	gpuName       string
}

func NewNVMLReader() *NVMLReader {
	candidates := []string{"nvml.dll"}
	if pf := os.Getenv("ProgramFiles"); pf != "" {
		candidates = append(candidates, filepath.Join(pf, "NVIDIA Corporation", "NVSMI", "nvml.dll"))
	}

	var dll *syscall.LazyDLL
	for _, path := range candidates {
		d := syscall.NewLazyDLL(path)
		if d.Load() == nil {
			dll = d
			break
		}
	}
	if dll == nil {
		return &NVMLReader{}
	}

	r := &NVMLReader{
		dll:       dll,
		pInit:     dll.NewProc("nvmlInit_v2"),
		pShutdown: dll.NewProc("nvmlShutdown"),
		pCount:    dll.NewProc("nvmlDeviceGetCount_v2"),
		pHandle:   dll.NewProc("nvmlDeviceGetHandleByIndex_v2"),
		pTemp:     dll.NewProc("nvmlDeviceGetTemperature"),
		pUtil:     dll.NewProc("nvmlDeviceGetUtilizationRates"),
		pMem:      dll.NewProc("nvmlDeviceGetMemoryInfo"),
		pName:     dll.NewProc("nvmlDeviceGetName"),
	}

	if r.pInit.Find() != nil || r.pCount.Find() != nil || r.pHandle.Find() != nil || r.pTemp.Find() != nil {
		return &NVMLReader{}
	}
	if ret, _, _ := r.pInit.Call(); ret != 0 {
		return &NVMLReader{}
	}

	var count uint32
	if ret, _, _ := r.pCount.Call(uintptr(unsafe.Pointer(&count))); ret != 0 || count == 0 {
		if r.pShutdown.Find() == nil {
			r.pShutdown.Call()
		}
		return &NVMLReader{}
	}

	var dev uintptr
	if ret, _, _ := r.pHandle.Call(0, uintptr(unsafe.Pointer(&dev))); ret != 0 || dev == 0 {
		if r.pShutdown.Find() == nil {
			r.pShutdown.Call()
		}
		return &NVMLReader{}
	}

	r.device = dev
	r.ready = true

	if r.pName.Find() == nil {
		var nameBuf [96]byte
		if ret, _, _ := r.pName.Call(dev, uintptr(unsafe.Pointer(&nameBuf[0])), uintptr(len(nameBuf))); ret == 0 {
			r.gpuName = cStringBytes(nameBuf[:])
		}
	}
	return r
}

func (r *NVMLReader) IsReady() bool {
	return r != nil && r.ready
}

func (r *NVMLReader) Close() {
	if r != nil && r.ready && r.pShutdown != nil && r.pShutdown.Find() == nil {
		r.pShutdown.Call()
		r.ready = false
	}
}

func (r *NVMLReader) Read(out *ThermalSnapshot) (gotTemp, gotLoad bool) {
	if r == nil || !r.ready || r.device == 0 {
		return false, false
	}

	if r.gpuName != "" {
		out.GPUName = r.gpuName
	}

	var temp uint32
	if ret, _, _ := r.pTemp.Call(r.device, 0, uintptr(unsafe.Pointer(&temp))); ret == 0 && temp > 0 && temp < 130 {
		out.GPUTempC = float64(temp)
		out.HasGPUTemp = true
		gotTemp = true
	}

	if r.pUtil != nil && r.pUtil.Find() == nil {
		var util nvmlUtilization
		ret, _, _ := r.pUtil.Call(r.device, uintptr(unsafe.Pointer(&util)))
		if ret == 0 && util.GPU <= 100 {
			out.GPULoad = float64(util.GPU)
			out.HasGPULoad = true
			gotLoad = true
			r.utilFailed = false
		} else {
			r.utilFailed = true
			if !r.utilErrLogged {
				r.utilErrLogged = true
				fmt.Printf("OSM NVML: GetUtilizationRates код %d (переход на PDH без nvidia-smi)\n", ret)
			}
		}
	} else {
		r.utilFailed = true
	}

	if r.pMem != nil && r.pMem.Find() == nil {
		var mem nvmlMemory
		if ret, _, _ := r.pMem.Call(r.device, uintptr(unsafe.Pointer(&mem))); ret == 0 && mem.Total > 0 {
			const gb = 1024.0 * 1024.0 * 1024.0
			out.GPUMemUsedGB = float64(mem.Used) / gb
			out.GPUMemTotalGB = float64(mem.Total) / gb
		}
	}

	return gotTemp, gotLoad
}

func cStringBytes(b []byte) string {
	for i, v := range b {
		if v == 0 {
			return strings.TrimSpace(string(b[:i]))
		}
	}
	return strings.TrimSpace(string(b))
}

// --- Запасной путь для NVIDIA через nvidia-smi (только если NVML полностью недоступен) ---

func ReadNvidiaSMIFallback(out *ThermalSnapshot) (gotTemp, gotLoad bool) {
	smiPath, err := exec.LookPath("nvidia-smi")
	if err != nil {
		if pf := os.Getenv("ProgramFiles"); pf != "" {
			cand := filepath.Join(pf, "NVIDIA Corporation", "NVSMI", "nvidia-smi.exe")
			if _, stErr := os.Stat(cand); stErr == nil {
				smiPath = cand
			}
		}
	}
	if smiPath == "" {
		return false, false
	}

	cmd := exec.Command(
		smiPath,
		"--query-gpu=name,temperature.gpu,utilization.gpu,memory.used,memory.total",
		"--format=csv,noheader,nounits",
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	raw, err := cmd.Output()
	if err != nil {
		return false, false
	}

	line := strings.TrimSpace(strings.Split(string(raw), "\n")[0])
	parts := strings.Split(line, ",")
	if len(parts) < 5 {
		return false, false
	}

	if out.GPUName == "" {
		out.GPUName = strings.TrimSpace(parts[0])
	}
	if !out.HasGPUTemp {
		if t, err := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64); err == nil && t > 0 && t < 130 {
			out.GPUTempC = t
			out.HasGPUTemp = true
			gotTemp = true
		}
	}
	if !out.HasGPULoad {
		if u, err := strconv.ParseFloat(strings.TrimSpace(parts[2]), 64); err == nil && u >= 0 && u <= 100 {
			out.GPULoad = u
			out.HasGPULoad = true
			gotLoad = true
		}
	}
	if out.GPUMemTotalGB <= 0 {
		if used, err := strconv.ParseFloat(strings.TrimSpace(parts[3]), 64); err == nil {
			if total, err2 := strconv.ParseFloat(strings.TrimSpace(parts[4]), 64); err2 == nil && total > 0 {
				out.GPUMemUsedGB = used / 1024.0
				out.GPUMemTotalGB = total / 1024.0
			}
		}
	}
	return gotTemp, gotLoad
}

// --- WMI-сенсоры температуры ЦП (и запасной GPU при наличии Libre/OpenHardwareMonitor) ---

type WMIThermalReader struct {
	locator    *ole.IDispatch
	unknown    *ole.IUnknown
	cpuSrcHint int // 0 = автопоиск, 1 = LHM, 2 = OHM, 3 = MSAcpi, 4 = ThermalZoneInfo
}

func NewWMIThermalReader() *WMIThermalReader {
	unk, err := oleutil.CreateObject("WbemScripting.SWbemLocator")
	if err != nil || unk == nil {
		return &WMIThermalReader{}
	}
	loc, err := unk.QueryInterface(ole.IID_IDispatch)
	if err != nil || loc == nil {
		unk.Release()
		return &WMIThermalReader{}
	}
	return &WMIThermalReader{
		unknown: unk,
		locator: loc,
	}
}

func (w *WMIThermalReader) Close() {
	if w == nil {
		return
	}
	if w.locator != nil {
		w.locator.Release()
		w.locator = nil
	}
	if w.unknown != nil {
		w.unknown.Release()
		w.unknown = nil
	}
}

func (w *WMIThermalReader) Read(out *ThermalSnapshot, needGPU bool) {
	if w == nil || w.locator == nil {
		return
	}

	trySource := func(src int) bool {
		switch src {
		case 1:
			return w.queryHardwareMonitor(`root\LibreHardwareMonitor`, "LHM", out, needGPU)
		case 2:
			return w.queryHardwareMonitor(`root\OpenHardwareMonitor`, "OHM", out, needGPU)
		case 3:
			return w.queryACPIThermal(out)
		case 4:
			return w.queryPerfThermalZone(out)
		}
		return false
	}

	if w.cpuSrcHint > 0 && trySource(w.cpuSrcHint) {
		return
	}
	w.cpuSrcHint = 0

	for src := 1; src <= 4; src++ {
		if trySource(src) {
			w.cpuSrcHint = src
			return
		}
	}
}

func (w *WMIThermalReader) queryHardwareMonitor(namespace, label string, out *ThermalSnapshot, needGPU bool) bool {
	svcRaw, err := oleutil.CallMethod(w.locator, "ConnectServer", nil, namespace)
	if err != nil || svcRaw == nil {
		return false
	}
	defer svcRaw.Clear()
	svc := svcRaw.ToIDispatch()
	if svc == nil {
		return false
	}

	resRaw, err := oleutil.CallMethod(svc, "ExecQuery", "SELECT Name, SensorType, Value FROM Sensor WHERE SensorType='Temperature' OR SensorType='Load'")
	if err != nil || resRaw == nil {
		return false
	}
	defer resRaw.Clear()
	res := resRaw.ToIDispatch()
	if res == nil {
		return false
	}

	var bestCPUPkg, bestCPUAny float64
	var bestGPUTemp, bestGPULoad float64
	hasGPULoad := false

	_ = oleutil.ForEach(res, func(v *ole.VARIANT) error {
		item := v.ToIDispatch()
		if item == nil {
			return nil
		}
		nameP, _ := oleutil.GetProperty(item, "Name")
		typeP, _ := oleutil.GetProperty(item, "SensorType")
		valP, _ := oleutil.GetProperty(item, "Value")
		if nameP != nil {
			defer nameP.Clear()
		}
		if typeP != nil {
			defer typeP.Clear()
		}
		if valP != nil {
			defer valP.Clear()
		}

		name := strings.ToLower(variantToString(nameP))
		sType := strings.ToLower(variantToString(typeP))
		val, ok := variantToFloat64(valP)
		if !ok {
			return nil
		}

		if sType == "temperature" && val >= 15 && val <= 120 {
			switch {
			case strings.Contains(name, "cpu package") || strings.Contains(name, "core (tctl") || strings.Contains(name, "tctl/tdie"):
				if val > bestCPUPkg {
					bestCPUPkg = val
				}
			case strings.Contains(name, "cpu") || strings.Contains(name, "core #"):
				if val > bestCPUAny {
					bestCPUAny = val
				}
			case needGPU && (strings.Contains(name, "gpu core") || strings.Contains(name, "gpu")):
				if val > bestGPUTemp {
					bestGPUTemp = val
				}
			}
		} else if needGPU && sType == "load" && strings.Contains(name, "gpu core") && val >= 0 && val <= 100 {
			bestGPULoad = val
			hasGPULoad = true
		}
		return nil
	})

	if bestCPUPkg > 0 {
		out.CPUTempC = bestCPUPkg
		out.HasCPUTemp = true
		out.CPUTempSource = label
	} else if bestCPUAny > 0 {
		out.CPUTempC = bestCPUAny
		out.HasCPUTemp = true
		out.CPUTempSource = label
	}

	if needGPU && bestGPUTemp > 0 && !out.HasGPUTemp {
		out.GPUTempC = bestGPUTemp
		out.HasGPUTemp = true
	}
	if needGPU && hasGPULoad && !out.HasGPULoad {
		out.GPULoad = bestGPULoad
		out.HasGPULoad = true
	}
	return out.HasCPUTemp
}

func (w *WMIThermalReader) queryACPIThermal(out *ThermalSnapshot) bool {
	svcRaw, err := oleutil.CallMethod(w.locator, "ConnectServer", nil, `root\WMI`)
	if err != nil || svcRaw == nil {
		return false
	}
	defer svcRaw.Clear()
	svc := svcRaw.ToIDispatch()
	if svc == nil {
		return false
	}

	resRaw, err := oleutil.CallMethod(svc, "ExecQuery", "SELECT CurrentTemperature FROM MSAcpi_ThermalZoneTemperature")
	if err != nil || resRaw == nil {
		return false
	}
	defer resRaw.Clear()
	res := resRaw.ToIDispatch()
	if res == nil {
		return false
	}

	best := 0.0
	_ = oleutil.ForEach(res, func(v *ole.VARIANT) error {
		item := v.ToIDispatch()
		if item == nil {
			return nil
		}
		p, err := oleutil.GetProperty(item, "CurrentTemperature")
		if err != nil || p == nil {
			return nil
		}
		defer p.Clear()
		if raw, ok := variantToFloat64(p); ok {
			if c, valid := normalizeKelvinToCelsius(raw); valid && c > best {
				best = c
			}
		}
		return nil
	})

	if best > 0 {
		out.CPUTempC = best
		out.HasCPUTemp = true
		out.CPUTempSource = "ACPI"
		return true
	}
	return false
}

func (w *WMIThermalReader) queryPerfThermalZone(out *ThermalSnapshot) bool {
	svcRaw, err := oleutil.CallMethod(w.locator, "ConnectServer", nil, `root\cimv2`)
	if err != nil || svcRaw == nil {
		return false
	}
	defer svcRaw.Clear()
	svc := svcRaw.ToIDispatch()
	if svc == nil {
		return false
	}

	resRaw, err := oleutil.CallMethod(svc, "ExecQuery", "SELECT Name, HighPrecisionTemperature, Temperature FROM Win32_PerfFormattedData_Counters_ThermalZoneInformation")
	if err != nil || resRaw == nil {
		return false
	}
	defer resRaw.Clear()
	res := resRaw.ToIDispatch()
	if res == nil {
		return false
	}

	bestPref := 0.0
	bestAny := 0.0

	_ = oleutil.ForEach(res, func(v *ole.VARIANT) error {
		item := v.ToIDispatch()
		if item == nil {
			return nil
		}

		nameP, _ := oleutil.GetProperty(item, "Name")
		hiP, _ := oleutil.GetProperty(item, "HighPrecisionTemperature")
		loP, _ := oleutil.GetProperty(item, "Temperature")
		if nameP != nil {
			defer nameP.Clear()
		}
		if hiP != nil {
			defer hiP.Clear()
		}
		if loP != nil {
			defer loP.Clear()
		}

		var c float64
		var valid bool
		if raw, ok := variantToFloat64(hiP); ok && raw > 0 {
			c, valid = normalizeKelvinToCelsius(raw)
		}
		if !valid {
			if raw, ok := variantToFloat64(loP); ok && raw > 0 {
				c, valid = normalizeKelvinToCelsius(raw)
			}
		}
		if !valid {
			return nil
		}

		name := strings.ToLower(variantToString(nameP))
		if strings.Contains(name, "cpu") || strings.Contains(name, "tz00") || strings.Contains(name, "thm") {
			if c > bestPref {
				bestPref = c
			}
		}
		if c > bestAny {
			bestAny = c
		}
		return nil
	})

	chosen := bestPref
	if chosen <= 0 {
		chosen = bestAny
	}
	if chosen > 0 {
		out.CPUTempC = chosen
		out.HasCPUTemp = true
		out.CPUTempSource = "WMI"
		return true
	}
	return false
}

func normalizeKelvinToCelsius(raw float64) (float64, bool) {
	c := raw
	switch {
	case raw > 2000 && raw < 4500:
		c = raw/10.0 - 273.15
	case raw > 250 && raw < 450:
		c = raw - 273.15
	}
	if c >= 15 && c <= 115 {
		return c, true
	}
	return 0, false
}

func variantToString(v *ole.VARIANT) string {
	if v == nil {
		return ""
	}
	if s, ok := v.Value().(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

func variantToFloat64(v *ole.VARIANT) (float64, bool) {
	if v == nil {
		return 0, false
	}
	switch x := v.Value().(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int64:
		return float64(x), true
	case int32:
		return float64(x), true
	case int16:
		return float64(x), true
	case int:
		return float64(x), true
	case uint64:
		return float64(x), true
	case uint32:
		return float64(x), true
	case uint16:
		return float64(x), true
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(x), 64); err == nil {
			return f, true
		}
	}
	return 0, false
}

func ShortGPUName(full string) string {
	s := strings.TrimSpace(full)
	s = strings.TrimPrefix(s, "NVIDIA ")
	s = strings.TrimPrefix(s, "GeForce ")
	s = strings.TrimPrefix(s, "Intel(R) ")
	s = strings.TrimPrefix(s, "Intel ")
	s = strings.ReplaceAll(s, "(R)", "")
	s = strings.TrimSuffix(s, " Laptop GPU")
	s = strings.TrimSuffix(s, " Graphics")
	return strings.Join(strings.Fields(s), " ")
}
