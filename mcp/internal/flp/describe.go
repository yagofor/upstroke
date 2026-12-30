package flp

import (
	"cmp"
	"encoding/binary"
	"slices"
)

// Shape describes how a project file is built, in numbers only. It exists so
// that people can help us learn the format without sharing their music: it has
// no names, no notes, no settings and no paths.
type Shape struct {
	SavedBy string       `json:"saved_by"`
	PPQ     int          `json:"ticks_per_beat"`
	Events  []EventShape `json:"events"`
	Mixer   MixerShape   `json:"mixer"`
	Clips   []ClipShape  `json:"clips"`
	Links   []LinkShape  `json:"links"`
}

type EventShape struct {
	ID    int `json:"id"`
	Count int `json:"count"`
	Min   int `json:"min_size"`
	Max   int `json:"max_size"`
}

type MixerShape struct {
	Tracks     int            `json:"tracks"`
	SlotCounts map[string]int `json:"tracks_by_slot_count"`
	Effects    int            `json:"effects"`
	IndexFirst *bool          `json:"index_first"` // nil if the file does not tell
	TrackOrder []int          `json:"event_order"` // event ids of the first track with an effect
	Values     int            `json:"values"`
	ValueSize  int            `json:"value_bytes_left_over"`
	ValueKinds []int          `json:"value_kinds"`
	Numbers    []uint32       `json:"track_numbers"` // of the first slot of each track in the values
	OtherValue []uint32       `json:"other_values"`  // targets of kind 0
	Wrappers   [][3]uint32    `json:"wrappers"`      // track, slot from 0, and the number at byte 4 of each effect
	Problem    string         `json:"problem,omitempty"`
}

type ClipShape struct {
	Bytes   int    `json:"bytes"`
	Stride  int    `json:"record_size"`
	Problem string `json:"problem,omitempty"`
}

// LinkShape says which target automation records of one kind name.
type LinkShape struct {
	Event  int    `json:"event"`
	Size   int    `json:"size"`
	Target uint32 `json:"target"`
	Count  int    `json:"count"`
}

// Describe builds the Shape.
func (f *File) Describe() Shape {
	s := Shape{SavedBy: f.Version(), PPQ: int(f.PPQ), Clips: []ClipShape{}, Links: []LinkShape{}}
	by := map[int]*EventShape{}
	links := map[LinkShape]int{}
	for _, e := range f.Events {
		id, n := int(e.ID), len(e.Data)
		if by[id] == nil {
			by[id] = &EventShape{ID: id, Min: n}
		}
		by[id].Count++
		by[id].Min, by[id].Max = min(by[id].Min, n), max(by[id].Max, n)
		switch e.ID {
		case evPlaylist:
			c := ClipShape{Bytes: n}
			var err error
			c.Stride, err = clipStride(e.Data)
			c.Problem = Code(err)
			s.Clips = append(s.Clips, c)
		case evLinkMIDI, evLinkInternal, evPatternCtrl, evFirstValues:
			first, step := linkTarget, max(n, 1)
			if e.ID == evPatternCtrl || e.ID == evFirstValues {
				first, step = 4, paramRecord
			}
			for p := first; p+4 <= n && len(links) < 200; p += step {
				links[LinkShape{Event: id, Size: n, Target: binary.LittleEndian.Uint32(e.Data[p:])}]++
			}
		}
	}
	for _, e := range by {
		s.Events = append(s.Events, *e)
	}
	slices.SortFunc(s.Events, func(a, b EventShape) int { return a.ID - b.ID })
	for l, n := range links {
		l.Count = n
		s.Links = append(s.Links, l)
	}
	slices.SortFunc(s.Links, func(a, b LinkShape) int {
		return cmp.Or(a.Event-b.Event, a.Size-b.Size, cmp.Compare(a.Target, b.Target))
	})
	s.Mixer = f.mixerShape()
	return s
}

func (f *File) mixerShape() MixerShape {
	m := MixerShape{SlotCounts: map[string]int{}, TrackOrder: []int{}, ValueKinds: []int{}, Numbers: []uint32{}, OtherValue: []uint32{}, Wrappers: [][3]uint32{}}
	for _, e := range f.Events {
		if e.ID != evMixerParams {
			continue
		}
		m.Values, m.ValueSize = len(e.Data)/paramRecord, len(e.Data)%paramRecord
		for i := 0; i+paramRecord <= len(e.Data); i += paramRecord {
			v := binary.LittleEndian.Uint32(e.Data[i+4:])
			if v&0xFFFF == 0 && len(m.OtherValue) < 20 {
				m.OtherValue = append(m.OtherValue, v)
			}
			if k := int(v & 0xFFFF); !slices.Contains(m.ValueKinds, k) && len(m.ValueKinds) < 400 {
				m.ValueKinds = append(m.ValueKinds, k)
			}
		}
		slices.Sort(m.ValueKinds)
	}
	spans, err := f.insertSpans()
	if err != nil {
		m.Problem = Code(err)
		return m
	}
	m.Tracks = len(spans)
	for _, s := range spans {
		slots, has := 0, false
		for _, e := range f.Events[s.from:s.to] {
			if e.ID == evSlotIndex {
				slots++
			}
			if e.ID == evPluginWrap {
				has = true
				m.Effects++
			}
		}
		m.SlotCounts[itoa(slots)]++
		if has && len(m.TrackOrder) == 0 {
			for _, e := range f.Events[s.from:min(s.to, s.from+200)] {
				m.TrackOrder = append(m.TrackOrder, int(e.ID))
			}
		}
	}
	first, known, err := f.indexFirst(spans)
	if known {
		m.IndexFirst = &first
	}
	mixer, e := f.Mixer()
	for _, in := range mixer {
		for _, slot := range in.Slots {
			for _, i := range slot.content {
				if d := f.Events[i].Data; f.Events[i].ID == evPluginWrap && len(d) >= 8 && len(m.Wrappers) < 200 {
					m.Wrappers = append(m.Wrappers, [3]uint32{uint32(in.Track), uint32(slot.Index - 1), binary.LittleEndian.Uint32(d[4:])})
				}
			}
		}
	}
	if e == nil {
		var numbers [][]uint32
		numbers, e = f.slotNumbers(mixer)
		for _, n := range numbers {
			if len(n) > 0 {
				m.Numbers = append(m.Numbers, n[0])
			}
		}
	}
	if err == nil {
		err = e
	}
	m.Problem = Code(err)
	return m
}

func itoa(n int) string {
	if n >= 10 {
		return itoa(n/10) + string(rune('0'+n%10))
	}
	return string(rune('0' + n))
}
