// Package chain tries the parts together: the page's requests, the chat, the
// gate, the pipe, the real MCP server and the real FL Studio script. Only the
// model and FL Studio itself are played.
package chain

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yagofor/upstroke/internal/api"
	"github.com/yagofor/upstroke/internal/chat"
	"github.com/yagofor/upstroke/internal/diag"
	"github.com/yagofor/upstroke/internal/gate"
	"github.com/yagofor/upstroke/internal/paths"
	"github.com/yagofor/upstroke/internal/proc"
	"github.com/yagofor/upstroke/internal/provider"
	"github.com/yagofor/upstroke/internal/settings"
)

// model is a provider whose answers are Go functions.
type model struct {
	provider.Provider
	think func(call func(tool, args string) string) string
}

func (*model) ID() string { return "claude" }
func (*model) Close()     {}
func (m *model) Open(_ context.Context, o provider.Options) (provider.Session, error) {
	return &session{m: m, o: o}, nil
}

type session struct {
	m *model
	o provider.Options
}

func (*session) Resume() string { return "" }
func (*session) Close()         {}
func (s *session) Send(_ context.Context, _ provider.Prompt, on func(provider.Event)) error {
	var c net.Conn
	c, err := gate.Dial(s.o.Tools.Env[gate.EnvAddress])
	if err != nil {
		return err
	}
	defer c.Close()
	fmt.Fprintln(c, s.o.Tools.Env[gate.EnvToken])
	in, id := bufio.NewReader(c), 0
	on(provider.Event{Kind: provider.Text, Text: s.m.think(func(tool, args string) string {
		id++
		fmt.Fprintf(c, `{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":%q,"arguments":%s}}`+"\n", id, tool, args)
		line, err := in.ReadString('\n')
		if err != nil {
			return err.Error()
		}
		return line
	})})
	return nil
}

type host struct{ api.Host }

func (host) Emit(string, any) {}

type rig struct {
	*api.API
	t     *testing.T
	m     *model
	chat  string
	steps chan gate.Step
	end   chan *chat.Message
	fl    io.Writer
	out   *bufio.Reader
}

func start(t *testing.T) *rig {
	t.Helper()
	python, err := exec.LookPath("python3")
	if err != nil {
		if python, err = exec.LookPath("python"); err != nil {
			t.Skip("needs Python")
		}
	}
	dir := t.TempDir()
	server, root := filepath.Join(dir, paths.Exe("server")), filepath.Join(dir, "FL Studio")
	if out, err := exec.Command("go", "build", "-C", "../../mcp", "-o", server, "./cmd/upstroke-mcp").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	for _, d := range []string{"Settings", "Projects"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	place := "UPSTROKE_FL_USER_DATA=" + root // no real FL Studio is touched
	setup := exec.Command(server, "setup", "--json", "--no-admin")
	setup.Env = append(os.Environ(), place)
	if out, _ := setup.Output(); !strings.Contains(string(out), `"up_to_date"`) {
		t.Fatal("setup: ", string(out))
	}
	fl := exec.Command(python, filepath.Join("..", "..", "mcp", "testdata", "fakefl", "fakefl.py"), root)
	fl.Env = append(os.Environ(), "PYTHONIOENCODING=utf-8")
	fl.Stderr = os.Stderr
	in, _ := fl.StdinPipe()
	out, _ := fl.StdoutPipe()
	if err := fl.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { in.Close(); _ = fl.Wait() })

	data := filepath.Join(dir, "data")
	st, err := settings.Open(data)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Change(func(s *settings.Settings) error {
		s.Current = []settings.Member{{ID: "a", Provider: "claude", Model: "m"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	studio := &gate.Studio{Spec: proc.Spec{Path: server, Dir: dir, Env: []string{place}}}
	g, err := gate.New(studio)
	if err != nil {
		t.Fatal(err)
	}
	m := &model{}
	r := &rig{t: t, m: m, steps: make(chan gate.Step, 1000), end: make(chan *chat.Message, 10), fl: in, out: bufio.NewReader(out)}
	tools := map[string]provider.Provider{"claude": m}
	engine := &chat.Engine{Providers: tools, Gate: g, Settings: st, Data: data, Workspace: filepath.Join(dir, "empty"), Bridge: []string{"none"},
		OnUpdate: func(u chat.Update) {
			if u.Part != nil && u.Part.Step != nil {
				r.steps <- *u.Part.Step
			}
			if u.Type == "end" {
				r.end <- u.Message
			}
		}}
	ctx, cancel := context.WithCancel(context.Background())
	r.API = &api.API{Host: host{}, Engine: engine, Settings: st, Providers: tools, Log: &diag.Log{Dir: data}, Data: data, Tools: studio, Alone: studio.Alone, Ctx: ctx}
	t.Cleanup(func() { cancel(); engine.Close(); g.Close(); studio.Close() })
	r.line("ready")
	c, err := engine.Create("")
	if err != nil {
		t.Fatal(err)
	}
	r.chat = c.ID
	return r
}

func (r *rig) line(want string) string {
	r.t.Helper()
	for {
		l, err := r.out.ReadString('\n')
		if err != nil {
			r.t.Fatal("the pretend FL Studio ended")
		}
		if l = strings.TrimSpace(l); want == "" && l != "ok" || l == want {
			return l
		}
	}
}

func (r *rig) tempo() float64 {
	r.t.Helper()
	fmt.Fprintln(r.fl, "dump")
	var d struct{ Tempo float64 }
	if err := json.Unmarshal([]byte(r.line("")), &d); err != nil {
		r.t.Fatal(err)
	}
	return d.Tempo
}

// ask runs one turn and says yes to every question. It returns the finished steps.
func (r *rig) ask(before func(gate.Step), think func(call func(tool, args string) string) string) []gate.Step {
	r.t.Helper()
	r.m.think = think
	if err := r.Engine.Send(r.chat, "go on", nil); err != nil {
		r.t.Fatal(err)
	}
	var last []gate.Step
	limit := time.After(60 * time.Second)
	for {
		select {
		case s := <-r.steps:
			if s.State == gate.Waiting {
				if before != nil {
					before(s)
				}
				if err := r.Engine.Answer(r.chat, s.ID, gate.Answer{Allow: true}); err != nil {
					r.t.Fatal(err)
				}
			}
		case m := <-r.end:
			for _, p := range m.Parts {
				if p.Step != nil {
					last = append(last, *p.Step)
				}
			}
			return last
		case <-limit:
			r.t.Fatal("the turn does not end")
		}
	}
}

func (r *rig) page(method string, params any, want string) json.RawMessage {
	r.t.Helper()
	p, _ := json.Marshal(params)
	res, f := r.Call(method, p)
	got := ""
	if f != nil {
		got = f.Code
	}
	if got != want {
		r.t.Errorf("%s: %q, want %q (%+v)", method, got, want, f)
	}
	b, _ := json.Marshal(res)
	return b
}

type fields = map[string]any

func TestWholeChain(t *testing.T) {
	r := start(t)
	was := r.tempo()

	// A model reads and changes; the user is asked, sees the change and takes it back.
	steps := r.ask(nil, func(call func(string, string) string) string {
		call("status", `{}`)
		call("project_overview", `{}`)
		return call("tempo_set", `{"bpm":150}`)
	})
	s := steps[len(steps)-1]
	if len(steps) != 3 || s.State != gate.Done || s.Change == 0 || !s.CanRevert || s.Project == "" || r.tempo() != 150 {
		t.Fatalf("%+v, tempo %v", steps, r.tempo())
	}
	r.page("studio.compare", fields{"run": s.Run, "change": s.Change, "show": "before"}, "")
	if r.tempo() != was {
		t.Error("before:", r.tempo())
	}
	r.page("studio.compare", fields{"run": s.Run, "change": s.Change, "show": "after"}, "")
	if r.tempo() != 150 {
		t.Error("after:", r.tempo())
	}
	fmt.Fprintln(r.fl, "tempo 99") // the user's own hand
	r.page("studio.compare", fields{"run": s.Run, "change": s.Change, "show": "before"}, "changed_since")
	if r.tempo() != 99 {
		t.Error("the user's value is gone:", r.tempo())
	}

	// A value set by hand on the page belongs to the step.
	steps = r.ask(nil, func(call func(string, string) string) string {
		return call("mixer_set", `{"track":1,"current_name":"Insert 1","pan":0.5}`)
	})
	if s = steps[0]; s.State != gate.Done {
		t.Fatalf("%+v", s)
	}
	raw := r.page("studio.adjust", fields{"chat": r.chat, "step": s.ID, "tool": s.Tool, "args": fields{"track": 1, "current_name": "Insert 1"}, "project": s.Project, "name": "pan", "value": -0.25}, "")
	if !strings.Contains(string(raw), `"canRevert":true`) {
		t.Error(string(raw))
	}

	// Another project is opened while the question waits: nothing may change there.
	steps = r.ask(func(gate.Step) {
		fmt.Fprintln(r.fl, "load")
		time.Sleep(300 * time.Millisecond)
		was = r.tempo()
	}, func(call func(string, string) string) string { return call("tempo_set", `{"bpm":171}`) })
	if steps[0].State != gate.Failed || r.tempo() != was {
		t.Errorf("%+v, tempo %v", steps, r.tempo())
	}
	r.page("studio.compare", fields{"run": s.Run, "change": s.Change, "show": "before"}, "other_project")

	// FL Studio still runs the script from before an update.
	fmt.Fprintln(r.fl, "old")
	time.Sleep(200 * time.Millisecond)
	r.page("studio.project", nil, "script_outdated")
}
