package provider

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yagofor/upstroke/internal/brand"
	"github.com/yagofor/upstroke/internal/paths"
	"github.com/yagofor/upstroke/internal/proc"
	"github.com/yagofor/upstroke/internal/wire"
)

// Codex drives `codex app-server`, the interface that OpenAI made for other
// applications. One server process serves all conversations.
type Codex struct {
	Path   string
	Env    []string
	Config map[string]any // extra thread configuration, for tests

	mu      sync.Mutex
	p       *proc.Process
	conn    *wire.Conn
	threads map[string]*codexSession
	login   *codexLogin // the sign-in that runs now
}

func (c *Codex) ID() string { return "codex" }

func (c *Codex) exe() string {
	if c.Path != "" {
		return c.Path
	}
	return find("codex", envDir("LOCALAPPDATA", "Programs", "codex"), envDir("LOCALAPPDATA", "Programs", "OpenAI", "Codex", "bin"), envDir("APPDATA", "npm"))
}

func (c *Codex) Close() {
	c.mu.Lock()
	p := c.p
	c.p, c.conn = nil, nil
	c.mu.Unlock()
	if p != nil {
		p.Close(time.Second)
	}
}

// server returns the running app server, starting it when needed.
func (c *Codex) server(ctx context.Context) (*wire.Conn, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn != nil {
		select {
		case <-c.conn.Done():
			c.conn = nil
		default:
			return c.conn, nil
		}
	}
	exe := c.exe()
	if exe == "" {
		return nil, fail(NotInstalled, "")
	}
	p, err := proc.Start(proc.Spec{Path: exe, Args: []string{"app-server"}, Env: c.Env, Dir: paths.Empty()})
	if err != nil {
		return nil, fail(Crashed, err.Error())
	}
	c.p, c.threads, c.login = p, map[string]*codexSession{}, nil
	conn := wire.New(p.Out, p.In, wire.Handler{Request: c.request, Notify: c.notify})
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := conn.Call(ctx, "initialize", map[string]any{
		"clientInfo":   map[string]string{"name": brand.ID, "title": brand.Name, "version": brand.Version},
		"capabilities": map[string]any{"experimentalApi": false},
	}, nil); err != nil {
		p.Close(0)
		return nil, fail(Outdated, p.Stderr())
	}
	_ = conn.Notify("initialized", nil)
	c.conn = conn
	return conn, nil
}

func (c *Codex) Status(ctx context.Context) Status {
	exe := c.exe()
	if exe == "" {
		return Status{Problem: NotInstalled}
	}
	s := Status{Installed: true, Version: version(ctx, exe, c.Env)}
	conn, err := c.server(ctx)
	if err != nil {
		s.Problem = AsFailure(err).Problem
		return s
	}
	var r struct {
		Account *struct {
			Type  string `json:"type"`
			Email string `json:"email"`
			Plan  string `json:"planType"`
		} `json:"account"`
		NeedsAuth bool `json:"requiresOpenaiAuth"`
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := conn.Call(ctx, "account/read", map[string]any{}, &r); err != nil {
		s.Problem = classify(err.Error())
		return s
	}
	s.SignedIn = r.Account != nil || !r.NeedsAuth
	if r.Account != nil {
		s.Account, s.Plan = r.Account.Email, r.Account.Plan
	}
	if !s.SignedIn {
		s.Problem = SignedOut
	}
	return s
}

func (c *Codex) Models(ctx context.Context) ([]Model, error) {
	conn, err := c.server(ctx)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var out []Model
	cursor := ""
	for range 10 {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		var r struct {
			Data []struct {
				Model   string `json:"model"`
				Name    string `json:"displayName"`
				Desc    string `json:"description"`
				Hidden  bool   `json:"hidden"`
				Default bool   `json:"isDefault"`
				Effort  string `json:"defaultReasoningEffort"`
				Efforts []struct {
					ID string `json:"reasoningEffort"`
				} `json:"supportedReasoningEfforts"`
				Input []string `json:"inputModalities"`
			} `json:"data"`
			Next string `json:"nextCursor"`
		}
		if err := conn.Call(ctx, "model/list", params, &r); err != nil {
			return nil, fail(classify(err.Error()), err.Error())
		}
		for _, m := range r.Data {
			if m.Hidden {
				continue
			}
			x := Model{ID: m.Model, Name: m.Name, Description: m.Desc, Default: m.Default, DefaultEffort: m.Effort}
			for _, e := range m.Efforts {
				x.Efforts = append(x.Efforts, e.ID)
			}
			for _, i := range m.Input {
				x.Images = x.Images || i == "image"
			}
			out = append(out, x)
		}
		if cursor = r.Next; cursor == "" {
			break
		}
	}
	return out, nil
}

type codexLimits struct {
	Name      string       `json:"limitName"`
	Primary   *codexWindow `json:"primary"`
	Secondary *codexWindow `json:"secondary"`
}

type codexWindow struct {
	Used   float64 `json:"usedPercent"`
	Resets int64   `json:"resetsAt"`
	Mins   int64   `json:"windowDurationMins"`
}

func (l codexLimits) list() (out []Limit) {
	for _, w := range []*codexWindow{l.Primary, l.Secondary} {
		if w == nil {
			continue
		}
		name := "window"
		switch {
		case w.Mins >= 7*24*60:
			name = "seven_day"
		case w.Mins >= 24*60:
			name = "daily"
		case w.Mins > 0:
			name = "five_hour"
		}
		out = append(out, Limit{Name: name, UsedPercent: w.Used, ResetsAt: w.Resets})
	}
	return out
}

func (c *Codex) Limits(ctx context.Context) ([]Limit, error) {
	conn, err := c.server(ctx)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var r struct {
		RateLimits codexLimits `json:"rateLimits"`
	}
	if err := conn.Call(ctx, "account/rateLimits/read", nil, &r); err != nil {
		return nil, fail(classify(err.Error()), err.Error())
	}
	return r.RateLimits.list(), nil
}

// codexLogin waits for the end of one sign-in. The end of an earlier one, which
// the user gave up, can arrive late and must not count for it.
type codexLogin struct {
	id    string           // "" until Codex has named it
	early map[string]error // ends that arrived before that
	ch    chan error
}

func (c *Codex) loginEnded(id string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch l := c.login; {
	case l == nil:
	case l.id == "":
		l.early[id] = err
	case id == l.id:
		select {
		case l.ch <- err:
		default:
		}
	}
}

func (c *Codex) SignIn(ctx context.Context, open func(string) error) error {
	conn, err := c.server(ctx)
	if err != nil {
		return err
	}
	var r struct {
		ID  string `json:"loginId"`
		URL string `json:"authUrl"`
	}
	l := &codexLogin{early: map[string]error{}, ch: make(chan error, 1)}
	c.mu.Lock()
	c.login = l
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		if c.login == l {
			c.login = nil
		}
		c.mu.Unlock()
	}()
	if err := conn.Call(ctx, "account/login/start", map[string]any{"type": "chatgpt"}, &r); err != nil {
		return fail(classify(err.Error()), err.Error())
	}
	if r.ID == "" {
		return fail(Outdated, "account/login/start gave no id")
	}
	c.mu.Lock()
	l.id = r.ID
	if err, ok := l.early[r.ID]; ok {
		l.ch <- err
	}
	c.mu.Unlock()
	if err := open(r.URL); err != nil {
		return err
	}
	select {
	case err := <-l.ch:
		return err
	case <-conn.Done():
		return fail(Crashed, "")
	case <-ctx.Done():
		stop, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = conn.Call(stop, "account/login/cancel", map[string]any{"loginId": r.ID}, nil)
		return ErrInterrupted
	}
}

func (c *Codex) SignOut(ctx context.Context) error {
	conn, err := c.server(ctx)
	if err != nil {
		return err
	}
	if err := conn.Call(ctx, "account/logout", nil, nil); err != nil {
		return fail(Unknown, err.Error())
	}
	return nil
}

// off lists the parts of Codex that act on the computer, on other services or
// on the user's own Codex setup. They have no place in this app.
var off = strings.Fields(`shell_tool unified_exec shell_snapshot apps browser_use browser_use_external
	browser_use_full_cdp_access computer_use in_app_browser in_app_local_automation image_generation hooks
	plugins remote_plugin tool_suggest multi_agent goals worktrees view_image sleep_tool
	skill_mcp_dependency_install code_mode_host tool_search_always_defer_mcp_tools`)

func (c *Codex) config(ctx context.Context, conn *wire.Conn, o Options) (map[string]any, error) {
	features := map[string]any{}
	for _, f := range off {
		features[f] = false
	}
	servers := map[string]any{}
	// The user's own MCP servers are for their other work: switch them off
	// here, for this thread only.
	var have struct {
		Config struct {
			Servers map[string]json.RawMessage `json:"mcp_servers"`
		} `json:"config"`
	}
	// Without the list they would stay on, out of reach of our gate.
	if err := conn.Call(ctx, "config/read", map[string]any{}, &have); err != nil {
		return nil, fail(Outdated, "config/read: "+err.Error())
	}
	for name := range have.Config.Servers {
		servers[name] = map[string]any{"enabled": false}
	}
	servers[serverName] = map[string]any{
		"command": o.Tools.Command, "args": o.Tools.Args, "env": o.Tools.Env,
		"enabled": true, "required": true, "startup_timeout_sec": 30,
		"tool_timeout_sec": toolTimeout.Seconds(),
		// Our own gate asks the user; Codex should not ask a second time.
		"default_tools_approval_mode":  "approve",
		"supports_parallel_tool_calls": true,
	}
	web := "disabled"
	if o.Web {
		web = "live"
	}
	cfg := map[string]any{"mcp_servers": servers, "features": features, "web_search": web, "project_doc_max_bytes": 0}
	for k, v := range c.Config {
		cfg[k] = v
	}
	return cfg, nil
}

type codexSession struct {
	c      *Codex
	conn   *wire.Conn
	id     string
	o      Options
	tell   bool // a resumed thread keeps its old instructions: send the new ones
	events chan codexEvent
	gone   chan struct{}
	active atomic.Bool // events outside a turn are dropped
	once   sync.Once
}

type codexEvent struct {
	method string
	params json.RawMessage
}

func (c *Codex) Open(ctx context.Context, o Options) (Session, error) {
	conn, err := c.server(ctx)
	if err != nil {
		return nil, err
	}
	cfg, err := c.config(ctx, conn, o)
	if err != nil {
		return nil, err
	}
	params := map[string]any{
		"cwd": o.Dir, "sandbox": "read-only", "approvalPolicy": "untrusted",
		"baseInstructions":      "You are an assistant inside another application. The developer message describes it.",
		"developerInstructions": o.Instructions, "config": cfg,
	}
	if o.Model != "" {
		params["model"] = o.Model
	}
	// "untrusted": Codex asks before it acts, and request says no.
	method := "thread/start"
	if o.Resume != "" {
		method = "thread/resume"
		params["threadId"] = o.Resume
	}
	var r struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	if err := conn.Call(ctx, method, params, &r); err != nil {
		return nil, fail(classify(err.Error()), err.Error())
	}
	s := &codexSession{c: c, conn: conn, id: r.Thread.ID, o: o, tell: o.Resume != "" && o.Reinstruct, events: make(chan codexEvent, 1024), gone: make(chan struct{})}
	c.mu.Lock()
	c.threads[s.id] = s
	c.mu.Unlock()
	return s, nil
}

func (c *Codex) notify(method string, params json.RawMessage) {
	if method == "account/login/completed" {
		var r struct {
			ID      string `json:"loginId"`
			Success bool   `json:"success"`
			Error   string `json:"error"`
		}
		_ = json.Unmarshal(params, &r)
		if r.Success {
			c.loginEnded(r.ID, nil)
		} else {
			c.loginEnded(r.ID, fail(SignedOut, r.Error))
		}
		return
	}
	var t struct {
		ThreadID string `json:"threadId"`
	}
	_ = json.Unmarshal(params, &t)
	c.mu.Lock()
	s := c.threads[t.ThreadID]
	c.mu.Unlock()
	if s != nil && s.active.Load() {
		select {
		case s.events <- codexEvent{method, params}:
		case <-s.gone:
		}
	}
}

// request answers Codex's questions. Whatever is not our own tool is refused.
func (c *Codex) request(_ context.Context, _ string, method string, params json.RawMessage) (any, error) {
	switch method {
	case "item/commandExecution/requestApproval", "item/fileChange/requestApproval":
		return map[string]any{"decision": "decline"}, nil
	case "applyPatchApproval", "execCommandApproval":
		return map[string]any{"decision": "denied"}, nil
	case "mcpServer/elicitation/request":
		return map[string]any{"action": "decline"}, nil
	}
	return nil, &wire.Error{Code: wire.CodeMethod, Message: "not available in this app"}
}

func (s *codexSession) Resume() string { return s.id }

func (s *codexSession) Close() {
	s.once.Do(func() {
		close(s.gone)
		s.c.mu.Lock()
		delete(s.c.threads, s.id)
		s.c.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.conn.Call(ctx, "thread/unsubscribe", map[string]any{"threadId": s.id}, nil)
	})
}

func (s *codexSession) Send(ctx context.Context, p Prompt, on func(Event)) error {
	for len(s.events) > 0 { // leftovers of an interrupted turn
		<-s.events
	}
	s.active.Store(true)
	defer s.active.Store(false)
	text := p.Text
	if s.tell {
		text = reminder(s.o.Instructions) + text
	}
	input := []any{map[string]any{"type": "text", "text": text}}
	for _, img := range p.Images {
		input = append(input, map[string]any{"type": "localImage", "path": img.Path})
	}
	params := map[string]any{"threadId": s.id, "input": input, "approvalPolicy": "untrusted", "summary": "auto"}
	if s.o.Model != "" {
		params["model"] = s.o.Model
	}
	if s.o.Effort != "" {
		params["effort"] = s.o.Effort
	}
	var r struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	if err := s.conn.Call(ctx, "turn/start", params, &r); err != nil {
		if ctx.Err() != nil {
			return ErrInterrupted
		}
		return fail(classify(err.Error()), err.Error())
	}
	s.tell = false
	stop := ctx.Done()
	var giveUp <-chan time.Time
	for {
		select {
		case <-stop:
			stop = nil
			go s.conn.Call(context.Background(), "turn/interrupt", map[string]any{"threadId": s.id, "turnId": r.Turn.ID}, nil)
			giveUp = time.After(8 * time.Second)
		case <-giveUp:
			return ErrInterrupted
		case <-s.conn.Done():
			return fail(Crashed, "")
		case e := <-s.events:
			done, err := s.event(e, r.Turn.ID, on)
			if done {
				if ctx.Err() != nil {
					return ErrInterrupted
				}
				return err
			}
		}
	}
}

func (s *codexSession) event(e codexEvent, turn string, on func(Event)) (bool, error) {
	var m struct {
		Delta string `json:"delta"`
		Item  struct {
			Type   string `json:"type"`
			Query  string `json:"query"`
			Server string `json:"server"`
			Status string `json:"status"`
		} `json:"item"`
		Usage struct {
			Last struct {
				Total int64 `json:"totalTokens"`
			} `json:"last"`
			Window int64 `json:"modelContextWindow"`
		} `json:"tokenUsage"`
		Turn struct {
			ID     string `json:"id"`
			Status string `json:"status"`
			Error  *struct {
				Message string          `json:"message"`
				Info    json.RawMessage `json:"codexErrorInfo"`
			} `json:"error"`
		} `json:"turn"`
	}
	if json.Unmarshal(e.params, &m) != nil {
		return false, nil
	}
	switch e.method {
	case "item/agentMessage/delta":
		on(Event{Kind: Text, Text: m.Delta})
	case "item/reasoning/summaryTextDelta", "item/reasoning/textDelta":
		on(Event{Kind: Thought, Text: m.Delta})
	case "item/reasoning/summaryPartAdded":
		on(Event{Kind: Thought, Text: "\n\n"})
	case "item/started", "item/completed":
		// Everything else is switched off above. Should a new version of Codex
		// bring such a tool back, end the turn instead of letting it work. Its file
		// editing tool stays: request refuses it, and the sandbox is read-only.
		if t := m.Item.Type; t == "commandExecution" || t == "dynamicToolCall" || t == "fileChange" && m.Item.Status == "completed" || t == "mcpToolCall" && m.Item.Server != serverName {
			go s.conn.Call(context.Background(), "turn/interrupt", map[string]any{"threadId": s.id, "turnId": turn}, nil)
			return true, fail(Outdated, "Codex used a tool that is not ours: "+t+" "+m.Item.Server)
		}
		if e.method == "item/started" {
			break
		}
		if m.Item.Type == "webSearch" {
			on(Event{Kind: Search, Text: m.Item.Query})
		}
	case "thread/tokenUsage/updated":
		on(Event{Kind: Usage, ContextUsed: m.Usage.Last.Total, ContextWindow: m.Usage.Window})
	case "turn/completed":
		if m.Turn.ID != turn {
			return false, nil
		}
		if m.Turn.Status == "completed" {
			return true, nil
		}
		if m.Turn.Error == nil {
			return true, fail(Unknown, m.Turn.Status)
		}
		return true, fail(codexProblem(string(m.Turn.Error.Info), m.Turn.Error.Message), m.Turn.Error.Message)
	}
	return false, nil
}

func codexProblem(info, msg string) Problem {
	has := func(s string) bool { return strings.Contains(info, s) }
	switch {
	case has("unauthorized"):
		return SignedOut
	case has("LimitExceeded") && !has("contextWindow"):
		return LimitReached
	case has("contextWindowExceeded"):
		return ContextFull
	case has("modelNotFound"):
		return ModelMissing
	case has("serverOverloaded"), has("policyCapacityUnavailable"):
		return Overloaded
	case has("Policy"):
		return Refused
	case has("onnectionFailed"), has("treamDisconnected"):
		return Offline
	}
	return classify(msg)
}
