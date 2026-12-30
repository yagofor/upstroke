package chat

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/yagofor/upstroke/internal/gate"
	"github.com/yagofor/upstroke/internal/proc"
	"github.com/yagofor/upstroke/internal/provider"
	"github.com/yagofor/upstroke/internal/settings"
)

// The test binary also plays the two programs that the engine starts.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "bridge":
			if err := gate.Bridge(os.Getenv(gate.EnvAddress), os.Getenv(gate.EnvToken), os.Stdin, os.Stdout); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			return
		case "studio":
			fakeStudio()
			return
		}
	}
	os.Exit(m.Run())
}

// fakeStudio is a minimal FL Studio MCP server.
func fakeStudio() {
	tempo := 128
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Name string `json:"name"`
				Args struct {
					BPM int `json:"bpm"`
				} `json:"arguments"`
			} `json:"params"`
		}
		if json.Unmarshal(in.Bytes(), &m) != nil || m.ID == nil {
			continue
		}
		reply := func(v any) {
			b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": v})
			fmt.Println(string(b))
		}
		text := func(s string) {
			reply(map[string]any{"content": []any{map[string]any{"type": "text", "text": s}}})
		}
		obj := func(p map[string]any) map[string]any { return map[string]any{"type": "object", "properties": p} }
		switch m.Method {
		case "initialize":
			reply(map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]any{"name": "fake", "version": "1"}})
		case "tools/list":
			reply(map[string]any{"tools": []any{
				map[string]any{"name": "status", "inputSchema": obj(map[string]any{}), "annotations": map[string]any{"readOnlyHint": true}},
				map[string]any{"name": "get_tempo", "title": "Read tempo", "description": "Read the tempo", "inputSchema": obj(map[string]any{}), "annotations": map[string]any{"readOnlyHint": true}},
				map[string]any{"name": "set_tempo", "title": "Set tempo", "description": "Set the tempo", "inputSchema": obj(map[string]any{"bpm": map[string]any{"type": "integer"}}), "annotations": map[string]any{"readOnlyHint": false, "destructiveHint": false}},
				map[string]any{"name": "clear_pattern", "description": "Delete all notes", "inputSchema": obj(map[string]any{}), "annotations": map[string]any{"readOnlyHint": false, "destructiveHint": true}},
			}})
		case "tools/call":
			switch m.Params.Name {
			case "status":
				reply(map[string]any{"content": []any{}, "structuredContent": map[string]any{"project_token": "p"}})
			case "set_tempo":
				tempo = m.Params.Args.BPM
				text(fmt.Sprintf("tempo is now %d", tempo))
			case "get_tempo":
				text(fmt.Sprintf("tempo=%d", tempo))
			default:
				text("ok")
			}
		}
	}
}

type rig struct {
	*Engine
	t    *testing.T
	mu   sync.Mutex
	ups  []Update
	more chan struct{}
}

func newRig(t *testing.T, ps map[string]provider.Provider, members ...settings.Member) *rig {
	t.Helper()
	dir := t.TempDir()
	self, _ := os.Executable()
	st, err := settings.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Change(func(s *settings.Settings) error { s.Current = members; return nil }); err != nil {
		t.Fatal(err)
	}
	studio := &gate.Studio{Spec: proc.Spec{Path: self, Args: []string{"studio"}}}
	g, err := gate.New(studio)
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{t: t, more: make(chan struct{}, 10000)}
	r.Engine = &Engine{Providers: ps, Gate: g, Settings: st, Data: dir, Workspace: filepath.Join(dir, "workspace"),
		Bridge: []string{self, "bridge"}, OnUpdate: func(u Update) {
			r.mu.Lock()
			r.ups = append(r.ups, u)
			r.mu.Unlock()
			r.more <- struct{}{}
		}}
	t.Cleanup(func() {
		r.Close()
		g.Close()
		studio.Close()
		for _, p := range ps {
			p.Close()
		}
	})
	return r
}

// until waits for an update that f accepts and returns it. Each update is
// looked at once.
func (r *rig) until(f func(Update) bool) Update {
	r.t.Helper()
	deadline := time.After(90 * time.Second)
	for {
		r.mu.Lock()
		for i, u := range r.ups {
			if f(u) {
				r.ups = r.ups[i+1:]
				r.mu.Unlock()
				return u
			}
		}
		r.mu.Unlock()
		select {
		case <-r.more:
		case <-deadline:
			r.t.Fatalf("no such update; last: %+v", r.ups)
		}
	}
}

func isEnd(u Update) bool { return u.Type == "end" }
func waiting(u Update) bool {
	return u.Part != nil && u.Part.Step != nil && u.Part.Step.State == gate.Waiting
}

func steps(m *Message) (out []string) {
	for _, p := range m.Parts {
		if p.Step != nil {
			out = append(out, p.Member+":"+p.Step.Tool+":"+string(p.Step.State))
		}
	}
	return
}
