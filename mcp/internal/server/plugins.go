package server

import (
	"context"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/yagofor/upstroke/mcp/internal/bridge"
)

// plug names a plugin: an instrument by its channel, an effect by track and slot.
type plug struct {
	Channel *int `json:"channel,omitempty" jsonschema:"for an instrument: its channel number"`
	Track   *int `json:"track,omitempty" jsonschema:"for an effect: its mixer track"`
	Slot    *int `json:"slot,omitempty" jsonschema:"for an effect: its slot, from 1"`
}

// at gives FL Studio's two numbers for the plugin.
func (p plug) at() (index, slot int, err error) {
	switch {
	case p.Channel != nil && p.Track == nil && p.Slot == nil && *p.Channel >= 0:
		return *p.Channel, -1, nil
	case p.Channel == nil && p.Track != nil && p.Slot != nil && *p.Track >= 0 && *p.Slot >= 1:
		return *p.Track, *p.Slot - 1, nil
	}
	return 0, 0, bad("give channel, or track and slot")
}

func pluginGuard(index, slot int, want string) bridge.Guard {
	return bridge.Guard{Call: bridge.C("plugins.getPluginName", index, slot, false, true), Want: want}
}

type param struct {
	Param int     `json:"param"`
	Name  string  `json:"name"`
	Value float64 `json:"value"`
	Shown string  `json:"shown,omitempty"`
}

func (s *Server) addPlugins() {
	type read struct {
		plug
		Search string `json:"search,omitempty" jsonschema:"only parameters whose name contains this"`
		From   int    `json:"from,omitempty" jsonschema:"skip this many matches"`
		Limit  int    `json:"limit,omitempty" jsonschema:"up to 200, normally 60"`
	}
	tool(s, readOnly, true, "plugin_read", "Read plugin settings",
		"A plugin's parameters with their values from 0 to 1 and as the plugin shows them. VST plugins report thousands of parameters, so use search.",
		func(ctx context.Context, _ *mcp.CallToolRequest, in read) (any, error) {
			index, slot, err := in.at()
			if err != nil {
				return nil, err
			}
			if in.Limit == 0 {
				in.Limit = 60
			}
			if in.Limit < 1 || in.Limit > 200 || in.From < 0 {
				return nil, bad("limit is 1 to 200")
			}
			valid, count, name, presets := false, 0, "", 0
			var b batch
			b.add(setBool(&valid), "plugins.isValid", index, slot, true)
			b.add(setInt(&count), "plugins.getParamCount", index, slot, true)
			b.add(setStr(&name), "plugins.getPluginName", index, slot, false, true)
			b.add(setInt(&presets), "plugins.getPresetCount", index, slot, true)
			if err := b.run(ctx, s.Bridge); err != nil {
				return nil, err
			}
			if !valid {
				return nil, &bridge.Error{Code: "no_plugin"}
			}
			names := make([]string, min(max(count, 0), 5000))
			for i := range names {
				b.add(setStr(&names[i]), "plugins.getParamName", i, index, slot, true)
			}
			if err := b.run(ctx, s.Bridge); err != nil {
				return nil, err
			}
			list := []*param{}
			matches := 0
			for i, n := range names {
				if strings.TrimSpace(n) == "" || !strings.Contains(strings.ToLower(n), strings.ToLower(in.Search)) {
					continue
				}
				matches++
				if matches <= in.From || len(list) >= in.Limit {
					continue
				}
				p := &param{Param: i, Name: n}
				list = append(list, p)
				b.add(setNum(&p.Value), "plugins.getParamValue", i, index, slot, true)
				b.add(setStr(&p.Shown), "plugins.getParamValueString", i, index, slot, 0, true)
			}
			return map[string]any{"plugin": name, "presets": presets, "matches": matches, "parameters": list}, b.run(ctx, s.Bridge)
		})

	type set struct {
		plug
		Plugin string `json:"plugin" jsonschema:"the plugin's name as last read; the change is refused if another plugin is there now"`
		Params []struct {
			Param int     `json:"param"`
			Name  string  `json:"name" jsonschema:"the parameter's name as last read"`
			Value float64 `json:"value" jsonschema:"0 to 1"`
		} `json:"parameters" jsonschema:"up to 50"`
	}
	tool(s, edit, true, "plugin_set", "Change plugin settings",
		"Set parameters of an instrument or effect. The result shows the values as the plugin displays them, so check that they mean what you intended.",
		func(ctx context.Context, _ *mcp.CallToolRequest, in set) (any, error) {
			index, slot, err := in.at()
			if err != nil {
				return nil, err
			}
			if len(in.Params) == 0 || len(in.Params) > 50 {
				return nil, bad("1 to 50 parameters")
			}
			guards := []bridge.Guard{pluginGuard(index, slot, in.Plugin)}
			var st []step
			var show []bridge.Call
			for _, p := range in.Params {
				if err := inRange(p.Name, p.Value, 0, 1); err != nil {
					return nil, err
				}
				guards = append(guards, bridge.Guard{Call: bridge.C("plugins.getParamName", p.Param, index, slot, true), Want: p.Name})
				st = append(st, step{what: p.Name,
					read:  bridge.C("plugins.getParamValue", p.Param, index, slot, true),
					write: bridge.C("plugins.setParamValue", p.Value, p.Param, index, slot, 0, true),
					back: func(old bridge.Result) bridge.Call {
						return bridge.C("plugins.setParamValue", old.Value, p.Param, index, slot, 0, true)
					}})
				show = append(show, bridge.C("plugins.getParamValueString", p.Param, index, slot, 0, true))
			}
			out, err := s.apply(ctx, in.Plugin, undoKnob, guards, st)
			if err != nil {
				return nil, err
			}
			shown := map[string]string{}
			if r, err := s.Bridge.Read(ctx, show); err == nil {
				for i, p := range in.Params {
					shown[p.Name] = r[i].Str()
				}
			}
			return map[string]any{"change": out.Change, "can_revert": out.CanRevert, "values": out.Values,
				"not_applied": out.Incomplete, "shown": shown}, nil
		})

	type slotSet struct {
		Track   int      `json:"track"`
		Slot    int      `json:"slot" jsonschema:"from 1"`
		Plugin  string   `json:"plugin" jsonschema:"the effect's plugin name as last read"`
		Enabled *bool    `json:"enabled,omitempty"`
		Mix     *float64 `json:"mix,omitempty" jsonschema:"0 dry to 1 wet"`
		Color   *string  `json:"color,omitempty" jsonschema:"#RRGGBB"`
	}
	tool(s, edit, true, "effect_set", "Adjust an effect slot",
		"Turn an effect on or off, or set its mix level or color. On/off needs FL Studio 26.2.",
		func(ctx context.Context, _ *mcp.CallToolRequest, in slotSet) (any, error) {
			if in.Slot < 1 {
				return nil, bad("slots count from 1")
			}
			at := []any{in.Track, in.Slot - 1}
			var st []step
			if in.Enabled != nil {
				st = append(st, flag("muted", "mixer.getPluginMuteState", "mixer.setPluginMuteState", at, !*in.Enabled))
			}
			if in.Mix != nil {
				if err := inRange("mix", *in.Mix, 0, 1); err != nil {
					return nil, err
				}
				st = append(st, value("mix", "mixer.getPluginMixLevel", "mixer.setPluginMixLevel", at, *in.Mix))
			}
			if in.Color != nil {
				c, err := parseColor(*in.Color)
				if err != nil {
					return nil, err
				}
				st = append(st, value("color", "mixer.getSlotColor", "mixer.setSlotColor", at, c))
			}
			return s.apply(ctx, in.Plugin, undoKnob, []bridge.Guard{pluginGuard(in.Track, in.Slot-1, in.Plugin)}, st)
		})

	type preset struct {
		plug
		Plugin string `json:"plugin" jsonschema:"the plugin's name as last read"`
		Go     string `json:"go" jsonschema:"next or previous"`
	}
	tool(s, destructive, false, "plugin_preset", "Change the preset",
		"Go to a plugin's next or previous preset. This replaces all its settings and change_revert cannot restore them.",
		func(ctx context.Context, _ *mcp.CallToolRequest, in preset) (any, error) {
			index, slot, err := in.at()
			if err != nil {
				return nil, err
			}
			fn := map[string]string{"next": "plugins.nextPreset", "previous": "plugins.prevPreset"}[in.Go]
			if fn == "" {
				return nil, bad("go is next or previous")
			}
			return s.apply(ctx, in.Plugin, undoKnob, []bridge.Guard{pluginGuard(index, slot, in.Plugin)}, []step{{what: "preset",
				read: bridge.C("plugins.getName", index, slot, 6, 0, true), write: bridge.C(fn, index, slot, true)}})
		})
}
