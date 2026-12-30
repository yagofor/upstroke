// Package bridge talks to the script that runs inside FL Studio.
//
// FL Studio's Python has no network and no threads, so requests and answers are
// files in the script's own folder. A MIDI message on the bridge's port wakes the
// script; without it the script only looks when FL Studio calls it by itself.
package bridge

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Protocol is the version of the scripts that this program needs. An older script
// refuses a newer request, and does so before it runs anything.
const Protocol = 3

// Codes of requests that did not reach their end.
const (
	ErrCodeOutdated  = "script_outdated" // FL Studio runs an older script
	ErrCodeCancelled = "cancelled"       // stopped before anything ran
	ErrCodeUnknown   = "outcome_unknown"
)

var (
	errCancelled = &Error{ErrCodeCancelled, "nothing was changed"}
	errUnknown   = &Error{ErrCodeUnknown, "the change may or may not have been made; read the project again"}
	errOutdated  = &Error{ErrCodeOutdated, "nothing was changed; FL Studio still runs an older script of ours; run setup, then restart FL Studio"}
)

// Kind says what a function may do.
type Kind byte

const (
	Read    Kind = 'r'
	Write   Kind = 'w'
	Control Kind = 'c' // view and playback
)

// Call is one FL Studio function with its arguments.
type Call struct {
	Fn   string
	Args []any
}

// C is shorthand for a Call.
func C(fn string, args ...any) Call {
	if args == nil {
		args = []any{}
	}
	return Call{fn, args}
}

func (c Call) MarshalJSON() ([]byte, error) { return json.Marshal([]any{c.Fn, c.Args}) }

// Guard makes a request run only if a read function still returns Want.
type Guard struct {
	Call Call
	Want any
}

func (g Guard) MarshalJSON() ([]byte, error) {
	return json.Marshal([]any{g.Call.Fn, g.Call.Args, g.Want})
}

// Result is what one call returned.
type Result struct {
	Value json.RawMessage `json:"v"`
	Err   string          `json:"x"` // Python exception type, or "missing"
	Text  string          `json:"m"`
}

// OK reports whether the call worked.
func (r Result) OK() bool { return r.Err == "" }

func (r Result) Int() int {
	return int(r.Float())
}

func (r Result) Float() float64 {
	var f float64
	if json.Unmarshal(r.Value, &f) == nil {
		return f
	}
	if r.Bool() {
		return 1
	}
	return 0
}

// Known reports whether FL Studio answered with yes, no or a number.
func (r Result) Known() bool {
	var v any
	json.Unmarshal(r.Value, &v)
	switch v.(type) {
	case bool, float64:
		return r.OK()
	}
	return false
}

// Bool accepts both answers FL Studio gives for yes: True and 1.
func (r Result) Bool() bool {
	var b bool
	if json.Unmarshal(r.Value, &b) == nil {
		return b
	}
	var f float64
	return json.Unmarshal(r.Value, &f) == nil && f != 0
}

func (r Result) Str() string {
	var s string
	json.Unmarshal(r.Value, &s)
	return s
}

// Error is a failure with a stable code.
type Error struct{ Code, Detail string }

func (e *Error) Error() string {
	if e.Detail == "" {
		return e.Code
	}
	return e.Code + ": " + e.Detail
}

// Code returns the code of err, or "".
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

type request struct {
	ID        string  `json:"id"`
	Protocol  int     `json:"protocol"`
	Expires   float64 `json:"expires"`
	Op        string  `json:"op"`
	Calls     []Call  `json:"calls,omitempty"`
	Guards    []Guard `json:"guards,omitempty"`
	Write     bool    `json:"write,omitempty"`
	Control   bool    `json:"control,omitempty"`
	Undo      string  `json:"undo,omitempty"`
	UndoFlags int     `json:"undo_flags,omitempty"`
	// The project the request is for; the script refuses it in any other.
	Session    *string `json:"session,omitempty"`
	Generation *int    `json:"generation,omitempty"`
}

type response struct {
	ID         string          `json:"id"`
	Protocol   int             `json:"protocol"`
	Generation int             `json:"generation"`
	Session    string          `json:"session"`
	Error      string          `json:"error"`
	Detail     string          `json:"detail"`
	Results    []Result        `json:"results"`
	raw        json.RawMessage `json:"-"`
}

// Client sends requests one at a time, also when other programs use the bridge.
type Client struct {
	Dir     string       // the script's folder
	Wake    func() error // sends the MIDI message; may be nil
	Timeout time.Duration
	// Observe receives timing of every exchange, never its content.
	Observe func(op string, calls int, took time.Duration, code string)

	mu       sync.Mutex
	project  Project   // open at the last answer
	answered time.Time // last time the script answered
	notesIn  string    // the session in which our piano roll script ran last
}

const maxCalls = 400

func newID() string {
	b := make([]byte, 12)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// WriteFile replaces a file in one step, so that a reader never sees half of it.
func WriteFile(path string, data []byte) error {
	tmp := path + "." + newID()[:8] + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	var err error
	for range 20 { // on Windows the rename fails while the script has the file open
		if err = os.Rename(tmp, path); err == nil {
			return nil
		}
		time.Sleep(5 * time.Millisecond)
	}
	os.Remove(tmp)
	return err
}

func (c *Client) exchange(ctx context.Context, r request) (*response, error) {
	timeout := c.Timeout
	if timeout == 0 {
		timeout = 4 * time.Second
	}
	r.ID, r.Protocol = newID(), Protocol
	if r.Write || r.Control {
		Sweep(c.Dir, takenFor)
	}
	pin := PinOf(ctx)
	if pin != nil && pin.Set {
		r.Session, r.Generation = &pin.Project.Session, &pin.Project.Generation
	}
	begin := time.Now()
	if ctx.Err() != nil {
		return nil, errCancelled
	}
	unlock, err := lock(ctx, c.Dir, timeout)
	if err != nil {
		if c.Observe != nil {
			c.Observe(r.Op, len(r.Calls), time.Since(begin), Code(err))
		}
		return nil, err
	}
	defer unlock()
	deadline := time.Now().Add(timeout)
	// The script must not start after we stopped waiting.
	r.Expires = float64(deadline.UnixMilli())/1000 - 0.3
	data, err := json.Marshal(r)
	if err != nil {
		return nil, &Error{"bad_request", err.Error()}
	}
	if len(data) > 500*1024 {
		return nil, &Error{"too_large", ""}
	}
	resp, err := c.wait(ctx, r, data, deadline)
	if pin != nil && resp != nil {
		now := Project{resp.Session, resp.Generation}
		if err == nil && !pin.Set {
			pin.Project, pin.Set = now, true
		}
		if Code(err) == ErrCodeChanged || pin.Set && now != pin.Project {
			if err == nil && r.Write { // the script checks this itself, so it cannot happen
				err = errUnknown
			} else {
				err = pin.refusal()
			}
		}
	}
	if c.Observe != nil {
		c.Observe(r.Op, len(r.Calls), time.Since(begin), Code(err))
	}
	return resp, err
}

// wait hands a request to the script and waits for the answer. A read is given up
// at once if ctx is cancelled. A change is taken back; if the script was quicker
// and has taken it, there is no way back, and its answer is still waited for.
func (c *Client) wait(ctx context.Context, r request, data []byte, deadline time.Time) (*response, error) {
	req := filepath.Join(c.Dir, "request.json")
	if err := WriteFile(req, data); err != nil {
		return nil, &Error{"folder_not_writable", ""}
	}
	// Whatever happens, nothing is left behind that could run later.
	defer WriteFile(req, []byte("{}"))
	wake := func() {
		if c.Wake != nil {
			c.Wake()
		}
	}
	look := func() *response {
		var resp response
		b, err := os.ReadFile(filepath.Join(c.Dir, "response.json"))
		if err != nil || json.Unmarshal(b, &resp) != nil || resp.ID != r.ID {
			return nil
		}
		resp.raw = b
		return &resp
	}
	wake()
	next := time.Now().Add(500 * time.Millisecond)
	taken, done := false, ctx.Done()
	for pause := 2 * time.Millisecond; ; pause = min(pause*3/2, 25*time.Millisecond) {
		resp, now := look(), time.Now()
		if resp == nil && !taken && (now.After(deadline) || ctx.Err() != nil) {
			why := errCancelled
			if ctx.Err() == nil {
				why = &Error{"no_answer", ""}
			}
			if !r.Write && !r.Control {
				return nil, why
			}
			taken = !recall(c.Dir, r.ID)
			if resp = look(); resp == nil && !taken {
				return nil, why
			}
			deadline, done = time.Now().Add(3*time.Second), nil
		}
		if resp != nil {
			switch {
			case resp.Error == "protocol":
				return nil, errOutdated
			case resp.Protocol != Protocol: // it should have refused, so nobody knows what it did
				if r.Write || r.Control {
					return nil, errUnknown
				}
				return nil, errOutdated
			case resp.Error == "expired": // taken in the last moment, and not carried out
				if ctx.Err() != nil {
					return resp, errCancelled
				}
				return resp, &Error{"no_answer", ""}
			case resp.Error != "":
				return resp, &Error{resp.Error, resp.Detail}
			}
			return resp, nil
		}
		if taken && now.After(deadline) {
			return nil, errUnknown
		}
		if !taken && now.After(next) { // a wake message can be lost while FL Studio is busy
			wake()
			next = now.Add(500 * time.Millisecond)
		}
		select {
		case <-done:
		case <-time.After(pause):
		}
	}
}

// Whoever makes this file first, followed by the id of a request, has the request:
// the script to carry it out, or this program to take it back. Making a file only if
// it is not there is one step for the system, so never both.
const takenPrefix = "taken-"

// recall takes a request back from a script. Only true means that it will never run.
func recall(dir, id string) bool {
	f, err := os.OpenFile(filepath.Join(dir, takenPrefix+id), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return false
	}
	f.Close()
	return true
}

// takenFor is how long the mark of a request stays, far longer than any request is
// valid. The scripts look at the time after they have taken a request, so one that
// is over cannot run without its mark.
const takenFor = 5 * time.Minute

// Sweep deletes the marks of requests that are older than age.
func Sweep(dir string, age time.Duration) {
	list, _ := os.ReadDir(dir)
	for _, e := range list {
		if !strings.HasPrefix(e.Name(), takenPrefix) || !e.Type().IsRegular() {
			continue
		}
		if st, err := e.Info(); err == nil && time.Since(st.ModTime()) >= age {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

func (c *Client) note(r *response) {
	if r != nil {
		c.project, c.answered = Project{r.Session, r.Generation}, time.Now()
	}
}

// Read runs read calls, splitting long lists, and returns one result per call.
func (c *Client) Read(ctx context.Context, calls []Call) ([]Result, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.read(ctx, calls)
}

func (c *Client) read(ctx context.Context, calls []Call) ([]Result, error) {
	out := make([]Result, 0, len(calls))
	if PinOf(ctx) == nil { // all parts must come from the same project
		ctx = WithPin(ctx, &Pin{})
	}
	for len(out) < len(calls) {
		part := calls[len(out):min(len(calls), len(out)+maxCalls)]
		r, err := c.exchange(ctx, request{Op: "run", Calls: part})
		c.note(r)
		if err != nil {
			return nil, err
		}
		if len(r.Results) == 0 || len(r.Results) > len(part) {
			return nil, &Error{"bad_answer", ""}
		}
		out = append(out, r.Results...)
	}
	return out, nil
}

// Control runs functions that move the view or playback.
// They run only if the guards hold.
func (c *Client) Control(ctx context.Context, calls []Call, guards ...Guard) ([]Result, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, err := c.exchange(ctx, request{Op: "run", Calls: calls, Guards: guards, Control: true})
	c.note(r)
	if err != nil {
		return nil, err
	}
	return r.Results, nil
}

// Do runs changes as one step that FL Studio can undo. It first checks guards,
// and it refuses if another project was opened since the last read.
func (c *Client) Do(ctx context.Context, undo string, undoFlags int, guards []Guard, calls []Call) ([]Result, error) {
	if len(calls) == 0 {
		return nil, nil
	}
	if len(calls) > maxCalls {
		return nil, &Error{"too_many_changes", fmt.Sprint(len(calls))}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	pin := PinOf(ctx)
	if pin == nil {
		pin = &Pin{}
		ctx = WithPin(ctx, pin)
	}
	if !pin.Set && !c.answered.IsZero() {
		pin.Project, pin.Set = c.project, true
	}
	r, err := c.change(ctx, request{Op: "run", Calls: calls, Guards: guards, Undo: undo, UndoFlags: undoFlags})
	if err != nil {
		return nil, err
	}
	if len(r.Results) != len(calls) {
		Mark(ctx, Unknown)
		return nil, &Error{"bad_answer", ""}
	}
	for i, x := range r.Results {
		// This one only makes FL Studio look at the routing again.
		if x.OK() && calls[i].Fn != "mixer.afterRoutingChanged" {
			Mark(ctx, Some)
		}
	}
	return r.Results, nil
}

// change sends a request that changes the project, and notes if its end is not known.
func (c *Client) change(ctx context.Context, q request) (*response, error) {
	q.Write = true
	// Make sure the script is there and of our version, so that silence after this
	// means something. An answer from another version does not count as one.
	if time.Since(c.answered) > 3*time.Second {
		if _, err := c.read(ctx, []Call{C("ui.getVersion")}); err != nil {
			return nil, err
		}
	}
	for try := 0; ; try++ {
		r, err := c.exchange(ctx, q)
		c.note(r)
		// FL Studio refuses edits at some moments. Nothing has run yet, so trying again is safe.
		if Code(err) == "unsafe_now" && try < 8 {
			select {
			case <-ctx.Done():
				return nil, errCancelled
			case <-time.After(time.Duration(40*(try+1)) * time.Millisecond):
			}
			continue
		}
		if code := Code(err); code == ErrCodeUnknown || code == "internal" {
			Mark(ctx, Unknown)
		}
		return r, err
	}
}

// SaveNewVersion uses FL Studio's own command, which leaves the current file as it is.
func (c *Client) SaveNewVersion(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err := c.change(ctx, request{Op: "save_new"})
	if err == nil {
		Mark(ctx, Some)
	}
	return err
}

// Probe asks what this FL Studio offers.
func (c *Client) Probe(ctx context.Context) (json.RawMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, err := c.exchange(ctx, request{Op: "probe"})
	c.note(r)
	if err != nil {
		return nil, err
	}
	return r.raw, nil
}
