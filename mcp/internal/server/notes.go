package server

import (
	"context"
	"crypto/rand"
	"slices"
	"strconv"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yagofor/upstroke/mcp/internal/bridge"
)

func itoa(n int) string { return strconv.Itoa(n) }

// beatNote is a note as models handle it best: in beats.
type beatNote struct {
	Index    *int     `json:"index,omitempty" jsonschema:"only in results: the note's number for remove"`
	Note     int      `json:"note" jsonschema:"MIDI note, 60 is C5 in FL Studio"`
	Start    float64  `json:"start" jsonschema:"beats from the start of the pattern"`
	Length   float64  `json:"length" jsonschema:"beats"`
	Velocity *float64 `json:"velocity,omitempty" jsonschema:"0 to 1, 0.78 is normal"`
	Pan      *float64 `json:"pan,omitempty" jsonschema:"0 to 1, 0.5 is center"`
	Release  *float64 `json:"release,omitempty" jsonschema:"0 to 1"`
	FCut     *float64 `json:"mod_x,omitempty" jsonschema:"0 to 1, filter cutoff"`
	FRes     *float64 `json:"mod_y,omitempty" jsonschema:"0 to 1, filter resonance"`
	PitchOfs *int     `json:"fine_pitch,omitempty" jsonschema:"-120 to 120, in tens of cents"`
	Color    *int     `json:"color,omitempty" jsonschema:"0 to 15"`
	Group    *int     `json:"group,omitempty" jsonschema:"notes with the same number above 0 are grouped"`
	Repeats  *int     `json:"repeats,omitempty" jsonschema:"0 to 14"`
	Slide    *bool    `json:"slide,omitempty"`
	Porta    *bool    `json:"porta,omitempty"`
	Muted    *bool    `json:"muted,omitempty"`
}

type notesTarget struct {
	Channel int    `json:"channel"`
	NameNow string `json:"current_name" jsonschema:"the channel's name as last read"`
	Pattern int    `json:"pattern,omitempty" jsonschema:"leave out for the selected pattern"`
}

// roll is a piano roll that was opened and proved to be the one asked for.
type roll struct {
	rollKey
	ppq    int
	guards []bridge.Guard // hold as long as the user stays there
}

type rollKey struct {
	project          bridge.Project
	channel, pattern int
}

// rollRead is what one answer said about a piano roll. It never changes, so the
// numbers of its notes keep their meaning whatever others read meanwhile.
type rollRead struct {
	rollKey
	revision string
	notes    []bridge.Note
}

// openRoll shows the piano roll of one channel and pattern, and proves that
// both are the ones asked for.
func (s *Server) openRoll(ctx context.Context, t notesTarget) (*roll, error) {
	now, err := s.selectPattern(ctx, t.Pattern)
	if err != nil {
		return nil, err
	}
	name, rec := "", bridge.Result{}
	r := &roll{rollKey: rollKey{channel: t.Channel, pattern: now}}
	var b batch
	b.add(setStr(&name), "channels.getChannelName", t.Channel, true)
	b.add(func(r bridge.Result) { rec = r }, "channels.getRecEventId", t.Channel, true)
	b.add(setInt(&r.ppq), "general.getRecPPQ")
	if err := b.run(ctx, s.Bridge); err != nil {
		return nil, err
	}
	if name != t.NameNow {
		return nil, &bridge.Error{Code: "target_changed", Detail: "channel name"}
	}
	if !rec.Known() || r.ppq <= 0 {
		return nil, &bridge.Error{Code: "bad_answer", Detail: "piano roll target"}
	}
	const pianoRoll, editorPianoRoll = 0x4000, 1
	open := []bridge.Call{bridge.C("ui.openEventEditor", rec.Int()+pianoRoll, editorPianoRoll),
		bridge.C("ui.showWindow", 3), bridge.C("ui.setFocused", 3)}
	if err := s.control(ctx, open...); err != nil {
		return nil, err
	}
	// The piano roll follows the selected channel and pattern, so the channel has to be
	// the selected one. Whether opening its piano roll selects it is not documented.
	selected := bridge.C("channels.selectedChannel", true, 0, true) // counts like t.Channel
	there := func(r []bridge.Result) bool { return r[0].Known() && r[0].Int() == t.Channel }
	time.Sleep(60 * time.Millisecond) // the selection may follow a moment later
	at, err := s.settled(ctx, []bridge.Call{selected}, there)
	if err != nil {
		return nil, err
	}
	if !there(at) {
		// If this fails, the selection stays as it is, and that is what counts.
		s.control(ctx, append([]bridge.Call{bridge.C("channels.selectOneChannel", t.Channel, true)}, open...)...)
		if at, err = s.settled(ctx, []bridge.Call{selected}, there); err != nil {
			return nil, err
		}
	}
	if !there(at) {
		return nil, &bridge.Error{Code: "target_unknown", Detail: "FL Studio does not say that this channel is the selected one; nothing was changed; ask the user to click it in the channel rack, then try again"}
	}
	r.guards = []bridge.Guard{{Call: selected, Want: t.Channel}, channelGuard(t.Channel, name),
		{Call: bridge.C("patterns.patternNumber"), Want: r.pattern}}
	r.project = bridge.PinOf(ctx).Project
	return r, nil
}

// runNotes returns the notes after the run and their revision.
func (s *Server) runNotes(ctx context.Context, req *mcp.CallToolRequest, on *roll, r bridge.NotesRequest) (*bridge.NotesResult, string, error) {
	waiting := func(again bool) {
		code := "notes_script_needs_user"
		if again {
			code = "notes_script_press_again"
		}
		if s.Log != nil {
			s.Log.Info("waiting", "code", code)
		}
		if token := req.Params.GetProgressToken(); token != nil {
			req.Session.NotifyProgress(ctx, &mcp.ProgressNotificationParams{ProgressToken: token, Progress: 0, Total: 1,
				Message: code}) // the app shows its own words for these codes
		}
	}
	res, err := s.Bridge.Notes(ctx, s.NotesDir, r, on.guards, s.NotesWait, waiting)
	if err != nil {
		return nil, "", err
	}
	read := rollRead{on.rollKey, rand.Text()[:12], res.Notes}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rolls = append(s.rolls, read); len(s.rolls) > 50 {
		s.rolls = s.rolls[1:]
	}
	return res, read.revision, nil
}

func fromTicks(list []bridge.Note, ppq int) []beatNote {
	out := make([]beatNote, len(list))
	for i, n := range list {
		beats := func(t int) float64 { return float64(t) / float64(ppq) }
		out[i] = beatNote{Index: &i, Note: n.Number, Start: beats(n.Time), Length: beats(n.Length), Velocity: n.Velocity,
			Pan: n.Pan, Release: n.Release, FCut: n.FCut, FRes: n.FRes, PitchOfs: n.PitchOfs, Color: n.Color, Group: n.Group, Repeats: n.Repeats,
			Slide: n.Slide, Porta: n.Porta, Muted: n.Muted}
	}
	return out
}

func toTicks(list []beatNote, ppq int) ([]bridge.Note, error) {
	out := make([]bridge.Note, len(list))
	for i, n := range list {
		for _, c := range []struct {
			name      string
			v         float64
			low, high float64
		}{{"note", float64(n.Note), 0, 131}, {"start", n.Start, 0, 1e5}, {"length", n.Length, 0, 1e5}} {
			if err := inRange(c.name, c.v, c.low, c.high); err != nil {
				return nil, err
			}
		}
		t := func(b float64) int { return int(b*float64(ppq) + 0.5) }
		out[i] = bridge.Note{Number: n.Note, Time: t(n.Start), Length: t(n.Length), Velocity: n.Velocity, Pan: n.Pan,
			Release: n.Release, FCut: n.FCut, FRes: n.FRes, PitchOfs: n.PitchOfs, Color: n.Color, Group: n.Group, Repeats: n.Repeats,
			Slide: n.Slide, Porta: n.Porta, Muted: n.Muted}
	}
	return out, nil
}

func (s *Server) addNotes() {
	const run = "The user has to run our script once for every call, within 40 seconds, so tell them before: in the piano roll's own window click the wrench (Tools), not the TOOLS menu at the top of FL Studio, then Scripts, Upstroke, Upstroke. Ctrl+Alt+Y repeats the last script, which is enough if that was ours."
	tool(s, readOnly, true, "notes_read", "Read notes",
		"The notes of a channel in the piano roll. It opens that piano roll in FL Studio. "+run,
		func(ctx context.Context, req *mcp.CallToolRequest, in notesTarget) (any, error) {
			on, err := s.openRoll(ctx, in)
			if err != nil {
				return nil, err
			}
			r, revision, err := s.runNotes(ctx, req, on, bridge.NotesRequest{Op: "read"})
			if err != nil {
				return nil, err
			}
			return map[string]any{"channel": in.Channel, "pattern": on.pattern, "revision": revision, "count": len(r.Notes), "notes": fromTicks(r.Notes, on.ppq)}, nil
		})

	type write struct {
		notesTarget
		Revision string     `json:"revision" jsonschema:"from the notes_read or notes_write whose notes this edit is based on"`
		Remove   []int      `json:"remove,omitempty" jsonschema:"indexes of notes in that revision"`
		Clear    bool       `json:"clear,omitempty" jsonschema:"remove all notes first"`
		Add      []beatNote `json:"add,omitempty" jsonschema:"up to 1000 notes"`
	}
	tool(s, destructive, false, "notes_write", "Edit notes",
		"Add and remove piano roll notes of a channel. Call notes_read first and give its revision; the edit is refused if the notes are no longer the ones of that revision. To change a note, remove it and add the new one with all its other values. FL Studio's undo (Ctrl+Z in the piano roll) takes the whole edit back, change_revert does not. "+run,
		func(ctx context.Context, req *mcp.CallToolRequest, in write) (any, error) {
			if len(in.Add) > 1000 || len(in.Add)+len(in.Remove) == 0 && !in.Clear {
				return nil, bad("give notes to add or remove, up to 1000")
			}
			s.mu.Lock()
			i := slices.IndexFunc(s.rolls, func(r rollRead) bool { return r.revision == in.Revision })
			var known rollRead
			if i >= 0 {
				known = s.rolls[i]
			}
			s.mu.Unlock()
			if i < 0 {
				return nil, &bridge.Error{Code: "target_changed", Detail: "this revision is not known; read the notes with notes_read first"}
			}
			on, err := s.openRoll(ctx, in.notesTarget)
			if err != nil {
				return nil, err
			}
			if known.rollKey != on.rollKey {
				return nil, &bridge.Error{Code: "target_changed", Detail: "this revision belongs to another channel, pattern or project; read this one with notes_read"}
			}
			add, err := toTicks(in.Add, on.ppq)
			if err != nil {
				return nil, err
			}
			r, revision, err := s.runNotes(ctx, req, on, bridge.NotesRequest{Op: "change", Expect: known.notes, Clear: in.Clear, Remove: in.Remove, Add: add})
			if err != nil {
				return nil, err
			}
			out := map[string]any{"channel": in.Channel, "pattern": on.pattern, "revision": revision, "added": r.Added, "removed": r.Removed,
				"count": len(r.Notes), "notes": fromTicks(r.Notes, on.ppq), "can_revert": false}
			if len(known.notes) == 0 {
				out["check"] = "The piano roll was empty before, and empty ones look alike to a script. Ask the user to look whether the notes are in the right channel and pattern."
			}
			return out, nil
		})
}
