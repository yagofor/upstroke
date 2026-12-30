package setup

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// candidates lists folders that may hold FL Studio's user data. The Documents
// folder is asked from Windows, because it can be moved, for example to OneDrive.
func candidates() []Place {
	var out []Place
	if k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Image-Line\Shared\Paths`, registry.QUERY_VALUE); err == nil {
		for _, name := range []string{"Shared data", "User data"} {
			if v, _, err := k.GetStringValue(name); err == nil {
				out = append(out, Place{v, "registry"})
			}
		}
		k.Close()
	}
	if d, err := windows.KnownFolderPath(windows.FOLDERID_Documents, 0); err == nil {
		out = append(out, Place{filepath.Join(d, "Image-Line"), "documents"})
	}
	if home, err := os.UserHomeDir(); err == nil {
		out = append(out, Place{filepath.Join(home, "Documents", "Image-Line"), "home"})
	}
	return out
}

func installedVersions() []string {
	out := []string{}
	for _, v := range []string{"ProgramFiles", "ProgramFiles(x86)"} {
		found, _ := filepath.Glob(filepath.Join(os.Getenv(v), "Image-Line", "FL Studio*", "FL64.exe"))
		for _, f := range found {
			name := filepath.Base(filepath.Dir(f))
			if os.Getenv(v) != "" && !slices.Contains(out, name) {
				out = append(out, name)
			}
		}
	}
	return out
}

func processes(names ...string) []uint32 {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snap)
	var out []uint32
	e := windows.ProcessEntry32{}
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		exe := windows.UTF16ToString(e.ExeFile[:])
		if slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, exe) }) {
			out = append(out, e.ProcessID)
		}
	}
	return out
}

func running() int { return len(processes("FL64.exe", "FL.exe")) }

func loopMIDIPath() string {
	for _, v := range []string{"ProgramFiles(x86)", "ProgramFiles"} {
		f := filepath.Join(os.Getenv(v), "Tobias Erichsen", "loopMIDI", "loopMIDI.exe")
		if st, err := os.Stat(f); os.Getenv(v) != "" && err == nil && !st.IsDir() {
			return f
		}
	}
	return ""
}

const loopPorts = `Software\Tobias Erichsen\loopMIDI\Ports`

// createPort asks an installed loopMIDI for our port. loopMIDI reads its list
// only when it starts, and closing it would cut other programs off, so if it is
// already running the user has to restart it. made is called if the port is new.
func createPort(made func()) error {
	exe := loopMIDIPath()
	if exe == "" {
		return errNoDriver
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, loopPorts, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return err
	}
	_, _, before := k.GetIntegerValue(PortName)
	err = k.SetDWordValue(PortName, 1)
	k.Close()
	if err != nil {
		return err
	}
	if errors.Is(before, registry.ErrNotExist) {
		made()
	}
	if len(processes("loopMIDI.exe")) > 0 {
		return errRestartLoop
	}
	cmd := exec.Command(exe)
	cmd.Dir = filepath.Dir(exe)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func removePort() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, loopPorts, registry.SET_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	return k.DeleteValue(PortName) == nil
}

// flSettings is where FL Studio keeps its settings; the test of them has a place of its own.
var flSettings = `Software\Image-Line`

// eachFL calls do with the registry path of every FL Studio version's MIDI inputs.
func eachFL(do func(path string)) {
	root := flSettings
	k, err := registry.OpenKey(registry.CURRENT_USER, root, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return
	}
	defer k.Close()
	names, _ := k.ReadSubKeyNames(-1)
	for _, n := range names {
		if rest, ok := strings.CutPrefix(n, "FL Studio "); ok && strings.Trim(rest, "0123456789") == "" {
			do(root + `\` + n + `\Devices\MIDI input`)
		}
	}
}

// linkPort selects our script for our port in FL Studio's own settings, which
// saves the user a visit to MIDI Settings. An existing choice is left alone.
func linkPort() (changed bool) {
	eachFL(func(path string) {
		k, existed, err := registry.CreateKey(registry.CURRENT_USER, path+`\`+PortName, registry.SET_VALUE)
		if err != nil {
			return
		}
		defer k.Close()
		if existed {
			return
		}
		for _, v := range [][2]string{{"Type", "-3"}, {"ScriptFolder", Folder}, {"Enabled", "1"}} {
			changed = k.SetStringValue(v[0], v[1]) == nil || changed
		}
	})
	return
}

// unlinkPort takes our script out of FL Studio's settings again. If the user has
// given the port to another script, that choice is not ours to delete.
func unlinkPort() {
	eachFL(func(path string) {
		k, err := registry.OpenKey(registry.CURRENT_USER, path+`\`+PortName, registry.QUERY_VALUE)
		if err != nil {
			return
		}
		script, _, err := k.GetStringValue("ScriptFolder")
		k.Close()
		if err == nil && strings.EqualFold(script, Folder) {
			registry.DeleteKey(registry.CURRENT_USER, path+`\`+PortName)
		}
	})
}

// portLinks shows what FL Studio stored about our port.
func portLinks() []map[string]string {
	var out []map[string]string
	eachFL(func(path string) {
		k, err := registry.OpenKey(registry.CURRENT_USER, path+`\`+PortName, registry.QUERY_VALUE)
		if err != nil {
			return
		}
		defer k.Close()
		m := map[string]string{}
		names, _ := k.ReadValueNames(-1)
		for _, n := range names {
			if v, _, err := k.GetStringValue(n); err == nil && len(v) < 64 {
				m[n] = v
			}
		}
		out = append(out, m)
	})
	return out
}

var (
	user32      = windows.NewLazySystemDLL("user32.dll")
	getWinLen   = user32.NewProc("GetWindowTextLengthW")
	getWinText  = user32.NewProc("GetWindowTextW")
	getWinOwner = user32.NewProc("GetWindow")
)

// Windows never frees a callback and allows only some, so there is one for all calls.
var (
	windowsMu sync.Mutex
	windowsOf []uint32
	windowsIn []windows.HWND
	windowsCB = sync.OnceValue(func() uintptr {
		return windows.NewCallback(func(h windows.HWND, _ uintptr) uintptr {
			var pid uint32
			windows.GetWindowThreadProcessId(h, &pid)
			if !slices.Contains(windowsOf, pid) || !windows.IsWindowVisible(h) {
				return 1
			}
			n, _, _ := getWinLen.Call(uintptr(h))
			if owner, _, _ := getWinOwner.Call(uintptr(h), 4); n > 0 && owner == 0 {
				windowsIn = append(windowsIn, h)
			}
			return 1
		})
	})
)

// mainWindows returns the visible windows with a title that belong to no other
// window, front to back.
func mainWindows(pids []uint32) []windows.HWND {
	windowsMu.Lock()
	defer windowsMu.Unlock()
	windowsOf, windowsIn = pids, nil
	windows.EnumWindows(windowsCB(), nil)
	return windowsIn
}

// WindowTitle returns the title of FL Studio's main window and the project file it
// names. Both are "" if it names none, or if FL Studio runs twice. FL Studio's own
// functions do not tell the name.
func WindowTitle() (title, file string) {
	pids := processes("FL64.exe", "FL.exe")
	if len(pids) != 1 {
		return "", ""
	}
	for _, h := range mainWindows(pids) {
		var b [1024]uint16
		// For a window of another program this reads a copy that Windows keeps, so it
		// does not wait when FL Studio is busy.
		getWinText.Call(uintptr(h), uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
		title = windows.UTF16ToString(b[:])
		if file = ProjectFile(title); file != "" {
			return title, file
		}
	}
	return "", ""
}
