package gate

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/yagofor/upstroke/internal/brand"
	"github.com/yagofor/upstroke/internal/proc"
	"github.com/yagofor/upstroke/internal/wire"
)

// Studio is the FL Studio MCP server. One process serves all models, because
// FL Studio itself can only be talked to by one at a time.
type Studio struct {
	Spec proc.Spec

	// alone is held for reading by tool calls. The server's setup commands run
	// as a second process on the same files, so they need FL Studio to themselves.
	alone sync.RWMutex

	mu    sync.Mutex
	p     *proc.Process
	conn  *wire.Conn
	tools []Tool
	run   string // names this start of the server

	pmu      sync.Mutex
	progress map[string]func(json.RawMessage)
	next     int
}

const protocol = "2025-06-18"

// Fields of _meta that we and our MCP server use, see mcp/README.md.
const (
	metaProject = "upstroke/project" // the mark of a project, in calls and in results
	metaOwner   = "upstroke/owner"   // whose change it is
	metaApplied = "upstroke/applied" // after an error: "none", "some" or "unknown"
)

func (s *Studio) connect(ctx context.Context) (*wire.Conn, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn != nil {
		select {
		case <-s.conn.Done():
			s.conn, s.tools = nil, nil
			go s.p.Close(0)
		default:
			return s.conn, nil
		}
	}
	p, err := proc.Start(s.Spec)
	if err != nil {
		return nil, err
	}
	var conn *wire.Conn
	conn = wire.New(p.Out, p.In, wire.Handler{Notify: s.notify, Abandoned: func(id int64) {
		_ = conn.Notify("notifications/cancelled", map[string]any{"requestId": id})
	}})
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	err = conn.Call(ctx, "initialize", map[string]any{"protocolVersion": protocol, "capabilities": map[string]any{},
		"clientInfo": map[string]string{"name": brand.ID, "version": brand.Version}}, nil)
	if err != nil {
		go p.Close(0)
		return nil, fmt.Errorf("the FL Studio connection did not start: %w", err)
	}
	_ = conn.Notify("notifications/initialized", nil)
	s.p, s.conn, s.run = p, conn, rand.Text()
	return conn, nil
}

func (s *Studio) notify(method string, params json.RawMessage) {
	switch method {
	case "notifications/tools/list_changed":
		s.mu.Lock()
		s.tools = nil
		s.mu.Unlock()
	case "notifications/progress":
		var p struct {
			Token string `json:"progressToken"`
		}
		if json.Unmarshal(params, &p) == nil {
			s.pmu.Lock()
			f := s.progress[p.Token]
			s.pmu.Unlock()
			if f != nil {
				f(params)
			}
		}
	}
}

// Tools lists what the server offers.
func (s *Studio) Tools(ctx context.Context) ([]Tool, error) {
	conn, err := s.connect(ctx)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	have := s.tools
	s.mu.Unlock()
	if have != nil {
		return have, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var all []Tool
	cursor := ""
	for range 50 {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		var r struct {
			Tools []Tool `json:"tools"`
			Next  string `json:"nextCursor"`
		}
		if err := conn.Call(ctx, "tools/list", params, &r); err != nil {
			return nil, err
		}
		all = append(all, r.Tools...)
		if cursor = r.Next; cursor == "" {
			break
		}
	}
	s.mu.Lock()
	s.tools = all
	s.mu.Unlock()
	return all, nil
}

// Run names the running server. The numbers of changes are only good for it.
func (s *Studio) Run() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn != nil {
		select {
		case <-s.conn.Done():
			return ""
		default:
		}
	}
	return s.run
}

// Alone runs f while no tool call runs. It returns false if one is running.
func (s *Studio) Alone(f func()) bool {
	if !s.alone.TryLock() {
		return false
	}
	defer s.alone.Unlock()
	f()
	return true
}

// Terms are what a call is bound to.
type Terms struct {
	Project  string        // the MCP server refuses the call unless the project with this mark is the open one
	Owner    string        // the conversation; without a number, undo takes the last change of the same one
	Patience time.Duration // how long to wait for the answer after the call was stopped
}

type termsKey struct{}

// On binds the calls that are made with the returned context.
func On(ctx context.Context, t Terms) context.Context { return context.WithValue(ctx, termsKey{}, t) }

// TermsOf returns what On has set.
func TermsOf(ctx context.Context) Terms {
	t, _ := ctx.Value(termsKey{}).(Terms)
	return t
}

// NotSent wraps the error of a call that never reached FL Studio's server, so
// nothing can have happened.
type NotSent struct{ error }

func (e NotSent) Unwrap() error { return e.error }

// Call runs a tool. progress may be nil.
func (s *Studio) Call(ctx context.Context, name string, args json.RawMessage, progress func(json.RawMessage)) (json.RawMessage, error) {
	s.alone.RLock()
	defer s.alone.RUnlock()
	conn, err := s.connect(ctx)
	if err == nil {
		err = ctx.Err() // it may have been stopped while it waited for its turn
	}
	if err != nil {
		return nil, NotSent{err}
	}
	params, meta := map[string]any{"name": name, "arguments": args}, map[string]any{}
	terms := TermsOf(ctx)
	if terms.Project != "" {
		meta[metaProject] = terms.Project
	}
	if terms.Owner != "" {
		meta[metaOwner] = terms.Owner
	}
	if progress != nil {
		s.pmu.Lock()
		s.next++
		token := fmt.Sprint("p", s.next)
		if s.progress == nil {
			s.progress = map[string]func(json.RawMessage){}
		}
		s.progress[token] = progress
		s.pmu.Unlock()
		defer func() {
			s.pmu.Lock()
			delete(s.progress, token)
			s.pmu.Unlock()
		}()
		meta["progressToken"] = token
	}
	if len(meta) > 0 {
		params["_meta"] = meta
	}
	var r json.RawMessage
	err = conn.CallPatient(ctx, terms.Patience, "tools/call", params, &r)
	if errors.Is(err, wire.ErrClosed) {
		return nil, errors.New("the FL Studio connection stopped during this call; check the project before trying again")
	}
	return r, err
}

// Close ends the server.
func (s *Studio) Close() {
	s.mu.Lock()
	p := s.p
	s.p, s.conn, s.tools, s.run = nil, nil, nil, ""
	s.mu.Unlock()
	if p != nil {
		p.Close(2 * time.Second)
	}
}
