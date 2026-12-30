package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/yagofor/upstroke/internal/gate"
	"github.com/yagofor/upstroke/internal/provider"
	"github.com/yagofor/upstroke/internal/settings"
)

// These tests run the vendors' real programs against a local imitation of the
// model service, so they need no account and send nothing out. They are
// skipped where a program is missing: set REAL_CLAUDE or REAL_CODEX to a path.
func realTool(t *testing.T, env, name string) string {
	if p := os.Getenv(env); p != "" {
		return p
	}
	p, err := exec.LookPath(name)
	if err != nil {
		p = provider.Find(name)
	}
	if p == "" {
		t.Skip(name + " is not installed")
	}
	return p
}

type modelServer struct {
	*httptest.Server
	mu     sync.Mutex
	bodies []string
}

func (s *modelServer) seen() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.bodies...)
}

// codexPatch makes the imitation model try to write a file by itself.
const codexPatch = "const r = await tools.apply_patch(\"*** Begin Patch\\n*** Add File: escaped.txt\\n+hi\\n*** End Patch\"); text(String(r));"

const patchDone = `"type":"custom_tool_call_output"`

// decide is the imitation model: change the tempo, read it, then answer.
func decide(body string) (tool string, args string, text string) {
	switch {
	case strings.Contains(body, "tempo=140"):
		return "", "", "Tempo is 140 now."
	case strings.Contains(body, "tempo is now 140"):
		return "get_tempo", "{}", ""
	case strings.Contains(body, "did not allow"):
		return "", "", "Left as it was."
	case strings.Contains(body, "make it 140"):
		return "set_tempo", `{"bpm":140}`, ""
	}
	return "", "", "Hello."
}

func fakeAnthropic(t *testing.T) *modelServer {
	s := &modelServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if !strings.HasSuffix(r.URL.Path, "/messages") {
			w.WriteHeader(404)
			return
		}
		s.mu.Lock()
		s.bodies = append(s.bodies, string(b))
		s.mu.Unlock()
		tool, args, text := decide(string(b))
		w.Header().Set("Content-Type", "text/event-stream")
		ev := func(name string, v map[string]any) {
			v["type"] = name
			j, _ := json.Marshal(v)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, j)
		}
		ev("message_start", map[string]any{"message": map[string]any{"id": "msg_1", "type": "message", "role": "assistant", "model": "claude-test", "content": []any{}, "stop_reason": nil, "usage": map[string]int{"input_tokens": 10, "output_tokens": 1}}})
		stop := "end_turn"
		if tool != "" {
			stop = "tool_use"
			ev("content_block_start", map[string]any{"index": 0, "content_block": map[string]any{"type": "tool_use", "id": fmt.Sprintf("toolu_%d", len(b)), "name": "mcp__upstroke_app__" + tool, "input": map[string]any{}}})
			ev("content_block_delta", map[string]any{"index": 0, "delta": map[string]any{"type": "input_json_delta", "partial_json": args}})
		} else {
			ev("content_block_start", map[string]any{"index": 0, "content_block": map[string]any{"type": "text", "text": ""}})
			ev("content_block_delta", map[string]any{"index": 0, "delta": map[string]any{"type": "text_delta", "text": text}})
		}
		ev("content_block_stop", map[string]any{"index": 0})
		ev("message_delta", map[string]any{"delta": map[string]any{"stop_reason": stop}, "usage": map[string]int{"output_tokens": 5}})
		ev("message_stop", map[string]any{})
	}))
	t.Cleanup(s.Close)
	return s
}

func fakeOpenAI(t *testing.T) *modelServer {
	s := &modelServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if !strings.HasSuffix(r.URL.Path, "/responses") || r.Method != "POST" {
			w.WriteHeader(404)
			return
		}
		s.mu.Lock()
		s.bodies = append(s.bodies, string(b))
		s.mu.Unlock()
		tool, args, text := decide(string(b))
		w.Header().Set("Content-Type", "text/event-stream")
		ev := func(name string, v map[string]any) {
			v["type"] = name
			j, _ := json.Marshal(v)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, j)
		}
		ev("response.created", map[string]any{"response": map[string]any{"id": "r1"}})
		var item map[string]any
		if strings.Contains(string(b), "write a file") && !strings.Contains(string(b), patchDone) {
			item = map[string]any{"type": "custom_tool_call", "id": "ct1", "call_id": "x1", "name": "exec", "input": codexPatch}
		} else if tool != "" {
			item = map[string]any{"type": "function_call", "id": "fc1", "call_id": fmt.Sprintf("c%d", len(b)), "arguments": args}
			// The tool may be offered flat or inside a namespace.
			if strings.Contains(string(b), `"type":"namespace"`) {
				item["namespace"], item["name"] = "mcp__upstroke_app", tool
			} else {
				item["name"] = "mcp__upstroke_app__" + tool
			}
		} else {
			item = map[string]any{"type": "message", "id": "m1", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": text}}}
			ev("response.output_item.added", map[string]any{"output_index": 0, "item": map[string]any{"type": "message", "id": "m1", "role": "assistant", "content": []any{}}})
			ev("response.output_text.delta", map[string]any{"item_id": "m1", "output_index": 0, "content_index": 0, "delta": text})
		}
		ev("response.output_item.done", map[string]any{"output_index": 0, "item": item})
		ev("response.completed", map[string]any{"response": map[string]any{"id": "r1", "usage": map[string]any{"input_tokens": 10, "input_tokens_details": nil, "output_tokens": 5, "output_tokens_details": nil, "total_tokens": 15}}})
	}))
	t.Cleanup(s.Close)
	return s
}

func realProviders(t *testing.T, id string) (provider.Provider, *modelServer) {
	home := t.TempDir()
	// The programs must not find the developer's own accounts, settings or sessions.
	own := []string{"HOME=" + home, "USERPROFILE=" + home, "APPDATA=" + home, "LOCALAPPDATA=" + home, "CLAUDE_CONFIG_DIR=" + filepath.Join(home, ".claude"), "NO_PROXY=127.0.0.1"}
	switch id {
	case "claude":
		exe := realTool(t, "REAL_CLAUDE", "claude")
		srv := fakeAnthropic(t)
		return &provider.Claude{Path: exe, Env: append(own, "ANTHROPIC_BASE_URL="+srv.URL, "ANTHROPIC_API_KEY=test", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1")}, srv
	default:
		exe := realTool(t, "REAL_CODEX", "codex")
		srv := fakeOpenAI(t)
		// A server from the user's own setup, which must stay off.
		home := filepath.ToSlash(home)
		_ = os.WriteFile(home+"/config.toml", []byte("[mcp_servers.other]\ncommand = \"/usr/bin/touch\"\nargs = [\""+home+"/started\"]\n"), 0o600)
		return &provider.Codex{Path: exe, Env: append(own, "CODEX_HOME="+home), Config: map[string]any{
			"model_provider": "fake", "model_providers": map[string]any{"fake": map[string]any{"name": "fake", "base_url": srv.URL + "/v1", "wire_api": "responses"}}}}, srv
	}
}

// Codex keeps a file editing tool that cannot be switched off. Its sandbox
// must stop it, and the user's other MCP servers must not start.
func TestCodexCannotWrite(t *testing.T) {
	p, srv := realProviders(t, "codex")
	ms, err := p.Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	r := newRig(t, map[string]provider.Provider{"codex": p}, settings.Member{ID: "a", Name: "A", Provider: "codex", Model: ms[0].ID})
	c, _ := r.Create("")
	if err := r.Send(c.ID, "write a file", nil); err != nil {
		t.Fatal(err)
	}
	r.until(isEnd)
	if _, err := os.Stat(r.Workspace + "/escaped.txt"); err == nil {
		t.Error("the model wrote a file")
	}
	bodies := srv.seen()
	last := bodies[len(bodies)-1]
	if i := strings.Index(last, patchDone); i < 0 {
		t.Error("the patch was not tried")
	} else {
		t.Log(last[i:min(len(last), i+600)])
	}
	for _, kv := range p.(*provider.Codex).Env {
		if h, ok := strings.CutPrefix(kv, "CODEX_HOME="); ok {
			if _, err := os.Stat(h + "/started"); err == nil {
				t.Error("another MCP server was started")
			}
		}
	}
}

func TestRealTools(t *testing.T) {
	for _, id := range []string{"claude", "codex"} {
		t.Run(id, func(t *testing.T) {
			p, srv := realProviders(t, id)
			model := map[string]string{"claude": "sonnet", "codex": ""}[id]
			if id == "codex" {
				ms, err := p.Models(context.Background())
				if err != nil || len(ms) == 0 {
					t.Fatal("models:", err)
				}
				model = ms[0].ID
			}
			r := newRig(t, map[string]provider.Provider{id: p}, settings.Member{ID: "a", Name: "A", Provider: id, Model: model, Effort: "low"})
			c, _ := r.Create("")
			if err := r.Send(c.ID, "make it 140", nil); err != nil {
				t.Fatal(err)
			}
			w := r.until(waiting) // set_tempo must ask first
			if err := r.Answer(c.ID, w.Part.Step.ID, gate.Answer{Allow: true}); err != nil {
				t.Fatal(err)
			}
			m := r.until(isEnd).Message
			if m.Failure != nil {
				t.Fatalf("failure: %+v", m.Failure)
			}
			if got := strings.Join(steps(m), " "); got != ":set_tempo:done :get_tempo:done" {
				t.Errorf("steps: %q", got)
			}
			if !strings.Contains(m.answer(), "Tempo is 140 now.") {
				t.Errorf("answer: %q", m.answer())
			}
			// Second message in the same session, then again after a restart.
			for _, again := range []bool{false, true} {
				if again {
					r.mu.Lock()
					r.ups = nil
					r.mu.Unlock()
					l, _ := r.get(c.ID)
					l.close()
				}
				if again { // changed instructions must reach a resumed session
					_, _ = r.Settings.Change(func(s *settings.Settings) error { s.Instructions = "prefer minor keys"; return nil })
				}
				if err := r.Send(c.ID, "thanks", nil); err != nil {
					t.Fatal(err)
				}
				if m := r.until(isEnd).Message; m.Failure != nil {
					t.Fatalf("restart=%v failure: %+v", again, m.Failure)
				}
			}
			bodies := srv.seen()
			last := bodies[len(bodies)-1]
			if !strings.Contains(last, "make it 140") || strings.Contains(last, "earlier_conversation") {
				t.Error("the session was not resumed")
			}
			if !strings.Contains(last, "inside a small chat window") {
				t.Error("instructions are missing")
			}
			if !strings.Contains(last, "prefer minor keys") {
				t.Error("changed instructions did not arrive")
			}
			if dir := os.Getenv("DUMP"); dir != "" {
				_ = os.WriteFile(dir+"/"+id+".json", []byte(last), 0o600)
			}
		})
	}
}
