package provider

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yagofor/upstroke/internal/brand"
	"github.com/yagofor/upstroke/internal/fsx"
	"github.com/yagofor/upstroke/internal/paths"
	"github.com/yagofor/upstroke/internal/proc"
	"github.com/yagofor/upstroke/internal/wire"
)

// Antigravity drives `agy acp`: the Agent Client Protocol, which Google offers
// for using its tool from another application.
type Antigravity struct {
	Path string
	Env  []string

	mu       sync.Mutex
	variants map[string]map[string]string // model id -> effort -> the tool's own slug
}

func (a *Antigravity) ID() string { return "antigravity" }
func (a *Antigravity) Close()     {}

func (a *Antigravity) exe() string {
	if a.Path != "" {
		return a.Path
	}
	return find("agy", envDir("LOCALAPPDATA", "agy", "bin"), home(".local", "bin"), envDir("LOCALAPPDATA", "Programs", "agy"))
}

func (a *Antigravity) Status(ctx context.Context) Status {
	exe := a.exe()
	if exe == "" {
		return Status{Problem: NotInstalled}
	}
	s := Status{Installed: true, Version: version(ctx, exe, a.Env)}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	_, err := proc.Output(ctx, proc.Spec{Path: exe, Args: []string{"login", "--status"}, Env: a.Env, Dir: paths.Empty()})
	switch {
	case ctx.Err() != nil:
		s.Problem = Crashed
	case err != nil:
		s.Problem = SignedOut
	default:
		s.SignedIn = true
	}
	return s
}

var levels = []string{"minimal", "low", "medium", "high", "xhigh", "max"}

// "Gemini 9 Pro (High)" -> "Gemini 9 Pro", "high"
var levelRE = regexp.MustCompile(`(?i)^(.*\S)\s*\((minimal|low|medium|high|xhigh|max)\)$`)

func (a *Antigravity) Models(ctx context.Context) ([]Model, error) {
	exe := a.exe()
	if exe == "" {
		return nil, fail(NotInstalled, "")
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	out, err := proc.Output(ctx, proc.Spec{Path: exe, Args: []string{"models"}, Env: a.Env, Dir: paths.Empty()})
	if err != nil {
		said := strings.TrimSpace(string(out) + "\n" + err.Error())
		return nil, fail(classify(said), said)
	}
	models, variants := parseAgyModels(string(out))
	if len(models) == 0 {
		return nil, fail(Outdated, "")
	}
	a.mu.Lock()
	a.variants = variants
	a.mu.Unlock()
	return models, nil
}

// parseAgyModels reads "slug<TAB>Title" lines. The tool lists each reasoning
// level as its own entry; here they become one model with levels.
func parseAgyModels(text string) ([]Model, map[string]map[string]string) {
	var models []Model
	variants := map[string]map[string]string{}
	at := map[string]int{}
	for line := range strings.Lines(text) {
		slug, title, ok := strings.Cut(strings.TrimSpace(line), "\t")
		slug, title = strings.TrimSpace(slug), strings.TrimSpace(title)
		if !ok || slug == "" || title == "" || strings.ContainsAny(slug, " :") {
			continue
		}
		name, level := title, ""
		if m := levelRE.FindStringSubmatch(title); m != nil {
			name, level = m[1], strings.ToLower(m[2])
		}
		i, seen := at[name]
		if !seen {
			i = len(models)
			at[name] = i
			models = append(models, Model{ID: slug, Name: name, Images: true, Default: i == 0})
			variants[slug] = map[string]string{}
		}
		if level != "" {
			variants[models[i].ID][level] = slug
			models[i].Efforts = append(models[i].Efforts, level)
		}
	}
	for i := range models {
		slices.SortFunc(models[i].Efforts, func(x, y string) int { return slices.Index(levels, x) - slices.Index(levels, y) })
	}
	return models, variants
}

func (a *Antigravity) slug(ctx context.Context, model, effort string) string {
	if model == "" || effort == "" {
		return model
	}
	a.mu.Lock()
	v := a.variants
	a.mu.Unlock()
	if v == nil {
		_, _ = a.Models(ctx)
		a.mu.Lock()
		v = a.variants
		a.mu.Unlock()
	}
	if s := v[model][effort]; s != "" {
		return s
	}
	return model
}

func (a *Antigravity) Limits(ctx context.Context) ([]Limit, error) {
	exe := a.exe()
	if exe == "" {
		return nil, fail(NotInstalled, "")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := proc.Output(ctx, proc.Spec{Path: exe, Args: []string{"usage", "--json"}, Env: a.Env, Dir: paths.Empty()})
	if err != nil {
		return nil, fail(Unknown, string(out))
	}
	return parseAgyUsage(out), nil
}

func parseAgyUsage(b []byte) (out []Limit) {
	var d struct {
		Command struct {
			Data struct {
				Groups []struct {
					Name    string `json:"name"`
					Buckets []struct {
						Window string   `json:"window"`
						Left   *float64 `json:"remaining_fraction"`
						Reset  string   `json:"reset_time"`
					} `json:"buckets"`
				} `json:"groups"`
			} `json:"data"`
		} `json:"command"`
	}
	if json.Unmarshal(b, &d) != nil {
		return nil
	}
	for _, g := range d.Command.Data.Groups {
		for _, x := range g.Buckets {
			if x.Left == nil {
				continue
			}
			l := Limit{Name: strings.TrimSpace(g.Name + " " + x.Window), UsedPercent: 100 * (1 - *x.Left)}
			if t, err := time.Parse(time.RFC3339, x.Reset); err == nil {
				l.ResetsAt = t.Unix()
			}
			out = append(out, l)
		}
	}
	return out
}

func (a *Antigravity) SignIn(ctx context.Context, _ func(string) error) error {
	return runSignIn(ctx, a.exe(), a.Env, "login")
}

func (a *Antigravity) SignOut(ctx context.Context) error {
	return runQuiet(ctx, a.exe(), a.Env, "logout")
}

// writeRules puts permission rules in a settings folder of our own, next to
// the user's, which stays untouched. Forbidden actions must be forbidden by
// rule: when the tool has to ask and is told no, it ends the turn without an
// answer, but after a rule it carries on.
//
// Opening a page of the model's choice stays forbidden even with web search on:
// an address can carry what the model has read to somebody else.
func (a *Antigravity) writeRules() error {
	deny := []string{"command(*)", "unsandboxed(*)", "read_file(*)", "write_file(*)", "execute_url(*)", "download_url(*)", "read_url(*)"}
	allow := []string{"mcp(" + serverName + "/*)"}
	// A rule cannot hold other names. Calls to those servers reach request, which refuses them.
	safe := regexp.MustCompile(`^[^()*/\s]+$`)
	for _, f := range []string{home(".gemini", "config", "mcp_config.json"), home(".gemini", "antigravity", "mcp_config.json")} {
		var c struct {
			Servers map[string]json.RawMessage `json:"mcpServers"`
		}
		if fsx.ReadJSON(f, &c) != nil {
			continue
		}
		for name := range c.Servers {
			if strings.EqualFold(name, serverName) {
				return fail(Unknown, f+" already has a server named "+serverName+". Rename it.")
			}
			if safe.MatchString(name) {
				deny = append(deny, "mcp("+name+"/*)")
			}
		}
	}
	slices.Sort(deny)
	return fsx.WriteJSON(home(".gemini", "antigravity-cli", brand.ID, "settings.json"),
		map[string]any{"permissions": map[string]any{"allow": allow, "deny": slices.Compact(deny)}})
}

type acpSession struct {
	p     *proc.Process
	conn  *wire.Conn
	id    string
	first string // instructions, sent once with the first message
	agent string
	web   bool
	mu    sync.Mutex
	on    func(Event)
	stray bool // it searched the web although the user has turned that off
}

// agents are the two ways in which the tool runs for us. No permission rule
// covers its web search, but an agent has only the tools that its file names.
// Without the file the tool quietly takes its own agent with all tools; the
// rules hold for that one too, and notify sees a search.
func agent(web bool) (name, file string) {
	name, tools := brand.ID, ""
	if web {
		name, tools = brand.ID+"-web", "search_web"
	}
	return name, "---\nname: " + name + "\ndescription: Works in FL Studio through its own tools.\ntools: [" + tools + "]\nmainAgent: true\nsubagent: false\n---\nThe first message holds your instructions.\n"
}

// place writes the agent's file and returns the folder that the tool runs in.
func place(dir, name, file string) (string, error) {
	dir = filepath.Join(dir, "antigravity")
	path := filepath.Join(dir, ".agents", "agents", name+".md")
	if b, err := os.ReadFile(path); err == nil && string(b) == file {
		return dir, nil
	}
	return dir, fsx.WriteAtomic(path, []byte(file), 0o600)
}

func (a *Antigravity) Open(ctx context.Context, o Options) (Session, error) {
	exe := a.exe()
	if exe == "" {
		return nil, fail(NotInstalled, "")
	}
	if err := a.writeRules(); err != nil {
		return nil, err
	}
	name, file := agent(o.Web)
	if o.Resume != "" {
		// A session keeps the agent that it began with, also if it is told another one.
		began, id, _ := strings.Cut(o.Resume, "/")
		if began != name || id == "" {
			return nil, fail(Unknown, "the saved session has other tools")
		}
		o.Resume = id
	}
	dir, err := place(o.Dir, name, file)
	if err != nil {
		return nil, err
	}
	o.Dir = dir
	slug := a.slug(ctx, o.Model, o.Effort)
	p, err := proc.Start(proc.Spec{Path: exe, Args: []string{"acp", "--cli_dir_name=" + brand.ID, "--agent", name}, Env: a.Env, Dir: dir})
	if err != nil {
		return nil, fail(Crashed, err.Error())
	}
	s := &acpSession{p: p, agent: name, web: o.Web}
	s.conn = wire.New(p.Out, p.In, wire.Handler{Request: s.request, Notify: s.notify})
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if err := s.start(ctx, o, slug); err != nil {
		p.Close(0)
		if err == wire.ErrClosed {
			return nil, s.crash()
		}
		return nil, fail(classify(err.Error()), err.Error())
	}
	return s, nil
}

func (s *acpSession) start(ctx context.Context, o Options, slug string) error {
	if err := s.conn.Call(ctx, "initialize", map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{},
		"clientInfo": map[string]string{"name": brand.ID, "version": brand.Version}}, nil); err != nil {
		return err
	}
	env := []map[string]string{}
	for k, v := range o.Tools.Env {
		env = append(env, map[string]string{"name": k, "value": v})
	}
	params := map[string]any{"cwd": o.Dir,
		"mcpServers": []any{map[string]any{"name": serverName, "command": o.Tools.Command, "args": o.Tools.Args, "env": env}},
		// Without this the tool wants to read tool descriptions from disk,
		// which our rules forbid.
		"_meta": map[string]any{"antigravity": map[string]any{"forceAllToolsEager": true}}}
	if o.Resume != "" {
		params["sessionId"] = o.Resume
		// If that fails, the caller starts a new session and tells it what was said.
		if err := s.conn.Call(ctx, "session/resume", params, nil); err != nil {
			return err
		}
		s.id = o.Resume
		if o.Reinstruct {
			s.first = o.Instructions
		}
	} else {
		var r struct {
			ID string `json:"sessionId"`
		}
		if err := s.conn.Call(ctx, "session/new", params, &r); err != nil {
			return err
		}
		s.id, s.first = r.ID, o.Instructions
	}
	if slug != "" {
		return s.conn.Call(ctx, "session/set_model", map[string]any{"sessionId": s.id, "modelId": slug}, nil)
	}
	return nil
}

func (s *acpSession) Resume() string { return s.agent + "/" + s.id }
func (s *acpSession) Close()         { s.p.Close(3 * time.Second) }

func (s *acpSession) notify(method string, params json.RawMessage) {
	if method != "session/update" {
		return
	}
	var n struct {
		Update struct {
			Kind    string          `json:"sessionUpdate"`
			Content json.RawMessage `json:"content"`
			Name    string          `json:"name"`
			Args    struct {
				Query string `json:"query"`
			} `json:"args"`
			Used int64 `json:"used"`
			Size int64 `json:"size"`
		} `json:"update"`
	}
	if json.Unmarshal(params, &n) != nil {
		return
	}
	s.mu.Lock()
	on := s.on
	s.mu.Unlock()
	if on == nil {
		return
	}
	var c struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(n.Update.Content, &c) // a list for some kinds, which we do not read
	switch n.Update.Kind {
	case "agent_message_chunk":
		if c.Text != "" {
			on(Event{Kind: Text, Text: c.Text})
		}
	case "agent_thought_chunk":
		if c.Text != "" {
			on(Event{Kind: Thought, Text: c.Text})
		}
	case "tool_call":
		if n.Update.Name != "search_web" {
			return
		}
		on(Event{Kind: Search, Text: clip(n.Update.Args.Query, 200)})
		if !s.web {
			s.mu.Lock()
			s.stray = true
			s.mu.Unlock()
			go s.p.Close(0)
		}
	case "usage_update":
		on(Event{Kind: Usage, ContextUsed: n.Update.Used, ContextWindow: n.Update.Size})
	}
}

// namesUs reads which MCP server a call is for: 1 for ours, 0 if there is
// nothing to read, -1 for anything else. A second spelling of the key would
// leave open which one counts, so it is refused.
func namesUs(raw json.RawMessage) int {
	if len(raw) == 0 || string(raw) == "null" {
		return 0
	}
	var in map[string]json.RawMessage
	if json.Unmarshal(raw, &in) != nil {
		return -1
	}
	var name string
	if json.Unmarshal(in["ServerName"], &name) != nil || name != serverName {
		return -1
	}
	for k := range in {
		if k != "ServerName" && strings.EqualFold(strings.ReplaceAll(k, "_", ""), "ServerName") {
			return -1
		}
	}
	return 1
}

// request answers permission questions: yes for our own tools, no for the rest.
func (s *acpSession) request(_ context.Context, _ string, method string, params json.RawMessage) (any, error) {
	if method != "session/request_permission" {
		return nil, &wire.Error{Code: wire.CodeMethod, Message: "not available in this app"}
	}
	var r struct {
		Tool struct {
			Name string          `json:"name"`
			Raw  json.RawMessage `json:"rawInput"`
			Args json.RawMessage `json:"args"`
		} `json:"toolCall"`
		Options []struct {
			ID   string `json:"optionId"`
			Kind string `json:"kind"`
		} `json:"options"`
	}
	_ = json.Unmarshal(params, &r)
	want := "reject_once"
	if r.Tool.Name == "call_mcp_tool" {
		if a, b := namesUs(r.Tool.Args), namesUs(r.Tool.Raw); a >= 0 && b >= 0 && a+b > 0 {
			want = "allow_once"
		}
	}
	for _, o := range r.Options {
		if o.Kind == want {
			return map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": o.ID}}, nil
		}
	}
	return map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}, nil
}

func (s *acpSession) Send(ctx context.Context, p Prompt, on func(Event)) error {
	text := p.Text
	if s.first != "" {
		text = reminder(s.first) + text
	}
	blocks := []any{map[string]any{"type": "text", "text": text}}
	for _, img := range p.Images {
		b, err := os.ReadFile(img.Path)
		if err != nil {
			return err
		}
		blocks = append(blocks, map[string]any{"type": "image", "mimeType": img.MIME, "data": base64.StdEncoding.EncodeToString(b)})
	}
	s.mu.Lock()
	s.on = on
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.on = nil
		s.mu.Unlock()
	}()
	// The protocol answers a cancelled prompt itself; only stop waiting when it
	// does not.
	wait, giveUp := context.WithCancel(context.Background())
	defer giveUp()
	stop := context.AfterFunc(ctx, func() {
		_ = s.conn.Notify("session/cancel", map[string]any{"sessionId": s.id})
		time.AfterFunc(8*time.Second, giveUp)
	})
	defer stop()
	var r struct {
		Stop string `json:"stopReason"`
	}
	err := s.conn.Call(wait, "session/prompt", map[string]any{"sessionId": s.id, "prompt": blocks}, &r)
	s.mu.Lock()
	stray := s.stray
	s.mu.Unlock()
	if stray {
		return fail(WebOff, "")
	}
	if ctx.Err() != nil {
		return ErrInterrupted
	}
	if err != nil {
		msg := err.Error()
		if e, ok := err.(*wire.Error); ok {
			var d struct {
				Message string `json:"message"`
			}
			if json.Unmarshal(e.Data, &d) == nil && d.Message != "" {
				msg = d.Message
			}
			return fail(classify(msg), msg)
		}
		return fail(Crashed, s.p.Stderr())
	}
	s.first = ""
	switch r.Stop {
	case "", "end_turn":
		return nil
	case "refusal":
		return fail(Refused, "")
	case "max_tokens":
		return fail(ContextFull, "")
	}
	return fail(Unknown, r.Stop)
}

func (s *acpSession) crash() error {
	msg := strings.TrimSpace(s.p.Stderr())
	if k := classify(msg); k != Unknown {
		return fail(k, msg)
	}
	return fail(Crashed, msg)
}
