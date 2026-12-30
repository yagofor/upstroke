package server

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yagofor/upstroke/mcp/internal/bridge"
	"github.com/yagofor/upstroke/mcp/internal/flp"
)

// Check is one line of a self test. It names what was tried and how it went,
// never what is in the project.
type Check struct {
	Name string  `json:"name"`
	OK   bool    `json:"ok"`
	Code string  `json:"code,omitempty"`
	MS   int64   `json:"ms"`
	Was  float64 `json:"value,omitempty"` // a measured number, where one helps
}

// SelfTest is the result of trying the tools against a real FL Studio.
type SelfTest struct {
	Checks   []Check    `json:"checks"`
	Complete bool       `json:"complete"` // it ran to its end; single checks may have failed
	Restored bool       `json:"restored"` // every value that was changed is back
	File     *flp.Shape `json:"file,omitempty"`
	FileCode string     `json:"file_code,omitempty"`
}

type m = map[string]any

// tester calls the tools through the same door the models use, and notes how it went.
type tester struct {
	ctx   context.Context
	c     *mcp.ClientSession
	lines *[]Check
	token string // the project the test is for, once it is known

	applied string // what the last call did, if its answer was an error
	close   func()
}

func (s *Server) tester(ctx context.Context, lines *[]Check) (*tester, error) {
	a, b := mcp.NewInMemoryTransports()
	ctx, cancel := context.WithCancel(ctx)
	go s.Run(ctx, a)
	c, err := mcp.NewClient(&mcp.Implementation{Name: "selftest", Version: s.Version}, nil).Connect(ctx, b, nil)
	if err != nil {
		cancel()
		return nil, err
	}
	return &tester{ctx: ctx, c: c, lines: lines, close: func() { c.Close(); cancel() }}, nil
}

func (x *tester) call(tool string, args m) (m, string) {
	p := &mcp.CallToolParams{Name: tool, Arguments: args}
	if x.token != "" {
		p.Meta = mcp.Meta{projectMeta: x.token}
	}
	r, err := x.c.CallTool(x.ctx, p)
	x.applied = bridge.Unknown
	if err != nil {
		return nil, "protocol"
	}
	text := r.Content[0].(*mcp.TextContent).Text
	if r.IsError {
		x.applied, _ = r.Meta[appliedMeta].(string)
		// Only the code; the rest of the message can quote the project.
		word, _, _ := strings.Cut(text, ":")
		if strings.ContainsAny(word, " \"") || len(word) > 40 {
			word = "other"
		}
		return nil, word
	}
	var v m
	if json.Unmarshal([]byte(text), &v) != nil {
		return nil, "bad_answer"
	}
	return v, ""
}

func (x *tester) try(name, tool string, args m) m {
	begin := time.Now()
	v, code := x.call(tool, args)
	*x.lines = append(*x.lines, Check{Name: name, OK: code == "", Code: code, MS: time.Since(begin).Milliseconds()})
	return v
}

// RunSelfTest tries every kind of access through the same door the models use.
// It changes a few values and puts each back at once. It refuses to start unless
// FL Studio says that the open project is saved, so that closing FL Studio without
// saving is always a way out. A value that cannot be put back is not changed, and
// the test ends as soon as it is not certain that everything is back, or if another
// project is opened. The check of the notes waits for a step by the user. A project file is only looked at if the
// user picked one.
func (s *Server) RunSelfTest(ctx context.Context, file string, notes bool) (*SelfTest, error) {
	s = New(s.Options) // with a history of its own
	s.strict = true
	out := &SelfTest{Restored: true}
	x, err := s.tester(ctx, &out.Checks)
	if err != nil {
		return nil, err
	}
	defer x.close()
	stopped := false
	stop := func() { out.Restored, stopped = false, true }
	try := func(name, tool string, args m) m {
		if stopped {
			return nil
		}
		v := x.try(name, tool, args)
		switch out.Checks[len(out.Checks)-1].Code {
		case bridge.ErrCodeOther, bridge.ErrCodeOutdated, bridge.ErrCodeBusy, bridge.ErrCodeCancelled, "no_answer", "protocol":
			stopped = true // nothing was changed by this one, and nothing may be from now on
		}
		return v
	}
	last := func() *Check { return &out.Checks[len(out.Checks)-1] }
	str := func(v any) string { t, _ := v.(string); return t }
	if file != "" {
		if raw, err := os.ReadFile(file); err != nil {
			out.FileCode = "file_not_readable"
		} else if f, err := flp.Parse(raw); err != nil {
			out.FileCode = flp.Code(err)
		} else {
			d := f.Describe()
			out.File = &d
		}
	}

	st := try("status", "status", nil)
	if st == nil {
		return out, nil
	}
	if unsaved, known := st["unsaved_changes"].(bool); !known {
		return nil, &bridge.Error{Code: "bad_answer", Detail: "FL Studio does not say whether the project is saved"}
	} else if unsaved {
		return nil, &bridge.Error{Code: "save_first"}
	}
	project, ok := bridge.ParseProject(str(st["project_token"]))
	if !ok {
		return nil, &bridge.Error{Code: "bad_answer", Detail: "project token"}
	}
	x.token = project.String() // from here on every call is for the project that is saved
	bound := bridge.WithPin(ctx, &bridge.Pin{Project: project, Set: true, Code: bridge.ErrCodeOther})
	view := try("overview", "project_overview", nil)
	if view == nil {
		return out, nil
	}
	history := func() int {
		r, err := s.Bridge.Read(bound, []bridge.Call{bridge.C("general.getUndoHistoryCount")})
		if err != nil {
			return 0
		}
		return r[0].Int()
	}

	// change makes one change, checks that the value read back is the one asked
	// for, and reverts it.
	change := func(name, tool, what string, want any, args m) {
		if stopped {
			return
		}
		before := history()
		v := try(name, tool, args)
		line := last()
		if v == nil {
			if x.applied != bridge.None {
				stop()
			}
			return
		}
		line.Was = float64(history() - before) // did FL Studio add an undo point?
		if missing, _ := v["not_applied"].([]any); len(missing) > 0 {
			line.OK, line.Code = false, "partly_applied"
		}
		values, _ := v["values"].([]any)
		for _, x := range values {
			x := x.(m)
			if got, isNum := x["after"].(float64); x["what"] == what && isNum {
				if w, ok := want.(float64); ok && (got-w > 0.02 || w-got > 0.02) {
					line.OK, line.Code, line.Was = false, "value_differs", got
				}
			}
		}
		code := "cannot_revert"
		if v["can_revert"] == true {
			_, code = x.call("change_revert", m{"change": v["change"]})
		}
		if code != "" {
			stop()
			out.Checks = append(out.Checks, Check{Name: name + "_revert", Code: code})
		}
	}

	// A track near the end is rarely in use.
	n, _ := view["mixer_track_count"].(float64)
	spare := max(1, int(n)-3)
	mix := try("mixer_read", "mixer_read", m{"tracks": []int{0, spare}})
	t, _ := mix["tracks"].([]any)
	if len(t) == 2 {
		name := str(t[1].(m)["name"])
		change("mixer_volume", "mixer_set", "volume", 0.5, m{"track": spare, "current_name": name, "volume": 0.5})
		change("mixer_volume_db", "mixer_set", "volume", volumeFromDB(-6), m{"track": spare, "current_name": name, "volume_db": -6})
		change("mixer_pan", "mixer_set", "pan", 0.5, m{"track": spare, "current_name": name, "pan": 0.5})
		change("mixer_separation", "mixer_set", "stereo_separation", 0.25, m{"track": spare, "current_name": name, "stereo_separation": 0.25})
		change("mixer_name", "mixer_set", "", nil, m{"track": spare, "current_name": name, "name": "Upstroke test", "color": "#3FA9F5"})
		change("mixer_mute", "mixer_set", "", nil, m{"track": spare, "current_name": name, "muted": true})
		change("mixer_solo", "mixer_set", "", nil, m{"track": spare, "current_name": name, "solo": true})
		change("mixer_switches", "mixer_set", "", nil, m{"track": spare, "current_name": name, "polarity_reversed": true, "channels_swapped": true, "effects_on": false})
		change("mixer_route", "mixer_route", "level", 0.4, m{"track": spare, "current_name": name, "to": spare + 1, "on": true, "level": 0.4})
		change("mixer_eq", "mixer_eq", "gain", 0.6, m{"track": spare, "current_name": name, "band": 1, "gain": 0.6})
	}
	// Any effect that is there already: its first parameter, mix and switch.
	rows, _ := view["mixer"].([]any)
	for _, r := range rows {
		effects, _ := r.(m)["effects"].([]any)
		if len(effects) == 0 {
			continue
		}
		e := effects[0].(m)
		at := m{"track": r.(m)["track"], "slot": e["slot"]}
		change("effect_mix", "effect_set", "mix", 0.5, m{"track": at["track"], "slot": at["slot"], "plugin": e["plugin"], "mix": 0.5})
		change("effect_switch", "effect_set", "", nil, m{"track": at["track"], "slot": at["slot"], "plugin": e["plugin"], "enabled": false})
		p := try("plugin_read", "plugin_read", m{"track": at["track"], "slot": at["slot"], "limit": 1})
		if list, _ := p["parameters"].([]any); len(list) == 1 {
			q := list[0].(m)
			change("plugin_set", "plugin_set", str(q["name"]), 0.5, m{"track": at["track"], "slot": at["slot"], "plugin": e["plugin"],
				"parameters": []m{{"param": q["param"], "name": q["name"], "value": 0.5}}})
		}
		break
	}
	if bpm, ok := st["tempo"].(float64); ok {
		change("tempo", "tempo_set", "tempo", bpm+1, m{"bpm": bpm + 1})
	}
	chans, _ := view["channels"].([]any)
	if len(chans) > 0 {
		ch := chans[0].(m)
		change("channel_volume", "channel_set", "volume", 0.6, m{"channel": ch["channel"], "current_name": ch["name"], "volume": 0.6})
		change("channel_track", "channel_set", "mixer_track", float64(spare), m{"channel": ch["channel"], "current_name": ch["name"], "mixer_track": spare})
		try("steps_read", "steps_read", m{"channel": ch["channel"]})
		if notes {
			try("notes_by_user", "notes_read", m{"channel": ch["channel"], "current_name": ch["name"]})
		}
	}
	try("playlist_read", "playlist_tracks_read", nil)
	lane, _ := s.Bridge.Read(bound, []bridge.Call{bridge.C("playlist.getTrackName", 499)})
	if !stopped && len(lane) == 1 && lane[0].OK() {
		change("playlist_track", "playlist_track_set", "", nil, m{"track": 499, "current_name": lane[0].Str(), "name": "Upstroke test"})
	}
	try("window", "window_show", m{"window": "mixer"})
	out.Complete = !stopped && len(t) == 2
	return out, nil
}
