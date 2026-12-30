package api

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/yagofor/upstroke/internal/chat"
	"github.com/yagofor/upstroke/internal/diag"
	"github.com/yagofor/upstroke/internal/gate"
	"github.com/yagofor/upstroke/internal/install"
	"github.com/yagofor/upstroke/internal/provider"
	"github.com/yagofor/upstroke/internal/settings"
	"github.com/yagofor/upstroke/internal/update"
)

type fakeHost struct{ opened, events []string }

func (h *fakeHost) Emit(e string, _ any)              { h.events = append(h.events, e) }
func (h *fakeHost) OpenURL(u string) error            { h.opened = append(h.opened, u); return nil }
func (h *fakeHost) Hide()                             {}
func (h *fakeHost) Shape(string)                      {}
func (h *fakeHost) OpenStudio() error                 { return nil }
func (h *fakeHost) CloseStudio(context.Context) error { return nil }
func (h *fakeHost) Notify(string)                     {}
func (h *fakeHost) Copy(string) error                 { return nil }
func (h *fakeHost) Uninstall() error                  { return nil }
func (h *fakeHost) Drag(string)                       {}
func (h *fakeHost) Ready()                            { h.events = append(h.events, "ready") }
func (h *fakeHost) Quit()                             {}
func (h *fakeHost) Restart() error                    { return nil }
func (h *fakeHost) ButtonMoved()                      { h.events = append(h.events, "button") }

type fakeTool struct {
	provider.Provider
	link string
	in   bool
}

func (f *fakeTool) ID() string { return "claude" }
func (f *fakeTool) Status(context.Context) provider.Status {
	return provider.Status{Installed: true, SignedIn: f.in}
}
func (f *fakeTool) Models(context.Context) ([]provider.Model, error) {
	return []provider.Model{{ID: "a"}, {ID: "b", Default: true, DefaultEffort: "high"}}, nil
}
func (f *fakeTool) SignIn(_ context.Context, open func(string) error) error {
	err := open(f.link)
	f.in = err == nil
	return err
}

func newAPI(t *testing.T, tool *fakeTool) (*API, *fakeHost) {
	t.Helper()
	dir := t.TempDir()
	st, err := settings.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	h := &fakeHost{}
	ps := map[string]provider.Provider{"claude": tool}
	return &API{Host: h, Settings: st, Providers: ps, Engine: &chat.Engine{Providers: ps, Settings: st, Data: dir},
		Updates: &update.Service{Settings: st, Slots: update.Slots{Dir: dir}}, Log: &diag.Log{Dir: dir}, Alone: func(f func()) bool { f(); return true }, Data: dir, Ctx: context.Background()}, h
}

func call(t *testing.T, a *API, method, params, wantCode string) any {
	t.Helper()
	res, f := a.Call(method, json.RawMessage(params))
	got := ""
	if f != nil {
		got = f.Code
	}
	if got != wantCode {
		t.Errorf("%s %s: %q, want %q (%+v)", method, params, got, wantCode, f)
	}
	return res
}

func TestLinks(t *testing.T) {
	for link, ok := range map[string]bool{"https://example.com/a?b=c": true, "http://example.com": true,
		"file:///C:/Windows/System32/calc.exe": false, "javascript:alert(1)": false, `\\server\share`: false, "ms-settings:": false,
		"https://user@example.com": false, `https://example.com/" --flag`: false, "https://": false, "": false, "C:\\a.exe": false} {
		if SafeLink(link) != ok {
			t.Errorf("%q: want %v", link, ok)
		}
	}
	a, h := newAPI(t, &fakeTool{})
	call(t, a, "app.openLink", `{"url":"file:///c:/x.exe"}`, "invalid_input")
	call(t, a, "app.openLink", `{"url":"https://example.com/"}`, "")
	if len(h.opened) != 1 {
		t.Error(h.opened)
	}
}

func TestSettings(t *testing.T) {
	a, h := newAPI(t, &fakeTool{})
	call(t, a, "settings.change", `{"instructions":"Kısa yaz"}`, "")
	call(t, a, "settings.change", `{"mode":"auto"}`, "")
	call(t, a, "settings.change", `{"mode":"everything"}`, "invalid_input")
	call(t, a, "settings.change", `{"unknown":1}`, "invalid_input")
	call(t, a, "settings.change", `{"current":[{"id":"x","provider":"claude","model":"--dangerous"}]}`, "invalid_input")
	call(t, a, "settings.change", `{"current":[{"id":"x","provider":"other","model":"m"}]}`, "invalid_input")
	call(t, a, "settings.change", `{"button":{"corner":"tr","x":150,"y":4}}`, "")
	if s := a.Settings.Get(); s.Instructions != "Kısa yaz" || s.Mode != "auto" || s.Button.Corner != "tr" || len(s.Current) != 0 {
		t.Errorf("%+v", s)
	}
	if n := len(h.events); n != 4 { // three changes and the moved button
		t.Error(h.events)
	}
}

func TestListsAreReplacedWhole(t *testing.T) {
	a, _ := newAPI(t, &fakeTool{})
	call(t, a, "settings.change", `{"current":[{"id":"x","provider":"claude","model":"m","effort":"high","instructions":"old"}],"teams":[{"id":"t","name":"T","members":[{"id":"y","provider":"claude","lookOnly":true}]}]}`, "")
	call(t, a, "settings.change", `{"current":[{"id":"z","provider":"claude","model":"n"}]}`, "")
	call(t, a, "settings.change", `{"teams":[{"id":"t","name":"T","members":[{"id":"w","provider":"claude"}]}]}`, "")
	s := a.Settings.Get()
	if c := s.Current[0]; c.ID != "z" || c.Effort != "" || c.Instructions != "" {
		t.Errorf("%+v", c)
	}
	if m := s.Teams[0].Members[0]; m.ID != "w" || m.LookOnly {
		t.Errorf("%+v", m)
	}
}

func TestSignInChoosesAModel(t *testing.T) {
	tool := &fakeTool{link: "http://insecure.example"}
	a, _ := newAPI(t, tool)
	call(t, a, "provider.signIn", `{"id":"claude"}`, "invalid_input")
	call(t, a, "provider.signIn", `{"id":"nobody"}`, "invalid_input")
	tool.link = "https://example.com/login"
	call(t, a, "provider.signIn", `{"id":"claude"}`, "")
	if c := a.Settings.Get().Current; len(c) != 1 || c[0].Model != "b" || c[0].Effort != "high" {
		t.Errorf("%+v", c)
	}
}

func TestFilesStayInside(t *testing.T) {
	a, _ := newAPI(t, &fakeTool{})
	for _, p := range []string{`{"id":"..","name":"settings.json"}`, `{"id":"0123456789abcdef","name":"../settings.json"}`} {
		call(t, a, "chat.image", p, "invalid_input")
	}
	for _, m := range []string{"chat.get", "chat.delete"} {
		if _, f := a.Call(m, json.RawMessage(`{"id":"../settings"}`)); f == nil {
			t.Error(m, "accepted a path")
		}
	}
	call(t, a, "no.such", `{}`, "unknown_method")
	call(t, a, "report.send", `{}`, "unknown") // not available in this build
}

type fakeTools struct{ calls []string }

func (f *fakeTools) Run() string { return "r1" }

func (f *fakeTools) Tools(context.Context) ([]gate.Tool, error) { return nil, nil }
func (f *fakeTools) Call(_ context.Context, name string, args json.RawMessage, _ func(json.RawMessage)) (json.RawMessage, error) {
	f.calls = append(f.calls, name+string(args))
	if len(f.calls) == 2 {
		return json.RawMessage(`{"isError":true,"content":[{"type":"text","text":"changed_since: volume"}]}`), nil
	}
	return json.RawMessage(`{"content":[],"structuredContent":{"showing":"before"}}`), nil
}

func TestCompare(t *testing.T) {
	a, _ := newAPI(t, &fakeTool{})
	f := &fakeTools{}
	a.Tools = f
	if r, _ := call(t, a, "studio.compare", `{"run":"r1","change":3,"show":"before"}`, "").(json.RawMessage); string(r) != `{"showing":"before"}` {
		t.Errorf("%s", r)
	}
	call(t, a, "studio.compare", `{"run":"r1","change":3,"show":"after"}`, "changed_since")
	call(t, a, "studio.compare", `{"run":"r1","change":3,"show":"after","force":true}`, "")
	call(t, a, "studio.compare", `{"tool":"clear_pattern"}`, "invalid_input")
	call(t, a, "studio.compare", `{"run":"r0","change":3,"show":"after"}`, "change_gone")
	want := []string{`change_compare{"change":3,"force":false,"show":"before"}`, `change_compare{"change":3,"force":false,"show":"after"}`, `change_compare{"change":3,"force":true,"show":"after"}`}
	if !slices.Equal(f.calls, want) {
		t.Error(f.calls)
	}
}

// The setup installs only what is missing and stops at the first real problem.
func TestPrepare(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as the MCP server")
	}
	defer func(f func(context.Context, string) error) { addMIDI = f }(addMIDI)
	for name, x := range map[string]struct {
		doctor, code string
		added        int
		addErr       error
		events       int
		loop         bool
	}{
		"nothing missing": {`{"problems":[],"midi":{"port":true}}`, "", 0, nil, 6, false},
		"port missing":    {`{"problems":["midi_port_missing"],"midi":{}}`, "", 1, nil, 6, false},
		"declined":        {`{"problems":["midi_port_missing"],"midi":{}}`, "permission_declined", 1, install.ErrDeclined, 4, false},
		"no place left":   {`{"problems":["midi_port_missing"],"midi":{}}`, "midi_slots_full", 1, install.ErrMIDIFull, 4, false},
		"the way around":  {`{"problems":["midi_port_missing"],"midi":{}}`, "", 0, install.ErrMIDIFull, 6, true},
		"no scripts":      {`{"problems":[],"midi":{"port":true}}`, "folder_not_writable", 0, nil, 6, false},
		"no FL Studio":    {`{"problems":["fl_studio_not_found"],"midi":{}}`, "fl_studio_not_found", 0, nil, 2, false},
	} {
		t.Run(name, func(t *testing.T) {
			a, h := newAPI(t, &fakeTool{})
			a.Studio = filepath.Join(t.TempDir(), "server")
			answer := `{"done":"setup","script":{"installed":true,"up_to_date":true}}`
			if name == "no scripts" {
				answer = `{"problems":["folder_not_writable"],"script":{"installed":true,"up_to_date":false}}`
			}
			script := "#!/bin/sh\nif [ $1 = doctor ]; then echo '" + x.doctor + "'; exit 1; fi\nif [ \"$3\" = --loopmidi ]; then echo '{\"midi\":{\"port\":true}}'; exit; fi\necho '" + answer + "'\n"
			if err := os.WriteFile(a.Studio, []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			added := 0
			addMIDI = func(context.Context, string) error { added++; return x.addErr }
			params := ""
			if x.loop {
				params = `{"loopmidi":true}`
			}
			r, _ := call(t, a, "studio.prepare", params, x.code).(json.RawMessage)
			if added != x.added || len(h.events) != x.events || (x.code == "" && !strings.Contains(string(r), `"setup"`)) {
				t.Errorf("added %d, events %v, answer %s", added, h.events, r)
			}
		})
	}
}
