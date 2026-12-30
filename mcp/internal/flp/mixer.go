package flp

import (
	"encoding/binary"
	"slices"
)

// Slot is one effect slot of a mixer track.
type Slot struct {
	Index  int    `json:"slot"`             // from 1, as FL Studio shows it
	Plugin string `json:"plugin,omitempty"` // internal name
	Name   string `json:"name,omitempty"`   // name shown, if the user gave one
	Empty  bool   `json:"empty,omitempty"`

	content []int // event positions, without the slot's index event
	marker  int   // event position of the index event
}

// Label is the name a person would use for the effect.
func (s Slot) Label() string {
	if s.Name != "" {
		return s.Name
	}
	return s.Plugin
}

// Insert is one mixer track. Track 0 is the master.
type Insert struct {
	Track int    `json:"track"`
	Name  string `json:"name,omitempty"`
	Slots []Slot `json:"slots"`
}

func slotContent(id uint32) bool {
	return id == evPluginID || id == evPluginWrap || id == evPluginData
}

func slotAny(id uint32) bool {
	return slotContent(id) || id == evPluginName || id == evSlotColor || id == evSlotIcon
}

type span struct{ from, to int }

// insertSpans finds the events of each mixer track. A track ends with its
// output event and holds exactly one flags event.
func (f *File) insertSpans() ([]span, error) {
	first := slices.IndexFunc(f.Events, func(e Event) bool { return e.ID == evInsertFlags })
	if first < 0 {
		return nil, refuse("no_mixer", "no mixer tracks in this file")
	}
	var spans []span
	from, flags := first, 0
	for i := first; i < len(f.Events); i++ {
		switch f.Events[i].ID {
		case evInsertFlags:
			flags++
		case evInsertOut:
			if flags != 1 {
				return nil, refuse("mixer_layout", "track %d has %d flag events", len(spans), flags)
			}
			spans = append(spans, span{from, i + 1})
			from, flags = i+1, 0
		}
	}
	if flags != 0 || len(spans) == 0 {
		return nil, refuse("mixer_layout", "the last track is not closed")
	}
	return spans, nil
}

// indexFirst tells whether a slot's index event comes before its plugin or after
// it. The format is not documented, so the file itself decides: a plugin before
// the first index event of a track, or after the last one, settles it, and so does
// a plugin's wrapper, which names the slot too.
func (f *File) indexFirst(spans []span) (indexFirst, known bool, err error) {
	before, after := 0, 0
	for _, s := range spans {
		prev := -1 // the last index event
		var open []Event
		for _, e := range f.Events[s.from:s.to] {
			if e.ID != evSlotIndex {
				if slotContent(e.ID) {
					open = append(open, e)
				}
				continue
			}
			for _, x := range open {
				switch {
				case prev < 0:
					before++
				case x.ID != evPluginWrap || len(x.Data) <= wrapSlot:
				case uint32(x.Data[wrapSlot]) == e.uint():
					before++
				case int(x.Data[wrapSlot]) == prev:
					after++
				}
			}
			prev, open = int(e.uint()), nil
		}
		if prev >= 0 {
			after += len(open)
		}
	}
	if before > 0 && after > 0 {
		return false, false, refuse("slot_layout", "effect slots are stored in an unknown order")
	}
	return after > 0, before+after > 0, nil
}

// Mixer lists the mixer tracks and their effects.
func (f *File) Mixer() ([]Insert, error) {
	spans, err := f.insertSpans()
	if err != nil {
		return nil, err
	}
	indexFirst, known, err := f.indexFirst(spans)
	if err != nil {
		return nil, err
	}
	out := make([]Insert, 0, len(spans))
	for t, s := range spans {
		in := Insert{Track: t}
		var marks []int
		plugins := false
		for i := s.from; i < s.to; i++ {
			switch id := f.Events[i].ID; {
			case id == evInsertName:
				in.Name = f.Events[i].text()
			case id == evSlotIndex:
				if len(marks) == maxSlots {
					return nil, refuse("slot_layout", "track %d has more than %d slots", t, maxSlots)
				}
				marks = append(marks, i)
			case slotContent(id):
				plugins = true
			}
		}
		if plugins && !known {
			return nil, refuse("slot_layout", "cannot tell which slot the effects belong to")
		}
		for k, m := range marks {
			var from, to int
			if indexFirst {
				from, to = m+1, s.to
				if k+1 < len(marks) {
					to = marks[k+1]
				} else {
					// After the last index the track's own events follow.
					to = m + 1
					for i := m + 1; i < s.to; i++ {
						if slotAny(f.Events[i].ID) {
							to = i + 1
						}
					}
				}
			} else {
				from, to = m, m
				if k > 0 {
					from = marks[k-1] + 1
				} else {
					for i := s.from; i < m; i++ {
						if slotAny(f.Events[i].ID) {
							from = i
							break
						}
					}
				}
			}
			slot := Slot{Index: int(f.Events[m].uint()) + 1, marker: m, Empty: true}
			for i := from; i < to; i++ {
				slot.content = append(slot.content, i)
				switch e := f.Events[i]; e.ID {
				case evPluginID:
					slot.Plugin = e.text()
				case evPluginName:
					slot.Name = e.text()
				}
				if slotContent(f.Events[i].ID) {
					slot.Empty = false
				}
			}
			if slot.Index != k+1 {
				return nil, refuse("slot_layout", "track %d: slot %d found at place %d", t, slot.Index, k+1)
			}
			in.Slots = append(in.Slots, slot)
		}
		out = append(out, in)
	}
	return out, nil
}

// The mixer's values, and everything that automates them, name their target with
// a 32-bit number: the parameter in the lower half, the effect slot in the upper
// half. How slots are numbered there differs between FL Studio versions. 26.2.1
// does not use the numbers from the scripting documentation, 0x2000 plus track*64
// plus slot. So nothing is assumed here: the list of values names every slot of
// every track in order, and slotNumbers takes the numbers from it.
//
// Lists of values hold 12-byte records with the target at byte 4.
const (
	paramSlotOn     = 0x1F00
	paramSlotMix    = 0x1F01
	paramTrackFirst = 0x1F40 // sends, volume, pan, EQ; below are the slot's own parameters
	paramPlugin     = 0x8000 // parameters of plugins that are not FL Studio's own
	paramRecord     = 12
	linkSize        = 20 // bytes of an automation or controller link
	linkTarget      = 8  // where it names its target
)

// isSlotParam tells whether the lower half belongs to a slot and not to the track.
func isSlotParam(low uint32) bool {
	return low < paramTrackFirst || low >= paramPlugin
}

// slotNumbers returns the upper half of the targets of each track's slots.
func (f *File) slotNumbers(mixer []Insert) ([][]uint32, error) {
	pos := slices.IndexFunc(f.Events, func(e Event) bool { return e.ID == evMixerParams })
	if pos < 0 {
		return nil, refuse("mixer_values", "the file has no mixer values")
	}
	d := f.Events[pos].Data
	if len(d)%paramRecord != 0 {
		return nil, refuse("mixer_values", "unknown record size (%d bytes)", len(d))
	}
	var on, mix []uint32
	for i := 0; i < len(d); i += paramRecord {
		switch id := binary.LittleEndian.Uint32(d[i+4:]); id & 0xFFFF {
		case paramSlotOn:
			on = append(on, id>>16)
		case paramSlotMix:
			mix = append(mix, id>>16)
		}
	}
	if !slices.Equal(on, mix) {
		return nil, refuse("mixer_values", "slots are listed in an unknown order")
	}
	out := make([][]uint32, len(mixer))
	for t, in := range mixer {
		n := len(in.Slots)
		if n == 0 || n > len(on) {
			return nil, refuse("mixer_values", "%d slots are left for track %d", len(on), t)
		}
		out[t], on = on[:n], on[n:]
		// Numbers go up from slot to slot and from track to track. Only the last
		// track, "Current", may have a place of its own.
		if !slices.IsSorted(out[t]) || t > 0 && t < len(mixer)-1 && out[t][0] <= out[t-1][len(out[t-1])-1] {
			return nil, refuse("mixer_values", "slots are numbered in an unknown way")
		}
	}
	if len(on) != 0 {
		return nil, refuse("mixer_values", "%d slots too many", len(on))
	}
	seen := map[uint32]bool{}
	for _, slots := range out {
		for _, n := range slots {
			if seen[n] {
				return nil, refuse("mixer_values", "a slot is listed twice")
			}
			seen[n] = true
		}
	}
	return out, nil
}

// MoveResult describes an effect move.
type MoveResult struct {
	Track  int      `json:"track"`
	Before []string `json:"before"`
	After  []string `json:"after"`
	Links  int      `json:"automation_links_updated"`
}

func labels(slots []Slot) []string {
	out := make([]string, len(slots))
	for i, s := range slots {
		out[i] = s.Label()
	}
	return out
}

// MoveEffect moves the effect in one slot to another; the effects between them
// close up, as they do in FL Studio. Slots count from 1. The effect's label must
// be want, so that a request based on an old view of the project changes nothing.
func (f *File) MoveEffect(track, from, to int, want string) (*File, MoveResult, error) {
	var res MoveResult
	mixer, err := f.Mixer()
	if err != nil {
		return nil, res, err
	}
	if track < 0 || track >= len(mixer) {
		return nil, res, refuse("no_such_track", "track %d", track)
	}
	slots := mixer[track].Slots
	if from < 1 || from > len(slots) || to < 1 || to > len(slots) || from == to {
		return nil, res, refuse("no_such_slot", "from %d to %d of %d", from, to, len(slots))
	}
	if slots[from-1].Empty {
		return nil, res, refuse("slot_empty", "slot %d", from)
	}
	if got := slots[from-1].Label(); got != want {
		return nil, res, refuse("target_changed", "slot %d holds %q, not %q", from, got, want)
	}
	numbers, err := f.slotNumbers(mixer)
	if err != nil {
		return nil, res, err
	}

	// order[new place] = old place, both from 0.
	order := make([]int, len(slots))
	for i := range order {
		order[i] = i
	}
	order = slices.Delete(order, from-1, from)
	order = slices.Insert(order, to-1, from-1)
	place := make([]int, len(slots))
	for n, o := range order {
		place[o] = n
	}

	if err := f.checkWrappers(slots); err != nil {
		return nil, res, err
	}
	out := f.clone()
	lo, hi := slots[0].marker, slots[len(slots)-1].marker
	for _, s := range slots {
		if len(s.content) > 0 {
			lo, hi = min(lo, s.content[0]), max(hi, s.content[len(s.content)-1])
		}
	}
	block := make([]Event, 0, hi-lo+1)
	for n, o := range order {
		s, mark := slots[o], f.Events[slots[n].marker]
		first := len(s.content) > 0 && s.content[0] > s.marker ||
			len(s.content) == 0 && anyIndexFirst(slots)
		if first {
			block = append(block, mark)
		}
		for _, i := range s.content {
			e := f.Events[i]
			if e.ID == evPluginWrap {
				e.Data = slices.Clone(e.Data)
				e.Data[wrapSlot] = byte(n)
			}
			block = append(block, e)
		}
		if !first {
			block = append(block, mark)
		}
	}
	if len(block) != hi-lo+1 {
		return nil, res, refuse("slot_layout", "track %d has events outside its slots", track)
	}
	copy(out.Events[lo:], block)

	if err := out.remapValues(numbers[track], place); err != nil {
		return nil, res, err
	}
	links, err := out.remapLinks(numbers[track], place)
	if err != nil {
		return nil, res, err
	}

	// Read the result back and check it, instead of trusting the steps above.
	check, err := Parse(out.Bytes())
	if err != nil {
		return nil, res, err
	}
	after, err := check.Mixer()
	if err != nil {
		return nil, res, err
	}
	for t := range mixer {
		wantLabels := labels(mixer[t].Slots)
		if t == track {
			res.Before = wantLabels
			wantLabels = make([]string, len(order))
			for n, o := range order {
				wantLabels[n] = res.Before[o]
			}
			res.After = wantLabels
		}
		if !slices.Equal(labels(after[t].Slots), wantLabels) {
			return nil, res, refuse("check_failed", "track %d is not as expected after the edit", t)
		}
	}
	if len(check.Bytes()) != len(f.Bytes()) {
		return nil, res, refuse("check_failed", "size changed")
	}
	res.Track, res.Links = track, links
	return check, res, nil
}

func anyIndexFirst(slots []Slot) bool {
	for _, s := range slots {
		if len(s.content) > 0 {
			return s.content[0] > s.marker
		}
	}
	return false
}

// wrapSlot is the byte of a plugin's wrapper event that names the slot again.
// FL Studio puts the effect there, whatever the slot's index event says.
const wrapSlot = 4

// checkWrappers makes sure that the effects of a track name the slots they are in.
func (f *File) checkWrappers(slots []Slot) error {
	for s, slot := range slots {
		wrappers := 0
		for _, i := range slot.content {
			if e := f.Events[i]; e.ID == evPluginWrap {
				wrappers++
				if len(e.Data) <= wrapSlot || int(e.Data[wrapSlot]) != s {
					return refuse("slot_index", "the effect in slot %d says that it is in another one", s+1)
				}
			}
		}
		if !slot.Empty && wrappers != 1 {
			return refuse("slot_index", "slot %d has %d wrappers", s+1, wrappers)
		}
	}
	return nil
}

// remapValues moves each slot's on/off state and mix level along with its effect.
// numbers are those of the track's slots.
func (f *File) remapValues(numbers []uint32, place []int) error {
	pos := slices.IndexFunc(f.Events, func(e Event) bool { return e.ID == evMixerParams })
	old := f.Events[pos].Data
	d := slices.Clone(old)
	at := map[uint32]int{} // target → record
	for i := 0; i < len(d); i += paramRecord {
		id := binary.LittleEndian.Uint32(d[i+4:])
		if !slices.Contains(numbers, id>>16) || !isSlotParam(id&0xFFFF) {
			continue
		}
		if _, twice := at[id]; twice {
			return refuse("mixer_values", "a value is listed twice")
		}
		at[id] = i
	}
	for id, i := range at {
		slot := slices.Index(numbers, id>>16)
		j, ok := at[numbers[place[slot]]<<16|id&0xFFFF]
		if !ok {
			return refuse("mixer_values", "slot %d has a value that slot %d lacks", slot+1, place[slot]+1)
		}
		copy(d[j+8:j+12], old[i+8:i+12])
	}
	f.Events[pos].Data = d
	return nil
}

// remapLinks points automation and controller links at the effects' new slots.
func (f *File) remapLinks(numbers []uint32, place []int) (int, error) {
	n := 0
	for i, e := range f.Events {
		list := e.ID == evPatternCtrl || e.ID == evFirstValues
		if !list && e.ID != evLinkMIDI && e.ID != evLinkInternal {
			continue
		}
		if list && len(e.Data)%paramRecord != 0 {
			return 0, refuse("links_unknown", "a list of automated values has an unknown record size")
		}
		first, step := linkTarget, len(e.Data)
		if list {
			first, step = 4, paramRecord
		} else if len(e.Data) != linkSize {
			first, step = 0, 2 // only to see whether it may matter
		}
		d := slices.Clone(e.Data)
		for p := first; p+4 <= len(e.Data); p += step {
			id := binary.LittleEndian.Uint32(e.Data[p:])
			slot := slices.Index(numbers, id>>16)
			if slot < 0 || !isSlotParam(id&0xFFFF) {
				continue
			}
			if step == 2 {
				return 0, refuse("links_unknown", "an automation link to this track cannot be read safely")
			}
			binary.LittleEndian.PutUint32(d[p:], numbers[place[slot]]<<16|id&0xFFFF)
			if place[slot] != slot && e.ID != evFirstValues { // those belong to a link already counted
				n++
			}
		}
		f.Events[i].Data = d
	}
	return n, nil
}
