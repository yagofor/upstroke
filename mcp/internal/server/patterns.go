package server

import (
	"cmp"
	"context"
	"math"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yagofor/upstroke/mcp/internal/bridge"
)

func channelGuard(n int, name string) bridge.Guard {
	return bridge.Guard{Call: bridge.C("channels.getChannelName", n, true), Want: name}
}

type channelSet struct {
	Channel int      `json:"channel"`
	NameNow string   `json:"current_name" jsonschema:"the channel's name as last read"`
	Name    *string  `json:"name,omitempty"`
	Color   *string  `json:"color,omitempty" jsonschema:"#RRGGBB"`
	Volume  *float64 `json:"volume,omitempty" jsonschema:"0 to 1, FL Studio's default is about 0.78"`
	Pan     *float64 `json:"pan,omitempty" jsonschema:"-1 left to 1 right"`
	Track   *int     `json:"mixer_track,omitempty" jsonschema:"send the channel to this mixer track"`
	Muted   *bool    `json:"muted,omitempty"`
}

// The step sequencer's per-step values, in FL Studio's numbering.
var stepParams = []struct {
	name string
	id   int
	top  float64
}{{"note", 0, 131}, {"velocity", 1, 127}, {"release", 2, 127}, {"fine_pitch", 3, 240}, {"pan", 4, 128}, {"shift", 7, 240}}

func (s *Server) addPatterns() {
	tool(s, edit, true, "channel_set", "Adjust a channel",
		"Change a channel rack channel: name, color, level, pan, mute or its mixer track.",
		func(ctx context.Context, _ *mcp.CallToolRequest, in channelSet) (any, error) {
			at := []any{in.Channel}
			var st []step
			if in.Name != nil {
				if err := okName(*in.Name); err != nil {
					return nil, err
				}
				st = append(st, step{what: "name", read: bridge.C("channels.getChannelName", in.Channel, true),
					write: bridge.C("channels.setChannelName", in.Channel, *in.Name, true),
					back: func(o bridge.Result) bridge.Call {
						return bridge.C("channels.setChannelName", in.Channel, o.Value, true)
					}})
			}
			num := func(what, get, set string, getArgs []any, v any, extra ...any) {
				args := func(x any) []any { return append([]any{in.Channel, x}, extra...) }
				st = append(st, step{what: what, read: bridge.C(get, getArgs...), write: bridge.C(set, args(v)...),
					back: func(o bridge.Result) bridge.Call { return bridge.C(set, args(o.Value)...) }})
			}
			if in.Color != nil {
				c, err := parseColor(*in.Color)
				if err != nil {
					return nil, err
				}
				num("color", "channels.getChannelColor", "channels.setChannelColor", append(at, true), c, true)
			}
			if in.Volume != nil {
				if err := inRange("volume", *in.Volume, 0, 1); err != nil {
					return nil, err
				}
				num("volume", "channels.getChannelVolume", "channels.setChannelVolume", append(at, false, true), *in.Volume, 0, true)
			}
			if in.Pan != nil {
				if err := inRange("pan", *in.Pan, -1, 1); err != nil {
					return nil, err
				}
				num("pan", "channels.getChannelPan", "channels.setChannelPan", append(at, true), *in.Pan, 0, true)
			}
			if in.Track != nil {
				if err := inRange("mixer_track", float64(*in.Track), 0, 999); err != nil {
					return nil, err
				}
				num("mixer_track", "channels.getTargetFxTrack", "channels.setTargetFxTrack", append(at, true), *in.Track, true)
			}
			if in.Muted != nil {
				set := func(v bool) bridge.Call { return bridge.C("channels.muteChannel", in.Channel, b2i(v), true) }
				st = append(st, step{what: "muted", read: bridge.C("channels.isChannelMuted", in.Channel, true),
					write: set(*in.Muted), back: func(o bridge.Result) bridge.Call { return set(o.Bool()) }})
			}
			out, err := s.apply(ctx, "channel", undoKnob, []bridge.Guard{channelGuard(in.Channel, in.NameNow)}, st)
			if err == nil && in.Name != nil {
				s.renamed(out.Change, bridge.C("channels.getChannelName", in.Channel, true), *in.Name)
			}
			return out, err
		})

	type stepsRead struct {
		Channel int `json:"channel"`
		Pattern int `json:"pattern,omitempty" jsonschema:"leave out for the selected pattern"`
		Steps   int `json:"steps,omitempty" jsonschema:"how many, normally 16, up to 128"`
	}
	type gridStep struct {
		Step   int            `json:"step"`
		Values map[string]any `json:"values,omitempty"`
	}
	tool(s, readOnly, true, "steps_read", "Read steps",
		"The step sequencer steps that are on for a channel, with note and velocity. Notes drawn in the piano roll do not appear here; use notes_read.",
		func(ctx context.Context, _ *mcp.CallToolRequest, in stepsRead) (any, error) {
			if in.Steps == 0 {
				in.Steps = 16
			}
			if in.Steps < 1 || in.Steps > 128 {
				return nil, bad("steps is 1 to 128")
			}
			now, err := s.selectPattern(ctx, in.Pattern)
			if err != nil {
				return nil, err
			}
			on := []*gridStep{}
			var b batch
			for i := range in.Steps {
				b.add(func(r bridge.Result) {
					if r.Bool() {
						on = append(on, &gridStep{Step: i + 1, Values: map[string]any{}})
					}
				}, "channels.getGridBit", in.Channel, i, true)
			}
			if err := b.run(ctx, s.Bridge); err != nil {
				return nil, err
			}
			for _, g := range on {
				for _, p := range stepParams {
					b.add(func(r bridge.Result) { g.Values[p.name] = plain(r) },
						"channels.getCurrentStepParam", in.Channel, g.Step-1, p.id, true)
				}
			}
			end := 0
			b.add(setInt(&end), "patterns.patternNumber")
			if err := b.run(ctx, s.Bridge); err != nil {
				return nil, err
			}
			if end != now {
				return nil, &bridge.Error{Code: "target_changed", Detail: "another pattern was selected meanwhile"}
			}
			return map[string]any{"channel": in.Channel, "pattern": now, "steps_on": on}, nil
		})

	type stepSet struct {
		Step      int      `json:"step" jsonschema:"from 1"`
		On        bool     `json:"on"`
		Note      *float64 `json:"note,omitempty" jsonschema:"MIDI note, 60 is C5 in FL Studio"`
		Velocity  *float64 `json:"velocity,omitempty" jsonschema:"0 to 127, 100 is normal"`
		Release   *float64 `json:"release,omitempty" jsonschema:"0 to 127"`
		FinePitch *float64 `json:"fine_pitch,omitempty" jsonschema:"0 to 240, 120 is none"`
		Pan       *float64 `json:"pan,omitempty" jsonschema:"0 to 128, 64 is center"`
		Shift     *float64 `json:"shift,omitempty" jsonschema:"delay in ticks"`
	}
	type stepsWrite struct {
		Channel int       `json:"channel"`
		NameNow string    `json:"current_name" jsonschema:"the channel's name as last read"`
		Pattern int       `json:"pattern" jsonschema:"the pattern's number, as last read"`
		Steps   []stepSet `json:"steps" jsonschema:"up to 64 steps; steps you leave out stay as they are"`
	}
	tool(s, destructive, true, "steps_write", "Write steps",
		"Turn step sequencer steps on or off for a channel and set their note, velocity and so on. Good for drums and simple lines. If the channel has piano roll notes in this pattern, FL Studio may replace them, so use notes_write there or pattern_clone first. FL Studio's undo (Ctrl+Alt+Z) takes the edit back, change_revert does not.",
		func(ctx context.Context, _ *mcp.CallToolRequest, in stepsWrite) (any, error) {
			if len(in.Steps) == 0 || len(in.Steps) > 64 {
				return nil, bad("1 to 64 steps")
			}
			if in.Pattern == 0 { // the selected one may be another by the time the user has agreed
				return nil, bad("give the pattern's number")
			}
			now, err := s.selectPattern(ctx, in.Pattern)
			if err != nil {
				return nil, err
			}
			// Nothing here can be put back: FL Studio shows no program all that a step
			// holds, nor the piano roll notes that a step may replace.
			var st []step
			for _, g := range in.Steps {
				if g.Step < 1 || g.Step > 512 {
					return nil, bad("step %d", g.Step)
				}
				i := g.Step - 1
				set := func(v bool) bridge.Call { return bridge.C("channels.setGridBit", in.Channel, i, b2i(v), true) }
				label := "step " + itoa(g.Step)
				st = append(st, step{what: label, read: bridge.C("channels.getGridBit", in.Channel, i, true), write: set(g.On)})
				for k, v := range []*float64{g.Note, g.Velocity, g.Release, g.FinePitch, g.Pan, g.Shift} {
					if v == nil || !g.On {
						continue
					}
					p := stepParams[k]
					if err := cmp.Or(inRange(p.name, *v, 0, p.top), whole(p.name, *v)); err != nil {
						return nil, err
					}
					st = append(st, step{what: label + " " + p.name, read: bridge.C("channels.getCurrentStepParam", in.Channel, i, p.id, true),
						write: bridge.C("channels.setStepParameterByIndex", in.Channel, now, i, p.id, int(*v), true)})
				}
			}
			return s.apply(ctx, "steps", undoSteps, []bridge.Guard{channelGuard(in.Channel, in.NameNow),
				{Call: bridge.C("patterns.patternNumber"), Want: now}}, st)
		})

	type patternEdit struct {
		Pattern int      `json:"pattern"`
		NameNow string   `json:"current_name" jsonschema:"the pattern's name as last read"`
		Name    *string  `json:"name,omitempty"`
		Color   *string  `json:"color,omitempty" jsonschema:"#RRGGBB"`
		Beats   *float64 `json:"beats,omitempty" jsonschema:"length in whole beats, 1 to 4096"`
	}
	tool(s, edit, true, "pattern_set", "Adjust a pattern", "Rename or color a pattern, or set its length.",
		func(ctx context.Context, _ *mcp.CallToolRequest, in patternEdit) (any, error) {
			at := []any{in.Pattern}
			var st []step
			if in.Name != nil {
				if err := okName(*in.Name); err != nil {
					return nil, err
				}
				st = append(st, value("name", "patterns.getPatternName", "patterns.setPatternName", at, *in.Name))
			}
			if in.Color != nil {
				c, err := parseColor(*in.Color)
				if err != nil {
					return nil, err
				}
				st = append(st, value("color", "patterns.getPatternColor", "patterns.setPatternColor", at, c))
			}
			if in.Beats != nil {
				if err := cmp.Or(inRange("beats", *in.Beats, 1, 4096), whole("beats", *in.Beats)); err != nil {
					return nil, err
				}
				st = append(st, value("beats", "patterns.getPatternLength", "patterns.setPatternLength", at, int(*in.Beats)))
			}
			name := bridge.C("patterns.getPatternName", in.Pattern)
			out, err := s.apply(ctx, "pattern", undoSteps, []bridge.Guard{{Call: name, Want: in.NameNow}}, st)
			if err == nil && in.Name != nil {
				s.renamed(out.Change, name, *in.Name)
			}
			return out, err
		})

	type clone struct {
		Pattern int    `json:"pattern"`
		NameNow string `json:"current_name" jsonschema:"the pattern's name as last read"`
	}
	tool(s, edit, false, "pattern_clone", "Copy a pattern",
		"Make a copy of a pattern, for example before changing its notes. FL Studio's undo removes the copy.",
		func(ctx context.Context, _ *mcp.CallToolRequest, in clone) (any, error) {
			if _, err := s.apply(ctx, "clone pattern", undoSteps, []bridge.Guard{{Call: bridge.C("patterns.getPatternName", in.Pattern), Want: in.NameNow}},
				[]step{{what: "patterns", read: bridge.C("patterns.patternCount"), write: bridge.C("patterns.clonePattern", in.Pattern)}}); err != nil {
				return nil, err
			}
			later, stop := bridge.Linger(ctx)
			defer stop()
			p, err := s.patternList(later)
			if err != nil { // the copy is there, so this is not an error: the model would make another one
				return map[string]any{"next": "The copy was made, but the list of patterns could not be read. Read project_overview."}, nil
			}
			return map[string]any{"patterns": p}, nil
		})

	type playlistRead struct{}
	type lane struct {
		Track int    `json:"track"`
		Name  string `json:"name"`
		Color string `json:"color"`
		Muted bool   `json:"muted"`
		Solo  bool   `json:"solo"`
	}
	tool(s, readOnly, true, "playlist_tracks_read", "Read playlist tracks",
		"Names, colors and mute state of the playlist tracks that were changed from their defaults. FL Studio does not show clips to other programs; project_file_read lists them from a saved file.",
		func(ctx context.Context, _ *mcp.CallToolRequest, _ playlistRead) (any, error) {
			n := 0
			var b batch
			b.add(setInt(&n), "playlist.trackCount")
			if err := b.run(ctx, s.Bridge); err != nil {
				return nil, err
			}
			all := make([]lane, min(max(n, 0), 500))
			for i := range all {
				l := &all[i]
				l.Track = i + 1
				b.add(setStr(&l.Name), "playlist.getTrackName", i+1)
				b.add(setColor(&l.Color), "playlist.getTrackColor", i+1)
				b.add(setBool(&l.Muted), "playlist.isTrackMuted", i+1)
				b.add(setBool(&l.Solo), "playlist.isTrackSolo", i+1)
			}
			if err := b.run(ctx, s.Bridge); err != nil {
				return nil, err
			}
			out := []lane{}
			for _, l := range all {
				if l.Name != "Track "+itoa(l.Track) || l.Muted || l.Solo {
					out = append(out, l)
				}
			}
			return map[string]any{"track_count": n, "tracks": out}, nil
		})

	type playlistSet struct {
		Track   int     `json:"track" jsonschema:"from 1"`
		NameNow string  `json:"current_name"`
		Name    *string `json:"name,omitempty"`
		Color   *string `json:"color,omitempty" jsonschema:"#RRGGBB"`
		Muted   *bool   `json:"muted,omitempty"`
		Solo    *bool   `json:"solo,omitempty"`
	}
	tool(s, edit, true, "playlist_track_set", "Adjust a playlist track", "Name, color, mute or solo a playlist track.",
		func(ctx context.Context, _ *mcp.CallToolRequest, in playlistSet) (any, error) {
			at := []any{in.Track}
			var st []step
			if in.Name != nil {
				if err := okName(*in.Name); err != nil {
					return nil, err
				}
				st = append(st, value("name", "playlist.getTrackName", "playlist.setTrackName", at, *in.Name))
			}
			if in.Color != nil {
				c, err := parseColor(*in.Color)
				if err != nil {
					return nil, err
				}
				st = append(st, value("color", "playlist.getTrackColor", "playlist.setTrackColor", at, c))
			}
			if in.Muted != nil {
				st = append(st, flag("muted", "playlist.isTrackMuted", "playlist.muteTrack", at, *in.Muted))
			}
			if in.Solo != nil {
				st = append(st, flag("solo", "playlist.isTrackSolo", "playlist.soloTrack", at, *in.Solo))
			}
			name := bridge.C("playlist.getTrackName", in.Track)
			out, err := s.apply(ctx, "playlist track", undoPlaylist, []bridge.Guard{{Call: name, Want: in.NameNow}}, st)
			if err == nil && in.Name != nil {
				s.renamed(out.Change, name, *in.Name)
			}
			return out, err
		})

	type marker struct {
		Beat float64 `json:"beat" jsonschema:"position in beats from the start"`
		Name string  `json:"name"`
	}
	tool(s, edit, false, "marker_add", "Add a marker",
		"Add a named time marker to the playlist. FL Studio's undo removes it.",
		func(ctx context.Context, _ *mcp.CallToolRequest, in marker) (any, error) {
			if err := okName(in.Name); err != nil {
				return nil, err
			}
			if err := inRange("beat", in.Beat, 0, 1e6); err != nil {
				return nil, err
			}
			st, err := s.status(ctx)
			if err != nil {
				return nil, err
			}
			return s.apply(ctx, "marker", undoPlaylist, nil, []step{{what: "marker", read: bridge.C("general.getUndoHistoryCount"),
				write: bridge.C("arrangement.addAutoTimeMarker", int(math.Round(in.Beat*float64(st.PPQ))), in.Name)}})
		})
}

// selectPattern makes a pattern the current one, or keeps the selection if n is 0.
// It returns the pattern that FL Studio then says is selected.
func (s *Server) selectPattern(ctx context.Context, n int) (int, error) {
	if n < 0 || n > 999 {
		return 0, bad("pattern %d", n)
	}
	if n != 0 {
		if err := s.control(ctx, bridge.C("patterns.jumpToPattern", n)); err != nil {
			return 0, err
		}
	}
	selected := func(r []bridge.Result) bool { return r[0].Known() && r[0].Int() > 0 && (n == 0 || r[0].Int() == n) }
	for range 4 { // about a second
		r, err := s.settled(ctx, []bridge.Call{bridge.C("patterns.patternNumber")}, selected)
		if err != nil {
			return 0, err
		}
		if selected(r) {
			return r[0].Int(), nil
		}
	}
	return 0, &bridge.Error{Code: "target_unknown", Detail: "FL Studio does not say that this pattern is selected; nothing was changed"}
}
