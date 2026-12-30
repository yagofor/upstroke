package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/yagofor/upstroke/internal/brand"
	"github.com/yagofor/upstroke/internal/install"
	"github.com/yagofor/upstroke/internal/paths"
	"github.com/yagofor/upstroke/internal/settings"
	"github.com/yagofor/upstroke/internal/update"
	"github.com/yagofor/upstroke/internal/window"
	"github.com/yagofor/upstroke/internal/words"
)

// say uses the language chosen in the app, or that of Windows.
func say() words.Set {
	if st, err := settings.Open(paths.Data()); err == nil && st.Get().Language != "" {
		return words.For(st.Get().Language)
	}
	return system()
}

// system is the language of Windows.
func system() words.Set {
	langs, err := windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME)
	if err != nil || len(langs) == 0 {
		return words.For("")
	}
	return words.For(langs[0])
}

func box(text string, style uint32) int32 {
	t, _ := windows.UTF16PtrFromString(text)
	c, _ := windows.UTF16PtrFromString(brand.Name)
	r, _ := windows.MessageBox(0, t, c, style|windows.MB_SETFOREGROUND)
	return r
}

// raised tells whether somebody chose "Run as administrator". The model tools
// would inherit those rights. It is false where Windows makes no difference:
// with its permission questions turned off, everything runs like that.
func raised() bool {
	const full = 2 // TokenElevationTypeFull
	var kind, n uint32
	err := windows.GetTokenInformation(windows.GetCurrentProcessToken(), windows.TokenElevationType, (*byte)(unsafe.Pointer(&kind)), 4, &n)
	return err == nil && kind == full
}

func windowsDir() string {
	d, err := windows.GetSystemWindowsDirectory()
	if err != nil {
		return `C:\Windows`
	}
	return d
}

func run(args []string) {
	self, err := os.Executable()
	if err != nil {
		os.Exit(1)
	}
	quiet := slices.Contains(args, "--quiet")
	switch {
	case install.HasPayload(self):
		setup(self, quiet)
	case len(args) > 0 && args[0] == "uninstall":
		uninstall(quiet, args)
	case raised():
		box(say().NotAsAdmin, windows.MB_ICONINFORMATION)
	case strings.EqualFold(filepath.Clean(self), filepath.Clean(install.Launcher())):
		launch(args)
	default:
		app(self, slices.Contains(args, "background"))
	}
}

// ---- setup and removal

// closeRunning asks a running copy to end and waits for it.
func closeRunning() bool {
	for range 60 {
		if !window.Signal(true) {
			return true
		}
		time.Sleep(250 * time.Millisecond)
	}
	return false
}

func setup(self string, quiet bool) {
	err := errors.New("the running copy did not close")
	if closeRunning() {
		time.Sleep(300 * time.Millisecond) // its helpers let go of their files
		err = install.Install(context.Background(), self)
	}
	if err != nil {
		if !quiet {
			w := say()
			text := w.SetupFailed + "\n\n" + err.Error()
			if errors.Is(err, install.ErrWebView) {
				text = w.NeedWebView
			}
			box(text, windows.MB_ICONERROR)
		}
		os.Exit(1)
	}
	if !quiet {
		begin := func() error { return start(install.Launcher()) }
		if raised() { // the app itself must not get administrator rights
			begin = func() error { return start(filepath.Join(windowsDir(), "explorer.exe"), install.Launcher()) }
		}
		if err := begin(); err != nil {
			box(say().StartFailed+"\n\n"+err.Error(), windows.MB_ICONERROR)
			os.Exit(1)
		}
	}
}

const yes = 6 // IDYES

func uninstall(quiet bool, args []string) {
	server := filepath.Join(install.Slots().Version(brand.Version), paths.Exe(brand.ID+"-mcp"))
	elevated := windows.GetCurrentProcessToken().IsElevated()
	if !elevated {
		// The launcher may be of another version than the app: that one knows its own files.
		if st, err := install.Slots().Read(); err == nil && st.Current != brand.Version {
			if start(filepath.Join(install.Slots().Version(st.Current), paths.Exe(brand.ID)), args...) == nil {
				return
			}
		}
	}
	data := false
	w := say()
	if !quiet {
		if box(w.UninstallAsk, windows.MB_YESNO|windows.MB_ICONQUESTION) != yes {
			return
		}
		data = box(w.UninstallData, windows.MB_YESNO|windows.MB_ICONQUESTION|windows.MB_DEFBUTTON2) == yes
	}
	if !closeRunning() {
		os.Exit(1)
	}
	time.Sleep(300 * time.Millisecond)
	left := leaveStudio(server, quiet, elevated)
	err := install.Remove(data)
	if quiet {
		if err != nil || left != nil {
			os.Exit(1)
		}
		return
	}
	if err != nil {
		box(err.Error(), windows.MB_ICONWARNING)
		return
	}
	if left != nil {
		box(w.UninstallDone+"\n\n"+w.StudioLeft, windows.MB_ICONWARNING)
		return
	}
	box(w.UninstallDone, windows.MB_ICONINFORMATION)
}

// leaveStudio lets the MCP server take its files out of FL Studio's folders.
// Only the server that came with this very program is started, because this may
// run as administrator. An error means that our scripts may still be there; the
// user decides about the port and knows it.
func leaveStudio(server string, quiet, elevated bool) error {
	server, release, err := install.Hold(server)
	if err != nil {
		return err
	}
	defer release()
	c := exec.Command(server, "remove", "--json", "--no-admin")
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	out, runErr := c.Output()
	var r struct {
		Problems []string `json:"problems"`
		MIDI     struct {
			Driver string `json:"driver"`
		} `json:"midi"`
	}
	// Taking the MIDI port out needs the user's permission, so a quiet removal
	// does it only if it runs as administrator.
	if err := json.Unmarshal(out, &r); err != nil {
		return errors.Join(runErr, err)
	}
	var left error
	if slices.Contains(r.Problems, "folder_not_writable") {
		left = errors.New("folder_not_writable")
	}
	if r.MIDI.Driver != brand.ID || (quiet && !elevated) {
		return left
	}
	for {
		err := install.RemoveMIDI(context.Background(), server)
		if err == nil {
			return left
		}
		if quiet {
			return errors.Join(left, err)
		}
		if box(say().MIDILeft, windows.MB_YESNO|windows.MB_ICONWARNING) != yes {
			return left
		}
	}
}

// ---- the launcher

// start runs one of our own programs without waiting for it.
func start(exe string, args ...string) error {
	c := exec.Command(exe, args...)
	c.Dir = filepath.Dir(exe)
	if err := c.Start(); err != nil {
		return err
	}
	return c.Process.Release()
}

// launch starts the current version. For a version that has just been
// installed it stays and watches: if that version ends with an error or its
// window does not work within a minute, the next try counts against it, and
// the previous version comes back.
func launch(args []string) {
	if len(args) == 2 && args[0] == "after" { // a restart: wait for the old process
		if pid, err := strconv.Atoi(args[1]); err == nil {
			waitFor(uint32(pid), 20*time.Second)
		}
		args = nil
	}
	if !first() {
		if !slices.Contains(args, "background") {
			appear()
		}
		return
	}
	slots := install.Slots()
	var last error
	for range update.MaxTrials + 2 {
		v, err := slots.Pick()
		if err != nil {
			last = err
			break
		}
		exe := filepath.Join(slots.Version(v), paths.Exe(brand.ID))
		c := exec.Command(exe, args...)
		c.Dir = filepath.Dir(exe)
		if err := c.Start(); err != nil {
			last = err
			continue
		}
		if st, err := slots.Read(); err != nil || st.Trial == 0 {
			_ = c.Process.Release()
			return
		}
		ended := make(chan error, 1)
		go func() { ended <- c.Wait() }()
		if watch(slots, v, ended, c) {
			return
		}
		last = errors.New("version " + v + " does not work")
	}
	_ = windows.ReleaseMutex(starting)
	box(say().StartFailed+"\n\n"+last.Error(), windows.MB_ICONERROR)
	os.Exit(1)
}

var starting windows.Handle

// first tells whether this launcher has to start the app. It has not if a copy
// runs or another launcher is at it: a second click must not count as a failed
// start of a new version. The name is held until this process ends
// or gives up.
func first() bool {
	runtime.LockOSThread() // a mutex belongs to a thread
	name, _ := windows.UTF16PtrFromString(`Local\` + brand.ID + "-launcher")
	starting, _ = windows.CreateMutex(nil, false, name)
	if starting == 0 {
		return true
	}
	if got, err := windows.WaitForSingleObject(starting, 2000); err == nil && got == uint32(windows.WAIT_TIMEOUT) {
		return false
	}
	return !isRunning()
}

func watch(slots update.Slots, v string, ended <-chan error, c *exec.Cmd) (ok bool) {
	tick := time.NewTicker(300 * time.Millisecond)
	defer tick.Stop()
	limit := time.After(time.Minute)
	for {
		select {
		case err := <-ended:
			return err == nil // the user closed it, or another copy was already open
		case <-tick.C:
			if st, err := slots.Read(); err == nil && (st.Current != v || st.Trial == 0) {
				return true
			}
		case <-limit:
			_ = c.Process.Kill()
			<-ended
			return false
		}
	}
}

func waitFor(pid uint32, limit time.Duration) {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return
	}
	defer windows.CloseHandle(h)
	_, _ = windows.WaitForSingleObject(h, uint32(limit.Milliseconds()))
}
