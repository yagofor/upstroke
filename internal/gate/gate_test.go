package gate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/yagofor/upstroke/internal/wire"
)

// upstream plays the FL Studio server.
type upstream struct {
	mu    sync.Mutex
	open  string // the mark of the open project
	calls []Terms
	set   func(ctx context.Context, args json.RawMessage) (json.RawMessage, error)
}

func (u *upstream) Tools(context.Context) ([]Tool, error) {
	yes, no := true, false
	return []Tool{
		{Name: "status", Annotations: &Annotations{ReadOnly: &yes}},
		{Name: "read", Annotations: &Annotations{ReadOnly: &yes}},
		{Name: "set", Annotations: &Annotations{ReadOnly: &no, Destructive: &no}},
		{Name: "copy", Annotations: &Annotations{ReadOnly: &no, Destructive: &no}, Meta: map[string]any{"writesFiles": true}},
	}, nil
}

func (u *upstream) Call(ctx context.Context, name string, args json.RawMessage, _ func(json.RawMessage)) (json.RawMessage, error) {
	u.mu.Lock()
	open, set := u.open, u.set
	if name == "set" || name == "copy" {
		u.calls = append(u.calls, TermsOf(ctx))
	}
	u.mu.Unlock()
	if name == "set" && set != nil {
		return set(ctx, args)
	}
	return json.RawMessage(fmt.Sprintf(`{"_meta":{"upstroke/project":%q},"structuredContent":{"project_token":%q}}`, open, open)), nil
}

func (u *upstream) switchTo(p string) { u.mu.Lock(); u.open = p; u.mu.Unlock() }

type model struct {
	*Grant
	conn  *wire.Conn
	mu    sync.Mutex
	steps []Step
}

func (m *model) see(s Step) error {
	m.mu.Lock()
	m.steps = append(m.steps, s)
	m.mu.Unlock()
	return nil
}
func (m *model) last() Step { m.mu.Lock(); defer m.mu.Unlock(); return m.steps[len(m.steps)-1] }
func (m *model) call(name, args string) error {
	return m.conn.Call(context.Background(), "tools/call", map[string]any{"name": name, "arguments": json.RawMessage(args)}, nil)
}

func join(t *testing.T, g *Gate, mode Mode, confirm func(context.Context, Step) (Answer, error)) *model {
	t.Helper()
	m := &model{}
	m.Grant = g.Admit(&Grant{Mode: func() Mode { return mode }, Memory: &Memory{}, Confirm: confirm, Owner: "chat"})
	c, err := Dial(g.address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	fmt.Fprintln(c, m.token)
	m.conn = wire.New(c, c, wire.Handler{})
	return m
}

func newGate(t *testing.T, u *upstream) *Gate {
	t.Helper()
	g, err := New(u)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(g.Close)
	return g
}

// A yes counts for the project that the model has read, not for one that
// somebody opened and another chat has read while the question was open.
func TestYesBelongsToItsProject(t *testing.T) {
	u := &upstream{open: "A"}
	g := newGate(t, u)
	other := join(t, g, View, nil)
	defer other.Begin(context.Background(), other.see)()
	m := join(t, g, Ask, func(context.Context, Step) (Answer, error) {
		u.switchTo("B")
		return Answer{Allow: true}, other.call("read", "{}")
	})
	defer m.Begin(context.Background(), m.see)()
	if err := errors.Join(m.call("read", "{}"), m.call("set", "{}")); err != nil {
		t.Fatal(err)
	}
	if c := u.calls[0]; c.Project != "A" || c.Owner != "chat" || c.Patience == 0 {
		t.Errorf("the change was sent with %+v", c)
	}
	// Without reading first, it is the project that is open when the question appears.
	fresh := join(t, g, Ask, func(context.Context, Step) (Answer, error) { u.switchTo("C"); return Answer{Allow: true}, nil })
	defer fresh.Begin(context.Background(), fresh.see)()
	if err := fresh.call("set", "{}"); err != nil || u.calls[1].Project != "B" {
		t.Errorf("%v, sent with %+v", err, u.calls[1])
	}
}

// Without knowing the project, or without a record of it, nothing is changed.
func TestNoChangeInTheDark(t *testing.T) {
	u := &upstream{}
	g := newGate(t, u)
	asked := false
	m := join(t, g, Ask, func(context.Context, Step) (Answer, error) { asked = true; return Answer{Allow: true}, nil })
	end := m.Begin(context.Background(), m.see)
	if _ = m.call("set", "{}"); asked || len(u.calls) != 0 || m.last().State != Failed {
		t.Errorf("asked %v, sent %v, %+v", asked, u.calls, m.last())
	}
	if _ = m.call("copy", "{}"); !asked || len(u.calls) != 1 { // it works on a file
		t.Errorf("asked %v, sent %v", asked, u.calls)
	}
	end()
	u.switchTo("A")
	defer m.Begin(context.Background(), func(s Step) error { _ = m.see(s); return errors.New("disk full") })()
	if _ = m.call("set", "{}"); len(u.calls) != 1 || m.last().State != Failed {
		t.Errorf("sent %v, %+v", u.calls, m.last())
	}
}

func TestForceAlwaysAsks(t *testing.T) {
	asked := 0
	g := newGate(t, &upstream{open: "A"})
	m := join(t, g, Auto, func(_ context.Context, s Step) (Answer, error) {
		asked++
		if s.CanRemember {
			t.Error("force can be allowed for the whole chat")
		}
		return Answer{}, nil
	})
	defer m.Begin(context.Background(), m.see)()
	for _, a := range []string{`{}`, `{"force":false}`, `{"force":true}`, `{"force":"yes"}`} {
		_ = m.call("set", a)
	}
	if asked != 2 {
		t.Errorf("%d questions, want 2", asked)
	}
}

func TestHowAChangeEnds(t *testing.T) {
	u := &upstream{open: "A"}
	m := join(t, newGate(t, u), Auto, nil)
	defer m.Begin(context.Background(), m.see)()
	for _, c := range []struct {
		res  string
		err  error
		want StepState
	}{
		{res: `{"structuredContent":{"change":3,"can_revert":true}}`, want: Done},
		{res: `{"isError":true,"_meta":{"upstroke/applied":"none"}}`, want: Failed},
		{res: `{"isError":true,"_meta":{"upstroke/applied":"some"}}`, want: Unsure},
		{res: `{"isError":true}`, want: Unsure},
		{err: errors.New("the connection stopped"), want: Unsure},
		{err: NotSent{errors.New("no server")}, want: Failed},
		{err: &wire.Error{Code: wire.CodeParams}, want: Failed},
	} {
		u.set = func(context.Context, json.RawMessage) (json.RawMessage, error) { return json.RawMessage(c.res), c.err }
		if _ = m.call("set", "{}"); m.last().State != c.want {
			t.Errorf("%s %v: %s, want %s", c.res, c.err, m.last().State, c.want)
		}
	}
}

// Stopping waits until a change that has begun has said what it did.
func TestStopWaitsForTheChange(t *testing.T) {
	u, begun := &upstream{open: "A"}, make(chan struct{})
	u.set = func(ctx context.Context, _ json.RawMessage) (json.RawMessage, error) {
		close(begun)
		<-ctx.Done()
		time.Sleep(200 * time.Millisecond) // FL Studio was already at it
		return json.RawMessage(`{"structuredContent":{"change":1}}`), nil
	}
	m := join(t, newGate(t, u), Auto, nil)
	end := m.Begin(context.Background(), m.see)
	go func() { _ = m.call("set", "{}") }()
	<-begun
	end()
	if m.last().State != Done {
		t.Errorf("the turn ended while the step was %s", m.last().State)
	}
}
