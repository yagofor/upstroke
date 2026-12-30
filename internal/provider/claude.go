package provider

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/yagofor/upstroke/internal/fsx"
	"github.com/yagofor/upstroke/internal/paths"
	"github.com/yagofor/upstroke/internal/proc"
	"github.com/yagofor/upstroke/internal/wire"
)

// Claude drives Claude Code in its documented print mode with JSON streams.
type Claude struct {
	Path string   // set by tests; found automatically when empty
	Env  []string // extra environment, for tests

	mu     sync.Mutex
	limits []Limit // Claude Code reports limits only during a turn
}

func (c *Claude) ID() string { return "claude" }
func (c *Claude) Close()     {}

func (c *Claude) exe() string {
	if c.Path != "" {
		return c.Path
	}
	return find("claude", home(".local", "bin"))
}

func (c *Claude) Status(ctx context.Context) Status {
	exe := c.exe()
	if exe == "" {
		return Status{Problem: NotInstalled}
	}
	s := Status{Installed: true, Version: version(ctx, exe, c.Env)}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := proc.Output(ctx, proc.Spec{Path: exe, Args: []string{"auth", "status", "--json"}, Env: c.Env, Dir: paths.Empty()})
	var a struct {
		LoggedIn         bool   `json:"loggedIn"`
		Email            string `json:"email"`
		SubscriptionType string `json:"subscriptionType"`
	}
	if json.Unmarshal(out, &a) != nil {
		s.Problem = Outdated
		if err != nil && ctx.Err() != nil {
			s.Problem = Crashed
		}
		return s
	}
	s.SignedIn, s.Account, s.Plan = a.LoggedIn, a.Email, a.SubscriptionType
	if !a.LoggedIn {
		s.Problem = SignedOut
	}
	return s
}

// flags shared by every run: no built-in tools, no settings, plugins, hooks or
// servers from the user's other work, and nothing that is not allowed by name.
func (c *Claude) flags(web bool) []string {
	tools, allow := "", "mcp__"+serverName
	if web {
		tools, allow = "WebSearch", allow+",WebSearch"
	}
	return []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--strict-mcp-config", "--setting-sources", "", "--disable-slash-commands", "--no-chrome",
		"--tools", tools, "--allowedTools", allow, "--permission-mode", "dontAsk"}
}

func (c *Claude) Models(ctx context.Context) ([]Model, error) {
	exe := c.exe()
	if exe == "" {
		return nil, fail(NotInstalled, "")
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	p, err := proc.Start(proc.Spec{Path: exe, Args: append(c.flags(false), "--no-session-persistence"), Env: c.Env, Dir: paths.Empty()})
	if err != nil {
		return nil, fail(Crashed, err.Error())
	}
	stop := context.AfterFunc(ctx, func() { p.Close(0) })
	defer stop()
	defer p.Close(0)
	// The handshake lists the models of the signed-in account. No message is
	// sent to a model.
	fmt.Fprintln(p.In, `{"type":"control_request","request_id":"init","request":{"subtype":"initialize"}}`)
	var models []Model
	found := false
	_ = wire.Lines(p.Out, func(line []byte) {
		var m struct {
			Type     string `json:"type"`
			Response struct {
				Response struct {
					Models []struct {
						Value       string   `json:"value"`
						Resolved    string   `json:"resolvedModel"`
						Name        string   `json:"displayName"`
						Description string   `json:"description"`
						Efforts     []string `json:"supportedEffortLevels"`
					} `json:"models"`
				} `json:"response"`
			} `json:"response"`
		}
		if found || json.Unmarshal(line, &m) != nil || m.Type != "control_response" {
			return
		}
		found = true
		def := ""
		for _, x := range m.Response.Response.Models {
			if x.Value == "default" {
				def = x.Resolved
				continue
			}
			models = append(models, Model{ID: x.Value, Name: x.Name, Description: x.Description,
				Efforts: x.Efforts, Images: true, Default: x.Resolved == def})
		}
		go p.Close(time.Second)
	})
	if len(models) == 0 {
		return nil, fail(Outdated, p.Stderr())
	}
	return models, nil
}

func (c *Claude) Limits(context.Context) ([]Limit, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.limits, nil
}

func (c *Claude) SignIn(ctx context.Context, _ func(string) error) error {
	return runSignIn(ctx, c.exe(), c.Env, "auth", "login")
}

func (c *Claude) SignOut(ctx context.Context) error {
	return runQuiet(ctx, c.exe(), c.Env, "auth", "logout")
}

// runSignIn runs a vendor's sign-in command, which opens the browser itself.
func runSignIn(ctx context.Context, exe string, env []string, args ...string) error {
	if exe == "" {
		return fail(NotInstalled, "")
	}
	p, err := proc.Start(proc.Spec{Path: exe, Args: args, Env: env, Dir: paths.Empty(), Detached: true})
	if err != nil {
		return fail(Crashed, err.Error())
	}
	stop := context.AfterFunc(ctx, func() { p.Close(0) })
	defer stop()
	go wire.Lines(p.Out, func([]byte) {}) // may contain a one-time address: not kept
	<-p.Done()
	if ctx.Err() != nil {
		return ErrInterrupted
	}
	if p.Err() != nil {
		return fail(SignedOut, "")
	}
	return nil
}

func runQuiet(ctx context.Context, exe string, env []string, args ...string) error {
	if exe == "" {
		return fail(NotInstalled, "")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if _, err := proc.Output(ctx, proc.Spec{Path: exe, Args: args, Env: env, Dir: paths.Empty()}); err != nil {
		return fail(Unknown, err.Error())
	}
	return nil
}

type claudeSession struct {
	c      *Claude
	p      *proc.Process
	lines  chan []byte
	mu     sync.Mutex
	wmu    sync.Mutex
	resume string
	window int64
}

func (c *Claude) Open(ctx context.Context, o Options) (Session, error) {
	exe := c.exe()
	if exe == "" {
		return nil, fail(NotInstalled, "")
	}
	// Instructions and the connection secret go through files that only this
	// user can read, never through the command line.
	mcp := filepath.Join(o.Private, "claude-mcp.json")
	if err := fsx.WriteJSON(mcp, map[string]any{"mcpServers": map[string]any{serverName: map[string]any{
		"type": "stdio", "command": o.Tools.Command, "args": o.Tools.Args, "env": o.Tools.Env}}}); err != nil {
		return nil, err
	}
	sys := filepath.Join(o.Private, "claude-instructions.md")
	if err := fsx.WriteAtomic(sys, []byte(o.Instructions), 0o600); err != nil {
		return nil, err
	}
	args := append(c.flags(o.Web), "--include-partial-messages", "--mcp-config", mcp, "--system-prompt-file", sys, "--system-prompt-snapshot", "off")
	if o.Model != "" {
		args = append(args, "--model", o.Model)
	}
	if o.Effort != "" {
		args = append(args, "--effort", o.Effort)
	}
	if o.Resume != "" {
		args = append(args, "--resume", o.Resume)
	}
	// A tool call may wait for the user's approval or for a teammate.
	env := append([]string{"MCP_TOOL_TIMEOUT=" + fmt.Sprint(toolTimeout.Milliseconds()), "MCP_TIMEOUT=30000"}, c.Env...)
	p, err := proc.Start(proc.Spec{Path: exe, Args: args, Dir: o.Dir, Env: env})
	if err != nil {
		return nil, fail(Crashed, err.Error())
	}
	s := &claudeSession{c: c, p: p, lines: make(chan []byte, 256), resume: o.Resume}
	go func() {
		_ = wire.Lines(p.Out, func(b []byte) { s.lines <- append([]byte(nil), b...) })
		close(s.lines)
	}()
	return s, nil
}

func (s *claudeSession) Resume() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.resume
}

func (s *claudeSession) Close() {
	go func() {
		for range s.lines { // unblock the reader
		}
	}()
	s.p.Close(3 * time.Second)
}

func (s *claudeSession) write(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s.wmu.Lock()
	defer s.wmu.Unlock()
	_, err = s.p.In.Write(append(b, '\n'))
	return err
}

type claudeLine struct {
	Type      string          `json:"type"`
	Subtype   string          `json:"subtype"`
	SessionID string          `json:"session_id"`
	Parent    *string         `json:"parent_tool_use_id"`
	Event     json.RawMessage `json:"event"`
	Message   json.RawMessage `json:"message"`
	RequestID string          `json:"request_id"`
	Request   json.RawMessage `json:"request"`

	IsError    bool     `json:"is_error"`
	Result     string   `json:"result"`
	Errors     []string `json:"errors"`
	ModelUsage map[string]struct {
		ContextWindow int64 `json:"contextWindow"`
	} `json:"modelUsage"`

	RateLimit *struct {
		Status      string  `json:"status"`
		Type        string  `json:"rateLimitType"`
		ResetsAt    int64   `json:"resetsAt"`
		Utilization float64 `json:"utilization"`
	} `json:"rate_limit_info"`
}

func (s *claudeSession) Send(ctx context.Context, p Prompt, on func(Event)) error {
	content := []any{}
	for _, img := range p.Images {
		b, err := os.ReadFile(img.Path)
		if err != nil {
			return err
		}
		content = append(content, map[string]any{"type": "image", "source": map[string]any{
			"type": "base64", "media_type": img.MIME, "data": base64.StdEncoding.EncodeToString(b)}})
	}
	content = append(content, map[string]any{"type": "text", "text": p.Text})
	if err := s.write(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": content}}); err != nil {
		return s.crashed()
	}
	interrupted := ctx.Done()
	var giveUp <-chan time.Time
	limited := false
	for {
		var line []byte
		var ok bool
		select {
		case <-interrupted:
			interrupted = nil
			_ = s.write(map[string]any{"type": "control_request", "request_id": "stop", "request": map[string]any{"subtype": "interrupt"}})
			giveUp = time.After(8 * time.Second)
			continue
		case <-giveUp:
			s.p.Close(0)
			return ErrInterrupted
		case line, ok = <-s.lines:
		}
		if !ok {
			if ctx.Err() != nil {
				return ErrInterrupted
			}
			return s.crashed()
		}
		var m claudeLine
		if json.Unmarshal(line, &m) != nil {
			continue
		}
		if m.SessionID != "" {
			s.mu.Lock()
			s.resume = m.SessionID
			s.mu.Unlock()
		}
		switch m.Type {
		case "stream_event":
			if m.Parent == nil {
				streamEvent(m.Event, on)
			}
		case "assistant":
			s.assistant(m.Message, on)
		case "rate_limit_event":
			if r := m.RateLimit; r != nil {
				limited = r.Status == "rejected"
				s.c.noteLimit(Limit{Name: r.Type, UsedPercent: r.Utilization * 100, ResetsAt: r.ResetsAt}, on)
			}
		case "control_request":
			// Everything the model may use is allowed by name already, so any
			// question that still arrives is about something else.
			_ = s.write(map[string]any{"type": "control_response", "response": map[string]any{
				"subtype": "success", "request_id": m.RequestID,
				"response": map[string]any{"behavior": "deny", "message": "Not available in this app."}}})
		case "result":
			for _, u := range m.ModelUsage {
				if u.ContextWindow > s.window {
					s.window = u.ContextWindow
				}
			}
			if ctx.Err() != nil {
				return ErrInterrupted
			}
			if !m.IsError && m.Subtype == "success" {
				return nil
			}
			detail := m.Result
			if detail == "" {
				detail = strings.Join(m.Errors, "\n")
			}
			if limited {
				return fail(LimitReached, detail)
			}
			return fail(classify(detail), detail)
		}
	}
}

func streamEvent(raw json.RawMessage, on func(Event)) {
	var e struct {
		Type  string `json:"type"`
		Delta struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			Thinking string `json:"thinking"`
		} `json:"delta"`
	}
	if json.Unmarshal(raw, &e) != nil || e.Type != "content_block_delta" {
		return
	}
	switch {
	case e.Delta.Type == "text_delta" && e.Delta.Text != "":
		on(Event{Kind: Text, Text: e.Delta.Text})
	case e.Delta.Type == "thinking_delta" && e.Delta.Thinking != "":
		on(Event{Kind: Thought, Text: e.Delta.Thinking})
	}
}

func (s *claudeSession) assistant(raw json.RawMessage, on func(Event)) {
	var m struct {
		Content []struct {
			Type  string `json:"type"`
			Name  string `json:"name"`
			Input struct {
				Query string `json:"query"`
			} `json:"input"`
		} `json:"content"`
		Usage struct {
			In      int64 `json:"input_tokens"`
			Read    int64 `json:"cache_read_input_tokens"`
			Created int64 `json:"cache_creation_input_tokens"`
			Out     int64 `json:"output_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal(raw, &m) != nil {
		return
	}
	for _, b := range m.Content {
		if b.Type == "tool_use" && b.Name == "WebSearch" {
			on(Event{Kind: Search, Text: b.Input.Query})
		}
	}
	if n := m.Usage.In + m.Usage.Read + m.Usage.Created + m.Usage.Out; n > 0 {
		on(Event{Kind: Usage, ContextUsed: n, ContextWindow: s.window})
	}
}

func (c *Claude) noteLimit(l Limit, on func(Event)) {
	if l.Name == "" {
		return
	}
	c.mu.Lock()
	next := []Limit{}
	for _, x := range c.limits {
		if x.Name != l.Name {
			next = append(next, x)
		}
	}
	c.limits = append(next, l)
	next = c.limits
	c.mu.Unlock()
	on(Event{Kind: Limits, Limits: next})
}

func (s *claudeSession) crashed() error {
	msg := strings.TrimSpace(s.p.Stderr())
	if k := classify(msg); k != Unknown {
		return fail(k, msg)
	}
	return fail(Crashed, msg)
}
