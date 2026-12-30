package gate

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yagofor/upstroke/internal/brand"
	"github.com/yagofor/upstroke/internal/wire"
)

// Environment variables that tell the bridge where to connect.
const (
	EnvAddress = "APP_GATE_ADDRESS"
	EnvToken   = "APP_GATE_TOKEN"
)

// MaxCalls bounds the tool calls of one turn, against a model stuck in a loop.
const MaxCalls = 500

const maxResult = 4 << 20

// StepState says how far a tool call is.
type StepState string

const (
	Waiting StepState = "waiting" // for the user's yes
	Running StepState = "running"
	Done    StepState = "done"
	Failed  StepState = "failed"
	Refused StepState = "refused"
	Unsure  StepState = "unsure" // it failed or was cut off, but all or a part of it may be in the project
)

// patience is how long a stopped change may take to say what it has done.
const patience = 6 * time.Second

// Step is one tool call, as shown to the user.
type Step struct {
	ID     string          `json:"id"`
	Tool   string          `json:"tool"`
	Title  string          `json:"title,omitempty"`
	Risk   Risk            `json:"risk"`
	State  StepState       `json:"state"`
	Args   json.RawMessage `json:"args,omitempty"`
	Millis int64           `json:"millis,omitempty"`
	// Change is the number that the MCP server gave to what this step changed.
	// The user can hear the project before and after it.
	Change int `json:"change,omitempty"`
	// Run is the MCP server's start that the number belongs to: a new server
	// counts from one again.
	Run string `json:"run,omitempty"`
	// CanRevert: the MCP server can put the whole change back.
	CanRevert bool `json:"canRevert,omitempty"`
	// Project is the MCP server's mark for the project that was open then.
	Project string `json:"project,omitempty"`
	// Reverted is the change that this step has put back.
	Reverted int `json:"reverted,omitempty"`
	// Later are changes that the user made to the step's values on the page.
	Later []Later `json:"later,omitempty"`
	// Note is a code from the MCP server while the step runs, for example that
	// the user has to do something in FL Studio.
	Note string `json:"note,omitempty"`
	// CanRemember: the user may say yes for the rest of the conversation.
	CanRemember bool `json:"canRemember,omitempty"`
}

// Later is a value that the user has moved after the step.
type Later struct {
	Name      string  `json:"name"`
	Value     float64 `json:"value"`
	Change    int     `json:"change,omitempty"`
	Run       string  `json:"run,omitempty"`
	CanRevert bool    `json:"canRevert,omitempty"`
}

// Answer is the user's decision about a step.
type Answer struct {
	Allow    bool `json:"allow"`
	Remember bool `json:"remember"`
}

// LocalTool is a tool that the app itself provides, such as asking a teammate.
type LocalTool struct {
	Tool
	Run func(ctx context.Context, args json.RawMessage) (string, error)
}

// Upstream is where tools come from.
type Upstream interface {
	Tools(ctx context.Context) ([]Tool, error)
	Call(ctx context.Context, name string, args json.RawMessage, progress func(json.RawMessage)) (json.RawMessage, error)
}

// Memory keeps the tools that the user allowed for a whole conversation.
type Memory struct {
	mu sync.Mutex
	m  map[string]bool
}

func (m *Memory) has(tool string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.m[tool]
}

func (m *Memory) add(tool string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.m == nil {
		m.m = map[string]bool{}
	}
	m.m[tool] = true
}

// Clear forgets everything, for example when the mode changes.
func (m *Memory) Clear() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.m = nil
}

// Grant is one model session's access. It works only during a turn.
type Grant struct {
	Mode   func() Mode
	Memory *Memory
	Local  []LocalTool
	// Owner names the conversation to the MCP server.
	Owner string
	// Confirm asks the user and blocks until there is an answer.
	Confirm func(ctx context.Context, s Step) (Answer, error)

	g     *Gate
	token string
	mu    sync.Mutex
	turn  *turn
	// project is the mark of the project that this model has read last. What it
	// asks to change belongs to that project, also while a question is open.
	project string
}

// turn is one message's use of a grant.
type turn struct {
	ctx    context.Context
	onStep func(Step) error
	calls  int
	active sync.WaitGroup
}

// Begin opens the grant for one turn. Call the returned function at its end: it
// stops tool calls that are still running and waits until they have said what
// they did. onStep hears about the calls of this turn only, also if one of them
// answers too late. If it returns an error, a change does not begin.
func (gr *Grant) Begin(ctx context.Context, onStep func(Step) error) (end func()) {
	ctx, cancel := context.WithCancel(ctx)
	t := &turn{ctx: ctx, onStep: onStep}
	gr.mu.Lock()
	gr.turn = t
	gr.mu.Unlock()
	return func() {
		gr.mu.Lock()
		gr.turn = nil // no new calls from here on
		gr.mu.Unlock()
		cancel()
		done := make(chan struct{})
		go func() { t.active.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(patience + 2*time.Second):
		}
	}
}

// enter counts a call of the running turn. It returns nil if there is none.
func (gr *Grant) enter() *turn {
	gr.mu.Lock()
	defer gr.mu.Unlock()
	if gr.turn != nil {
		gr.turn.calls++
		gr.turn.active.Add(1)
	}
	return gr.turn
}

// Project returns the mark of the project that the model knows.
func (gr *Grant) Project() string {
	gr.mu.Lock()
	defer gr.mu.Unlock()
	return gr.project
}

// Knows tells a new grant what the model has read before.
func (gr *Grant) Knows(project string) {
	gr.mu.Lock()
	defer gr.mu.Unlock()
	gr.project = project
}

// Env is what the bridge process needs.
func (gr *Grant) Env() map[string]string {
	return map[string]string{EnvAddress: gr.g.address, EnvToken: gr.token}
}

// Revoke ends the access for good.
func (gr *Grant) Revoke() {
	gr.g.mu.Lock()
	delete(gr.g.grants, gr.token)
	gr.g.mu.Unlock()
}

// Gate accepts the bridges of the model sessions.
type Gate struct {
	up      Upstream
	ln      net.Listener
	address string
	name    string // begins the ids of this start's steps, because old ones are kept in files
	steps   atomic.Int64
	mu      sync.Mutex
	grants  map[string]*Grant
}

// New starts listening on a private pipe (a private socket outside Windows).
func New(up Upstream) (*Gate, error) {
	ln, address, err := listen()
	if err != nil {
		return nil, err
	}
	g := &Gate{up: up, ln: ln, address: address, name: rand.Text()[:8], grants: map[string]*Grant{}}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				if errors.Is(err, net.ErrClosed) || strings.Contains(err.Error(), "closed") {
					return
				}
				time.Sleep(50 * time.Millisecond)
				continue
			}
			go g.serve(c)
		}
	}()
	return g, nil
}

// Close stops the gate.
func (g *Gate) Close() { g.ln.Close() }

// Admit creates the access for one model session.
func (g *Gate) Admit(gr *Grant) *Grant {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	gr.g, gr.token = g, base64.RawURLEncoding.EncodeToString(b)
	g.mu.Lock()
	g.grants[gr.token] = gr
	g.mu.Unlock()
	return gr
}

func (g *Gate) serve(c net.Conn) {
	defer c.Close()
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	r := bufio.NewReaderSize(c, 4096)
	line, err := r.ReadSlice('\n') // at most the buffer's size
	if err != nil {
		return
	}
	g.mu.Lock()
	gr := g.grants[strings.TrimSpace(string(line))]
	g.mu.Unlock()
	if gr == nil {
		return
	}
	_ = c.SetReadDeadline(time.Time{})
	s := &peer{g: g, gr: gr, running: map[string]context.CancelFunc{}}
	ready := make(chan struct{})
	conn := wire.New(gated{r, ready}, c, wire.Handler{Request: s.request, Notify: s.notify})
	s.conn = conn
	close(ready)
	<-conn.Done()
}

// gated holds back reading until the peer is completely set up.
type gated struct {
	r     io.Reader
	ready chan struct{}
}

func (g gated) Read(b []byte) (int, error) {
	<-g.ready
	return g.r.Read(b)
}

// peer is one connected model session, speaking MCP.
type peer struct {
	g       *Gate
	gr      *Grant
	conn    *wire.Conn
	mu      sync.Mutex
	running map[string]context.CancelFunc
}

func (s *peer) notify(method string, params json.RawMessage) {
	if method != "notifications/cancelled" {
		return
	}
	var p struct {
		ID json.RawMessage `json:"requestId"`
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}
	s.mu.Lock()
	cancel := s.running[strings.Trim(string(p.ID), `"`)]
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *peer) request(ctx context.Context, id, method string, params json.RawMessage) (any, error) {
	switch method {
	case "initialize":
		var p struct {
			Version string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(params, &p)
		if p.Version == "" {
			p.Version = protocol
		}
		return map[string]any{"protocolVersion": p.Version, "capabilities": map[string]any{"tools": map[string]any{}},
			"serverInfo": map[string]string{"name": brand.ID, "title": brand.Name, "version": brand.Version}}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		tools, err := s.g.up.Tools(ctx)
		if err != nil {
			// The conversation still works without FL Studio; a call explains.
			tools = nil
		}
		out := make([]Tool, 0, len(tools)+len(s.gr.Local))
		for _, l := range s.gr.Local {
			out = append(out, l.Tool)
		}
		out = append(out, tools...)
		for i := range out {
			meta := map[string]any{"antigravity/alwaysLoad": true}
			for k, v := range out[i].Meta {
				meta[k] = v
			}
			out[i].Meta = meta
		}
		return map[string]any{"tools": out}, nil
	case "tools/call":
		return s.call(ctx, id, params)
	}
	return nil, &wire.Error{Code: wire.CodeMethod, Message: "method not found"}
}

func text(isError bool, s string) map[string]any {
	return map[string]any{"content": []any{map[string]any{"type": "text", "text": s}}, "isError": isError}
}

func (s *peer) call(ctx context.Context, id string, params json.RawMessage) (any, error) {
	var p struct {
		Name string          `json:"name"`
		Args json.RawMessage `json:"arguments"`
		Meta struct {
			Token json.RawMessage `json:"progressToken"`
		} `json:"_meta"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, &wire.Error{Code: wire.CodeParams, Message: "invalid tool call"}
	}
	if len(p.Args) == 0 || string(p.Args) == "null" {
		p.Args = json.RawMessage("{}")
	}
	gr := s.gr
	turn := gr.enter()
	if turn == nil {
		return text(true, "There is no open message from the user, so tools are closed."), nil
	}
	defer turn.active.Done()
	gr.mu.Lock()
	calls := turn.calls
	gr.mu.Unlock()
	if calls > MaxCalls {
		return text(true, "This message has reached its limit of tool calls. Stop here and tell the user what is left."), nil
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(turn.ctx, cancel)()
	s.mu.Lock()
	s.running[id] = cancel
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.running, id)
		s.mu.Unlock()
	}()

	var local *LocalTool
	var tool Tool
	for i := range gr.Local {
		if gr.Local[i].Name == p.Name {
			local, tool = &gr.Local[i], gr.Local[i].Tool
		}
	}
	if local == nil {
		tools, err := s.g.up.Tools(ctx)
		if err != nil {
			return text(true, "FL Studio cannot be reached: "+err.Error()), nil
		}
		for _, t := range tools {
			if t.Name == p.Name {
				tool = t
			}
		}
		if tool.Name == "" {
			return text(true, "There is no tool named "+p.Name+"."), nil
		}
	}

	step := Step{ID: fmt.Sprint(s.g.name, "-", s.g.steps.Add(1)), Tool: p.Name, Title: title(tool), Risk: riskOfCall(tool, p.Args), State: Running, Args: p.Args}
	changes := local == nil && step.Risk != Reads
	terms := Terms{Owner: gr.Owner}
	if changes {
		// Bound before the question, so that a yes counts for the project that was open then.
		if terms.Project = gr.Project(); terms.Project == "" && gr.Mode() != View {
			var err error
			// A tool that writes a copy of a file works without FL Studio.
			if terms.Project, err = s.openProject(ctx); err != nil && tool.Meta["writesFiles"] != true {
				step.State = Failed
				_ = turn.onStep(step)
				return text(true, "Nothing was changed, because FL Studio did not say which project is open: "+err.Error()+". Read the project first, then try again."), nil
			}
		}
		terms.Patience = patience
	}
	stopBeat := s.heartbeat(p.Meta.Token)
	defer stopBeat()
	switch Decide(gr.Mode(), step.Risk, gr.Memory.has(p.Name)) {
	case Deny:
		step.State = Refused
		_ = turn.onStep(step)
		return text(true, "The user chose look-only mode, so this change was not made. Describe the change instead."), nil
	case NeedsYes:
		step.State, step.CanRemember = Waiting, step.Risk == Changes
		_ = turn.onStep(step)
		a, err := gr.Confirm(ctx, step)
		if err != nil || !a.Allow {
			step.State = Refused
			_ = turn.onStep(step)
			return text(true, "The user did not allow this change. Do not try it another way; ask what they want instead."), nil
		}
		// The user may have switched to look-only while the question was open.
		if gr.Mode() == View {
			step.State = Refused
			_ = turn.onStep(step)
			return text(true, "The user chose look-only mode, so this change was not made."), nil
		}
		if a.Remember && step.CanRemember {
			gr.Memory.add(p.Name)
		}
		step.State = Running
	}
	start := time.Now()
	finish := func(st StepState) {
		step.State, step.Millis = st, time.Since(start).Milliseconds()
		_ = turn.onStep(step)
	}
	// What is about to change has to be on record first: after a crash nobody
	// could tell otherwise.
	if err := turn.onStep(step); err != nil && changes {
		finish(Failed)
		return text(true, "Nothing was changed, because the app could not write down the change first. Tell the user that the disk may be full."), nil
	}
	if local != nil {
		out, err := local.Run(ctx, p.Args)
		if err != nil {
			finish(Failed)
			return text(true, err.Error()), nil
		}
		finish(Done)
		return text(false, out), nil
	}
	var noting sync.Mutex // progress arrives on another goroutine
	over := false
	res, err := s.g.up.Call(On(ctx, terms), p.Name, p.Args, func(raw json.RawMessage) {
		s.forward(p.Meta.Token, raw)
		var n struct {
			Message string `json:"message"`
		}
		noting.Lock()
		defer noting.Unlock()
		if json.Unmarshal(raw, &n) == nil && noteRE.MatchString(n.Message) && n.Message != step.Note && !over {
			step.Note = n.Message
			_ = turn.onStep(step)
		}
	})
	noting.Lock()
	over, step.Note = true, ""
	noting.Unlock()
	// A change that did not clearly fail before it began may be in the project.
	unclear := Failed
	if changes {
		unclear = Unsure
	}
	if err != nil {
		var early NotSent
		var refused *wire.Error
		if errors.As(err, &early) || errors.As(err, &refused) && (refused.Code == wire.CodeParams || refused.Code == wire.CodeMethod) {
			unclear = Failed
		}
		finish(unclear)
		if unclear == Unsure {
			return text(true, err.Error()+". It is not known whether the change was made. Read the project before you do anything else."), nil
		}
		return text(true, err.Error()), nil
	}
	if len(res) > maxResult {
		finish(unclear)
		return text(true, "The result was too large. Ask for a smaller part."), nil
	}
	var flag struct {
		IsError bool `json:"isError"`
		Meta    struct {
			Project string `json:"upstroke/project"`
			Applied string `json:"upstroke/applied"`
		} `json:"_meta"`
		Data struct {
			Change    int    `json:"change"`
			CanRevert bool   `json:"can_revert"`
			Reverted  int    `json:"reverted"`
			Project   string `json:"project_token"`
		} `json:"structuredContent"`
	}
	_ = json.Unmarshal(res, &flag)
	if flag.Meta.Project == "" {
		flag.Meta.Project = flag.Data.Project
	}
	if flag.IsError {
		if flag.Meta.Applied == "none" {
			unclear = Failed
		}
		finish(unclear)
	} else {
		// status shows nothing of a project, so it does not count as reading it.
		if flag.Meta.Project != "" && p.Name != statusTool {
			gr.Knows(flag.Meta.Project)
		}
		step.Reverted = flag.Data.Reverted
		if step.Risk != Reads {
			if step.Change = flag.Data.Change; step.Change > 0 || step.Reverted > 0 {
				step.CanRevert, step.Project = flag.Data.CanRevert, flag.Meta.Project
				if r, ok := s.g.up.(interface{ Run() string }); ok {
					step.Run = r.Run()
				}
			}
		}
		finish(Done)
	}
	return res, nil
}

const statusTool = "status"

// openProject returns the mark of the project that is open now.
func (s *peer) openProject(ctx context.Context) (string, error) {
	res, err := s.g.up.Call(ctx, statusTool, json.RawMessage("{}"), nil)
	if err != nil {
		return "", err
	}
	var r struct {
		IsError bool `json:"isError"`
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		Data struct {
			Project string `json:"project_token"`
		} `json:"structuredContent"`
	}
	if json.Unmarshal(res, &r) != nil || r.IsError || r.Data.Project == "" {
		if r.IsError && len(r.Content) > 0 {
			return "", errors.New(r.Content[0].Text)
		}
		return "", errors.New("no answer")
	}
	return r.Data.Project, nil
}

// Only codes are shown as notes; free text stays with the model.
var noteRE = regexp.MustCompile(`^[a-z]+(_[a-z]+)+$`)

func title(t Tool) string {
	if t.Title == "" && t.Annotations != nil {
		return t.Annotations.Title
	}
	return t.Title
}

// heartbeat tells the CLI that a long call is alive, so that it does not give
// up while the user thinks about a question.
func (s *peer) heartbeat(token json.RawMessage) (stop func()) {
	if len(token) == 0 {
		return func() {}
	}
	done := make(chan struct{})
	go func() {
		t := time.NewTicker(10 * time.Second)
		defer t.Stop()
		for n := 1; ; n++ {
			select {
			case <-done:
				return
			case <-t.C:
				_ = s.conn.Notify("notifications/progress", map[string]any{"progressToken": token, "progress": float64(n) / 1000})
			}
		}
	}()
	return sync.OnceFunc(func() { close(done) })
}

func (s *peer) forward(token, raw json.RawMessage) {
	if len(token) == 0 {
		return
	}
	var p map[string]any
	if json.Unmarshal(raw, &p) == nil {
		p["progressToken"] = token
		_ = s.conn.Notify("notifications/progress", p)
	}
}

// Bridge is the small program that a CLI starts as its "MCP server". It only
// connects the CLI's standard input and output to the running app.
func Bridge(address, token string, in io.Reader, out io.Writer) error {
	c, err := dial(address)
	if err != nil {
		return err
	}
	defer c.Close()
	if _, err := fmt.Fprintln(c, token); err != nil {
		return err
	}
	go func() {
		_, _ = io.Copy(c, in)
		c.Close()
	}()
	_, err = io.Copy(out, c)
	if errors.Is(err, net.ErrClosed) {
		return nil
	}
	return err
}

// Dial opens the gate's pipe. The caller then sends its token on one line.
func Dial(address string) (net.Conn, error) { return dial(address) }
