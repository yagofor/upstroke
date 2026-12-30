package chat

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yagofor/upstroke/internal/gate"
	"github.com/yagofor/upstroke/internal/provider"
	"github.com/yagofor/upstroke/internal/settings"
)

// script is a provider whose model is a Go function.
type script struct {
	think func(s *scriptSession, ctx context.Context, p provider.Prompt, on func(provider.Event)) error
	mu    sync.Mutex
	opens []provider.Options
}

func (*script) ID() string                                       { return "claude" }
func (*script) Close()                                           {}
func (*script) Status(context.Context) provider.Status           { return provider.Status{} }
func (*script) Models(context.Context) ([]provider.Model, error) { return nil, nil }
func (*script) Limits(context.Context) ([]provider.Limit, error) { return nil, nil }
func (*script) SignIn(context.Context, func(string) error) error { return nil }
func (*script) SignOut(context.Context) error                    { return nil }
func (s *script) Open(_ context.Context, o provider.Options) (provider.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.opens = append(s.opens, o)
	return &scriptSession{s: s, o: o}, nil
}

type scriptSession struct {
	s    *script
	o    provider.Options
	conn net.Conn
	r    *bufio.Reader
	id   int
}

func (s *scriptSession) Resume() string { return "saved" }
func (s *scriptSession) Close() {
	if s.conn != nil {
		s.conn.Close()
	}
}
func (s *scriptSession) Send(ctx context.Context, p provider.Prompt, on func(provider.Event)) error {
	return s.s.think(s, ctx, p, on)
}

// call uses a tool the way a real tool would: through the pipe.
func (s *scriptSession) call(ctx context.Context, name, args string) string {
	if s.conn == nil {
		c, err := gate.Dial(s.o.Tools.Env[gate.EnvAddress])
		if err != nil {
			return err.Error()
		}
		s.conn, s.r = c, bufio.NewReader(c)
		fmt.Fprintln(c, s.o.Tools.Env[gate.EnvToken])
	}
	s.id++
	fmt.Fprintf(s.conn, `{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":%q,"arguments":%s}}`+"\n", s.id, name, args)
	stop := context.AfterFunc(ctx, func() { s.conn.SetReadDeadline(time.Now()) })
	defer stop()
	line, err := s.r.ReadString('\n')
	if err != nil {
		return err.Error()
	}
	var r struct {
		Result struct {
			Content []struct{ Text string } `json:"content"`
		} `json:"result"`
	}
	_ = json.Unmarshal([]byte(line), &r)
	if len(r.Result.Content) == 0 {
		return line
	}
	return r.Result.Content[0].Text
}

func say(on func(provider.Event), s string) { on(provider.Event{Kind: provider.Text, Text: s}) }

var one = settings.Member{ID: "a", Name: "Lead", Provider: "claude", Model: "m"}

func ps(s *script) map[string]provider.Provider { return map[string]provider.Provider{"claude": s} }

func TestTeam(t *testing.T) {
	sc := &script{}
	sc.think = func(s *scriptSession, ctx context.Context, p provider.Prompt, on func(provider.Event)) error {
		if s.o.Model == "helper" {
			// A look-only member may read but not change, in any mode.
			say(on, s.call(ctx, "get_tempo", "{}")+"; "+s.call(ctx, "set_tempo", `{"bpm":99}`))
			// It cannot hand out work either.
			say(on, "; "+s.call(ctx, "ask_teammate", `{"teammate":"b","task":"x"}`))
			return nil
		}
		say(on, "lead heard: "+s.call(ctx, "ask_teammate", `{"teammate":"b","task":"read the tempo"}`))
		s.call(ctx, "set_tempo", `{"bpm":150}`)
		return nil
	}
	r := newRig(t, ps(sc), one, settings.Member{ID: "b", Name: "Ear", Provider: "claude", Model: "helper", LookOnly: true})
	c, _ := r.Create("")
	if err := r.Configure(c.ID, c.Members, gate.Auto); err != nil {
		t.Fatal(err)
	}
	if err := r.Send(c.ID, "go", nil); err != nil {
		t.Fatal(err)
	}
	m := r.until(isEnd).Message
	want := ":ask_teammate:done b:get_tempo:done b:set_tempo:refused :set_tempo:done"
	if got := strings.Join(steps(m), " "); got != want {
		t.Errorf("steps\n got %s\nwant %s", got, want)
	}
	a := m.answer()
	if !strings.Contains(a, "lead heard: tempo=128; The user chose look-only") || !strings.Contains(a, "no tool named ask_teammate") {
		t.Errorf("answer: %s", a)
	}
	if !strings.Contains(sc.opens[0].Instructions, "Ear (id b), can only look") {
		t.Error("the lead does not know its team")
	}
}

func TestApproval(t *testing.T) {
	sc := &script{}
	sc.think = func(s *scriptSession, ctx context.Context, p provider.Prompt, on func(provider.Event)) error {
		tool, _, _ := strings.Cut(p.Text, " ")
		say(on, s.call(ctx, tool, `{"bpm":100}`))
		return nil
	}
	r := newRig(t, ps(sc), one)
	c, _ := r.Create("")
	ask := func(text string, a *gate.Answer) *Message {
		t.Helper()
		if err := r.Send(c.ID, text, nil); err != nil {
			t.Fatal(err)
		}
		if a != nil {
			s := r.until(waiting).Part.Step
			if err := r.Answer(c.ID, s.ID, *a); err != nil {
				t.Fatal(err)
			}
			if r.Answer(c.ID, s.ID, *a) == nil {
				t.Error("a step was answered twice")
			}
		}
		return r.until(isEnd).Message
	}
	if m := ask("set_tempo 1", &gate.Answer{}); !strings.Contains(m.answer(), "did not allow") {
		t.Error("refused change went through:", m.answer())
	}
	if m := ask("set_tempo 2", &gate.Answer{Allow: true, Remember: true}); !strings.Contains(m.answer(), "now 100") {
		t.Error(m.answer())
	}
	ask("set_tempo 3", nil) // remembered
	ask("clear_pattern 1", &gate.Answer{Allow: true, Remember: true})
	ask("clear_pattern 2", &gate.Answer{}) // risky tools always ask again
	_ = r.Configure(c.ID, c.Members, gate.Auto)
	ask("set_tempo 4", nil)
	ask("clear_pattern 3", &gate.Answer{})
	_ = r.Configure(c.ID, c.Members, gate.Ask)
	ask("set_tempo 5", &gate.Answer{}) // changing the mode forgets
	_ = r.Configure(c.ID, c.Members, gate.View)
	if m := ask("set_tempo 6", nil); steps(m)[0] != ":set_tempo:refused" {
		t.Error("look-only mode allowed a change")
	}
}

func TestStopWhileWaiting(t *testing.T) {
	sc := &script{}
	sc.think = func(s *scriptSession, ctx context.Context, p provider.Prompt, on func(provider.Event)) error {
		s.call(ctx, "set_tempo", "{}")
		if ctx.Err() != nil {
			return provider.ErrInterrupted
		}
		return nil
	}
	r := newRig(t, ps(sc), one)
	c, _ := r.Create("")
	_ = r.Send(c.ID, "go", nil)
	r.until(waiting)
	if err := r.Send(c.ID, "again", nil); !errors.Is(err, ErrBusy) {
		t.Error("two turns at once:", err)
	}
	r.Stop(c.ID)
	m := r.until(isEnd).Message
	if !m.Stopped || m.Parts[0].Step.State == gate.Waiting {
		t.Errorf("%+v", m)
	}
	if r.Busy() {
		t.Error("still busy")
	}
}

// Tools are closed between turns, whatever a leftover process tries.
func TestNoTurnNoTools(t *testing.T) {
	var kept *scriptSession
	sc := &script{}
	sc.think = func(s *scriptSession, ctx context.Context, p provider.Prompt, on func(provider.Event)) error {
		kept = s
		s.call(ctx, "get_tempo", "{}")
		return nil
	}
	r := newRig(t, ps(sc), one)
	c, _ := r.Create("")
	_ = r.Send(c.ID, "go", nil)
	r.until(isEnd)
	if got := kept.call(context.Background(), "get_tempo", "{}"); !strings.Contains(got, "tools are closed") {
		t.Error(got)
	}
	// A made-up token gets nothing at all.
	n, err := gate.Dial(kept.o.Tools.Env[gate.EnvAddress])
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintln(n, "wrong")
	n.SetReadDeadline(time.Now().Add(2 * time.Second))
	if k, _ := n.Read(make([]byte, 10)); k != 0 {
		t.Error("answered a wrong token")
	}
}

func TestLostSessionAndSwitch(t *testing.T) {
	lost := false
	var last string
	sc := &script{}
	sc.think = func(s *scriptSession, ctx context.Context, p provider.Prompt, on func(provider.Event)) error {
		if s.o.Resume != "" && lost {
			return &provider.Failure{Problem: provider.Crashed, Detail: "no such session"}
		}
		last = p.Text
		say(on, "noted")
		return nil
	}
	r := newRig(t, ps(sc), one)
	c, _ := r.Create("")
	_ = r.Send(c.ID, "my key is F minor", nil)
	r.until(isEnd)
	l, _ := r.get(c.ID)
	l.close()
	lost = true
	_ = r.Send(c.ID, "which key?", nil)
	if m := r.until(isEnd).Message; m.Failure != nil {
		t.Fatal(m.Failure)
	}
	if !strings.Contains(last, "User: my key is F minor") || !strings.HasSuffix(last, "which key?") {
		t.Error("the new session was not told:", last)
	}
	saved, err := r.store().load(c.ID)
	if err != nil || len(saved.Messages) != 4 || saved.Title != "my key is F minor" {
		t.Errorf("saved: %+v %v", saved, err)
	}
	if err := r.Delete(c.ID); err != nil {
		t.Error(err)
	}
	if _, err := r.Load(c.ID); !errors.Is(err, ErrNotFound) {
		t.Error("still there")
	}
	if _, err := r.Load("../settings"); !errors.Is(err, ErrNotFound) {
		t.Error("a path was accepted as an id")
	}
}

func TestRulesFollowTheOpenProject(t *testing.T) {
	sc := &script{think: func(_ *scriptSession, _ context.Context, _ provider.Prompt, on func(provider.Event)) error {
		say(on, "ok")
		return nil
	}}
	r := newRig(t, ps(sc), one)
	if _, err := r.Settings.Change(func(s *settings.Settings) error {
		s.Projects = map[string]string{"a": "stay in F minor", "b": "keep it at 90"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	open := "a"
	r.OpenProject = func(context.Context) string { return open }
	c, _ := r.Create("a")
	for _, x := range []struct{ open, has, not string }{{"a", "F minor", "at 90"}, {"b", "at 90", "F minor"}, {"", "cannot see now", "F minor"}} {
		open = x.open
		if err := r.Send(c.ID, "go", nil); err != nil {
			t.Fatal(err)
		}
		r.until(isEnd)
		if got := sc.opens[len(sc.opens)-1].Instructions; !strings.Contains(got, x.has) || strings.Contains(got, x.not) {
			t.Errorf("open %q: %s", x.open, got)
		}
	}
}

// A tool that has started may have changed the project already: the same request
// must not be sent again, and the next model has to hear about it.
func TestNoSecondTryAfterAChange(t *testing.T) {
	crash, sent, last := false, 0, ""
	sc := &script{}
	sc.think = func(s *scriptSession, ctx context.Context, p provider.Prompt, on func(provider.Event)) error {
		sent++
		last = p.Text
		if crash {
			crash = false
			s.call(ctx, "set_tempo", `{"bpm":150}`)
			return &provider.Failure{Problem: provider.Crashed}
		}
		say(on, "ok")
		return nil
	}
	r := newRig(t, ps(sc), one)
	c, _ := r.Create("")
	_ = r.Configure(c.ID, c.Members, gate.Auto)
	_ = r.Send(c.ID, "hello", nil)
	r.until(isEnd)
	crash = true
	_ = r.Send(c.ID, "faster", nil)
	if m := r.until(isEnd).Message; m.Failure == nil || sent != 2 {
		t.Errorf("sent %d times, %+v", sent, m)
	}
	_ = r.Send(c.ID, "go on", nil)
	r.until(isEnd)
	if !strings.Contains(last, "set_tempo (done)") || !strings.Contains(last, "cut off") {
		t.Error("the model was not told:", last)
	}
}

// Whoever opens a conversation while it works gets a copy that says so, and the
// number of the last event in it.
func TestOpenWhileBusy(t *testing.T) {
	sc := &script{think: func(s *scriptSession, ctx context.Context, _ provider.Prompt, on func(provider.Event)) error {
		say(on, "I will ")
		s.call(ctx, "set_tempo", `{"bpm":100}`)
		return nil
	}}
	r := newRig(t, ps(sc), one)
	c, _ := r.Create("")
	_ = r.Send(c.ID, "slower", nil)
	u := r.until(waiting)
	l, err := r.Load(c.ID)
	if err != nil || !l.Busy || l.Seq < u.Seq || len(l.Messages) != 2 || len(l.Messages[1].Parts) != 2 || l.Messages[1].Parts[1].Step.State != gate.Waiting {
		t.Errorf("%+v %v", l, err)
	}
	_ = r.Answer(c.ID, u.Part.Step.ID, gate.Answer{Allow: true})
	end := r.until(isEnd)
	if l, _ := r.Load(c.ID); l.Busy || l.Seq != end.Seq {
		t.Errorf("%+v", l)
	}
	if saved, _ := r.store().load(c.ID); saved.Busy || saved.Seq != 0 {
		t.Error("what is only for the page was saved")
	}
}

func TestAnswerThatCannotBeSaved(t *testing.T) {
	r := (*rig)(nil)
	dir := ""
	sc := &script{think: func(_ *scriptSession, _ context.Context, _ provider.Prompt, on func(provider.Event)) error {
		say(on, "ok")
		if err := os.Rename(dir, dir+".gone"); err != nil {
			return err
		}
		return os.WriteFile(dir, nil, 0o600) // a file is in the way of the folder
	}}
	r = newRig(t, ps(sc), one)
	dir = r.store().dir
	c, _ := r.Create("")
	_ = r.Send(c.ID, "hello", nil)
	if u := r.until(isEnd); !u.Unsaved || u.Message.answer() == "" {
		t.Errorf("%+v", u)
	}
	if r.Save(c.ID) == nil {
		t.Error("saved without a folder")
	}
	_ = os.Remove(dir)
	_ = os.Rename(dir+".gone", dir)
	if err := r.Save(c.ID); err != nil {
		t.Error(err)
	}
	if saved, _ := r.store().load(c.ID); saved.Messages[1].answer() == "" {
		t.Error("the answer is lost")
	}
}

// A change that cannot be written down first is not made.
func TestNoChangeWithoutARecord(t *testing.T) {
	dir, said := "", ""
	sc := &script{}
	sc.think = func(s *scriptSession, ctx context.Context, _ provider.Prompt, on func(provider.Event)) error {
		if err := os.Rename(dir, dir+".gone"); err != nil {
			return err
		}
		if err := os.WriteFile(dir, nil, 0o600); err != nil {
			return err
		}
		s.call(ctx, "set_tempo", `{"bpm":150}`)
		said = s.call(ctx, "get_tempo", `{}`)
		return nil
	}
	r := newRig(t, ps(sc), one)
	dir = r.store().dir
	c, _ := r.Create("")
	_ = r.Configure(c.ID, c.Members, gate.Auto)
	_ = r.Send(c.ID, "faster", nil)
	if m := r.until(isEnd).Message; said != "tempo=128" || strings.Join(steps(m), " ") != ":set_tempo:failed :get_tempo:done" {
		t.Errorf("%s, %v", said, steps(m))
	}
}

// The app may be closed or crash while FL Studio carries out a change.
func TestRecoverAnUnfinishedAnswer(t *testing.T) {
	s := store{t.TempDir()}
	id, step := newID(), func(state gate.StepState, r gate.Risk) Part {
		return Part{Kind: "step", Step: &gate.Step{Tool: "pattern_clone", State: state, Risk: r}}
	}
	if err := s.save(&Conversation{ID: id, Messages: []Message{{Role: "user", Text: "Copy it"}, {Role: "assistant", Open: true,
		Parts: []Part{{Kind: "text", Text: strings.Repeat("x", 5000)}, step(gate.Running, gate.Changes), step(gate.Running, gate.Reads), step(gate.Waiting, gate.Risky)}}}}); err != nil {
		t.Fatal(err)
	}
	c, err := s.load(id)
	if err != nil {
		t.Fatal(err)
	}
	m := c.Messages[1]
	if m.Open || !m.Cut || m.Parts[1].Step.State != gate.Unsure || m.Parts[2].Step.State != gate.Failed || m.Parts[3].Step.State != gate.Refused || c.Changes != 1 {
		t.Errorf("after the restart: %+v", m)
	}
	if r := recap(c.Messages); !strings.Contains(r, "pattern_clone (may have been done)") || !strings.Contains(r, "cut off") {
		t.Errorf("the next model is not told: %.300s", r)
	}
}
