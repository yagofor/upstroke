package midi

import (
	"fmt"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	winmm           = windows.NewLazySystemDLL("winmm.dll")
	midiInNum       = winmm.NewProc("midiInGetNumDevs")
	midiInCaps      = winmm.NewProc("midiInGetDevCapsW")
	midiOutNum      = winmm.NewProc("midiOutGetNumDevs")
	midiOutCaps     = winmm.NewProc("midiOutGetDevCapsW")
	midiOutOpen     = winmm.NewProc("midiOutOpen")
	midiOutShortMsg = winmm.NewProc("midiOutShortMsg")
	midiOutClose    = winmm.NewProc("midiOutClose")
)

// The two capability structures begin alike; the output one is the longer.
type caps struct {
	mid, pid uint16
	version  uint32
	name     [32]uint16
	rest     [8]uint16
}

func list(num, get *windows.LazyProc, size uintptr) []string {
	n, _, _ := num.Call()
	out := make([]string, 0, n)
	for i := uintptr(0); i < n && i < 256; i++ {
		var c caps
		if r, _, _ := get.Call(i, uintptr(unsafe.Pointer(&c)), size); r != 0 {
			out = append(out, "") // keep the numbering
			continue
		}
		out = append(out, windows.UTF16ToString(c.name[:]))
	}
	return out
}

// Inputs lists the MIDI inputs other programs, such as FL Studio, can open.
func Inputs() []string { return list(midiInNum, midiInCaps, 76) }

// Outputs lists the MIDI outputs.
func Outputs() []string { return list(midiOutNum, midiOutCaps, 84) }

// Listening reports whether FL Studio has our own MIDI port open right now.
func Listening() bool { return signal(false) }

func signal(set bool) bool {
	name, _ := windows.UTF16PtrFromString(wakeEvent)
	h, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE|windows.SYNCHRONIZE, false, name)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	return !set || windows.SetEvent(h) == nil
}

// WakePort wakes our own MIDI port, or else sends to an output with the port's
// name, such as one made with loopMIDI. That one is opened when first needed.
type WakePort struct {
	port string
	mu   sync.Mutex
	h    uintptr
}

// Waker prepares the port with the given name.
func Waker(port string) *WakePort { return &WakePort{port: port} }

// Wake sends the message. If the port went away, it is looked up again.
func (w *WakePort) Wake() error {
	if signal(true) {
		return nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for range 2 {
		if w.h == 0 {
			i := -1
			for k, name := range Outputs() {
				if strings.EqualFold(name, w.port) {
					i = k
					break
				}
			}
			if i < 0 {
				return fmt.Errorf("MIDI port not found")
			}
			if r, _, _ := midiOutOpen.Call(uintptr(unsafe.Pointer(&w.h)), uintptr(i), 0, 0, 0); r != 0 {
				w.h = 0
				return fmt.Errorf("MIDI port cannot be opened (%d)", r)
			}
		}
		if r, _, _ := midiOutShortMsg.Call(w.h, wakeMessage); r == 0 {
			return nil
		}
		w.close()
	}
	return fmt.Errorf("MIDI port does not accept messages")
}

func (w *WakePort) close() {
	if w.h != 0 {
		midiOutClose.Call(w.h)
		w.h = 0
	}
}

// Close releases the port.
func (w *WakePort) Close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.close()
}
