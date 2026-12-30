package provider

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The test binary also plays the tool.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "acp" {
		fakeAgy()
		return
	}
	os.Exit(m.Run())
}

// fakeAgy has a web search unless its agent leaves it out, and like the real
// one it does not say so when the agent's file is missing.
func fakeAgy() {
	name := os.Args[slices.Index(os.Args, "--agent")+1]
	file, err := os.ReadFile(filepath.Join(".agents", "agents", name+".md"))
	search := err != nil || strings.Contains(string(file), "search_web") || os.Getenv("IGNORES_AGENTS") != ""
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				ID string `json:"sessionId"`
			} `json:"params"`
		}
		_ = json.Unmarshal(in.Bytes(), &m)
		answer := `"result":{}`
		switch m.Method {
		case "session/new":
			answer = `"result":{"sessionId":"new"}`
		case "session/resume":
			if m.Params.ID != "old" {
				answer = `"error":{"code":-32000,"message":"no such session"}`
			}
		case "session/prompt":
			if search {
				fmt.Println(`{"jsonrpc":"2.0","method":"session/update","params":{"update":{"sessionUpdate":"tool_call","name":"search_web","args":{"query":"news"}}}}`)
			}
			answer = `"result":{"stopReason":"end_turn"}`
		}
		if m.ID != nil {
			fmt.Printf("{\"jsonrpc\":\"2.0\",\"id\":%s,%s}\n", m.ID, answer)
		}
	}
}

func TestAntigravityWebSearch(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // the rules are written there
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	self, _ := os.Executable()
	dir := t.TempDir()
	for _, x := range []struct {
		name, resume, ignores string
		web                   bool
		searches              int
		open, send            Problem
	}{
		{name: "off"},
		{name: "on", web: true, searches: 1},
		{name: "continued", resume: "upstroke/old"},
		{name: "turned off since then", resume: "upstroke-web/old", open: Unknown},
		{name: "from before there were agents", resume: "old", open: Unknown},
		{name: "lost", resume: "upstroke/gone", open: Unknown},
		{name: "a tool that ignores agents", ignores: "yes", searches: 1, send: WebOff},
	} {
		t.Run(x.name, func(t *testing.T) {
			a := &Antigravity{Path: self, Env: []string{"IGNORES_AGENTS=" + x.ignores}}
			s, err := a.Open(t.Context(), Options{Dir: dir, Web: x.web, Resume: x.resume})
			if x.open != "" {
				if err == nil || AsFailure(err).Problem != x.open {
					t.Fatal(err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			n := 0
			err = s.Send(context.Background(), Prompt{Text: "hi"}, func(e Event) {
				if e.Kind == Search && e.Text == "news" {
					n++
				}
			})
			if n != x.searches || (x.send == "") != (err == nil) || (err != nil && AsFailure(err).Problem != x.send) {
				t.Errorf("%d searches, %v", n, err)
			}
			if x.resume != "" && s.Resume() != x.resume {
				t.Error(s.Resume())
			}
		})
	}
}
