package window

import (
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/yagofor/upstroke/internal/brand"
)

var (
	shell32     = windows.NewLazySystemDLL("shell32.dll")
	pNotifyIcon = shell32.NewProc("Shell_NotifyIconW")
	pHotkey     = user32.NewProc("RegisterHotKey")
	pNoHotkey   = user32.NewProc("UnregisterHotKey")
)

// noticeData is NOTIFYICONDATAW.
type noticeData struct {
	size             uint32
	hwnd             uintptr
	id, flags, msg   uint32
	icon             uintptr
	tip              [128]uint16
	state, stateMask uint32
	info             [256]uint16
	version          uint32
	title            [64]uint16
	infoFlags        uint32
	guid             windows.GUID
	balloonIcon      uintptr
}

// Notify shows a Windows notification. A click on it opens the chat window.
func (w *Window) Notify(text string) {
	w.do(func() {
		w.unnotify()
		var inst windows.Handle
		_ = windows.GetModuleHandleEx(0, nil, &inst)
		icon, _, _ := pLoadIcon.Call(uintptr(inst), 1)
		n := noticeData{hwnd: w.button, id: 1, flags: 1 | 2 | 4 | 0x10, msg: msgNotice, icon: icon}
		n.size = uint32(unsafe.Sizeof(n))
		put := func(to []uint16, s string) {
			u, err := windows.UTF16FromString(s)
			if err == nil {
				copy(to[:len(to)-1], u)
			}
		}
		put(n.tip[:], brand.Name)
		put(n.title[:], brand.Name)
		put(n.info[:], text)
		pNotifyIcon.Call(0, uintptr(unsafe.Pointer(&n)))
	})
}

func (w *Window) unnotify() {
	n := noticeData{hwnd: w.button, id: 1}
	n.size = uint32(unsafe.Sizeof(n))
	pNotifyIcon.Call(2, uintptr(unsafe.Pointer(&n)))
}

// Shown reports whether the user can see the chat window.
func (w *Window) Shown() bool {
	ch := make(chan bool, 1)
	w.do(func() { ch <- w.shown })
	return <-ch
}

// listen takes the shortcut Ctrl+Alt+U only while the user works in FL Studio
// or here. Elsewhere it may type a letter, as on a Polish keyboard.
func (w *Window) listen(on bool) {
	if on == w.hotkey {
		return
	}
	if w.hotkey = on; on {
		pHotkey.Call(w.host, 1, 0x4000|2|1, 'U')
	} else {
		pNoHotkey.Call(w.host, 1)
	}
}

// CloseStudio asks FL Studio to close, as its own close button does. It
// returns the process and its program, or 0 if FL Studio is not open.
func (w *Window) CloseStudio() (pid uint32, exe string) {
	done := make(chan struct{})
	w.do(func() {
		defer close(done)
		if w.fl != 0 && truth(pIsWindow, w.fl) {
			pid, exe = w.flPID, pathOf(w.flPID)
			pSetForeground.Call(w.fl) // it may ask about unsaved work
			pPostMessage.Call(w.fl, wmClose, 0, 0)
		}
	})
	<-done
	return
}
