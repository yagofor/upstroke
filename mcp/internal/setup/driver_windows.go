package setup

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	drivers32  = `SOFTWARE\Microsoft\Windows NT\CurrentVersion\Drivers32`
	driverName = "upstroke_midi.dll"
)

func driverPath() (string, error) {
	dir, err := windows.GetSystemDirectory()
	return filepath.Join(dir, driverName), err
}

// driverSlot returns the registry name under which Windows loads our driver.
func driverSlot(k registry.Key) string {
	for i := 1; i <= 9; i++ {
		name := "midi" + strconv.Itoa(i)
		if v, _, err := k.GetStringValue(name); err == nil && strings.EqualFold(v, driverName) {
			return name
		}
	}
	return ""
}

// driverState tells whether anything of our driver is there, and whether it is the
// one of this version and Windows loads it.
func driverState() (installed, current bool) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, drivers32, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return
	}
	defer k.Close()
	path, err := driverPath()
	if err != nil {
		return
	}
	slot := driverSlot(k) != ""
	b, err := os.ReadFile(path)
	return slot || err == nil, slot && err == nil && bytes.Equal(b, driverDLL())
}

// moveAway frees a file name, also while a program still uses the file.
func moveAway(path string) error {
	if err := os.Remove(path); err == nil || os.IsNotExist(err) {
		return nil
	}
	old := path + "." + strconv.Itoa(os.Getpid()) + ".old"
	if err := os.Rename(path, old); err != nil {
		return err
	}
	if p, err := windows.UTF16PtrFromString(old); err == nil {
		windows.MoveFileEx(p, nil, windows.MOVEFILE_DELAY_UNTIL_REBOOT)
	}
	return nil
}

func installDriver() error {
	path, err := driverPath()
	if err != nil {
		return err
	}
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, drivers32, registry.QUERY_VALUE|registry.SET_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return err
	}
	defer k.Close()
	slot := driverSlot(k)
	// Windows itself owns midi and midi1. Taking midi1 on a computer that does not
	// have the new MIDI service yet would break that service when it arrives.
	for i := 2; i <= 9 && slot == ""; i++ {
		name := "midi" + strconv.Itoa(i)
		if v, _, err := k.GetStringValue(name); err == registry.ErrNotExist || err == nil && v == "" {
			slot = name
		}
	}
	if slot == "" {
		return errSlotsFull
	}
	if old, err := os.ReadFile(path); err != nil || !bytes.Equal(old, driverDLL()) {
		if err := moveAway(path); err != nil {
			return err
		}
		if err := os.WriteFile(path, driverDLL(), 0o644); err != nil {
			return err
		}
	}
	return k.SetStringValue(slot, driverName)
}

func removeDriver() error {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, drivers32, registry.QUERY_VALUE|registry.SET_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return err
	}
	defer k.Close()
	for slot := driverSlot(k); slot != ""; slot = driverSlot(k) {
		if err := k.DeleteValue(slot); err != nil {
			return err
		}
	}
	path, err := driverPath()
	if err != nil {
		return err
	}
	return moveAway(path)
}

var (
	shell32      = windows.NewLazySystemDLL("shell32.dll")
	shellExecute = shell32.NewProc("ShellExecuteExW")
)

type shellExecuteInfo struct {
	size       uint32
	mask       uint32
	hwnd       uintptr
	verb       *uint16
	file       *uint16
	parameters *uint16
	directory  *uint16
	show       int32
	instApp    uintptr
	idList     uintptr
	class      *uint16
	keyClass   uintptr
	hotKey     uint32
	icon       uintptr
	process    windows.Handle
}

// elevated runs one Helper step with administrator rights. Windows asks the user.
func elevated(step string) error {
	if windows.GetCurrentProcessToken().IsElevated() {
		if step == "midi-port-install" {
			return installDriver()
		}
		return removeDriver()
	}
	return runAsAdmin(step)
}

// holdFile keeps a file from being written, renamed or deleted until the handle is
// closed. Others can still read and start it.
func holdFile(path string) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	for try := 0; ; try++ {
		h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
		if err != windows.ERROR_SHARING_VIOLATION || try == 20 {
			return h, err
		}
		time.Sleep(100 * time.Millisecond) // an antivirus program may be looking at it
	}
}

func runAsAdmin(step string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	// The program often lies in a folder that the user's other programs can write
	// to. Held like this it cannot be exchanged between here and Windows' question.
	held, err := holdFile(exe)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(held)
	str := func(s string) *uint16 { p, _ := windows.UTF16PtrFromString(s); return p }
	const noCloseProcess, noAsync = 0x40, 0x100
	info := shellExecuteInfo{mask: noCloseProcess | noAsync, verb: str("runas"), file: str(exe), parameters: str(step)}
	info.size = uint32(unsafe.Sizeof(info))
	if ok, _, err := shellExecute.Call(uintptr(unsafe.Pointer(&info))); ok == 0 {
		if err == syscall.Errno(windows.ERROR_CANCELLED) {
			return errDeclined
		}
		return err
	}
	defer windows.CloseHandle(info.process)
	if s, err := windows.WaitForSingleObject(info.process, 60000); err != nil || s != windows.WAIT_OBJECT_0 {
		return errDeclined
	}
	var code uint32
	if err := windows.GetExitCodeProcess(info.process, &code); err != nil {
		return err
	}
	switch code {
	case 0:
		return nil
	case 3:
		return errSlotsFull
	}
	return errDeclined
}
