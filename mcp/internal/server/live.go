package server

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yagofor/upstroke/mcp/internal/bridge"
)

// Undo groups of FL Studio's history.
const (
	undoSteps    = 1 << 1
	undoPlaylist = 1 << 2
	undoKnob     = 1 << 5
)

type none struct{}

// batch collects reads and hands each result to its receiver.
type batch struct {
	calls []bridge.Call
	then  []func(bridge.Result)
}

func (b *batch) add(then func(bridge.Result), fn string, args ...any) {
	b.calls = append(b.calls, bridge.C(fn, args...))
	b.then = append(b.then, then)
}

func (b *batch) run(ctx context.Context, c *bridge.Client) error {
	r, err := c.Read(ctx, b.calls)
	if err != nil {
		return err
	}
	for i, f := range b.then {
		f(r[i])
	}
	b.calls, b.then = nil, nil
	return nil
}

func setInt(p *int) func(bridge.Result)      { return func(r bridge.Result) { *p = r.Int() } }
func setStr(p *string) func(bridge.Result)   { return func(r bridge.Result) { *p = r.Str() } }
func setBool(p *bool) func(bridge.Result)    { return func(r bridge.Result) { *p = r.Bool() } }
func setColor(p *string) func(bridge.Result) { return func(r bridge.Result) { *p = color(r) } }
func setNum(p *float64) func(bridge.Result) {
	return func(r bridge.Result) {
		if f, ok := plain(r).(float64); ok {
			*p = f
		}
	}
}

type effect struct {
	Slot    int      `json:"slot"`
	Plugin  string   `json:"plugin"`
	Name    string   `json:"name,omitempty"`
	Enabled *bool    `json:"enabled,omitempty"`
	Mix     *float64 `json:"mix,omitempty"`
}

type send struct {
	To    int     `json:"to"`
	Level float64 `json:"level"`
}

type band struct {
	Band      int     `json:"band"`
	Gain      float64 `json:"gain"`
	Frequency float64 `json:"frequency"`
	Width     float64 `json:"width"`
}

type track struct {
	Track      int      `json:"track"`
	Name       string   `json:"name"`
	Color      string   `json:"color,omitempty"`
	Volume     float64  `json:"volume"`
	VolumeDB   float64  `json:"volume_db"`
	Pan        float64  `json:"pan"`
	Separation float64  `json:"stereo_separation"`
	Muted      bool     `json:"muted"`
	Solo       bool     `json:"solo"`
	Armed      bool     `json:"armed"`
	EffectsOn  bool     `json:"effects_on"`
	Polarity   bool     `json:"polarity_reversed"`
	Swapped    bool     `json:"channels_swapped"`
	Effects    []effect `json:"effects"`
	Sends      []send   `json:"sends"`
	EQ         []band   `json:"eq,omitempty"`
}

type shape struct{ tracks, slots, api int }

func (s *Server) shape(ctx context.Context) (shape, error) {
	sh := shape{}
	slots := bridge.Result{}
	var b batch
	b.add(setInt(&sh.tracks), "mixer.trackCount")
	b.add(func(r bridge.Result) { slots = r }, "mixer.getSlotCount", 0)
	b.add(setInt(&sh.api), "general.getVersion")
	if err := b.run(ctx, s.Bridge); err != nil {
		return sh, err
	}
	sh.slots = 10 // before FL Studio 26.2 every track had ten slots
	if slots.OK() && slots.Int() > 0 && slots.Int() <= 100 {
		sh.slots = slots.Int()
	}
	if sh.tracks < 1 || sh.tracks > 1000 {
		return sh, &bridge.Error{Code: "bad_answer", Detail: "mixer size"}
	}
	return sh, nil
}

// effects fills in the plugins of the given tracks.
func (s *Server) effects(ctx context.Context, sh shape, list []*track, detail bool) error {
	counts := make([]int, len(list))
	var b batch
	for i, t := range list {
		counts[i] = sh.slots
		b.add(func(r bridge.Result) {
			if n := r.Int(); r.OK() && n > 0 && n <= 100 {
				counts[i] = n
			}
		}, "mixer.getSlotCount", t.Track)
	}
	if err := b.run(ctx, s.Bridge); err != nil {
		return err
	}
	for i, t := range list {
		t.Effects = []effect{}
		for k := range counts[i] {
			b.add(func(r bridge.Result) {
				if r.Bool() {
					t.Effects = append(t.Effects, effect{Slot: k + 1})
				}
			}, "plugins.isValid", t.Track, k, true)
		}
	}
	if err := b.run(ctx, s.Bridge); err != nil {
		return err
	}
	for _, t := range list {
		for i := range t.Effects {
			e := &t.Effects[i]
			b.add(setStr(&e.Plugin), "plugins.getPluginName", t.Track, e.Slot-1, false, true)
			b.add(func(r bridge.Result) {
				if r.Str() != e.Plugin {
					e.Name = r.Str()
				}
			}, "plugins.getPluginName", t.Track, e.Slot-1, true, true)
			if detail {
				b.add(func(r bridge.Result) {
					if r.OK() {
						on := !r.Bool()
						e.Enabled = &on
					}
				}, "mixer.getPluginMuteState", t.Track, e.Slot-1)
				b.add(func(r bridge.Result) {
					if f, ok := plain(r).(float64); ok {
						e.Mix = &f
					}
				}, "mixer.getPluginMixLevel", t.Track, e.Slot-1)
			}
		}
	}
	return b.run(ctx, s.Bridge)
}

func (s *Server) tracks(ctx context.Context, sh shape, want []int, eq bool) ([]*track, error) {
	var b batch
	var out []*track
	bands := 0
	b.add(setInt(&bands), "mixer.getEqBandCount")
	for _, n := range want {
		if n < 0 || n >= sh.tracks {
			return nil, bad("there is no mixer track %d", n)
		}
		t := &track{Track: n, Sends: []send{}}
		out = append(out, t)
		b.add(setStr(&t.Name), "mixer.getTrackName", n)
		b.add(setColor(&t.Color), "mixer.getTrackColor", n)
		b.add(setNum(&t.Volume), "mixer.getTrackVolume", n)
		b.add(setNum(&t.VolumeDB), "mixer.getTrackVolume", n, 1)
		b.add(setNum(&t.Pan), "mixer.getTrackPan", n)
		b.add(setNum(&t.Separation), "mixer.getTrackStereoSep", n)
		b.add(setBool(&t.Muted), "mixer.isTrackMuted", n)
		b.add(setBool(&t.Solo), "mixer.isTrackSolo", n)
		b.add(setBool(&t.Armed), "mixer.isTrackArmed", n)
		b.add(setBool(&t.EffectsOn), "mixer.isTrackSlotsEnabled", n)
		b.add(setBool(&t.Polarity), "mixer.isTrackRevPolarity", n)
		b.add(setBool(&t.Swapped), "mixer.isTrackSwapChannels", n)
		for d := range sh.tracks {
			if d != n {
				b.add(func(r bridge.Result) {
					if r.Bool() {
						t.Sends = append(t.Sends, send{To: d})
					}
				}, "mixer.getRouteSendActive", n, d)
			}
		}
	}
	if err := b.run(ctx, s.Bridge); err != nil {
		return nil, err
	}
	for _, t := range out {
		for i := range t.Sends {
			b.add(setNum(&t.Sends[i].Level), "mixer.getRouteToLevel", t.Track, t.Sends[i].To)
		}
		if eq && bands > 0 && bands <= 16 {
			t.EQ = make([]band, bands)
			for k := range t.EQ {
				t.EQ[k].Band = k + 1
				b.add(setNum(&t.EQ[k].Gain), "mixer.getEqGain", t.Track, k)
				b.add(setNum(&t.EQ[k].Frequency), "mixer.getEqFrequency", t.Track, k)
				b.add(setNum(&t.EQ[k].Width), "mixer.getEqBandwidth", t.Track, k)
			}
		}
	}
	if err := b.run(ctx, s.Bridge); err != nil {
		return nil, err
	}
	return out, s.effects(ctx, sh, out, true)
}

type status struct {
	FL        string  `json:"fl_studio"`
	API       int     `json:"scripting_version"`
	Title     string  `json:"window_title"`
	File      string  `json:"project_file,omitempty"`
	Token     string  `json:"project_token"`
	Unsaved   *bool   `json:"unsaved_changes"` // null if FL Studio does not say
	Tempo     float64 `json:"tempo"`
	Playing   bool    `json:"playing"`
	Recording bool    `json:"recording"`
	Mode      string  `json:"mode"`
	Position  string  `json:"position"`
	Pattern   int     `json:"selected_pattern"`
	PPQ       int     `json:"ticks_per_beat"`
}

func (s *Server) status(ctx context.Context) (*status, error) {
	st := &status{}
	var b batch
	b.add(setStr(&st.FL), "ui.getVersion")
	b.add(setInt(&st.API), "general.getVersion")
	b.add(setStr(&st.Title), "ui.getProgTitle")
	b.add(func(r bridge.Result) {
		if v := r.Bool(); r.Known() {
			st.Unsaved = &v
		}
	}, "general.getChangedFlag")
	b.add(func(r bridge.Result) { st.Tempo, _ = tempoOf(r).(float64) }, "mixer.getCurrentTempo")
	b.add(setBool(&st.Playing), "transport.isPlaying")
	b.add(setBool(&st.Recording), "transport.isRecording")
	b.add(func(r bridge.Result) {
		st.Mode = "pattern"
		if r.Int() == 1 {
			st.Mode = "song"
		}
	}, "transport.getLoopMode")
	b.add(setStr(&st.Position), "transport.getSongPosHint")
	b.add(setInt(&st.Pattern), "patterns.patternNumber")
	b.add(setInt(&st.PPQ), "general.getRecPPQ")
	if err := b.run(ctx, s.Bridge); err != nil {
		return nil, err
	}
	if pin := bridge.PinOf(ctx); pin != nil && pin.Set {
		st.Token = pin.Project.String()
	}
	if s.WindowTitle != nil {
		if title, file := s.WindowTitle(); file != "" {
			st.Title, st.File = title, file
		}
	}
	return st, nil
}

type channel struct {
	Channel int     `json:"channel"`
	Name    string  `json:"name"`
	Plugin  string  `json:"plugin,omitempty"`
	Track   int     `json:"mixer_track"`
	Volume  float64 `json:"volume"`
	Pan     float64 `json:"pan"`
	Muted   bool    `json:"muted,omitempty"`
	Color   string  `json:"color,omitempty"`
}

func (s *Server) channels(ctx context.Context) ([]*channel, error) {
	n := 0
	var b batch
	b.add(setInt(&n), "channels.channelCount", true)
	if err := b.run(ctx, s.Bridge); err != nil {
		return nil, err
	}
	out := make([]*channel, 0, n)
	for i := range min(n, 1000) {
		c := &channel{Channel: i}
		out = append(out, c)
		b.add(setStr(&c.Name), "channels.getChannelName", i, true)
		b.add(setStr(&c.Plugin), "plugins.getPluginName", i, -1, false, true)
		b.add(setInt(&c.Track), "channels.getTargetFxTrack", i, true)
		b.add(setNum(&c.Volume), "channels.getChannelVolume", i, false, true)
		b.add(setNum(&c.Pan), "channels.getChannelPan", i, true)
		b.add(setBool(&c.Muted), "channels.isChannelMuted", i, true)
		b.add(setColor(&c.Color), "channels.getChannelColor", i, true)
	}
	return out, b.run(ctx, s.Bridge)
}

type pattern struct {
	Pattern int     `json:"pattern"`
	Name    string  `json:"name"`
	Beats   float64 `json:"beats"`
}

func (s *Server) patternList(ctx context.Context) ([]*pattern, error) {
	count := 0
	var b batch
	b.add(setInt(&count), "patterns.patternCount")
	if err := b.run(ctx, s.Bridge); err != nil {
		return nil, err
	}
	// Patterns in use need not be the first ones, so look a little further.
	limit := min(count+50, 999)
	var out []*pattern
	for i := 1; i <= limit; i++ {
		b.add(func(r bridge.Result) {
			if r.OK() && !r.Bool() {
				out = append(out, &pattern{Pattern: i})
			}
		}, "patterns.isPatternDefault", i)
	}
	if err := b.run(ctx, s.Bridge); err != nil {
		return nil, err
	}
	for _, p := range out {
		b.add(setStr(&p.Name), "patterns.getPatternName", p.Pattern)
		b.add(setNum(&p.Beats), "patterns.getPatternLength", p.Pattern)
	}
	return out, b.run(ctx, s.Bridge)
}

func trackGuard(n int, name string) bridge.Guard {
	return bridge.Guard{Call: bridge.C("mixer.getTrackName", n), Want: name}
}

func value(what, get, set string, target []any, v any, extra ...any) step {
	args := func(x any) []any { return append(append(slices.Clone(target), x), extra...) }
	return step{what: what, read: bridge.C(get, target...), write: bridge.C(set, args(v)...),
		back: func(old bridge.Result) bridge.Call { return bridge.C(set, args(old.Value)...) }}
}

// flag is value for functions that want 1 or 0.
func flag(what, get, set string, target []any, v bool) step {
	st := value(what, get, set, target, b2i(v))
	st.back = func(old bridge.Result) bridge.Call {
		return bridge.C(set, append(slices.Clone(target), b2i(old.Bool()))...)
	}
	return st
}

// tempoOf turns FL Studio's answer into beats per minute. FL Studio 26.2.1
// returns thousandths; no tempo is above 522, so the size tells the unit.
func tempoOf(r bridge.Result) any {
	v, ok := plain(r).(float64)
	if !ok {
		return nil
	}
	if v >= 1000 {
		v /= 1000
	}
	return math.Round(v*1000) / 1000
}

// tempoStep sets the tempo through FL Studio's event for it, whose unit, a
// thousandth of a beat per minute, is documented; that of setCurrentTempo is not.
func tempoStep(bpm float64) step {
	const recTempo, recControl, recUpdateControl = 0x40000005, 0x3CD, 0x10
	set := func(v any) bridge.Call {
		t, _ := v.(float64)
		return bridge.C("general.processRECEvent", recTempo, int(math.Round(t*1000)), recControl|recUpdateControl)
	}
	return step{what: "tempo", read: bridge.C("mixer.getCurrentTempo"), write: set(bpm), show: tempoOf,
		back: func(old bridge.Result) bridge.Call { return set(tempoOf(old)) }}
}

type mixerSet struct {
	Track     int      `json:"track" jsonschema:"mixer track, 0 is the master"`
	NameNow   string   `json:"current_name" jsonschema:"the track's name as last read; the change is refused if it no longer matches"`
	Name      *string  `json:"name,omitempty" jsonschema:"new name"`
	Color     *string  `json:"color,omitempty" jsonschema:"#RRGGBB"`
	Volume    *float64 `json:"volume,omitempty" jsonschema:"0 to 1, 0.8 is 0 dB"`
	VolumeDB  *float64 `json:"volume_db,omitempty" jsonschema:"-60 to 5.6; use this or volume"`
	Pan       *float64 `json:"pan,omitempty" jsonschema:"-1 left to 1 right"`
	Sep       *float64 `json:"stereo_separation,omitempty" jsonschema:"-1 to 1"`
	Muted     *bool    `json:"muted,omitempty"`
	Solo      *bool    `json:"solo,omitempty"`
	Armed     *bool    `json:"armed,omitempty" jsonschema:"armed for recording"`
	EffectsOn *bool    `json:"effects_on,omitempty"`
	Polarity  *bool    `json:"polarity_reversed,omitempty"`
	Swapped   *bool    `json:"channels_swapped,omitempty"`
}

func (s *Server) addLive() {
	tool(s, readOnly, true, "status", "FL Studio status",
		"FL Studio version, tempo, playback, the file name of the open project (missing if it is not known) and whether it has unsaved changes. project_token stands for the open project and changes when another one is opened.",
		func(ctx context.Context, _ *mcp.CallToolRequest, _ none) (any, error) { return s.status(ctx) })

	tool(s, readOnly, true, "project_overview", "Project overview",
		"The open project at a glance: channels, patterns, and the mixer tracks that are in use with the names of their effects. Read this first.",
		func(ctx context.Context, _ *mcp.CallToolRequest, _ none) (any, error) {
			st, err := s.status(ctx)
			if err != nil {
				return nil, err
			}
			ch, err := s.channels(ctx)
			if err != nil {
				return nil, err
			}
			pt, err := s.patternList(ctx)
			if err != nil {
				return nil, err
			}
			sh, err := s.shape(ctx)
			if err != nil {
				return nil, err
			}
			all := make([]*track, sh.tracks-1) // the last one is FL Studio's "current track"
			var b batch
			for i := range all {
				t := &track{Track: i}
				all[i] = t
				b.add(setStr(&t.Name), "mixer.getTrackName", i)
			}
			if err := b.run(ctx, s.Bridge); err != nil {
				return nil, err
			}
			if err := s.effects(ctx, sh, all, false); err != nil {
				return nil, err
			}
			type brief struct {
				Track   int      `json:"track"`
				Name    string   `json:"name"`
				Effects []effect `json:"effects"`
			}
			var used []brief
			for _, t := range all {
				fed := slices.ContainsFunc(ch, func(c *channel) bool { return c.Track == t.Track })
				if t.Track == 0 || fed || len(t.Effects) > 0 || t.Name != fmt.Sprintf("Insert %d", t.Track) {
					used = append(used, brief{t.Track, t.Name, t.Effects})
				}
			}
			return map[string]any{"status": st, "channels": ch, "patterns": pt, "mixer": used,
				"mixer_track_count": sh.tracks - 1}, nil
		})

	type mixerRead struct {
		Tracks []int `json:"tracks" jsonschema:"mixer track numbers, up to 16"`
	}
	tool(s, readOnly, true, "mixer_read", "Read mixer tracks",
		"Everything about some mixer tracks: levels, switches, effects in slot order, sends and the built-in EQ.",
		func(ctx context.Context, _ *mcp.CallToolRequest, in mixerRead) (any, error) {
			if len(in.Tracks) == 0 || len(in.Tracks) > 16 {
				return nil, bad("ask for 1 to 16 tracks")
			}
			sh, err := s.shape(ctx)
			if err != nil {
				return nil, err
			}
			t, err := s.tracks(ctx, sh, in.Tracks, true)
			return map[string]any{"tracks": t}, err
		})

	tool(s, edit, true, "mixer_set", "Adjust a mixer track",
		"Change one mixer track: name, color, level, pan and switches. Only the fields you give are changed.",
		func(ctx context.Context, _ *mcp.CallToolRequest, in mixerSet) (any, error) {
			at := []any{in.Track}
			var st []step
			if in.Name != nil {
				if err := okName(*in.Name); err != nil {
					return nil, err
				}
				st = append(st, value("name", "mixer.getTrackName", "mixer.setTrackName", at, *in.Name))
			}
			if in.Color != nil {
				c, err := parseColor(*in.Color)
				if err != nil {
					return nil, err
				}
				st = append(st, value("color", "mixer.getTrackColor", "mixer.setTrackColor", at, c))
			}
			if in.VolumeDB != nil {
				if in.Volume != nil {
					return nil, bad("give volume or volume_db, not both")
				}
				if err := inRange("volume_db", *in.VolumeDB, -60, 5.6); err != nil {
					return nil, err
				}
				v := volumeFromDB(*in.VolumeDB)
				in.Volume = &v
			}
			for _, n := range []struct {
				name, get, set string
				v              *float64
				low            float64
			}{
				{"volume", "mixer.getTrackVolume", "mixer.setTrackVolume", in.Volume, 0},
				{"pan", "mixer.getTrackPan", "mixer.setTrackPan", in.Pan, -1},
				{"stereo_separation", "mixer.getTrackStereoSep", "mixer.setTrackStereoSep", in.Sep, -1},
			} {
				if n.v == nil {
					continue
				}
				if err := inRange(n.name, *n.v, n.low, 1); err != nil {
					return nil, err
				}
				st = append(st, value(n.name, n.get, n.set, at, *n.v))
			}
			for _, n := range []struct {
				name, get, set string
				v              *bool
			}{
				{"muted", "mixer.isTrackMuted", "mixer.muteTrack", in.Muted},
				{"solo", "mixer.isTrackSolo", "mixer.soloTrack", in.Solo},
				{"effects_on", "mixer.isTrackSlotsEnabled", "mixer.enableTrackSlots", in.EffectsOn},
				{"polarity_reversed", "mixer.isTrackRevPolarity", "mixer.revTrackPolarity", in.Polarity},
				{"channels_swapped", "mixer.isTrackSwapChannels", "mixer.swapTrackChannels", in.Swapped},
			} {
				if n.v != nil {
					st = append(st, flag(n.name, n.get, n.set, at, *n.v))
				}
			}
			guards := []bridge.Guard{trackGuard(in.Track, in.NameNow)}
			if in.Armed != nil {
				// FL Studio can only toggle this one, so it depends on the state now.
				r, err := s.Bridge.Read(ctx, []bridge.Call{bridge.C("mixer.isTrackArmed", in.Track)})
				if err != nil {
					return nil, err
				}
				if r[0].Bool() != *in.Armed {
					toggle := bridge.C("mixer.armTrack", in.Track)
					st = append(st, step{what: "armed", read: bridge.C("mixer.isTrackArmed", in.Track), write: toggle,
						back: func(bridge.Result) bridge.Call { return toggle }})
				} else if len(st) == 0 {
					return map[string]any{"already": "armed state is as asked"}, nil
				}
			}
			out, err := s.apply(ctx, "mixer track", undoKnob, guards, st)
			if err == nil && in.Name != nil {
				s.renamed(out.Change, bridge.C("mixer.getTrackName", in.Track), *in.Name)
			}
			return out, err
		})

	type route struct {
		Track   int      `json:"track"`
		NameNow string   `json:"current_name" jsonschema:"the source track's name as last read"`
		To      int      `json:"to" jsonschema:"destination track"`
		On      bool     `json:"on"`
		Level   *float64 `json:"level,omitempty" jsonschema:"send level 0 to 1, 0.8 is 0 dB"`
	}
	tool(s, edit, true, "mixer_route", "Mixer routing",
		"Send a mixer track to another one, or stop sending it. Give level only with on: true.",
		func(ctx context.Context, _ *mcp.CallToolRequest, in route) (any, error) {
			if in.Track == in.To {
				return nil, bad("a track cannot be sent to itself")
			}
			at := []any{in.Track, in.To}
			st := []step{flag("send", "mixer.getRouteSendActive", "mixer.setRouteTo", at, in.On)}
			if !in.On {
				if in.Level != nil { // setting a level can open the send again
					return nil, bad("level goes with on: true")
				}
				r, err := s.Bridge.Read(ctx, []bridge.Call{bridge.C("mixer.getRouteSendActive", at...), bridge.C("mixer.getRouteToLevel", at...)})
				if err != nil {
					return nil, err
				}
				if r[0].Bool() && r[1].OK() { // closing forgets the level; change_revert has to know it
					st = []step{value("level", "mixer.getRouteToLevel", "mixer.setRouteToLevel", at, r[1].Value), st[0]}
				}
			}
			if in.Level != nil {
				if err := inRange("level", *in.Level, 0, 1); err != nil {
					return nil, err
				}
				st = append(st, value("level", "mixer.getRouteToLevel", "mixer.setRouteToLevel", at, *in.Level))
			}
			return s.apply(ctx, "routing", undoKnob, []bridge.Guard{trackGuard(in.Track, in.NameNow)}, st,
				bridge.C("mixer.afterRoutingChanged"))
		})

	type eq struct {
		Track     int      `json:"track"`
		NameNow   string   `json:"current_name" jsonschema:"the track's name as last read"`
		Band      int      `json:"band" jsonschema:"from 1"`
		Gain      *float64 `json:"gain,omitempty" jsonschema:"0 to 1, 0.5 is flat"`
		Frequency *float64 `json:"frequency,omitempty" jsonschema:"0 to 1"`
		Width     *float64 `json:"width,omitempty" jsonschema:"0 to 1"`
	}
	tool(s, edit, true, "mixer_eq", "Adjust the mixer EQ",
		"Change one band of a mixer track's built-in EQ (not an EQ plugin).",
		func(ctx context.Context, _ *mcp.CallToolRequest, in eq) (any, error) {
			if in.Band < 1 || in.Band > 16 {
				return nil, bad("band counts from 1")
			}
			var st []step
			for _, n := range []struct {
				name string
				v    *float64
			}{{"Gain", in.Gain}, {"Frequency", in.Frequency}, {"Bandwidth", in.Width}} {
				if n.v == nil {
					continue
				}
				if err := inRange(strings.ToLower(n.name), *n.v, 0, 1); err != nil {
					return nil, err
				}
				st = append(st, value(strings.ToLower(n.name), "mixer.getEq"+n.name, "mixer.setEq"+n.name, []any{in.Track, in.Band - 1}, *n.v))
			}
			return s.apply(ctx, "track EQ", undoKnob, []bridge.Guard{trackGuard(in.Track, in.NameNow)}, st)
		})

	type transport struct {
		Action string   `json:"action" jsonschema:"play, stop, song_mode, pattern_mode or go_to"`
		Beat   *float64 `json:"beat,omitempty" jsonschema:"for go_to: position in beats from the start"`
	}
	tool(s, view, false, "transport", "Playback control",
		"Play, stop, switch between song and pattern mode, or move the play position. Play is refused while recording is on, because it would record into the project.",
		func(ctx context.Context, _ *mcp.CallToolRequest, in transport) (any, error) {
			st, err := s.status(ctx)
			if err != nil {
				return nil, err
			}
			var c []bridge.Call
			switch in.Action {
			case "play":
				if !st.Playing {
					if err := s.play(ctx, false); err != nil {
						return nil, err
					}
				}
			case "stop":
				c = append(c, bridge.C("transport.stop"))
			case "song_mode", "pattern_mode":
				if st.Mode+"_mode" != in.Action {
					c = append(c, bridge.C("transport.setLoopMode"))
				}
			case "go_to":
				if in.Beat == nil || *in.Beat < 0 || *in.Beat > 1e6 {
					return nil, bad("go_to needs a beat")
				}
				c = append(c, bridge.C("transport.setSongPos", int(math.Round(*in.Beat*float64(st.PPQ))), 2))
			default:
				return nil, bad("unknown action %q", in.Action)
			}
			if err := s.control(ctx, c...); err != nil {
				return nil, err
			}
			return s.status(ctx)
		})

	type record struct {
		On   bool `json:"on"`
		Play bool `json:"play,omitempty" jsonschema:"with on: true, also start playing, which records into the project"`
	}
	tool(s, destructive, true, "record_set", "Turn recording on or off",
		"Turn FL Studio's recording mode on or off. While it is on, playing back records into the project and can replace what is there. This is also the only tool that starts playing while recording is on.",
		func(ctx context.Context, _ *mcp.CallToolRequest, in record) (any, error) {
			st, err := s.status(ctx)
			if err != nil {
				return nil, err
			}
			if in.Play && !in.On {
				return nil, bad("play goes with on: true")
			}
			if !in.Play && st.Recording == in.On {
				return st, nil
			}
			if err := s.record(ctx, in.On); err != nil {
				return nil, err
			}
			if in.Play && !st.Playing {
				if err := s.play(ctx, true); err != nil {
					return nil, err
				}
			}
			later, stop := bridge.Linger(ctx)
			defer stop()
			return s.status(later)
		})

	type tempo struct {
		BPM float64 `json:"bpm" jsonschema:"10 to 522"`
	}
	tool(s, edit, true, "tempo_set", "Change the tempo", "Set the project tempo.",
		func(ctx context.Context, _ *mcp.CallToolRequest, in tempo) (any, error) {
			if err := inRange("bpm", in.BPM, 10, 522); err != nil {
				return nil, err
			}
			return s.apply(ctx, "tempo", undoKnob, nil, []step{tempoStep(in.BPM)})
		})

	type revert struct {
		Change int  `json:"change" jsonschema:"number from the change's result or changes_list"`
		Force  bool `json:"force,omitempty" jsonschema:"also overwrite values that were changed since; only if the user says so"`
	}
	tool(s, edit, false, "change_revert", "Take a change back",
		"Put back the values from before one of your changes in this session. Only while the same project is open.",
		func(ctx context.Context, _ *mcp.CallToolRequest, in revert) (any, error) {
			return s.revert(ctx, in.Change, in.Force)
		})

	type compare struct {
		Change int    `json:"change" jsonschema:"number from the change's result or changes_list"`
		Show   string `json:"show" jsonschema:"before or after"`
		Force  bool   `json:"force,omitempty" jsonschema:"also overwrite values that were changed since; only if the user says so"`
	}
	tool(s, edit, true, "change_compare", "Compare before and after",
		"Let the user hear the project before and after one of your changes: puts the old or the new values in place and keeps the change, so it can be switched as often as needed.",
		func(ctx context.Context, _ *mcp.CallToolRequest, in compare) (any, error) {
			if in.Show != "before" && in.Show != "after" {
				return nil, bad("show is before or after")
			}
			c, err := s.show(ctx, in.Change, in.Show == "before", in.Force)
			if err != nil {
				return nil, err
			}
			return map[string]any{"change": c.id, "what": c.label, "showing": in.Show}, nil
		})

	tool(s, readOnly, true, "changes_list", "List changes",
		"Your changes in this session, newest last, which of them can be compared or reverted, and which side is in place now: before, after, or mixed if switching stopped halfway.",
		func(ctx context.Context, _ *mcp.CallToolRequest, _ none) (any, error) {
			owner, _ := ctx.Value(ownerKey{}).(string)
			type row struct {
				Change    int    `json:"change"`
				What      string `json:"what"`
				CanRevert bool   `json:"can_revert"`
				Showing   string `json:"showing"`
				Token     string `json:"project_token"`
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			out := []row{}
			for _, c := range s.changes {
				if owner != "" && c.owner != owner {
					continue
				}
				r := row{c.id, c.label, c.full, "after", c.project.String()}
				switch {
				case c.mixed:
					r.Showing = "mixed"
				case c.before:
					r.Showing = "before"
				}
				out = append(out, r)
			}
			return map[string]any{"changes": out}, nil
		})

	type window struct {
		Window string `json:"window" jsonschema:"mixer, channels, playlist, piano_roll or browser"`
	}
	tool(s, view, true, "window_show", "Show a window", "Bring one of FL Studio's windows to the front inside FL Studio.",
		func(ctx context.Context, _ *mcp.CallToolRequest, in window) (any, error) {
			i := slices.Index([]string{"mixer", "channels", "playlist", "piano_roll", "browser"}, in.Window)
			if i < 0 {
				return nil, bad("unknown window %q", in.Window)
			}
			return map[string]any{"shown": in.Window}, s.control(ctx, bridge.C("ui.showWindow", i), bridge.C("ui.setFocused", i))
		})

	type raw struct {
		Calls []rawCall `json:"calls" jsonschema:"up to 50 calls"`
	}
	tool(s, readOnly, true, "api_read", "Read with FL Studio functions",
		"Call reading functions of FL Studio's MIDI scripting API directly, for details the other tools do not show, for example {\"function\":\"mixer.getTrackPeaks\",\"arguments\":[1,0]}. Track, slot and channel numbers count from 0 here.",
		func(ctx context.Context, _ *mcp.CallToolRequest, in raw) (any, error) {
			c, err := rawCalls(in.Calls)
			if err != nil {
				return nil, err
			}
			r, err := s.Bridge.Read(ctx, c) // the script refuses functions that write
			return rawResults(c, r), err
		})
	tool(s, destructive, false, "api_write", "Change with FL Studio functions",
		"Call changing functions of FL Studio's MIDI scripting API directly. Use only when no other tool does it: there is no check of the target and no change_revert. Numbers count from 0 here.",
		func(ctx context.Context, _ *mcp.CallToolRequest, in raw) (any, error) {
			c, err := rawCalls(in.Calls)
			if err != nil {
				return nil, err
			}
			r, err := s.Bridge.Do(ctx, "AI: script functions", undoSteps|undoPlaylist|undoKnob, nil, c)
			return rawResults(c, r), err
		})
}

// renamed corrects the guard of a change that renamed its own target.
func (s *Server) renamed(id int, c bridge.Call, name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.changes {
		if s.changes[i].id == id {
			s.changes[i].since = []bridge.Guard{{Call: c, Want: name}}
		}
	}
}

// recording returns the call that tells whether recording is on, and its answer now.
func (s *Server) recording(ctx context.Context) (bridge.Guard, bool, error) {
	c := bridge.C("transport.isRecording")
	r, err := s.Bridge.Read(ctx, []bridge.Call{c})
	if err == nil && !r[0].Known() {
		err = &bridge.Error{Code: "recording_unknown", Detail: "FL Studio does not say whether recording is on; nothing was started"}
	}
	if err != nil {
		return bridge.Guard{}, false, err
	}
	return bridge.Guard{Call: c, Want: r[0].Value}, r[0].Bool(), nil
}

// play starts playing, but only if recording is as the caller expects. The script in
// FL Studio checks that again in the moment of the start.
func (s *Server) play(ctx context.Context, record bool) error {
	guard, on, err := s.recording(ctx)
	if err != nil {
		return err
	}
	if on && !record {
		return &bridge.Error{Code: "recording_on", Detail: "playing would record into the project; nothing was started; ask the user, then turn recording off with record_set"}
	}
	if !on && record {
		return &bridge.Error{Code: "not_applied", Detail: "recording is not on; nothing was started"}
	}
	return s.risk(ctx, record, bridge.C("transport.start"), guard)
}

// record turns recording on or off. FL Studio only has a function that toggles it.
func (s *Server) record(ctx context.Context, want bool) error {
	guard, on, err := s.recording(ctx)
	if err != nil || on == want {
		return err
	}
	if err := s.risk(ctx, true, bridge.C("transport.record"), guard); err != nil {
		return err
	}
	later, stop := bridge.Linger(ctx)
	defer stop()
	for range 4 { // about a second, for FL Studio to follow
		r, err := s.settled(later, []bridge.Call{guard.Call}, func(r []bridge.Result) bool { return r[0].Known() && r[0].Bool() == want })
		if err != nil {
			return err
		}
		if r[0].Known() && r[0].Bool() == want {
			return nil
		}
	}
	return &bridge.Error{Code: "not_applied", Detail: "recording did not change"}
}

// risk is control for something that can change the project, which it then notes.
func (s *Server) risk(ctx context.Context, marks bool, c bridge.Call, guards ...bridge.Guard) error {
	r, err := s.Bridge.Control(ctx, []bridge.Call{c}, guards...)
	switch {
	case !marks:
	case bridge.Code(err) == bridge.ErrCodeUnknown || bridge.Code(err) == "internal":
		bridge.Mark(ctx, bridge.Unknown)
	case err == nil && r[0].OK():
		bridge.Mark(ctx, bridge.Some)
	}
	if err == nil && !r[0].OK() {
		err = &bridge.Error{Code: "not_applied", Detail: r[0].Err}
	}
	return err
}

// control runs view and playback functions, which need no undo point.
func (s *Server) control(ctx context.Context, c ...bridge.Call) error {
	if len(c) == 0 {
		return nil
	}
	r, err := s.Bridge.Control(ctx, c)
	if err != nil {
		return err
	}
	for _, x := range r {
		if !x.OK() {
			return &bridge.Error{Code: "not_applied", Detail: x.Err}
		}
	}
	return nil
}

type rawCall struct {
	Function  string `json:"function"`
	Arguments []any  `json:"arguments,omitempty"`
}

func rawCalls(in []rawCall) ([]bridge.Call, error) {
	if len(in) == 0 || len(in) > 50 {
		return nil, bad("1 to 50 calls")
	}
	out := make([]bridge.Call, len(in))
	for i, c := range in {
		for k, a := range c.Arguments {
			switch v := a.(type) {
			case float64:
				if v == float64(int64(v)) {
					c.Arguments[k] = int64(v) // FL Studio wants whole numbers as int
				}
			case string, bool:
			default:
				return nil, bad("arguments are numbers, text, true or false")
			}
		}
		out[i] = bridge.C(c.Function, c.Arguments...)
	}
	return out, nil
}

func rawResults(c []bridge.Call, r []bridge.Result) any {
	type line struct {
		Function string `json:"function"`
		Value    any    `json:"value"`
		Error    string `json:"error,omitempty"`
	}
	out := make([]line, len(r))
	for i := range r {
		out[i] = line{c[i].Fn, plain(r[i]), strings.TrimSpace(r[i].Err + " " + r[i].Text)}
	}
	return map[string]any{"results": out}
}
