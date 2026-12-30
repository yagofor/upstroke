// devfl opens an empty window with the class name of FL Studio's main window,
// so that the button can be tested without FL Studio. Build it as FL64.exe.
package main

import (
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func main() {
	runtime.LockOSThread()
	u := windows.NewLazySystemDLL("user32.dll")
	def := u.NewProc("DefWindowProcW")
	name, _ := windows.UTF16PtrFromString("TFruityLoopsMainForm")
	title, _ := windows.UTF16PtrFromString("demo.flp - FL Studio 2026")
	class := struct {
		size, style            uint32
		proc                   uintptr
		a, b                   int32
		instance, icon, cursor uintptr
		background             uintptr
		menu, name             *uint16
		small                  uintptr
	}{background: 13, name: name, proc: syscall.NewCallback(func(h, m, w, l uintptr) uintptr {
		if m == 2 {
			u.NewProc("PostQuitMessage").Call(0)
		}
		r, _, _ := def.Call(h, m, w, l)
		return r
	})}
	class.size = uint32(unsafe.Sizeof(class))
	u.NewProc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&class)))
	u.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(title)), 0x10CF0000, 60, 40, 860, 680, 0, 0, 0, 0)
	var m [16]uint64
	for {
		if r, _, _ := u.NewProc("GetMessageW").Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0); int32(r) <= 0 {
			return
		}
		u.NewProc("DispatchMessageW").Call(uintptr(unsafe.Pointer(&m)))
	}
}
