package winapi

import (
	"fmt"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	hkModAlt      = 0x0001
	hkModControl  = 0x0002
	hkModShift    = 0x0004
	hkModWin      = 0x0008
	hkModNoRepeat = 0x4000

	wmHotkey = 0x0312
	pmRemove = 0x0001

	vkControl = 0x11
	vkMenu    = 0x12 // Alt
	vkShift   = 0x10
	vkLWin    = 0x5B
	vkRWin    = 0x5C
)

var (
	hkUser32           = syscall.NewLazyDLL("user32.dll")
	hkRegisterHotKey   = hkUser32.NewProc("RegisterHotKey")
	hkUnregisterHotKey = hkUser32.NewProc("UnregisterHotKey")
	hkPeekMessageW     = hkUser32.NewProc("PeekMessageW")
	hkGetAsyncKeyState = hkUser32.NewProc("GetAsyncKeyState")
	hkSetForegroundWin = hkUser32.NewProc("SetForegroundWindow")
)

type hkPoint struct {
	X, Y int32
}

type hkMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      hkPoint
	LPriv   uint32
}

type HotkeyBinding struct {
	Action   string
	Combo    string
	HoldMode bool // true = отправлять Released:true, когда комбинацию отпустили
}

type HotkeyEvent struct {
	Action   string
	Released bool
}

type registeredHotkey struct {
	id       int32
	action   string
	mods     uint32
	vk       uint32
	holdMode bool
}

type GlobalHotkeyManager struct {
	cmdCh   chan func()
	stopCh  chan struct{}
	doneCh  chan struct{}
	eventCh chan HotkeyEvent
	once    sync.Once

	mu     sync.Mutex
	paused bool
	saved  []HotkeyBinding
	failed map[string]bool
}

func NewGlobalHotkeyManager() *GlobalHotkeyManager {
	m := &GlobalHotkeyManager{
		cmdCh:   make(chan func(), 16),
		stopCh:  make(chan struct{}),
		doneCh:  make(chan struct{}),
		eventCh: make(chan HotkeyEvent, 32),
		failed:  make(map[string]bool),
	}
	go m.loop()
	return m
}

func (m *GlobalHotkeyManager) IsFailed(action string) bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.failed[action]
}

func FocusWindowWin(hwnd uintptr) {
	if hwnd != 0 {
		hkSetForegroundWin.Call(hwnd)
	}
}

func isVKDown(vk uint32) bool {
	r, _, _ := hkGetAsyncKeyState.Call(uintptr(vk))
	return (r & 0x8000) != 0
}

func isComboStillHeld(mods, vk uint32) bool {
	if !isVKDown(vk) {
		return false
	}
	if mods&hkModControl != 0 && !isVKDown(vkControl) {
		return false
	}
	if mods&hkModAlt != 0 && !isVKDown(vkMenu) {
		return false
	}
	if mods&hkModShift != 0 && !isVKDown(vkShift) {
		return false
	}
	if mods&hkModWin != 0 && !isVKDown(vkLWin) && !isVKDown(vkRWin) {
		return false
	}
	return true
}

func (m *GlobalHotkeyManager) loop() {
	defer close(m.doneCh)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// Принудительно инициализируем Win32-очередь сообщений для этого потока до RegisterHotKey
	var msg hkMsg
	hkPeekMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 0)

	active := make(map[int32]registeredHotkey)
	var held *registeredHotkey

	unregisterAll := func() {
		if held != nil {
			m.pushEvent(HotkeyEvent{Action: held.action, Released: true})
			held = nil
		}
		for id := range active {
			hkUnregisterHotKey.Call(0, uintptr(id))
			delete(active, id)
		}
	}
	defer unregisterAll()

	applyNow := func(bindings []HotkeyBinding, paused bool) {
		unregisterAll()
		failedMap := make(map[string]bool)
		if paused {
			return
		}
		nextID := int32(1)
		var failedList []string
		for _, b := range bindings {
			mods, vk, ok := ParseHotkeyCombo(b.Combo)
			if !ok {
				continue
			}
			ret, _, callErr := hkRegisterHotKey.Call(0, uintptr(nextID), uintptr(mods|hkModNoRepeat), uintptr(vk))
			if ret != 0 {
				active[nextID] = registeredHotkey{
					id:       nextID,
					action:   b.Action,
					mods:     mods,
					vk:       vk,
					holdMode: b.HoldMode,
				}
				nextID++
			} else {
				failedMap[b.Action] = true
				failedList = append(failedList, fmt.Sprintf("%s=%s (%v)", b.Action, b.Combo, callErr))
			}
		}
		m.mu.Lock()
		m.failed = failedMap
		m.mu.Unlock()

		if len(failedList) > 0 {
			fmt.Printf("OSM HOTKEYS: активны %d, заняты системой: %s\n", len(active), strings.Join(failedList, ", "))
		} else if len(active) > 0 {
			fmt.Printf("OSM HOTKEYS: зарегистрировано %d глобальных хоткеев\n", len(active))
		}
	}

	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-m.stopCh:
			return
		case fn := <-m.cmdCh:
			fn()
			m.mu.Lock()
			cp := append([]HotkeyBinding(nil), m.saved...)
			p := m.paused
			m.mu.Unlock()
			applyNow(cp, p)
		case <-ticker.C:
			for {
				ret, _, _ := hkPeekMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, pmRemove)
				if ret == 0 {
					break
				}
				if msg.Message == wmHotkey {
					id := int32(msg.WParam)
					if reg, ok := active[id]; ok {
						if reg.holdMode {
							if held == nil {
								regCopy := reg
								held = &regCopy
								fmt.Println("OSM HOTKEY START:", reg.action)
								m.pushEvent(HotkeyEvent{Action: reg.action, Released: false})
							}
						} else {
							fmt.Println("OSM HOTKEY:", reg.action)
							m.pushEvent(HotkeyEvent{Action: reg.action, Released: false})
						}
					}
				}
			}

			if held != nil && !isComboStillHeld(held.mods, held.vk) {
				act := held.action
				held = nil
				m.pushEvent(HotkeyEvent{Action: act, Released: true})
			}
		}
	}
}

func (m *GlobalHotkeyManager) pushEvent(ev HotkeyEvent) {
	select {
	case m.eventCh <- ev:
	default:
	}
}

func (m *GlobalHotkeyManager) Apply(bindings []HotkeyBinding) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.saved = append([]HotkeyBinding(nil), bindings...)
	m.mu.Unlock()
	select {
	case m.cmdCh <- func() {}:
	default:
	}
}

func (m *GlobalHotkeyManager) SetPaused(paused bool) {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.paused == paused {
		m.mu.Unlock()
		return
	}
	m.paused = paused
	m.mu.Unlock()
	select {
	case m.cmdCh <- func() {}:
	default:
	}
}

func (m *GlobalHotkeyManager) Poll() []HotkeyEvent {
	if m == nil {
		return nil
	}
	var out []HotkeyEvent
	for {
		select {
		case ev := <-m.eventCh:
			out = append(out, ev)
		default:
			return out
		}
	}
}

func (m *GlobalHotkeyManager) Close() {
	if m == nil {
		return
	}
	m.once.Do(func() {
		close(m.stopCh)
		<-m.doneCh
	})
}

func ParseHotkeyCombo(combo string) (mods uint32, vk uint32, ok bool) {
	clean := strings.TrimSpace(combo)
	if clean == "" || strings.EqualFold(clean, "NONE") || strings.EqualFold(clean, "ВЫКЛ") {
		return 0, 0, false
	}
	parts := strings.Split(clean, "+")
	for _, raw := range parts {
		p := strings.ToUpper(strings.TrimSpace(raw))
		if p == "" {
			continue
		}
		switch p {
		case "CTRL", "CONTROL":
			mods |= hkModControl
		case "ALT":
			mods |= hkModAlt
		case "SHIFT":
			mods |= hkModShift
		case "WIN", "SUPER":
			mods |= hkModWin
		default:
			if v, valid := keyNameToVK(p); valid {
				vk = v
			} else {
				return 0, 0, false
			}
		}
	}
	if vk == 0 {
		return 0, 0, false
	}
	return mods, vk, true
}

func keyNameToVK(k string) (uint32, bool) {
	if len(k) == 1 {
		ch := k[0]
		if ch >= 'A' && ch <= 'Z' {
			return uint32(ch), true
		}
		if ch >= '0' && ch <= '9' {
			return uint32(ch), true
		}
	}
	switch k {
	case "SPACE":
		return 0x20, true
	case "TAB":
		return 0x09, true
	case "ENTER":
		return 0x0D, true
	case "INSERT", "INS":
		return 0x2D, true
	case "DELETE", "DEL":
		return 0x2E, true
	case "HOME":
		return 0x24, true
	case "END":
		return 0x23, true
	case "PGUP", "PAGEUP":
		return 0x21, true
	case "PGDN", "PAGEDOWN":
		return 0x22, true
	case "UP":
		return 0x26, true
	case "DOWN":
		return 0x28, true
	case "LEFT":
		return 0x25, true
	case "RIGHT":
		return 0x27, true
	case "F1":
		return 0x70, true
	case "F2":
		return 0x71, true
	case "F3":
		return 0x72, true
	case "F4":
		return 0x73, true
	case "F5":
		return 0x74, true
	case "F6":
		return 0x75, true
	case "F7":
		return 0x76, true
	case "F8":
		return 0x77, true
	case "F9":
		return 0x78, true
	case "F10":
		return 0x79, true
	case "F11":
		return 0x7A, true
	case "F12":
		return 0x7B, true
	case "`", "~":
		return 0xC0, true
	case "-":
		return 0xBD, true
	case "=":
		return 0xBB, true
	case "[":
		return 0xDB, true
	case "]":
		return 0xDD, true
	case `\`:
		return 0xDC, true
	case ";":
		return 0xBA, true
	case "'":
		return 0xDE, true
	case ",":
		return 0xBC, true
	case ".":
		return 0xBE, true
	case "/":
		return 0xBF, true
	}
	return 0, false
}
