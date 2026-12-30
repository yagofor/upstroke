package bridge

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// Note is one piano roll note, with the names and ranges of FL Studio's own
// piano roll scripts. Times are in ticks.
type Note struct {
	Number   int      `json:"number"`
	Time     int      `json:"time"`
	Length   int      `json:"length"`
	Velocity *float64 `json:"velocity,omitempty"`
	Pan      *float64 `json:"pan,omitempty"`
	Release  *float64 `json:"release,omitempty"`
	FCut     *float64 `json:"fcut,omitempty"`
	FRes     *float64 `json:"fres,omitempty"`
	PitchOfs *int     `json:"pitchofs,omitempty"`
	Color    *int     `json:"color,omitempty"`
	Group    *int     `json:"group,omitempty"`
	Repeats  *int     `json:"repeats,omitempty"`
	Slide    *bool    `json:"slide,omitempty"`
	Porta    *bool    `json:"porta,omitempty"`
	Muted    *bool    `json:"muted,omitempty"`
	Selected *bool    `json:"selected,omitempty"`
}

// NotesRequest is one run of the piano roll script.
type NotesRequest struct {
	ID       string  `json:"id"`
	Protocol int     `json:"protocol"`
	Expires  float64 `json:"expires"`
	Op       string  `json:"op"` // "read" or "change"
	// Expect are the notes that an edit is based on. The script compares them with
	// the open piano roll right before it changes anything.
	Expect []Note `json:"expect"`
	Clear  bool   `json:"clear,omitempty"`
	Remove []int  `json:"remove,omitempty"`
	Add    []Note `json:"add,omitempty"`
}

// NotesResult is the piano roll after the run.
type NotesResult struct {
	ID       string `json:"id"`
	Protocol int    `json:"protocol"`
	Error    string `json:"error"`
	Detail   string `json:"detail"`
	Changed  bool   `json:"changed"` // with an error: some notes may be changed already
	PPQ      int    `json:"ppq"`
	Notes    []Note `json:"notes"`
	Added    int    `json:"added"`
	Removed  int    `json:"removed"`
	Count    int    `json:"count"`
}

// how often Notes looks whether the user is still at the right piano roll
const watchEvery = 300 * time.Millisecond

// Notes leaves a request for the piano roll script and waits until the user has
// run it.
//
// FL Studio offers no function that starts such a script. It has a key that
// repeats the last one, but nobody can tell which one that was: it may be another
// script that changes notes. So the key is left to the user. waiting is called
// once; again tells whether ours has run before in this FL Studio, so that the
// key is likely to do.
//
// A piano roll script cannot see which channel and pattern it works on. guards
// describe the target for the other script, which is asked before, again and again
// while the request waits, and after it. If the user goes somewhere else, the
// request is taken back. Before and after, only a clear yes counts.
func (c *Client) Notes(ctx context.Context, dir string, r NotesRequest, guards []Guard, total time.Duration, waiting func(again bool)) (res *NotesResult, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	begin := time.Now()
	defer func() {
		if c.Observe != nil {
			c.Observe("notes_"+r.Op, len(r.Add), time.Since(begin), Code(err))
		}
	}()
	// A run can wait for the user, so another program is told soon that it must wait.
	unlock, err := lock(ctx, dir, 4*time.Second)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if err := c.confirm(ctx, guards); err != nil {
		return nil, err
	}
	Sweep(dir, takenFor)
	r.ID, r.Protocol = newID(), Protocol
	r.Expires = float64(time.Now().Add(total).UnixMilli())/1000 - 0.5
	if r.Expect == nil {
		r.Expect = []Note{}
	}
	data, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	req, answer := filepath.Join(dir, "notes_request.json"), filepath.Join(dir, "notes_response.json")
	os.Remove(answer) // an old one would tell nothing about this run
	if err := WriteFile(req, data); err != nil {
		return nil, &Error{"folder_not_writable", ""}
	}
	defer WriteFile(req, []byte("{}"))

	again := c.notesIn != "" && c.notesIn == c.project.Session
	c.notesIn = ""
	code := "notes_script_not_run"
	take := func() *NotesResult {
		var res NotesResult
		b, err := os.ReadFile(answer)
		if err != nil || json.Unmarshal(b, &res) != nil {
			return nil
		}
		if res.ID == "" && res.Error != "" {
			code = res.Error // the script ran but could not take the request
		}
		if res.ID != r.ID {
			return nil
		}
		return &res
	}
	if waiting != nil {
		waiting(again)
	}
	// finish checks an answer: whether it is one, and whether the target is still the same.
	finish := func(res *NotesResult, why error) (*NotesResult, error) {
		c.notesIn = c.project.Session
		change := r.Op != "read"
		if res.Error == "protocol" || res.Protocol != Protocol && (!change || res.Error != "") {
			return nil, errOutdated
		}
		if res.Protocol != Protocol { // it should have refused, so nobody knows what it did
			Mark(ctx, Unknown)
			return nil, errUnknown
		}
		if res.Error != "" {
			if change && res.Changed {
				Mark(ctx, Unknown)
				return nil, &Error{ErrCodeUnknown, "the edit stopped halfway (" + res.Detail + "); ask the user to undo it with Ctrl+Z in the piano roll"}
			}
			return nil, &Error{res.Error, res.Detail}
		}
		after, stop := Linger(ctx)
		defer stop()
		if !moved(why) {
			why = c.confirm(after, guards)
		}
		if why == nil {
			if change {
				Mark(ctx, Some)
			}
			return res, nil
		}
		if !change {
			return nil, why
		}
		Mark(ctx, Unknown)
		return nil, &Error{ErrCodeUnknown, "the notes were edited, but it is not certain that it was still the right piano roll; ask the user to look, and to undo it with Ctrl+Z in the piano roll if it is wrong"}
	}
	var why error // the reason for taking the request back
	end, next, done := begin.Add(total), time.Now().Add(watchEvery), ctx.Done()
	for {
		if res := take(); res != nil {
			return finish(res, why)
		}
		now := time.Now()
		if why != nil && now.After(end) { // the script has started on it and does not answer
			if r.Op == "read" {
				return nil, why
			}
			Mark(ctx, Unknown)
			return nil, errUnknown
		}
		if why == nil {
			switch {
			case ctx.Err() != nil:
				why = errCancelled
			case now.After(end):
				why = &Error{code, ""}
			case now.After(next):
				// If FL Studio is busy, for example with an open menu, that says nothing yet.
				if err := c.ask(ctx, guards); moved(err) {
					why = err
				}
				next = time.Now().Add(watchEvery)
			}
			if why != nil {
				if recall(dir, r.ID) {
					if res := take(); res != nil {
						return finish(res, why)
					}
					return nil, why
				}
				end, done = time.Now().Add(3*time.Second), nil
			}
		}
		select {
		case <-done:
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// moved tells whether an error means that the target is another one now.
func moved(err error) bool {
	switch Code(err) {
	case "target_changed", ErrCodeChanged, ErrCodeOther:
		return true
	}
	return false
}

// ask asks the script in FL Studio whether the target is still the same.
func (c *Client) ask(ctx context.Context, guards []Guard) error {
	short, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	r, err := c.exchange(short, request{Op: "run", Calls: []Call{C("ui.getVersion")}, Guards: guards})
	c.note(r)
	if Code(err) == ErrCodeCancelled && ctx.Err() == nil {
		return &Error{"no_answer", ""}
	}
	return err
}

// confirm is ask, but waits a little for a clear answer.
func (c *Client) confirm(ctx context.Context, guards []Guard) (err error) {
	for range 3 {
		if err = c.ask(ctx, guards); err == nil || moved(err) || ctx.Err() != nil {
			return err
		}
	}
	return err
}
