package winapi

import (
	"fmt"
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"github.com/go-ole/go-ole"
)

type GPUProcStat struct {
	DGPU   float64
	IGPU   float64
	VRAMMB float64
}

type GPUTotalSnapshot struct {
	HasPDH         bool
	HasDGPUAdapter bool
	HasIGPUAdapter bool
	DGPUName       string
	IGPUName       string
	DGPULoad       float64
	IGPULoad       float64
	VRAMUsedGB     float64
	VRAMTotalGB    float64
	UpdatedNano    int64
}

// --- DXGI: классификация адаптеров dGPU / iGPU по LUID ---

type comObj struct {
	vtbl *[16]uintptr
}

type dxgiLUID struct {
	LowPart  uint32
	HighPart int32
}

type dxgiAdapterDesc1 struct {
	Description           [128]uint16
	VendorId              uint32
	DeviceId              uint32
	SubSysId              uint32
	Revision              uint32
	DedicatedVideoMemory  uintptr
	DedicatedSystemMemory uintptr
	SharedSystemMemory    uintptr
	AdapterLuid           dxgiLUID
	Flags                 uint32
	_                     uint32
}

var (
	dxgiDLL                = syscall.NewLazyDLL("dxgi.dll")
	procCreateDXGIFactory1 = dxgiDLL.NewProc("CreateDXGIFactory1")

	iidIDXGIFactory1 = ole.GUID{
		Data1: 0x770aae78,
		Data2: 0xf26f,
		Data3: 0x4dba,
		Data4: [8]byte{0xa8, 0x29, 0x25, 0x3c, 0x83, 0xd1, 0xb3, 0x87},
	}
)

type adapterRegistry struct {
	dgpuLUIDs  map[string]bool
	igpuLUIDs  map[string]bool
	dgpuName   string
	igpuName   string
	dgpuVRAMGB float64
	igpuVRAMGB float64
}

func makeLUIDKey(high int32, low uint32) string {
	return fmt.Sprintf("%08x_%08x", uint32(high), low)
}

func enumDXGIAdapters() adapterRegistry {
	reg := adapterRegistry{
		dgpuLUIDs: make(map[string]bool),
		igpuLUIDs: make(map[string]bool),
	}

	if dxgiDLL.Load() != nil || procCreateDXGIFactory1.Find() != nil {
		return reg
	}

	var factory *comObj
	hr, _, _ := procCreateDXGIFactory1.Call(
		uintptr(unsafe.Pointer(&iidIDXGIFactory1)),
		uintptr(unsafe.Pointer(&factory)),
	)
	if uint32(hr) != 0 || factory == nil || factory.vtbl == nil {
		return reg
	}
	defer syscall.SyscallN(factory.vtbl[2], uintptr(unsafe.Pointer(factory))) // Release

	const (
		dxgiFlagSoftware = 2
		discreteVRAMMin  = uintptr(1536) * 1024 * 1024 // ~1.5 ГБ для отличия дискретки Intel/AMD от встройки
		gbBytes          = 1024.0 * 1024.0 * 1024.0
	)

	for idx := uint32(0); idx < 16; idx++ {
		var adapter *comObj
		r, _, _ := syscall.SyscallN(
			factory.vtbl[12], // IDXGIFactory1::EnumAdapters1
			uintptr(unsafe.Pointer(factory)),
			uintptr(idx),
			uintptr(unsafe.Pointer(&adapter)),
		)
		if uint32(r) != 0 || adapter == nil || adapter.vtbl == nil {
			break
		}

		var desc dxgiAdapterDesc1
		dr, _, _ := syscall.SyscallN(
			adapter.vtbl[10], // IDXGIAdapter1::GetDesc1
			uintptr(unsafe.Pointer(adapter)),
			uintptr(unsafe.Pointer(&desc)),
		)
		syscall.SyscallN(adapter.vtbl[2], uintptr(unsafe.Pointer(adapter))) // Release
		if uint32(dr) != 0 {
			continue
		}
		if desc.Flags&dxgiFlagSoftware != 0 {
			continue
		}

		name := strings.TrimSpace(syscall.UTF16ToString(desc.Description[:]))
		key := makeLUIDKey(desc.AdapterLuid.HighPart, desc.AdapterLuid.LowPart)
		vramGB := float64(desc.DedicatedVideoMemory) / gbBytes

		isDGPU := false
		switch desc.VendorId {
		case 0x10DE: // NVIDIA — всегда дискретная на ПК/ноутбуках
			isDGPU = true
		case 0x8086, 0x1002: // Intel / AMD
			isDGPU = desc.DedicatedVideoMemory >= discreteVRAMMin
		default:
			isDGPU = desc.DedicatedVideoMemory >= discreteVRAMMin
		}

		if isDGPU {
			reg.dgpuLUIDs[key] = true
			if reg.dgpuName == "" {
				reg.dgpuName = name
			}
			if vramGB > reg.dgpuVRAMGB {
				reg.dgpuVRAMGB = vramGB
			}
		} else {
			reg.igpuLUIDs[key] = true
			if reg.igpuName == "" {
				reg.igpuName = name
			}
			if vramGB > reg.igpuVRAMGB {
				reg.igpuVRAMGB = vramGB
			}
		}
	}

	return reg
}

// --- Windows PDH: нагрузка dGPU/iGPU и выделенная VRAM по процессам ---

const (
	pdhFmtDouble        = 0x00000200
	pdhMoreData         = 0x800007D2
	pdhCStatusValidData = 0x00000000
	pdhCStatusNewData   = 0x00000001
)

var (
	pdhDLL                           = syscall.NewLazyDLL("pdh.dll")
	procPdhOpenQueryW                = pdhDLL.NewProc("PdhOpenQueryW")
	procPdhAddEnglishCounterW        = pdhDLL.NewProc("PdhAddEnglishCounterW")
	procPdhCollectQueryData          = pdhDLL.NewProc("PdhCollectQueryData")
	procPdhGetFormattedCounterArrayW = pdhDLL.NewProc("PdhGetFormattedCounterArrayW")
	procPdhCloseQuery                = pdhDLL.NewProc("PdhCloseQuery")
)

type pdhFmtCounterValueDoubleItemW struct {
	szName      *uint16
	cStatus     uint32
	_           uint32
	doubleValue float64
}

type PDHGPUReader struct {
	adapters   adapterRegistry
	hQuery     uintptr
	hEngine    uintptr
	hDedicated uintptr
	ready      bool
	hasBase    bool
}

func NewPDHGPUReader() *PDHGPUReader {
	r := &PDHGPUReader{
		adapters: enumDXGIAdapters(),
	}
	if pdhDLL.Load() != nil ||
		procPdhOpenQueryW.Find() != nil ||
		procPdhAddEnglishCounterW.Find() != nil ||
		procPdhCollectQueryData.Find() != nil ||
		procPdhGetFormattedCounterArrayW.Find() != nil ||
		procPdhCloseQuery.Find() != nil {
		return r
	}

	var hQuery uintptr
	ret, _, _ := procPdhOpenQueryW.Call(0, 0, uintptr(unsafe.Pointer(&hQuery)))
	if uint32(ret) != 0 || hQuery == 0 {
		return r
	}
	r.hQuery = hQuery

	addCounter := func(path string) uintptr {
		p, err := syscall.UTF16PtrFromString(path)
		if err != nil {
			return 0
		}
		var hCounter uintptr
		cr, _, _ := procPdhAddEnglishCounterW.Call(
			r.hQuery,
			uintptr(unsafe.Pointer(p)),
			0,
			uintptr(unsafe.Pointer(&hCounter)),
		)
		if uint32(cr) != 0 {
			return 0
		}
		return hCounter
	}

	r.hEngine = addCounter(`\GPU Engine(*)\Utilization Percentage`)
	r.hDedicated = addCounter(`\GPU Process Memory(*)\Dedicated Usage`)

	if r.hEngine == 0 && r.hDedicated == 0 {
		r.Close()
		return r
	}
	r.ready = true
	return r
}

func (r *PDHGPUReader) Close() {
	if r == nil {
		return
	}
	if r.hQuery != 0 {
		procPdhCloseQuery.Call(r.hQuery)
		r.hQuery = 0
		r.hEngine = 0
		r.hDedicated = 0
	}
	r.ready = false
	r.hasBase = false
}

// CollectBaseline снимает первый базовый отсчёт (требуется для счётчика загрузки GPU).
func (r *PDHGPUReader) CollectBaseline() bool {
	if r == nil || !r.ready || r.hQuery == 0 {
		return false
	}
	ret, _, _ := procPdhCollectQueryData.Call(r.hQuery)
	if uint32(ret) != 0 {
		return false
	}
	r.hasBase = true
	return true
}

func (r *PDHGPUReader) IsReady() bool {
	return r != nil && r.ready
}

func (r *PDHGPUReader) Collect() (map[int32]GPUProcStat, GPUTotalSnapshot, bool) {
	snap := GPUTotalSnapshot{
		HasDGPUAdapter: len(r.adapters.dgpuLUIDs) > 0,
		HasIGPUAdapter: len(r.adapters.igpuLUIDs) > 0,
		DGPUName:       r.adapters.dgpuName,
		IGPUName:       r.adapters.igpuName,
		VRAMTotalGB:    r.adapters.dgpuVRAMGB,
	}
	if !snap.HasDGPUAdapter && r.adapters.igpuVRAMGB > 0 {
		snap.VRAMTotalGB = r.adapters.igpuVRAMGB
	}

	if r == nil || !r.ready || r.hQuery == 0 {
		return nil, snap, false
	}

	ret, _, _ := procPdhCollectQueryData.Call(r.hQuery)
	if uint32(ret) != 0 {
		return nil, snap, false
	}
	r.hasBase = true

	procs := make(map[int32]GPUProcStat)

	// 1. Загрузка движков dGPU и iGPU (как в Диспетчере задач: сумма по engtype, максимум среди типов)
	if r.hEngine != 0 {
		items, err := readPDHCounterArrayDouble(r.hEngine)
		if err == nil && len(items) > 0 {
			type procEngKey struct {
				pid     int32
				luid    string
				engType string
			}
			type totalEngKey struct {
				luid    string
				engType string
			}
			procEng := make(map[procEngKey]float64, len(items))
			totalEng := make(map[totalEngKey]float64)

			for _, it := range items {
				if it.cStatus != pdhCStatusValidData && it.cStatus != pdhCStatusNewData {
					continue
				}
				if it.doubleValue <= 0.001 || it.szName == nil {
					continue
				}
				name := utf16PtrToString(it.szName)
				pid, luid, engType, ok := parseGPUPDHInstance(name)
				if !ok {
					continue
				}
				if !r.adapters.dgpuLUIDs[luid] && !r.adapters.igpuLUIDs[luid] {
					continue
				}
				if engType == "" {
					engType = "other"
				}
				procEng[procEngKey{pid: pid, luid: luid, engType: engType}] += it.doubleValue
				totalEng[totalEngKey{luid: luid, engType: engType}] += it.doubleValue
			}

			for k, sum := range procEng {
				if sum > 100 {
					sum = 100
				}
				st := procs[k.pid]
				if r.adapters.dgpuLUIDs[k.luid] {
					if sum > st.DGPU {
						st.DGPU = sum
					}
				} else if r.adapters.igpuLUIDs[k.luid] {
					if sum > st.IGPU {
						st.IGPU = sum
					}
				}
				procs[k.pid] = st
			}

			for k, sum := range totalEng {
				if sum > 100 {
					sum = 100
				}
				if r.adapters.dgpuLUIDs[k.luid] {
					if sum > snap.DGPULoad {
						snap.DGPULoad = sum
					}
				} else if r.adapters.igpuLUIDs[k.luid] {
					if sum > snap.IGPULoad {
						snap.IGPULoad = sum
					}
				}
			}
		}
	}

	// 2. Выделенная видеопамять (Dedicated VRAM) по процессам
	if r.hDedicated != 0 {
		items, err := readPDHCounterArrayDouble(r.hDedicated)
		if err == nil && len(items) > 0 {
			const mb = 1024.0 * 1024.0
			var totalVRAMMB float64
			for _, it := range items {
				if it.cStatus != pdhCStatusValidData && it.cStatus != pdhCStatusNewData {
					continue
				}
				if it.doubleValue <= 0 || it.szName == nil {
					continue
				}
				name := utf16PtrToString(it.szName)
				pid, luid, _, ok := parseGPUPDHInstance(name)
				if !ok {
					continue
				}
				if snap.HasDGPUAdapter {
					if !r.adapters.dgpuLUIDs[luid] {
						continue
					}
				} else if !r.adapters.igpuLUIDs[luid] {
					continue
				}
				vmb := it.doubleValue / mb
				st := procs[pid]
				st.VRAMMB += vmb
				procs[pid] = st
				totalVRAMMB += vmb
			}
			snap.VRAMUsedGB = totalVRAMMB / 1024.0
		}
	}

	snap.HasPDH = true
	return procs, snap, true
}

func readPDHCounterArrayDouble(hCounter uintptr) ([]pdhFmtCounterValueDoubleItemW, error) {
	if hCounter == 0 {
		return nil, nil
	}
	var bufSize uint32
	var itemCount uint32
	elemSize := uint32(unsafe.Sizeof(pdhFmtCounterValueDoubleItemW{}))

	for attempt := 0; attempt < 3; attempt++ {
		ret, _, _ := procPdhGetFormattedCounterArrayW.Call(
			hCounter,
			pdhFmtDouble,
			uintptr(unsafe.Pointer(&bufSize)),
			uintptr(unsafe.Pointer(&itemCount)),
			0,
		)
		if uint32(ret) != pdhMoreData {
			if uint32(ret) != 0 {
				return nil, fmt.Errorf("pdh size: 0x%x", uint32(ret))
			}
			return nil, nil
		}
		if bufSize == 0 {
			return nil, nil
		}

		nElems := (bufSize + elemSize - 1) / elemSize
		items := make([]pdhFmtCounterValueDoubleItemW, nElems+8)
		bufSize = uint32(len(items)) * elemSize
		ret, _, _ = procPdhGetFormattedCounterArrayW.Call(
			hCounter,
			pdhFmtDouble,
			uintptr(unsafe.Pointer(&bufSize)),
			uintptr(unsafe.Pointer(&itemCount)),
			uintptr(unsafe.Pointer(&items[0])),
		)
		if uint32(ret) == pdhMoreData {
			continue
		}
		if uint32(ret) != 0 {
			return nil, fmt.Errorf("pdh array: 0x%x", uint32(ret))
		}
		if int(itemCount) > len(items) {
			itemCount = uint32(len(items))
		}
		return items[:itemCount], nil
	}
	return nil, fmt.Errorf("pdh array overflow")
}

func parseGPUPDHInstance(name string) (pid int32, luidKey string, engType string, ok bool) {
	s := strings.ToLower(strings.TrimSpace(name))
	if !strings.HasPrefix(s, "pid_") {
		return 0, "", "", false
	}
	parts := strings.Split(s, "_")
	if len(parts) < 5 || parts[2] != "luid" {
		return 0, "", "", false
	}
	pid64, err := strconv.ParseInt(parts[1], 10, 32)
	if err != nil || pid64 <= 0 {
		return 0, "", "", false
	}
	hi, errH := strconv.ParseUint(parts[3], 0, 32)
	lo, errL := strconv.ParseUint(parts[4], 0, 32)
	if errH != nil || errL != nil {
		return 0, "", "", false
	}
	luidKey = fmt.Sprintf("%08x_%08x", uint32(hi), uint32(lo))
	for i := 5; i+1 < len(parts); i++ {
		if parts[i] == "engtype" {
			engType = strings.Join(parts[i+1:], "_")
			break
		}
	}
	return int32(pid64), luidKey, engType, true
}

func utf16PtrToString(p *uint16) string {
	if p == nil {
		return ""
	}
	const maxLen = 512
	s := unsafe.Slice(p, maxLen)
	n := 0
	for n < maxLen && s[n] != 0 {
		n++
	}
	return syscall.UTF16ToString(s[:n])
}
