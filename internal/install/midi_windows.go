package install

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ErrDeclined means that the user said no to Windows' permission question.
var ErrDeclined = errors.New("permission_declined")

// ErrMIDIFull means that Windows has no place left for a MIDI driver.
var ErrMIDIFull = errors.New("midi_slots_full")

// serverSum is the SHA-256 of the MCP server that was built together with this
// program (build.sh sets it). Only that file is started as administrator.
var serverSum string

var errChanged = errors.New("upstroke-mcp.exe is not the file that came with this version; install the app again")

// AddMIDI installs the MIDI port through which FL Studio is woken. The port is
// part of the MCP server's program, see mcp/driver. This and its removal are the
// only steps for which Windows asks for administrator rights.
func AddMIDI(ctx context.Context, server string) error {
	return elevated(ctx, server, "midi-port-install")
}

// RemoveMIDI takes the port out again.
func RemoveMIDI(ctx context.Context, server string) error {
	return elevated(ctx, server, "midi-port-remove")
}

// ownFront returns the window in front if it is ours.
func ownFront() uintptr {
	user32 := windows.NewLazySystemDLL("user32.dll")
	h, _, _ := user32.NewProc("GetForegroundWindow").Call()
	var pid uint32
	user32.NewProc("GetWindowThreadProcessId").Call(h, uintptr(unsafe.Pointer(&pid)))
	if pid != windows.GetCurrentProcessId() {
		return 0
	}
	return h
}

// Hold keeps the MCP server that came with this version from being changed until
// release is called, and tells its real place if it is that file.
func Hold(server string) (real string, release func(), err error) {
	f, real, err := hold(server)
	if err != nil {
		return "", nil, err
	}
	return real, func() { _ = f.Close() }, nil
}

// hold opens a program so that nobody can replace or change it until the file
// is closed, checks that it is ours, and returns its real place.
func hold(exe string) (*os.File, string, error) {
	name, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return nil, "", err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, "", err
	}
	f := os.NewFile(uintptr(h), exe)
	if serverSum != "" { // tests run other builds
		sum := sha256.New()
		if _, err := io.Copy(sum, f); err != nil || hex.EncodeToString(sum.Sum(nil)) != serverSum {
			f.Close()
			return nil, "", errChanged
		}
	}
	buf := make([]uint16, 1024)
	n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0)
	if err != nil || int(n) >= len(buf) {
		f.Close()
		return nil, "", fmt.Errorf("the place of %s is unknown: %v", filepath.Base(exe), err)
	}
	real := strings.TrimPrefix(windows.UTF16ToString(buf[:n]), `\\?\`)
	if len(real) < 3 || real[1] != ':' {
		f.Close()
		return nil, "", errors.New("the app is on a network drive")
	}
	return f, real, nil
}

// elevated runs a program as administrator. Windows asks the user first.
func elevated(ctx context.Context, exe, args string) error {
	held, exe, err := hold(exe)
	if err != nil {
		return err
	}
	defer held.Close()
	info := struct {
		size, mask               uint32
		hwnd                     uintptr
		verb, file, params, dir  *uint16
		show                     int32
		inst, idlist, class, key uintptr
		hotkey                   uint32
		icon                     uintptr
		process                  windows.Handle
	}{mask: 0x40 | 0x100 | 0x400} // keep the process handle; wait for the start; show no error box
	info.size = uint32(unsafe.Sizeof(info))
	info.verb, _ = windows.UTF16PtrFromString("runas")
	info.file, _ = windows.UTF16PtrFromString(exe)
	info.params, _ = windows.UTF16PtrFromString(args)
	// Windows shows the question at once only when the window in front asks for it.
	info.hwnd = ownFront()
	r, _, err := windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW").Call(uintptr(unsafe.Pointer(&info)))
	if r == 0 {
		if errors.Is(err, syscall.Errno(windows.ERROR_CANCELLED)) {
			return ErrDeclined
		}
		return err
	}
	defer windows.CloseHandle(info.process)
	for {
		s, err := windows.WaitForSingleObject(info.process, 500)
		if err != nil {
			return err
		}
		if s == windows.WAIT_OBJECT_0 {
			break
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	var code uint32
	if err := windows.GetExitCodeProcess(info.process, &code); err != nil {
		return err
	}
	switch code {
	case 0:
		return nil
	case 3:
		return ErrMIDIFull
	}
	return fmt.Errorf("the MIDI port was not changed (code %d)", code)
}
