package flp

import (
	"encoding/binary"
	"math"
	"slices"
)

// Clip is one item on the playlist.
type Clip struct {
	Index     int     `json:"clip"` // place in the arrangement's list; valid until the file changes
	Kind      string  `json:"kind"` // "pattern" or "channel" (audio and automation clips)
	Source    int     `json:"source"`
	Name      string  `json:"name,omitempty"`
	Track     int     `json:"track"`
	StartBeat float64 `json:"start_beat"`
	Length    float64 `json:"length_beats"`
}

// Arrangement is one playlist arrangement.
type Arrangement struct {
	Index int    `json:"arrangement"`
	Name  string `json:"name,omitempty"`
	Clips []Clip `json:"clips"`

	event  int
	stride int
}

// Named is a numbered thing with a name.
type Named struct {
	Index  int    `json:"index"`
	Name   string `json:"name,omitempty"`
	Plugin string `json:"plugin,omitempty"`
}

// Patterns lists the patterns that have a name or content.
func (f *File) Patterns() []Named {
	names := map[int]string{}
	var order []int
	cur := -1
	for _, e := range f.Events {
		switch e.ID {
		case evPatternNew:
			cur = int(e.uint())
			if _, ok := names[cur]; !ok {
				names[cur] = ""
				order = append(order, cur)
			}
		case evPatternName:
			if cur >= 0 {
				names[cur] = e.text()
			}
		case evChannelNew, evArrangeNew, evInsertFlags:
			cur = -1
		}
	}
	slices.Sort(order)
	out := make([]Named, 0, len(order))
	for _, i := range order {
		out = append(out, Named{Index: i, Name: names[i]})
	}
	return out
}

// ChannelRack lists the channels. Index is the number clips refer to.
func (f *File) ChannelRack() []Named {
	var out []Named
	open := false
	for _, e := range f.Events {
		switch e.ID {
		case evChannelNew:
			out = append(out, Named{Index: int(e.uint())})
			open = true
		case evPluginID:
			if open {
				out[len(out)-1].Plugin = e.text()
			}
		case evPluginName:
			if open {
				out[len(out)-1].Name = e.text()
			}
		case evArrangeNew, evInsertFlags:
			open = false
		}
	}
	return out
}

const (
	clipBase   = 0x5000
	clipTracks = 500
)

// clipStride finds the record size of a clip list. Newer versions of FL Studio
// made the record longer, so it is measured: every record has the same marker.
func clipStride(d []byte) (int, error) {
	if len(d) == 0 {
		return 0, nil
	}
	var fits []int
	for s := 32; s <= 256 && s <= len(d); s += 4 {
		if len(d)%s != 0 {
			continue
		}
		ok := true
		for i := 0; i < len(d) && ok; i += s {
			ok = binary.LittleEndian.Uint16(d[i+4:]) == clipBase &&
				binary.LittleEndian.Uint16(d[i+12:]) < clipTracks
		}
		if ok {
			fits = append(fits, s)
		}
	}
	// Multiples of the true size fit as well when the count allows; the smallest is the size.
	if len(fits) == 0 {
		return 0, refuse("clip_layout", "unknown clip record size (%d bytes)", len(d))
	}
	return fits[0], nil
}

// Arrangements lists the playlist's arrangements with their clips.
func (f *File) Arrangements() ([]Arrangement, error) {
	pats, chans := map[int]string{}, map[int]string{}
	for _, p := range f.Patterns() {
		pats[p.Index] = p.Name
	}
	for _, c := range f.ChannelRack() {
		chans[c.Index] = c.Name
	}
	var out []Arrangement
	total := 0
	for i, e := range f.Events {
		switch e.ID {
		case evArrangeNew:
			out = append(out, Arrangement{Index: int(e.uint()), event: -1})
		case evArrangeName:
			if len(out) > 0 {
				out[len(out)-1].Name = e.text()
			}
		case evPlaylist:
			if len(out) == 0 || out[len(out)-1].event >= 0 {
				return nil, refuse("clip_layout", "clip list outside an arrangement")
			}
			a := &out[len(out)-1]
			stride, err := clipStride(e.Data)
			if err != nil {
				return nil, err
			}
			a.event, a.stride = i, stride
			if stride > 0 {
				total += len(e.Data) / stride
			}
			if total > maxClips {
				return nil, refuse("too_large", "more than %d clips", maxClips)
			}
			for p := 0; stride > 0 && p < len(e.Data); p += stride {
				a.Clips = append(a.Clips, f.readClip(e.Data[p:p+stride], len(a.Clips), pats, chans))
			}
		}
	}
	return out, nil
}

func (f *File) readClip(r []byte, n int, pats, chans map[int]string) Clip {
	le := binary.LittleEndian
	c := Clip{Index: n, Track: clipTracks - int(le.Uint16(r[12:]))}
	c.StartBeat = float64(le.Uint32(r)) / float64(max(f.PPQ, 1))
	c.Length = float64(le.Uint32(r[8:])) / float64(max(f.PPQ, 1))
	if item := int(le.Uint16(r[6:])); item > clipBase {
		c.Kind, c.Source = "pattern", item-clipBase
		c.Name = pats[c.Source]
	} else {
		c.Kind, c.Source = "channel", item
		c.Name = chans[c.Source]
	}
	return c
}

// ClipEdit is one change to the playlist. Op is "delete", "move" or "duplicate".
type ClipEdit struct {
	Op    string   `json:"op"`
	Clip  int      `json:"clip"`
	Track int      `json:"track,omitempty"`
	Beat  *float64 `json:"beat,omitempty"`
}

// EditClips applies changes to one arrangement. Clip numbers are those of the
// file as read.
func (f *File) EditClips(arrangement int, edits []ClipEdit) (*File, error) {
	list, err := f.Arrangements()
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(list, func(a Arrangement) bool { return a.Index == arrangement })
	if i < 0 || list[i].event < 0 {
		return nil, refuse("no_such_arrangement", "%d", arrangement)
	}
	a := list[i]
	le := binary.LittleEndian
	old := f.Events[a.event].Data
	recs := make([][]byte, len(a.Clips))
	for n := range recs {
		recs[n] = slices.Clone(old[n*a.stride : (n+1)*a.stride])
	}
	touched := map[int]bool{}
	var extra [][]byte
	for _, ed := range edits {
		if ed.Clip < 0 || ed.Clip >= len(recs) {
			return nil, refuse("no_such_clip", "%d", ed.Clip)
		}
		if ed.Op != "duplicate" {
			if touched[ed.Clip] {
				return nil, refuse("bad_edit", "clip %d is changed twice", ed.Clip)
			}
			touched[ed.Clip] = true
		}
		if ed.Op == "delete" {
			recs[ed.Clip] = nil
			continue
		}
		if ed.Op != "move" && ed.Op != "duplicate" {
			return nil, refuse("bad_edit", "unknown operation %q", ed.Op)
		}
		r := slices.Clone(old[ed.Clip*a.stride : (ed.Clip+1)*a.stride])
		if ed.Track != 0 {
			if ed.Track < 1 || ed.Track > clipTracks {
				return nil, refuse("bad_edit", "track %d", ed.Track)
			}
			le.PutUint16(r[12:], uint16(clipTracks-ed.Track))
		}
		if ed.Beat != nil {
			t := math.Round(*ed.Beat * float64(f.PPQ))
			if !(t >= 0 && t < 1<<31) {
				return nil, refuse("bad_edit", "beat %v", *ed.Beat)
			}
			le.PutUint32(r, uint32(t))
		}
		if ed.Op == "move" {
			recs[ed.Clip] = r
		} else {
			extra = append(extra, r)
		}
	}
	recs = append(slices.DeleteFunc(recs, func(r []byte) bool { return r == nil }), extra...)
	// FL Studio lists clips by start time.
	slices.SortStableFunc(recs, func(x, y []byte) int { return int(int64(le.Uint32(x)) - int64(le.Uint32(y))) })
	out := f.clone()
	out.Events[a.event].Data = slices.Concat(recs...)
	check, err := Parse(out.Bytes())
	if err != nil {
		return nil, err
	}
	again, err := check.Arrangements()
	if err != nil {
		return nil, err
	}
	if len(again[i].Clips) != len(recs) {
		return nil, refuse("check_failed", "%d clips after the edit, not %d", len(again[i].Clips), len(recs))
	}
	return check, nil
}

// Change is one difference between two projects, without any of the user's content.
type Change struct {
	Event  int    `json:"event"`
	Kind   string `json:"kind"` // "changed", "added", "removed"
	Offset []int  `json:"offsets,omitempty"`
	Size   int    `json:"size"`
	At     int    `json:"at"`
}

// Compare lists which events differ. It reports positions and sizes only, so
// that the result can be shared to learn the format without sharing the music.
// It stops after limit differences, because looking for the next match is slow.
func Compare(a, b *File, limit int) []Change {
	var out []Change
	i, j := 0, 0
	same := func(x, y Event) bool { return x.ID == y.ID && slices.Equal(x.Data, y.Data) }
	for len(out) < limit && (i < len(a.Events) || j < len(b.Events)) {
		switch {
		case i < len(a.Events) && j < len(b.Events) && same(a.Events[i], b.Events[j]):
			i, j = i+1, j+1
			continue
		case i < len(a.Events) && j < len(b.Events) && a.Events[i].ID == b.Events[j].ID &&
			len(a.Events[i].Data) == len(b.Events[j].Data):
			c := Change{Event: int(a.Events[i].ID), Kind: "changed", Size: len(a.Events[i].Data), At: i}
			for k := range a.Events[i].Data {
				if a.Events[i].Data[k] != b.Events[j].Data[k] && len(c.Offset) < 64 {
					c.Offset = append(c.Offset, k)
				}
			}
			out = append(out, c)
			i, j = i+1, j+1
			continue
		}
		// Look a little ahead for the next match.
		da, db := len(a.Events)-i, len(b.Events)-j
		found := false
		for d := 1; d < 200 && !found; d++ {
			for k := 0; k <= d; k++ {
				if k <= da && d-k <= db && i+k < len(a.Events) && j+d-k < len(b.Events) &&
					same(a.Events[i+k], b.Events[j+d-k]) {
					da, db, found = k, d-k, true
					break
				}
			}
		}
		for k := 0; k < da && len(out) < limit; k++ {
			out = append(out, Change{Event: int(a.Events[i+k].ID), Kind: "removed", Size: len(a.Events[i+k].Data), At: i + k})
		}
		for k := 0; k < db && len(out) < limit; k++ {
			out = append(out, Change{Event: int(b.Events[j+k].ID), Kind: "added", Size: len(b.Events[j+k].Data), At: j + k})
		}
		i, j = i+da, j+db
	}
	return out
}
