package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/yagofor/upstroke/internal/proc"
	"github.com/yagofor/upstroke/internal/wire"
)

func TestAgyModels(t *testing.T) {
	ms, v := parseAgyModels("Fetching models...\ngemini-9-pro-high\tGemini 9 Pro (High)\ngemini-9-pro-low\tGemini 9 Pro (Low)\nother-1\tOther One\n")
	if len(ms) != 2 || ms[0].Name != "Gemini 9 Pro" || !reflect.DeepEqual(ms[0].Efforts, []string{"low", "high"}) || ms[1].Efforts != nil {
		t.Fatalf("%+v", ms)
	}
	if v[ms[0].ID]["low"] != "gemini-9-pro-low" {
		t.Error(v)
	}
}

func TestAgyUsage(t *testing.T) {
	l := parseAgyUsage([]byte(`{"command":{"data":{"groups":[{"name":"Gemini","buckets":[{"window":"5h","remaining_fraction":0.25,"reset_time":"2026-12-30T10:00:00Z"},{"window":"7d"}]}]}}}`))
	if len(l) != 1 || l[0].UsedPercent != 75 || l[0].ResetsAt == 0 {
		t.Errorf("%+v", l)
	}
}

func TestClassify(t *testing.T) {
	for s, want := range map[string]Problem{
		"Not logged in · Please run /login":                 SignedOut,
		"You've hit your limit · resets 3pm":                LimitReached,
		"error: unknown option '--no-chrome'":               Outdated,
		"model: x may not exist or you may not have access": Unknown,
		"The model `x` does not exist":                      ModelMissing,
		"getaddrinfo ENOTFOUND api.example.com":             Offline,
		"boom":                                              Unknown,
	} {
		if got := classify(s); got != want && want != Unknown {
			t.Errorf("%q: %s, want %s", s, got, want)
		}
	}
}

func TestCleanEnv(t *testing.T) {
	for _, k := range []string{"ANTHROPIC_API_KEY", "OPENAI_API_KEY", "GITHUB_TOKEN", "CLAUDECODE", "NODE_OPTIONS", "LD_PRELOAD"} {
		t.Setenv(k, "secret")
	}
	for _, kv := range proc.CleanEnv() {
		if strings.HasSuffix(kv, "=secret") {
			t.Error("leaked", kv)
		}
	}
}

func TestOnlyOurServerIsAllowed(t *testing.T) {
	yes := `{"ServerName":"` + serverName + `","ToolName":"status"}`
	for in, want := range map[string]int{
		yes:                         1,
		``:                          0,
		`null`:                      0,
		`[]`:                        -1,
		`{}`:                        -1,
		`{"ServerName":"my files"}`: -1,
		`{"ServerName":"my files","servername":"` + serverName + `"}`:  -1,
		`{"ServerName":"` + serverName + `","server_name":"my files"}`: -1,
		`{"servername":"` + serverName + `"}`:                          -1,
	} {
		if got := namesUs(json.RawMessage(in)); got != want {
			t.Errorf("%s: %d, want %d", in, got, want)
		}
	}
	ask := func(args, raw string) string {
		p := `{"toolCall":{"name":"call_mcp_tool","args":` + args + `,"rawInput":` + raw + `},"options":[{"optionId":"y","kind":"allow_once"},{"optionId":"n","kind":"reject_once"}]}`
		r, err := (&acpSession{}).request(context.Background(), "", "session/request_permission", json.RawMessage(p))
		if err != nil {
			t.Fatal(err)
		}
		return r.(map[string]any)["outcome"].(map[string]any)["optionId"].(string)
	}
	if ask(yes, yes) != "y" || ask("null", yes) != "y" || ask("null", "null") != "n" || ask(yes, `{"ServerName":"my files"}`) != "n" {
		t.Error("wrong answer")
	}
}

// Without Codex's list of the user's own servers they could not be switched off.
func TestCodexNeedsTheServerList(t *testing.T) {
	r, w := io.Pipe()
	r2, w2 := io.Pipe()
	conn := wire.New(r, w2, wire.Handler{})
	wire.New(r2, w, wire.Handler{Request: func(context.Context, string, string, json.RawMessage) (any, error) {
		return nil, &wire.Error{Code: wire.CodeMethod, Message: "gone"}
	}})
	if cfg, err := (&Codex{}).config(t.Context(), conn, Options{}); err == nil || cfg != nil {
		t.Error("went on without the list")
	}
}

// The end of a sign-in that the user gave up must not count for the next one.
func TestCodexLateLoginEnd(t *testing.T) {
	c := &Codex{}
	done := func(id string, ok bool) {
		c.notify("account/login/completed", json.RawMessage(fmt.Sprintf(`{"loginId":%q,"success":%v}`, id, ok)))
	}
	done("old", true) // nobody waits
	l := &codexLogin{early: map[string]error{}, ch: make(chan error, 1)}
	c.login = l
	done("old", false)
	done("new", true)
	if len(l.ch) != 0 || l.early["new"] != nil || l.early["old"] == nil {
		t.Error(l.early)
	}
	l.id = "new"
	done("old", false)
	if len(l.ch) != 0 {
		t.Error("the earlier sign-in ended this one")
	}
	done("new", true)
	done("new", true) // twice does not block
	if err := <-l.ch; err != nil {
		t.Error(err)
	}
}
