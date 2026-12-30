package window

import (
	"errors"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Copy puts text on the clipboard.
func (w *Window) Copy(text string) error {
	u, err := windows.UTF16FromString(text)
	if err != nil {
		return err
	}
	done := make(chan error, 1)
	w.do(func() { done <- w.copy(u) }) // the clipboard belongs to a window, and so to its thread
	select {
	case err = <-done:
		return err
	case <-time.After(5 * time.Second):
		return errClipboard
	}
}

var errClipboard = errors.New("the clipboard is in use")

func (w *Window) copy(u []uint16) error {
	open := false
	for range 10 { // another program may have it open for a moment
		if r, _, _ := pOpenClipboard.Call(w.host); r != 0 {
			open = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !open {
		return errClipboard
	}
	defer pCloseClipboard.Call()
	pEmptyClipboard.Call()
	// Windows takes this memory over when SetClipboardData succeeds.
	mem, err := windows.LocalAlloc(0, uint32(len(u)*2)) // fixed memory: the handle is its address
	if err != nil {
		return err
	}
	copy(unsafe.Slice(*(**uint16)(unsafe.Pointer(&mem)), len(u)), u)
	if r, _, err := pSetClipboardData.Call(13, mem); r == 0 { // CF_UNICODETEXT
		_, _ = windows.LocalFree(windows.Handle(mem))
		return err
	}
	return nil
}
