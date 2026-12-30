package install

import (
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	ole32          = windows.NewLazySystemDLL("ole32.dll")
	coCreate       = ole32.NewProc("CoCreateInstance")
	clsidShellLink = windows.GUID{Data1: 0x00021401, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidShellLinkW  = windows.GUID{Data1: 0x000214F9, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidPersistFile = windows.GUID{Data1: 0x0000010B, Data4: [8]byte{0xC0, 0, 0, 0, 0, 0, 0, 0x46}}
)

// object is a COM object: its first field points to its method table.
type object struct{ methods *[32]uintptr }

// call runs a method. The next line keeps what the arguments point to in one
// place: without it Go may move a variable before Windows writes to it.
//
//go:uintptrescapes
func (o *object) call(method int, args ...uintptr) error {
	r, _, _ := syscall.SyscallN(o.methods[method], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	if int32(r) < 0 {
		return syscall.Errno(r)
	}
	return nil
}

func writeShortcut(link, target, description string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err == nil || err == syscall.Errno(1) {
		defer windows.CoUninitialize()
	}
	var sl *object
	r, _, _ := coCreate.Call(uintptr(unsafe.Pointer(&clsidShellLink)), 0, 1, uintptr(unsafe.Pointer(&iidShellLinkW)), uintptr(unsafe.Pointer(&sl)))
	if int32(r) < 0 {
		return syscall.Errno(r)
	}
	defer sl.call(2) // Release
	for _, set := range []struct {
		method int
		text   string
	}{{20, target}, {9, filepath.Dir(target)}, {7, description}} { // SetPath, SetWorkingDirectory, SetDescription
		p, err := windows.UTF16PtrFromString(set.text)
		if err != nil {
			return err
		}
		if err := sl.call(set.method, uintptr(unsafe.Pointer(p))); err != nil {
			return err
		}
	}
	var file *object
	if err := sl.call(0, uintptr(unsafe.Pointer(&iidPersistFile)), uintptr(unsafe.Pointer(&file))); err != nil {
		return err
	}
	defer file.call(2)
	p, err := windows.UTF16PtrFromString(link)
	if err != nil {
		return err
	}
	return file.call(6, uintptr(unsafe.Pointer(p)), 1) // Save
}
