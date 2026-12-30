// Package chat runs conversations: it sends messages to the models, lets a
// team's lead hand out work, and keeps the history.
package chat

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yagofor/upstroke/internal/fsx"
	"github.com/yagofor/upstroke/internal/gate"
	"github.com/yagofor/upstroke/internal/provider"
	"github.com/yagofor/upstroke/internal/settings"
)

// Limits of one message.
const (
	MaxText        = 60000
	MaxImages      = 6
	MaxImageBytes  = 8 << 20
	MaxDelegations = 12 // a lead's requests to teammates in one turn
)

// Errors that the interface explains.
var (
	ErrBusy    = errors.New("busy")
	ErrNoModel = errors.New("no_model")
	ErrInput   = errors.New("invalid_input")
)

// Update is sent to the interface while something changes.
type Update struct {
	Type         string          `json:"type"` // "message", "part", "delta", "usage", "limits", "end"
	Conversation string          `json:"conversation"`
	Message      *Message        `json:"message,omitempty"`
	MessageID    string          `json:"messageId,omitempty"`
	Index        int             `json:"index"`
	Part         *Part           `json:"part,omitempty"`
	Text         string          `json:"text,omitempty"`
	Member       string          `json:"member,omitempty"`
	Provider     string          `json:"provider,omitempty"`
	Event        *provider.Event `json:"event,omitempty"`
	// Seq counts the events of a conversation, so that the interface can fit
	// them to the copy that it has loaded.
	Seq int64 `json:"seq,omitempty"`
	// Unsaved: the answer is not on the disk. Save tries again.
	Unsaved bool `json:"unsaved,omitempty"`
}

// Engine is the conversation service.
type Engine struct {
	Providers map[string]provider.Provider
	Gate      *gate.Gate
	Settings  *settings.Store
	Data      string   // the app's data folder
	Workspace string   // the empty folder that the tools run in
	Bridge    []string // program and arguments that start gate.Bridge
	OnUpdate  func(Update)
	// OpenProject names the project that is open in FL Studio now. It is empty
	// when that is not known: FL Studio does not show every project's name.
	OpenProject func(context.Context) string
	// OnStep is for the local record of what was done. It gets no arguments
	// or project content.
	OnStep func(conversation, member string, s gate.Step)

	mu   sync.Mutex
	live map[string]*live
}

// live is a conversation that has been used since the app started.
type live struct {
	e        *Engine
	mu       sync.Mutex // guards c, msg, sessions and questions
	c        *Conversation
	nowOpen  string // the project that was open when the turn began, "" if unknown
	msg      *Message
	stop     context.CancelFunc // non-nil while a turn runs
	ended    chan struct{}
	memory   gate.Memory
	sessions map[string]*memberSession
	waiting  map[string]*asked
	seq      int64
	acted    bool // a tool that may change the project has started in this turn
	unsaved  bool // the last try to save failed
}

type memberSession struct {
	use   sync.Mutex // one task at a time
	key   string     // what the session was opened with
	s     provider.Session
	grant *gate.Grant
	dir   string
	asker atomic.Pointer[askFunc]
	knows string // the project that the model has read last, for the next grant
}

func (e *Engine) store() store { return store{filepath.Join(e.Data, "conversations")} }

func (e *Engine) get(id string) (*live, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if l := e.live[id]; l != nil {
		return l, nil
	}
	c, err := e.store().load(id)
	if err != nil {
		return nil, err
	}
	return e.adopt(c), nil
}

func (e *Engine) adopt(c *Conversation) *live {
	if e.live == nil {
		e.live = map[string]*live{}
	}
	if c.Links == nil {
		c.Links = map[string]Link{}
	}
	l := &live{e: e, c: c, sessions: map[string]*memberSession{}, waiting: map[string]*asked{}}
	e.live[c.ID] = l
	return l
}

// List returns all conversations, newest first.
func (e *Engine) List() []Summary {
	out := e.store().list()
	e.mu.Lock()
	defer e.mu.Unlock()
	for i := range out {
		if l := e.live[out[i].ID]; l != nil {
			l.mu.Lock()
			out[i].Busy = l.stop != nil
			l.mu.Unlock()
		}
	}
	return out
}

// Load returns one conversation.
func (e *Engine) Load(id string) (*Conversation, error) {
	l, err := e.get(id)
	if err != nil {
		return nil, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	c := clone(l.c)
	c.Busy, c.Seq, c.Unsaved = l.stop != nil, l.seq, l.unsaved
	return c, nil
}

// Save writes a conversation again after that has failed.
func (e *Engine) Save(id string) error {
	l, err := e.get(id)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.save()
}

// save writes the conversation and remembers whether that worked. Call it with
// mu held.
func (l *live) save() error {
	err := l.e.store().save(l.c)
	l.unsaved = err != nil
	return err
}

// Adjusted records that the user has moved a value of a finished step on the
// page, so that it is known after a restart and can be put back.
func (e *Engine) Adjusted(id, step string, v gate.Later) error {
	l, err := e.get(id)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := range l.c.Messages {
		for j := range l.c.Messages[i].Parts {
			if s := l.c.Messages[i].Parts[j].Step; s != nil && s.ID == step {
				s.Later = append(s.Later, v)
				return l.save()
			}
		}
	}
	return ErrInput
}

func clone(c *Conversation) *Conversation {
	b, _ := json.Marshal(c)
	out := &Conversation{}
	_ = json.Unmarshal(b, out)
	out.Links = nil // the interface has no use for them
	return out
}

// Create starts an empty conversation with the user's current choice.
// project is the name of the open project, or empty.
func (e *Engine) Create(project string) (*Conversation, error) {
	if len(project) > 400 {
		return nil, ErrInput
	}
	s := e.Settings.Get()
	now := time.Now()
	c := &Conversation{ID: newID(), Project: project, Created: now, Updated: now, Mode: s.Mode, Members: s.Current, Messages: []Message{}}
	e.mu.Lock()
	e.adopt(c)
	e.mu.Unlock()
	return clone(c), nil // saved with its first message
}

// Configure changes who answers and what they may do.
func (e *Engine) Configure(id string, members []settings.Member, mode gate.Mode) error {
	if err := settings.CheckMembers(members); err != nil {
		return err
	}
	if !mode.Valid() {
		return ErrInput
	}
	l, err := e.get(id)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if mode != l.c.Mode {
		l.c.Mode = mode // takes effect at once, also in a running turn
		l.memory.Clear()
	}
	if l.stop != nil {
		if !same(members, l.c.Members) {
			return ErrBusy
		}
		return nil
	}
	l.c.Members = members
	if len(l.c.Messages) == 0 {
		return nil
	}
	return l.save()
}

func same(a, b []settings.Member) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// Delete removes a conversation and its images.
func (e *Engine) Delete(id string) error {
	l, err := e.get(id)
	if err != nil {
		return err
	}
	e.Stop(id)
	l.wait()
	l.close()
	e.mu.Lock()
	delete(e.live, id)
	e.mu.Unlock()
	_ = os.RemoveAll(filepath.Join(e.Data, "images", id))
	err = e.store().remove(id)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// Stop interrupts the running turn, if any.
func (e *Engine) Stop(id string) {
	if l, err := e.get(id); err == nil {
		l.mu.Lock()
		if l.stop != nil {
			l.stop()
		}
		l.mu.Unlock()
	}
}

func (l *live) wait() {
	l.mu.Lock()
	ended := l.ended
	l.mu.Unlock()
	if ended != nil {
		<-ended
	}
}

func (l *live) close() {
	l.mu.Lock()
	ss := l.sessions
	l.sessions = map[string]*memberSession{}
	l.mu.Unlock()
	for _, s := range ss {
		s.close()
	}
}

func (s *memberSession) close() {
	if s.s != nil {
		s.s.Close()
		s.s = nil
	}
	if s.grant != nil {
		s.knows = s.grant.Project()
		s.grant.Revoke()
		s.grant = nil
	}
	if s.dir != "" {
		_ = os.RemoveAll(s.dir)
		s.dir = ""
	}
}

type askFunc func(context.Context, json.RawMessage) (string, error)

// setAsk gives the lead's teammate tool the function of the current turn.
func (s *memberSession) setAsk(f askFunc) { s.asker.Store(&f) }

func (s *memberSession) ask(ctx context.Context, args json.RawMessage) (string, error) {
	if f := s.asker.Load(); f != nil && *f != nil {
		return (*f)(ctx, args)
	}
	return "", errors.New("no teammates here")
}

// Busy reports whether any turn is running.
func (e *Engine) Busy() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, l := range e.live {
		l.mu.Lock()
		b := l.stop != nil
		l.mu.Unlock()
		if b {
			return true
		}
	}
	return false
}

// Close stops everything.
func (e *Engine) Close() {
	e.mu.Lock()
	var all []*live
	for _, l := range e.live {
		all = append(all, l)
	}
	e.mu.Unlock()
	for _, l := range all {
		e.Stop(l.c.ID)
		l.wait()
		l.close()
	}
}

// Answer gives the user's decision about a waiting step.
func (e *Engine) Answer(id, step string, a gate.Answer) error {
	l, err := e.get(id)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	q := l.waiting[step]
	if q == nil || q.given {
		return ErrInput
	}
	q.given = true
	q.answer <- a
	return nil
}

// Steer sends a message while a turn runs: the work stops where it is and
// goes on with the new message, in the same session.
func (e *Engine) Steer(id, text string, images [][]byte) error {
	l, err := e.get(id)
	if err != nil {
		return err
	}
	e.Stop(id)
	l.wait()
	return e.Send(id, text, images)
}

// Send starts a turn. It returns once the message is accepted; the answer
// arrives through OnUpdate.
func (e *Engine) Send(id, text string, images [][]byte) error {
	text = strings.TrimSpace(text)
	if (text == "" && len(images) == 0) || len(text) > MaxText || len(images) > MaxImages {
		return ErrInput
	}
	l, err := e.get(id)
	if err != nil {
		return err
	}
	saved, names, err := e.saveImages(id, images)
	if err != nil {
		return err
	}
	l.mu.Lock()
	if l.stop != nil {
		l.mu.Unlock()
		return ErrBusy
	}
	if len(l.c.Members) == 0 {
		l.c.Members = e.Settings.Get().Current
	}
	if len(l.c.Members) == 0 {
		l.mu.Unlock()
		return ErrNoModel
	}
	before := append([]Message(nil), l.c.Messages...)
	um := Message{ID: newID(), Role: "user", At: time.Now(), Text: text, Images: names}
	l.c.Messages = append(l.c.Messages, um, Message{ID: newID(), Role: "assistant", At: time.Now(), Open: true})
	l.msg = &l.c.Messages[len(l.c.Messages)-1]
	if l.c.Title == "" {
		l.c.Title = oneLine(text, 60)
	}
	l.c.Updated = time.Now()
	ctx, stop := context.WithCancel(context.Background())
	l.stop, l.ended, l.acted = stop, make(chan struct{}), false
	am := *l.msg
	if err = l.save(); err != nil {
		stop()
		l.c.Messages, l.stop, l.msg = before, nil, nil
		close(l.ended)
		l.mu.Unlock()
		return err
	}
	l.emit(Update{Type: "message", Message: &um})
	l.emit(Update{Type: "message", Message: &am})
	l.mu.Unlock()
	go l.run(ctx, stop, before, provider.Prompt{Text: text, Images: saved})
	return nil
}

func (e *Engine) saveImages(id string, images [][]byte) (out []provider.Image, names []string, err error) {
	ext := map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/webp": ".webp", "image/gif": ".gif"}
	for _, b := range images {
		mime := http.DetectContentType(b)
		if ext[mime] == "" || len(b) > MaxImageBytes {
			return nil, nil, ErrInput
		}
		name := newID() + ext[mime]
		p := filepath.Join(e.Data, "images", id, name)
		if err := fsx.WriteAtomic(p, b, 0o600); err != nil {
			return nil, nil, err
		}
		out, names = append(out, provider.Image{Path: p, MIME: mime}), append(names, name)
	}
	return out, names, nil
}

func (e *Engine) emit(u Update) {
	if e.OnUpdate != nil {
		e.OnUpdate(u)
	}
}

// emit numbers an event of the conversation and sends it. Call it with mu held,
// so that no copy is taken between a change and its number.
func (l *live) emit(u Update) {
	l.seq++
	u.Conversation, u.Seq = l.c.ID, l.seq
	l.e.emit(u)
}

func (l *live) run(ctx context.Context, stop context.CancelFunc, before []Message, p provider.Prompt) {
	delegations := 0
	var dmu sync.Mutex
	l.mu.Lock()
	members := append([]settings.Member(nil), l.c.Members...)
	l.mu.Unlock()
	open := ""
	if l.e.OpenProject != nil && len(l.e.Settings.Get().Projects) > 0 {
		open = l.e.OpenProject(ctx)
	}
	l.mu.Lock()
	l.nowOpen = open
	l.mu.Unlock()

	ask := func(ctx context.Context, raw json.RawMessage) (string, error) {
		var a struct{ Teammate, Task string }
		if json.Unmarshal(raw, &a) != nil || strings.TrimSpace(a.Task) == "" || len(a.Task) > MaxText {
			return "", errors.New("give a teammate and a task")
		}
		for i := 1; i < len(members); i++ {
			if members[i].ID != a.Teammate {
				continue
			}
			dmu.Lock()
			delegations++
			n := delegations
			dmu.Unlock()
			if n > MaxDelegations {
				return "", errors.New("no more teammate requests in this message; finish with what you have")
			}
			var answer strings.Builder
			err := l.turn(ctx, members, i, nil, provider.Prompt{Text: a.Task}, nil, &answer)
			if errors.Is(err, provider.ErrInterrupted) {
				return "", errors.New("stopped by the user")
			}
			if err != nil {
				return "", fmt.Errorf("%s could not finish (%s)", members[i].Name, provider.AsFailure(err).Problem)
			}
			if answer.Len() == 0 {
				return "The teammate finished without a written answer.", nil
			}
			return answer.String(), nil
		}
		return "", errors.New("there is no teammate with this id")
	}
	err := l.turn(ctx, members, 0, before, p, ask, nil)
	stop()

	l.mu.Lock()
	switch {
	case errors.Is(err, provider.ErrInterrupted):
		l.msg.Stopped = true
	case err != nil:
		l.msg.Failure = provider.AsFailure(err)
	}
	l.msg.Open = false
	l.c.Changes += l.msg.settle() // nothing may look unfinished afterwards
	m := *l.msg
	m.Parts = append([]Part(nil), m.Parts...)
	l.c.Updated = time.Now()
	err = l.save()
	l.stop, l.msg = nil, nil
	close(l.ended)
	l.emit(Update{Type: "end", Provider: members[0].Provider, Message: &m, Unsaved: err != nil})
	l.mu.Unlock()
}

// turn runs one task of member i. history is what a new session has to be
// told; answer collects a teammate's text for the lead.
func (l *live) turn(ctx context.Context, members []settings.Member, i int, history []Message, p provider.Prompt,
	ask askFunc, answer *strings.Builder) error {
	m := members[i]
	pv := l.e.Providers[m.Provider]
	if pv == nil {
		return &provider.Failure{Problem: provider.Unknown, Detail: m.Provider}
	}
	l.mu.Lock()
	ms := l.sessions[m.ID]
	if ms == nil {
		ms = &memberSession{}
		l.sessions[m.ID] = ms
	}
	l.mu.Unlock()
	ms.use.Lock()
	defer ms.use.Unlock()

	set := l.e.Settings.Get()
	l.mu.Lock()
	project := projectRules(set.Projects, l.nowOpen, l.c.Project)
	l.mu.Unlock()
	rules := instructions(set.Instructions, project, members, i)
	sum := sha256.Sum256([]byte(rules))
	hash := hex.EncodeToString(sum[:8])
	link := m.ID + "/" + m.Provider
	tag := ""
	if i > 0 {
		tag = m.ID
	}
	key := strings.Join([]string{m.Provider, m.Model, m.Effort, hash, fmt.Sprint(set.Web, len(members) > 1 && i == 0)}, "|")

	l.mu.Lock()
	ln := l.c.Links[link]
	seen := len(l.c.Messages)
	l.mu.Unlock()
	if ms.s != nil && ms.key != key {
		ms.close()
	}
	said := false
	on := func(ev provider.Event) {
		switch ev.Kind {
		case provider.Text, provider.Thought, provider.Search:
			said = true
			if answer != nil && ev.Kind == provider.Text {
				answer.WriteString(ev.Text)
			}
			l.append(string(ev.Kind), tag, ev.Text)
		case provider.Usage, provider.Limits:
			l.mu.Lock()
			l.emit(Update{Type: string(ev.Kind), Member: m.ID, Provider: m.Provider, Event: &ev})
			l.mu.Unlock()
		}
	}
	for attempt := 0; ; attempt++ {
		fresh := ln.Resume == ""
		if ms.s == nil {
			if err := l.open(ctx, ms, pv, members, i, rules, ln, hash, set.Web, tag); err != nil {
				if ctx.Err() != nil {
					return provider.ErrInterrupted
				}
				if !fresh && attempt == 0 && retryable(err) {
					ln = Link{}
					continue
				}
				return err
			}
			ms.key = key
		}
		q := p
		if i == 0 && ln.Seen < len(history) {
			q.Text = recap(history[ln.Seen:]) + q.Text // all of it for a new session
		}
		ms.setAsk(ask)
		l.mu.Lock()
		msg := l.msg.ID
		l.mu.Unlock()
		end := ms.grant.Begin(ctx, func(s gate.Step) error { return l.step(msg, tag, s) })
		err := ms.s.Send(ctx, q, on)
		end()
		if err == nil || errors.Is(err, provider.ErrInterrupted) {
			l.mu.Lock()
			l.c.Links[link] = Link{Resume: ms.s.Resume(), Seen: seen, Rules: hash, Project: ms.grant.Project()}
			l.mu.Unlock()
			if err == nil {
				return nil
			}
		}
		// After a failure the session's state is unknown: open it again next time.
		ms.close()
		l.mu.Lock()
		acted := l.acted
		l.mu.Unlock()
		// A second try could make the same change twice.
		if !fresh && attempt == 0 && !said && !acted && ctx.Err() == nil && retryable(err) {
			ln = Link{}
			continue
		}
		return err
	}
}

// retryable: the saved session may be the reason, so a new one is worth a try.
func retryable(err error) bool {
	switch provider.AsFailure(err).Problem {
	case provider.Crashed, provider.Unknown, provider.ContextFull:
		return true
	}
	return false
}

func (l *live) open(ctx context.Context, ms *memberSession, pv provider.Provider, members []settings.Member, i int,
	rules string, ln Link, hash string, web bool, tag string) error {
	m := members[i]
	dir := filepath.Join(l.e.Data, "sessions", newID())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(l.e.Workspace, 0o700); err != nil {
		return err
	}
	grant := &gate.Grant{
		Memory: &l.memory,
		Mode: func() gate.Mode {
			if m.LookOnly {
				return gate.View
			}
			l.mu.Lock()
			defer l.mu.Unlock()
			return l.c.Mode
		},
		Owner:   l.c.ID,
		Confirm: l.confirm,
	}
	if ms.knows == "" { // a session of an earlier start knows the project that it read then
		ms.knows = ln.Project
	}
	if lead := l.leader(members); ms.knows == "" && i > 0 && lead != nil { // the task is about the project that the lead has read
		ms.knows = lead.Project()
	}
	grant.Knows(ms.knows)
	if i == 0 && len(members) > 1 {
		grant.Local = []gate.LocalTool{teammateTool(members[1:], ms)}
	}
	ms.grant, ms.dir = l.e.Gate.Admit(grant), dir
	s, err := pv.Open(ctx, provider.Options{
		Model: m.Model, Effort: m.Effort, Instructions: rules, Resume: ln.Resume, Reinstruct: ln.Rules != hash,
		Web: web, Dir: l.e.Workspace, Private: dir,
		Tools: provider.ToolServer{Command: l.e.Bridge[0], Args: l.e.Bridge[1:], Env: ms.grant.Env()},
	})
	if err != nil {
		ms.close()
		return err
	}
	ms.s = s
	return nil
}

// asked is a question that is open on the page. It takes one answer.
type asked struct {
	answer chan gate.Answer
	given  bool
}

// question returns the one about a step. It is there before the page hears of
// the step. Call it with mu held.
func (l *live) question(step string) *asked {
	if l.waiting[step] == nil {
		l.waiting[step] = &asked{answer: make(chan gate.Answer, 1)}
	}
	return l.waiting[step]
}

// leader is the access of the member who hands out the work, while it works.
func (l *live) leader(members []settings.Member) *gate.Grant {
	l.mu.Lock()
	defer l.mu.Unlock()
	if ms := l.sessions[members[0].ID]; ms != nil {
		return ms.grant
	}
	return nil
}

func (l *live) confirm(ctx context.Context, s gate.Step) (gate.Answer, error) {
	l.mu.Lock()
	ch := l.question(s.ID).answer
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		delete(l.waiting, s.ID)
		l.mu.Unlock()
	}()
	select {
	case a := <-ch:
		return a, nil
	case <-ctx.Done():
		return gate.Answer{}, ctx.Err()
	}
}

// append adds streamed text to the answer. Text of the same kind and member
// continues the last part of it.
func (l *live) append(kind, member, text string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.msg == nil {
		return
	}
	n := len(l.msg.Parts)
	if n > 0 && kind != "search" {
		if last := &l.msg.Parts[n-1]; last.Kind == kind && last.Member == member {
			last.Text += text
			l.emit(Update{Type: "delta", MessageID: l.msg.ID, Index: n - 1, Text: text})
			return
		}
	}
	pt := Part{Kind: kind, Member: member, Text: text}
	l.msg.Parts = append(l.msg.Parts, pt)
	l.emit(Update{Type: "part", MessageID: l.msg.ID, Index: n, Part: &pt})
}

// step records a step of the answer msg. A change that was stopped may tell what
// it did after the answer has ended. The error says that it is not on the disk.
func (l *live) step(msg, member string, s gate.Step) (err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.e.OnStep != nil {
		l.e.OnStep(l.c.ID, member, s)
	}
	var m *Message
	for i := range l.c.Messages {
		if l.c.Messages[i].ID == msg {
			m = &l.c.Messages[i]
		}
	}
	if m == nil {
		return nil
	}
	i := len(m.Parts)
	for j := range m.Parts {
		if x := m.Parts[j].Step; x != nil && x.ID == s.ID {
			i = j
		}
	}
	if m != l.msg && (i == len(m.Parts) || m.Parts[i].Step.State != gate.Unsure || s.State == gate.Waiting || s.State == gate.Running) {
		return nil // only what was left open can still change
	}
	changes := s.Risk != gate.Reads
	if s.State == gate.Waiting {
		l.question(s.ID)
	}
	pt := Part{Kind: "step", Member: member, Step: &s}
	if i == len(m.Parts) {
		m.Parts = append(m.Parts, pt)
	} else {
		m.Parts[i] = pt
	}
	// Written before a change begins and after it ends, so that it is known even
	// if the app stops in between.
	if changes && s.State != gate.Waiting {
		err = l.save()
	}
	if changes && s.State == gate.Running && err == nil {
		l.acted = true
	}
	copied := s
	l.emit(Update{Type: "part", MessageID: m.ID, Index: i, Unsaved: l.unsaved, Part: &Part{Kind: "step", Member: member, Step: &copied}})
	return err
}

func teammateTool(ms []settings.Member, lead *memberSession) gate.LocalTool {
	ids, desc := []string{}, "Give a task to a teammate and wait for its answer. Teammates:"
	for _, m := range ms {
		ids = append(ids, m.ID)
		desc += " " + m.ID + " = " + oneLine(m.Name, 60) + ";"
	}
	schema, _ := json.Marshal(map[string]any{"type": "object", "additionalProperties": false,
		"required": []string{"teammate", "task"},
		"properties": map[string]any{
			"teammate": map[string]any{"type": "string", "enum": ids},
			"task":     map[string]any{"type": "string", "description": "The goal, the facts it needs, and what to return."}}})
	yes := true
	return gate.LocalTool{
		Tool: gate.Tool{Name: "ask_teammate", Title: "Ask a teammate", Description: desc, InputSchema: schema,
			// Asking changes nothing by itself; the teammate's own calls pass the gate.
			Annotations: &gate.Annotations{ReadOnly: &yes}},
		Run: func(ctx context.Context, args json.RawMessage) (string, error) { return lead.ask(ctx, args) },
	}
}
