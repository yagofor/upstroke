package flp

import (
	"bytes"
	"math/rand"
	"slices"
	"strings"
	"testing"
	"time"
)

// Broken files must be refused quickly, whatever they contain.
func TestBrokenFilesAreFast(t *testing.T) {
	raw := build{slots: 10, stride: 60, clips: [][3]int{{0, clipBase + 1, 1}, {9, 0, 2}}, effects: map[int]map[int]string{1: {1: "EQ", 2: "Comp"}}}.file()
	r := rand.New(rand.NewSource(1))
	for i := range 20000 {
		b := slices.Clone(raw)
		for range 1 + r.Intn(4) {
			switch p := r.Intn(len(b)); r.Intn(3) {
			case 0:
				b[p] = byte(r.Int())
			case 1:
				b = slices.Delete(b, p, min(len(b), p+r.Intn(9)))
			default:
				b = slices.Insert(b, p, byte(r.Int()), byte(r.Int()))
			}
		}
		begin := time.Now()
		if p, err := Parse(b); err == nil {
			p.Arrangements()
			if m, err := p.Mixer(); err == nil && len(m) > 1 && len(m[1].Slots) > 1 {
				p.MoveEffect(1, 1, 2, m[1].Slots[0].Label())
			}
			beat := 3.0
			p.EditClips(0, []ClipEdit{{Op: "move", Clip: 0, Beat: &beat}})
		}
		if d := time.Since(begin); d > time.Second {
			t.Fatalf("case %d took %v", i, d)
		}
	}
}

// A small file can ask for a lot of memory: with very many events, or with a long
// name that every clip repeats.
func TestLimits(t *testing.T) {
	wrap := func(events []byte) []byte {
		b := slices.Concat([]byte("FLhd"), u32(6), []byte{0, 0, 1, 0, 96, 0}, []byte("FLdt"), u32(len(events)), events)
		return b
	}
	if _, err := Parse(wrap(make([]byte, 2*maxEvents))); err != nil {
		t.Error(err)
	}
	if _, err := Parse(wrap(make([]byte, 2*maxEvents+2))); Code(err) != "too_large" {
		t.Error(err)
	}
	if _, err := Parse(make([]byte, MaxSize+1)); Code(err) != "too_large" {
		t.Error(err)
	}

	many := build{slots: 10, stride: 32, clips: make([][3]int, maxClips+1), extra: []Event{{evPluginName, str(strings.Repeat("ş", 100_000))}}}
	for i := range many.clips {
		many.clips[i] = [3]int{i, 0, 1}
	}
	f, err := Parse(many.file())
	if err != nil {
		t.Fatal(err)
	}
	if n := f.ChannelRack()[0].Name; n != strings.Repeat("ş", maxText)+"…" {
		t.Errorf("%d bytes", len(n))
	}
	if _, err := f.Arrangements(); Code(err) != "too_large" {
		t.Error(err)
	}
	many.clips = many.clips[1:]
	if f, err = Parse(many.file()); err != nil {
		t.Fatal(err)
	}
	if a, err := f.Arrangements(); err != nil || len(a[0].Clips) != maxClips {
		t.Error(err)
	}

	many = build{slots: maxSlots + 1, stride: 32}
	if f, err = Parse(many.file()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Mixer(); Code(err) != "slot_layout" {
		t.Error(err)
	}
	for text, want := range map[string]string{strings.Repeat("🎹", maxText): strings.Repeat("🎹", maxText), strings.Repeat("🎹", maxText+1): strings.Repeat("🎹", maxText) + "…", "": ""} {
		if got := (Event{evTitle, str(text)}).text(); got != want {
			t.Errorf("%q", got)
		}
	}
	if got := (Event{evVersion, bytes.Repeat([]byte("1"), 5000)}).text(); got != strings.Repeat("1", maxText)+"…" {
		t.Errorf("%q", got)
	}
}
