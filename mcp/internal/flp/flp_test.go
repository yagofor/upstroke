package flp

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"
)

// No real project is stored here, so the tests build files from the parts the
// package reads, in the order and sizes seen in a project saved by FL Studio
// 26.2.1. That proves the logic, not that FL Studio accepts the result.

func u16(v int) []byte { return binary.LittleEndian.AppendUint16(nil, uint16(v)) }
func u32(v int) []byte { return binary.LittleEndian.AppendUint32(nil, uint32(v)) }
func str(s string) []byte {
	var b []byte
	for _, c := range append(utf16.Encode([]rune(s)), 0) {
		b = binary.LittleEndian.AppendUint16(b, c)
	}
	return b
}

type build struct {
	indexFirst bool
	slots      int
	effects    map[int]map[int]string // track → slot from 1 → plugin
	extra      []Event
	clips      [][3]int // tick, source, track
	stride     int
	mix        map[[2]int]uint32 // track, slot from 1 → mix level
}

// slotTarget numbers slots as the scripting documentation does.
func slotTarget(track, slot int) uint32 { return uint32(0x2000 | track<<6 | slot) }

// record is one entry of a list of values, link one automation link.
func record(target, v uint32) []byte { return slices.Concat(u32(0), u32(int(target)), u32(int(v))) }
func link(target uint32) []byte {
	return slices.Concat(u16(0), []byte{1, 0}, u32(6), u32(int(target)), u32(8), u32(469))
}

func (b build) file() []byte {
	ev := []Event{{evVersion, []byte("26.2.0.1\x00")}, {0xC0000101, str("FL Studio 26.2.0.1")}, {evTempo, u32(140000)},
		{0x100, []byte{0}}, {evPatternNew, u16(1)}, {evPatternName, str("Davul")},
		{evChannelNew, u16(0)}, {evPluginID, str("Sampler")}, {evPluginName, str("Kick")}}
	ev = append(ev, b.extra...)
	values := record(0x14000000, 1) // FL Studio's list starts with a value of no track
	value := func(id, v uint32) { values = append(values, record(id, v)...) }
	ev = append(ev, Event{evArrangeNew, u16(0)}, Event{evArrangeName, str("Arrangement")})
	var clips []byte
	for _, c := range b.clips {
		r := make([]byte, b.stride)
		binary.LittleEndian.PutUint32(r, uint32(c[0]))
		binary.LittleEndian.PutUint16(r[4:], clipBase)
		binary.LittleEndian.PutUint16(r[6:], uint16(c[1]))
		binary.LittleEndian.PutUint32(r[8:], 384)
		binary.LittleEndian.PutUint16(r[12:], uint16(500-c[2]))
		r[b.stride-1] = byte(c[0]) // unknown bytes must travel with the clip
		clips = append(clips, r...)
	}
	ev = append(ev, Event{evPlaylist, clips})
	for t := range 4 {
		ev = append(ev, Event{evInsertFlags, make([]byte, 12)}, Event{evInsertName, str("T")}, Event{53, []byte{1}})
		for s := range b.slots {
			mark := Event{evSlotIndex, u16(s)}
			if b.indexFirst {
				ev = append(ev, mark)
			}
			if p := b.effects[t][s+1]; p != "" {
				ev = append(ev, Event{evPluginID, str("Fruity Wrapper")}, Event{evPluginWrap, []byte{1, 2, 3, 4, byte(s), 0, 0, 0, 9}},
					Event{evPluginName, str(p)}, Event{evSlotIcon, u32(7)}, Event{evSlotColor, u32(9)}, Event{41, []byte{1}}, Event{evPluginData, bytes.Repeat([]byte(p), 90)})
			}
			if !b.indexFirst {
				ev = append(ev, mark)
			}
			mix, on := uint32(1000*t+s), uint32(s%2)
			if v, ok := b.mix[[2]int{t, s + 1}]; ok {
				mix, on = v, 1
			}
			value(slotTarget(t, s)<<16|0x1F00, on)
			value(slotTarget(t, s)<<16|0x1F01, mix)
		}
		for _, low := range []uint32{0x1FC0, 0x1FC1, 0x1FC2, 0x1FD0, 0x1FD1, 0x1FD2, 0x1FD8, 0x1FD9, 0x1FDA, 0x1FE0, 0x1FE1, 0x1FE2} {
			value(slotTarget(t, 0)<<16|low, 12800)
		}
		ev = append(ev, Event{evInsertRoute, []byte{1}}, Event{165, u32(3)}, Event{166, u32(1)}, Event{49, []byte{0}}, Event{evInsertIn, u32(-1)}, Event{evInsertOut, u32(0)})
	}
	ev = append(ev, Event{evMixerParams, values}, Event{77, u16(9)})
	f := &File{Events: ev, head: append(append([]byte("FLhd"), u32(6)...), 0, 0, 1, 0, 96, 0, 'F', 'L', 'd', 't')}
	return f.Bytes()
}

func level(t *testing.T, f *File, track, slot int) uint32 {
	t.Helper()
	for _, e := range f.Events {
		if e.ID == evMixerParams {
			for i := 0; i < len(e.Data); i += 12 {
				if binary.LittleEndian.Uint32(e.Data[i+4:]) == slotTarget(track, slot-1)<<16|0x1F01 {
					return binary.LittleEndian.Uint32(e.Data[i+8:])
				}
			}
		}
	}
	t.Fatal("no level")
	return 0
}

func TestMoveEffect(t *testing.T) {
	for _, indexFirst := range []bool{false, true} {
		for _, count := range []int{10, 25} {
			own, other := slotTarget(1, 0)<<16|0x0005, slotTarget(2, 0)<<16|0x8005
			b := build{indexFirst: indexFirst, slots: count, effects: map[int]map[int]string{
				1: {1: "EQ", 2: "Comp", 4: "Reverb"}, 2: {1: "Delay"}, 3: {count: "Limiter"}},
				extra: []Event{{evPatternCtrl, append(record(own, 1), record(other, 2)...)}, {evFirstValues, record(own, 1)},
					{evLinkInternal, link(own)}, {evLinkMIDI, link(slotTarget(1, 3)<<16 | 0x8005)}, {evLinkInternal, link(other)},
					{evLinkInternal, link(slotTarget(1, 0)<<16 | 0x1FC0)}}} // the track's volume stays
			raw := b.file()
			f, err := Parse(raw)
			if err != nil {
				t.Fatal(err)
			}
			g, res, err := f.MoveEffect(1, 1, 4, "EQ")
			if err != nil {
				t.Fatal(err)
			}
			if got := res.After[:5]; !slices.Equal(got, []string{"Comp", "", "Reverb", "EQ", ""}) {
				t.Errorf("order %q", got)
			}
			if res.Links != 3 {
				t.Errorf("links %d", res.Links)
			}
			if level(t, g, 1, 4) != 1000 || level(t, g, 1, 1) != 1001 || level(t, g, 1, 3) != 1003 || level(t, g, 1, 5) != 1004 {
				t.Error("levels did not follow the effects")
			}
			// Moving back must restore the file exactly.
			h, _, err := g.MoveEffect(1, 4, 1, "EQ")
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(h.Bytes(), raw) {
				t.Error("moving back does not restore the file")
			}
			if !bytes.Equal(f.Bytes(), raw) {
				t.Error("the original was modified")
			}
		}
	}
}

func TestMoveRefusals(t *testing.T) {
	b := build{slots: 10, effects: map[int]map[int]string{1: {1: "EQ", 2: "Comp"}}}
	f, err := Parse(b.file())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		track, from, to int
		want, code      string
	}{
		{1, 1, 2, "Comp", "target_changed"}, {1, 5, 2, "", "slot_empty"}, {1, 1, 11, "EQ", "no_such_slot"},
		{1, 1, 1, "EQ", "no_such_slot"}, {9, 1, 2, "EQ", "no_such_track"}, {-1, 1, 2, "EQ", "no_such_track"},
	} {
		if _, _, err := f.MoveEffect(c.track, c.from, c.to, c.want); Code(err) != c.code {
			t.Errorf("%+v: %v", c, err)
		}
	}
	// A link of an unknown form that may name the effect.
	b.extra = []Event{{evLinkInternal, append(u32(0), link(slotTarget(1, 0)<<16|5)...)}}
	f, _ = Parse(b.file())
	if _, _, err := f.MoveEffect(1, 1, 2, "EQ"); Code(err) != "links_unknown" {
		t.Error(err)
	}
	// One effect in the middle only: its wrapper tells which slot it is in. A new
	// project is like that, with a limiter in the master's last slot.
	for _, first := range []bool{false, true} {
		f, _ = Parse(build{indexFirst: first, slots: 10, effects: map[int]map[int]string{0: {10: "Limiter"}, 1: {5: "EQ"}}}.file())
		m, err := f.Mixer()
		if err != nil || m[1].Slots[4].Label() != "EQ" || m[0].Slots[9].Label() != "Limiter" {
			t.Error(first, err)
		}
	}
	// Without that the file does not reveal the layout.
	f, _ = Parse(build{slots: 10, effects: map[int]map[int]string{1: {5: "EQ"}}}.file())
	for i, e := range f.Events {
		if e.ID == evPluginWrap {
			f.Events[i].Data = []byte{1}
		}
	}
	if _, err := f.Mixer(); Code(err) != "slot_layout" {
		t.Error(err)
	}
}

func TestClips(t *testing.T) {
	for _, stride := range []int{32, 60, 80} {
		b := build{slots: 10, stride: stride, clips: [][3]int{{0, clipBase + 1, 1}, {384, 0, 2}, {768, clipBase + 1, 1}}}
		f, err := Parse(b.file())
		if err != nil {
			t.Fatal(err)
		}
		beat := 1.0
		g, err := f.EditClips(0, []ClipEdit{{Op: "delete", Clip: 1}, {Op: "move", Clip: 2, Track: 7, Beat: &beat}, {Op: "duplicate", Clip: 0, Track: 3}})
		if err != nil {
			t.Fatal(err)
		}
		a, err := g.Arrangements()
		if err != nil {
			t.Fatal(err)
		}
		c := a[0].Clips
		if len(c) != 3 || c[0].Name != "Davul" || c[2].Track != 7 || c[2].StartBeat != 1 || c[1].Track != 3 {
			t.Errorf("stride %d: %+v", stride, c)
		}
		if _, err := f.EditClips(0, []ClipEdit{{Op: "delete", Clip: 3}}); Code(err) != "no_such_clip" {
			t.Error(err)
		}
	}
}

func TestCompare(t *testing.T) {
	f, _ := Parse(build{slots: 10, effects: map[int]map[int]string{1: {1: "EQ", 2: "Comp"}}}.file())
	g, _, err := f.MoveEffect(1, 1, 2, "EQ")
	if err != nil {
		t.Fatal(err)
	}
	if d := Compare(f, f, 100); len(d) != 0 {
		t.Error(d)
	}
	if d := Compare(f, g, 100); len(d) == 0 || len(d) > 40 {
		t.Error(len(d))
	}
}

// The first bytes of an empty project saved by FL Studio 26.2.1, without the
// texts of the user. Its two ids above 255 were read wrongly once.
func TestLongIDs(t *testing.T) {
	ev := []byte{199, 12}
	ev = append(ev, "26.2.1.5872\x00"...)
	ev = append(ev, 159, 0xF0, 0x16, 0, 0, 169, 15, 0, 0, 0, 28, 1, 0xAC, 1, 1, 0, 0xC0, 54)
	name := str("FL Studio 26.2.1.5872.5872")
	ev = append(append(ev, name...), 37, 1, 156, 0xD0, 0xFB, 1, 0, 195, 2, 0, 0, 0xAC, 0, 1, 0, 0, 0, 237, 1, 7)
	file := func(ev []byte) []byte {
		return slices.Concat([]byte("FLhd"), u32(6), []byte{0, 0, 5, 0, 96, 0}, []byte("FLdt"), u32(len(ev)), ev)
	}
	if len(name) != 54 {
		t.Fatal(len(name))
	}
	f, err := Parse(file(ev))
	if err != nil {
		t.Fatal(err)
	}
	var ids []uint32
	for _, e := range f.Events {
		ids = append(ids, e.ID)
	}
	if !slices.Equal(ids, []uint32{199, 159, 169, 28, 0xC0000101, 37, 156, 195, 0x100, 237}) || f.Tempo() != 130 {
		t.Errorf("%x %v", ids, f.Tempo())
	}
	for _, bad := range [][]byte{{0xAC, 1}, {0xAC, 5, 0, 0, 0, 1}, {0xAC, 1, 1, 0, 0x10, 1}, {0xAC, 1, 1, 0, 0xC0, 9, 1}} {
		if _, err := Parse(file(bad)); err == nil {
			t.Errorf("%x accepted", bad)
		}
	}
}

// Real projects hold names, so they are not stored here. This runs when a folder
// with some is given.
func TestRealFiles(t *testing.T) {
	dir := os.Getenv("UPSTROKE_TEST_FLP")
	if dir == "" {
		t.Skip("UPSTROKE_TEST_FLP is not set")
	}
	list, _ := filepath.Glob(filepath.Join(dir, "*.flp"))
	for _, name := range list {
		b, _ := os.ReadFile(name)
		f, err := Parse(b)
		if err != nil {
			t.Errorf("%s: %v", filepath.Base(name), err)
			continue
		}
		s := f.Describe()
		t.Logf("%s: tempo %v, %d tracks, %d effects, clips %+v, problem %q", filepath.Base(name), f.Tempo(), s.Mixer.Tracks, s.Mixer.Effects, s.Clips, s.Mixer.Problem)
		if f.Tempo() < 10 || f.Tempo() > 522 || s.Mixer.Problem != "" || s.Mixer.Tracks < 2 {
			t.Errorf("%s: %+v", filepath.Base(name), s.Mixer)
		}
	}
}

func FuzzParse(f *testing.F) {
	raw := build{slots: 10, stride: 60, clips: [][3]int{{0, clipBase + 1, 1}}, effects: map[int]map[int]string{1: {1: "EQ", 2: "Comp"}}}.file()
	f.Add(raw)
	r := rand.New(rand.NewSource(1))
	for range 50 {
		b := slices.Clone(raw)
		for range 3 {
			b[r.Intn(len(b))] = byte(r.Int())
		}
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		p, err := Parse(b)
		if err != nil {
			return
		}
		p.Patterns()
		p.ChannelRack()
		p.Arrangements()
		if m, err := p.Mixer(); err == nil && len(m) > 1 && len(m[1].Slots) > 1 {
			p.MoveEffect(1, 1, 2, m[1].Slots[0].Label())
		}
		beat := 3.0
		p.EditClips(0, []ClipEdit{{Op: "move", Clip: 0, Beat: &beat}})
	})
}

func TestDescribeHasNoContent(t *testing.T) {
	b := build{slots: 10, stride: 60, clips: [][3]int{{0, clipBase + 1, 1}}, effects: map[int]map[int]string{1: {1: "SecretEQ", 2: "Comp"}},
		extra: []Event{{evLinkInternal, link(slotTarget(1, 0)<<16 | 5)}}}
	f, err := Parse(b.file())
	if err != nil {
		t.Fatal(err)
	}
	out, _ := json.Marshal(f.Describe())
	for _, s := range []string{"Secret", "Davul", "Kick", "Comp"} {
		if strings.Contains(string(out), s) {
			t.Errorf("%q in %s", s, out)
		}
	}
	s := f.Describe()
	if s.Mixer.IndexFirst == nil || *s.Mixer.IndexFirst || s.Mixer.Effects != 2 || s.Clips[0].Stride != 60 || len(s.Links) != 1 || s.Links[0].Target != slotTarget(1, 0)<<16|5 ||
		len(s.Mixer.OtherValue) != 1 || !slices.Equal(s.Mixer.Numbers, []uint32{0x2000, 0x2040, 0x2080, 0x20C0}) || s.Mixer.Problem != "" {
		t.Errorf("%s", out)
	}
}

// The other packages test with a file written here.
func TestSample(t *testing.T) {
	want := build{slots: 25, stride: 60, clips: [][3]int{{0, clipBase + 1, 1}, {384, 0, 2}},
		effects: map[int]map[int]string{1: {1: "EQ", 2: "Comp", 4: "Reverb"}, 2: {1: "Delay"}}}.file()
	const name = "../../testdata/synthetic.flp"
	if os.Getenv("UPDATE") != "" {
		os.WriteFile(name, want, 0o644)
	}
	if got, err := os.ReadFile(name); err != nil || !bytes.Equal(got, want) {
		t.Error("run UPDATE=1 go test ./internal/flp", err)
	}
}

// realProject is built like the test project of a real FL Studio 26.2.1, from the
// two reports about it: the same events in the same places with the same sizes,
// 18 tracks with 10 slots, and 577 values.
func realProject(number func(track, slot int) uint32) *File {
	var ev []Event
	fill := func(to int) {
		for len(ev) < to {
			ev = append(ev, Event{43, []byte{0}})
		}
	}
	wrap := func(n, slot byte) []byte {
		b := bytes.Repeat([]byte{n}, 52)
		copy(b[4:], []byte{slot, 0, 0, 0})
		return b
	}
	state := func(n byte, size int) []byte { return bytes.Repeat([]byte{n}, size) }
	effect := func(n, slot byte, plugin, name string, size int) {
		ev = append(ev, Event{evPluginID, str(plugin)}, Event{evPluginWrap, wrap(n, slot)})
		if name != "" {
			ev = append(ev, Event{evPluginName, str(name)})
		}
		ev = append(ev, Event{155, u32(0)}, Event{128, u32(0x565148)}, Event{41, []byte{0}}, Event{evPluginData, state(n, size)})
	}
	ev = append(ev, Event{evVersion, []byte("26.2.1.5872\x00")})
	fill(50)
	automated := number(1, 2)<<16 | 6
	ev = append(ev, Event{evFirstValues, record(automated, 33)})
	fill(54)
	ev = append(ev, Event{evLinkInternal, link(automated)})
	for range 3 {
		ev = append(ev, Event{evLinkMIDI, link(5)})
	}
	const tracks, slots = 18, 10
	// Track 0 has a flags event, one more, ten slots and six events at its end;
	// the last slot of the master is not empty in the reports' "event_order".
	fill(1377 - 2 - (2 + slots + 6 + 6))
	values := record(0x14000000, 1)
	for t := range tracks {
		ev = append(ev, Event{evInsertFlags, make([]byte, 12)}, Event{53, []byte{0}})
		for s := range slots {
			switch {
			case t == 0 && s == slots-1:
				effect(9, 9, "Fruity Limiter", "", 169)
			case t == 1 && s == 0:
				effect(1, 0, "Fruity Parametric EQ 2", "Fruity parametric EQ 2", 354)
			case t == 1 && s == 1:
				effect(2, 1, "Fruity Limiter", "", 169)
			case t == 1 && s == 2:
				effect(3, 2, "Fruity Reeverb 2", "", 66)
			}
			ev = append(ev, Event{evSlotIndex, u16(s)})
			mix := uint32(12800)
			if t == 1 && s == 2 {
				mix = 6400
			}
			values = append(values, record(number(t, s)<<16|0x1F00, 1)...)
			values = append(values, record(number(t, s)<<16|0x1F01, mix)...)
		}
		for _, low := range []uint32{0x1FC0, 0x1FC1, 0x1FC2, 0x1FD0, 0x1FD1, 0x1FD2, 0x1FD8, 0x1FD9, 0x1FDA, 0x1FE0, 0x1FE1, 0x1FE2} {
			values = append(values, record(number(t, 0)<<16|low, 12800)...)
		}
		ev = append(ev, Event{evInsertRoute, []byte{1}}, Event{165, u32(3)}, Event{166, u32(1)}, Event{49, []byte{0}},
			Event{evInsertIn, u32(-1)}, Event{evInsertOut, u32(0)})
	}
	fill(1716)
	ev = append(ev, Event{evMixerParams, values})
	return &File{Events: ev, head: append(append([]byte("FLhd"), u32(6)...), 0, 0, 6, 0, 96, 0, 'F', 'L', 'd', 't')}
}

// changedByFL is what FL Studio itself changed in that project when a person moved
// the effect from slot 3 of track 1 to slot 1, copied from the reports. Left out
// is event 208, the state of the windows.
const changedByFL = `[{"event":216,"kind":"changed","offsets":[6],"size":12,"at":50},{"event":227,"kind":"changed","offsets":[10],"size":20,"at":54},
{"event":201,"kind":"removed","size":46,"at":1377},{"event":212,"kind":"removed","size":52,"at":1378},{"event":203,"kind":"removed","size":46,"at":1379},
{"event":201,"kind":"added","size":34,"at":1377},{"event":212,"kind":"added","size":52,"at":1378},
{"event":213,"kind":"removed","size":354,"at":1383},{"event":213,"kind":"added","size":66,"at":1382},
{"event":201,"kind":"removed","size":30,"at":1385},{"event":212,"kind":"removed","size":52,"at":1386},
{"event":201,"kind":"added","size":46,"at":1384},{"event":212,"kind":"added","size":52,"at":1385},{"event":203,"kind":"added","size":46,"at":1386},
{"event":213,"kind":"removed","size":169,"at":1390},{"event":213,"kind":"added","size":354,"at":1390},
{"event":201,"kind":"removed","size":34,"at":1392},{"event":212,"kind":"removed","size":52,"at":1393},
{"event":201,"kind":"added","size":30,"at":1392},{"event":212,"kind":"added","size":52,"at":1393},
{"event":213,"kind":"removed","size":66,"at":1397},{"event":213,"kind":"added","size":169,"at":1397},
{"event":225,"kind":"changed","offsets":[417,465],"size":6924,"at":1716}]`

// The same move by us must change exactly what FL Studio changed, however slots
// are numbered. The third report says how FL Studio 26.2.1 does it.
func TestMoveLikeFLStudio(t *testing.T) {
	var want []Change
	if err := json.Unmarshal([]byte(changedByFL), &want); err != nil {
		t.Fatal(err)
	}
	for name, number := range map[string]func(track, slot int) uint32{
		"documented": slotTarget,
		"high":       func(t, s int) uint32 { return uint32(0x8000 + t*64 + s) },
		"odd":        func(t, s int) uint32 { return uint32(0x4FC0 + t*64 + s) },
		"26.2.1":     func(t, s int) uint32 { return uint32(0x7000 + (t+t/17*484)*64 + s) }, // from the third report
		"wide":       func(t, s int) uint32 { return uint32(0x8000 + t*256 + s) },
	} {
		f, err := Parse(realProject(number).Bytes())
		if err != nil {
			t.Fatal(err)
		}
		if m := f.Describe().Mixer; m.Tracks != 18 || m.Effects != 4 || m.Values != 577 || m.Problem != "" || *m.IndexFirst || len(m.Numbers) != 18 {
			t.Errorf("%s: not like the report: %+v", name, m)
		}
		g, res, err := f.MoveEffect(1, 3, 1, "Fruity Reeverb 2")
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got := Compare(f, g, 100); res.Links != 1 || !slices.EqualFunc(got, want, func(a, b Change) bool {
			return a.Event == b.Event && a.Kind == b.Kind && a.Size == b.Size && a.At == b.At && slices.Equal(a.Offset, b.Offset)
		}) {
			t.Errorf("%s: %d links\n got %+v\nwant %+v", name, res.Links, got, want)
		}
		// FL Studio reads the slot from byte 4 of the wrapper as well. A copy that
		// kept the old number there opened with the effects in their old places.
		m, _ := g.Mixer()
		for _, slot := range m[1].Slots {
			for _, i := range slot.content {
				if e := g.Events[i]; e.ID == evPluginWrap && int(e.Data[4]) != slot.Index-1 {
					t.Errorf("%s: slot %d is called %d in its wrapper", name, slot.Index, e.Data[4])
				}
			}
		}
		h, _, err := g.MoveEffect(1, 1, 3, "Fruity Reeverb 2")
		if err != nil || !bytes.Equal(h.Bytes(), f.Bytes()) {
			t.Errorf("%s: moving back does not restore the file: %v", name, err)
		}
	}
	// An effect that calls itself something else than its slot is not touched.
	f, _ := Parse(realProject(slotTarget).Bytes())
	m, _ := f.Mixer()
	for _, i := range m[1].Slots[1].content {
		if f.Events[i].ID == evPluginWrap {
			f.Events[i].Data[4] = 7
		}
	}
	if _, _, err := f.MoveEffect(1, 3, 1, "Fruity Reeverb 2"); Code(err) != "slot_index" {
		t.Error(err)
	}
	// Numbers that make no sense are refused.
	f, _ = Parse(realProject(func(t, s int) uint32 { return uint32(0x8000 + 64*(20-t) + s) }).Bytes())
	if _, _, err := f.MoveEffect(1, 3, 1, "Fruity Reeverb 2"); Code(err) != "mixer_values" {
		t.Error(err)
	}
}
