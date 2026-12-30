package main

import (
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"golang.org/x/sys/windows"

	"github.com/yagofor/upstroke/internal/brand"
	"github.com/yagofor/upstroke/internal/chat"
	"github.com/yagofor/upstroke/internal/core"
	"github.com/yagofor/upstroke/internal/diag"
	"github.com/yagofor/upstroke/internal/gate"
	"github.com/yagofor/upstroke/internal/install"
	"github.com/yagofor/upstroke/internal/settings"
	"github.com/yagofor/upstroke/internal/window"
	"github.com/yagofor/upstroke/internal/words"
	"github.com/yagofor/upstroke/ui"
)

// host connects the page's requests to Windows.
type host struct {
	w       *window.Window
	c       *core.Core
	version string // the folder that this program runs from
	ready   sync.Once

	mu      sync.Mutex
	waiting map[string]bool // steps that wait for an answer
	busy    map[string]bool // conversations with a turn running
	studio  string          // the FL Studio that was closed for a restart
}

func (h *host) Emit(event string, data any) {
	if u, ok := data.(chat.Update); ok {
		h.mark(u)
		h.tell(u)
	}
	h.w.Send(core.Event(event, data))
}

// mark keeps the button's dot right, so that the user sees with a closed
// chat window that work goes on or that an answer is needed.
func (h *host) mark(u chat.Update) {
	h.mu.Lock()
	switch {
	case u.Type == "end":
		delete(h.busy, u.Conversation)
		if len(h.busy) == 0 {
			clear(h.waiting)
		}
	case u.Part != nil && u.Part.Step != nil:
		if id := u.Part.Step.ID; u.Part.Step.State == gate.Waiting {
			h.waiting[id] = true
		} else {
			delete(h.waiting, id)
		}
		if s := u.Part.Step.State; s != gate.Waiting && s != gate.Running {
			break // it may arrive after the end
		}
		fallthrough
	default:
		if u.Type == "message" || u.Type == "part" {
			h.busy[u.Conversation] = true
		}
	}
	m := window.NoMark
	if len(h.waiting) > 0 {
		m = window.Asking
	} else if len(h.busy) > 0 {
		m = window.Working
	}
	h.mu.Unlock()
	h.w.SetMark(m)
}

// tell shows a notification for what the user would miss with a closed window.
func (h *host) tell(u chat.Update) {
	asks := u.Part != nil && u.Part.Step != nil && u.Part.Step.State == gate.Waiting
	stopped := u.Message != nil && u.Message.Stopped
	if (u.Type != "end" || stopped) && !asks {
		return
	}
	s := h.c.Settings.Get()
	if !s.Notify {
		return
	}
	go func() {
		if h.w.Shown() {
			return
		}
		say := words.For(s.Language)
		if s.Language == "" {
			say = system()
		}
		text := say.Done
		if asks {
			text = say.Waiting
		}
		h.w.Notify(text)
	}()
}

// OpenURL opens a web address in the user's browser. The caller has checked
// that it is one.
func (h *host) OpenURL(address string) error {
	verb, _ := windows.UTF16PtrFromString("open")
	p, err := windows.UTF16PtrFromString(address)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, p, nil, nil, windows.SW_SHOWNORMAL)
}

// Ready: the page has drawn itself, so this version works and is kept.
func (h *host) Ready() {
	h.ready.Do(func() {
		h.c.Log.Add(diag.Entry{Event: "page", Version: brand.Version})
		if err := h.c.Slots.Confirm(brand.Version); err == nil && filepath.Base(h.version) == brand.Version {
			install.NoteVersion(h.version)
			go install.RefreshLauncher(h.version) // the launcher ends in a moment, now that this version works
		}
	})
}

func (h *host) Hide()                  { h.w.Hide() }
func (h *host) Shape(name string)      { h.w.Shape(name) }
func (h *host) Notify(text string)     { h.w.Notify(text) }
func (h *host) Copy(text string) error { return h.w.Copy(text) }

// Uninstall leaves it to the launcher, which asks first.
func (h *host) Uninstall() error { return start(install.Launcher(), "uninstall") }
func (h *host) Drag(edge string) { h.w.Drag(edge) }
func (h *host) Quit()            { h.w.Quit() }

func (h *host) Restart() error {
	if _, err := os.Stat(install.Launcher()); err != nil {
		return err
	}
	if err := start(install.Launcher(), "after", strconv.Itoa(os.Getpid())); err != nil {
		return err
	}
	h.w.Quit()
	return nil
}

func (h *host) ButtonMoved() {
	h.w.ButtonChanged()
	_ = install.Autostart(h.c.Settings.Get().Autostart)
}

// oneCopy names what the one copy per user session holds until it ends.
func oneCopy() *uint16 {
	name, _ := windows.UTF16PtrFromString(`Local\` + brand.ID)
	return name
}

func isRunning() bool {
	h, err := windows.OpenMutex(windows.SYNCHRONIZE, false, oneCopy())
	if err != nil {
		return false
	}
	_ = windows.CloseHandle(h)
	return true
}

// appear shows the copy that runs.
func appear() {
	for range 20 { // it may still be starting
		if window.Signal(false) {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// app is the running program. background means that Windows started it.
func app(self string, background bool) {
	if _, err := windows.CreateMutex(nil, false, oneCopy()); err == windows.ERROR_ALREADY_EXISTS {
		if !background {
			appear()
		}
		return
	}
	fatal := func(err error) {
		if !background {
			box(say().StartFailed+"\n\n"+err.Error(), windows.MB_ICONERROR)
		}
		os.Exit(1)
	}
	version := filepath.Dir(self)
	h := &host{version: version, waiting: map[string]bool{}, busy: map[string]bool{}}
	c, err := core.Start(h, version)
	if err != nil {
		fatal(err)
	}
	h.c = c
	st, serr := c.Slots.Read()
	h.w, err = window.New(window.Config{
		Files: ui.Files, Data: c.Data, Preload: serr == nil && st.Trial > 0,
		Request: c.Handle,
		Button:  func() settings.Button { return c.Settings.Get().Button },
		Moved: func(b settings.Button) {
			if s, err := c.Settings.Change(func(s *settings.Settings) error { s.Button = b; return nil }); err == nil {
				h.Emit("settings", s)
			}
			h.w.ButtonChanged()
		},
		Studio: func(open bool) {
			state := "closed"
			if open {
				state = "open"
			}
			c.Log.Add(diag.Entry{Event: "studio", State: state})
			h.Emit("studio", map[string]bool{"open": open})
		},
		Fatal: func(err error) {
			c.Log.Add(diag.Entry{Event: "page_failed"})
			c.Stop()
			fatal(err)
		},
	})
	if err != nil {
		fatal(err)
	}
	if filepath.Base(version) == brand.Version { // an installed copy
		_ = install.Autostart(c.Settings.Get().Autostart)
	}
	if !background {
		h.w.Show()
	}
	h.w.Run()
	c.Stop()
}
