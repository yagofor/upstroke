// Package flp reads and edits FL Studio project files.
//
// Image-Line does not document the format, so the package is built to refuse
// rather than guess: a file is only accepted if writing it back unchanged gives
// the same bytes, every edit checks the structure it relies on, and events it
// does not know are carried along untouched.
package flp

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"unicode/utf16"
)

// Limits on what a hostile or broken file can make us use. Projects have some
// thousand events and thousand clips; what makes a file large is plugin data.
const (
	MaxSize   = 128 << 20
	maxEvents = 400_000
	maxClips  = 50_000
	maxSlots  = 64  // effect slots of one mixer track; FL Studio has 10
	maxText   = 200 // characters of a name; the rest is cut
)

// Error is a refusal with a stable code that callers can act on.
type Error struct{ Code, Detail string }

func (e *Error) Error() string {
	if e.Detail == "" {
		return e.Code
	}
	return e.Code + ": " + e.Detail
}

func refuse(code, format string, args ...any) error {
	return &Error{code, fmt.Sprintf(format, args...)}
}

// Code returns the refusal code of err, or "" if it has none.
func Code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// Event ids used by this package. Below 64 the payload is one byte, below 128
// two, below 192 four; from 192 on a length comes first. Newer versions of FL
// Studio also have ids above 255: the byte evExtended, then the id with 32 bits,
// whose highest four bits say in the same way how long the payload is.
const (
	evExtended     = 172
	evChannelNew   = 64
	evPatternNew   = 65
	evSlotIndex    = 98
	evArrangeNew   = 99
	evSlotColor    = 128
	evInsertOut    = 147
	evInsertIn     = 154
	evSlotIcon     = 155
	evTempo        = 156
	evPatternName  = 193
	evTitle        = 194
	evVersion      = 199
	evPluginID     = 201 // internal plugin name
	evPluginName   = 203 // name given by the user
	evInsertName   = 204
	evPluginWrap   = 212
	evPluginData   = 213
	evFirstValues  = 216 // values of automated controls at the start of the song
	evPatternCtrl  = 223
	evPatternNotes = 224
	evMixerParams  = 225
	evLinkMIDI     = 226
	evLinkInternal = 227
	evPlaylist     = 233
	evInsertRoute  = 235
	evInsertFlags  = 236
	evTrackData    = 238
	evTrackName    = 239
	evArrangeName  = 241
)

// Event is one record of the project's event stream.
type Event struct {
	ID   uint32
	Data []byte
}

// Sizes of a payload.
const (
	sizeByte = iota
	sizeWord
	sizeLong
	sizeGiven // the length comes first
	sizeUnknown
)

func sizeOf(id uint32) int {
	if id < 256 {
		return int(id >> 6)
	}
	if id>>28&3 != 0 {
		return sizeUnknown
	}
	return int(id >> 30)
}

// File is a parsed project.
type File struct {
	Format   int16
	Channels uint16
	PPQ      uint16
	Events   []Event

	head []byte // everything before the event chunk's length
	tail []byte // anything after the event chunk
}

// Parse reads a project and proves that it can be written back unchanged.
func Parse(b []byte) (*File, error) {
	if len(b) > MaxSize {
		return nil, refuse("too_large", "%d bytes", len(b))
	}
	if len(b) < 22 || string(b[:4]) != "FLhd" {
		return nil, refuse("not_a_project", "missing FLhd header")
	}
	hl := int(binary.LittleEndian.Uint32(b[4:]))
	if hl < 6 || hl > 1024 || len(b) < 8+hl+8 {
		return nil, refuse("not_a_project", "header length %d", hl)
	}
	d := 8 + hl
	if string(b[d:d+4]) != "FLdt" {
		return nil, refuse("not_a_project", "missing FLdt chunk")
	}
	size := int64(binary.LittleEndian.Uint32(b[d+4:]))
	start := d + 8
	if size > int64(len(b)-start) {
		return nil, refuse("truncated", "file ends early")
	}
	f := &File{
		Format:   int16(binary.LittleEndian.Uint16(b[8:])),
		Channels: binary.LittleEndian.Uint16(b[10:]),
		PPQ:      binary.LittleEndian.Uint16(b[12:]),
		head:     b[:d+4],
		tail:     b[start+int(size):],
	}
	data := b[start : start+int(size)]
	for pos := 0; pos < len(data); {
		id := uint32(data[pos])
		pos++
		if id == evExtended {
			if len(data)-pos < 4 {
				return nil, refuse("truncated", "an event id runs past the end")
			}
			if id = binary.LittleEndian.Uint32(data[pos:]); id < 256 {
				return nil, refuse("unknown_event", "%d as a long id", id)
			}
			pos += 4
		}
		n := 0
		switch sizeOf(id) {
		case sizeByte:
			n = 1
		case sizeWord:
			n = 2
		case sizeLong:
			n = 4
		case sizeUnknown:
			return nil, refuse("unknown_event", "%#x", id)
		default:
			shift := 0
			for {
				if pos >= len(data) || shift > 28 {
					return nil, refuse("truncated", "bad length for event %d", id)
				}
				c := data[pos]
				pos++
				n |= int(c&0x7f) << shift
				shift += 7
				if c&0x80 == 0 {
					break
				}
			}
		}
		if n < 0 || n > len(data)-pos {
			return nil, refuse("truncated", "event %d runs past the end", id)
		}
		if len(f.Events) == maxEvents {
			return nil, refuse("too_large", "more than %d events", maxEvents)
		}
		f.Events = append(f.Events, Event{id, data[pos : pos+n : pos+n]})
		pos += n
	}
	if !bytes.Equal(f.Bytes(), b) {
		return nil, refuse("not_reproducible", "this file cannot be written back byte for byte")
	}
	return f, nil
}

// Bytes writes the project.
func (f *File) Bytes() []byte {
	size := 0
	for _, e := range f.Events {
		size += len(e.Data) + 10
	}
	out := make([]byte, 0, len(f.head)+4+size+len(f.tail))
	out = append(out, f.head...)
	at := len(out)
	out = append(out, 0, 0, 0, 0)
	for _, e := range f.Events {
		if e.ID < 256 {
			out = append(out, byte(e.ID))
		} else {
			out = binary.LittleEndian.AppendUint32(append(out, evExtended), e.ID)
		}
		if sizeOf(e.ID) == sizeGiven {
			n := len(e.Data)
			for n >= 0x80 {
				out = append(out, byte(n)|0x80)
				n >>= 7
			}
			out = append(out, byte(n))
		}
		out = append(out, e.Data...)
	}
	binary.LittleEndian.PutUint32(out[at:], uint32(len(out)-at-4))
	return append(out, f.tail...)
}

// clone copies the event list; payloads are shared and must be replaced, not modified.
func (f *File) clone() *File {
	c := *f
	c.Events = append([]Event(nil), f.Events...)
	return &c
}

func (e Event) uint() uint32 {
	switch len(e.Data) {
	case 1:
		return uint32(e.Data[0])
	case 2:
		return uint32(binary.LittleEndian.Uint16(e.Data))
	case 4:
		return binary.LittleEndian.Uint32(e.Data)
	}
	return 0
}

// text decodes a string event and cuts it to maxText characters. FL Studio 11.5
// and later store UTF-16.
func (e Event) text() string {
	d := e.Data
	if e.ID != evVersion && len(d)%2 == 0 && (len(d) == 0 || bytes.HasSuffix(d, []byte{0, 0})) {
		u := make([]uint16, min(len(d)/2, 2*maxText+2)) // a character takes one or two
		for i := range u {
			u[i] = binary.LittleEndian.Uint16(d[2*i:])
		}
		for len(u) > 0 && u[len(u)-1] == 0 {
			u = u[:len(u)-1]
		}
		return cut(utf16.Decode(u))
	}
	return cut([]rune(string(bytes.TrimRight(d[:min(len(d), 4*maxText+4)], "\x00"))))
}

func cut(r []rune) string {
	if len(r) > maxText {
		return string(r[:maxText]) + "…"
	}
	return string(r)
}

// Version is the FL Studio version that saved the file, such as "26.2.0.5432".
func (f *File) Version() string {
	for _, e := range f.Events {
		if e.ID == evVersion {
			return e.text()
		}
	}
	return ""
}

// Tempo in beats per minute, or 0 if the file does not say.
func (f *File) Tempo() float64 {
	for _, e := range f.Events {
		if e.ID == evTempo {
			return float64(e.uint()) / 1000
		}
	}
	return 0
}
