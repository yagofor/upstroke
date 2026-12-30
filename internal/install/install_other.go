//go:build !windows

package install

import (
	"context"
	"errors"
)

func winget() string     { return "" }
func powershell() string { return "" }
func systemPath() string { return "" }

// ErrDeclined means that the user said no to the system's permission question.
var ErrDeclined = errors.New("permission_declined")

// ErrMIDIFull means that there is no place left for a MIDI driver.
var ErrMIDIFull = errors.New("midi_slots_full")

// AddMIDI exists only on Windows.
func AddMIDI(context.Context, string) error { return ErrUnsupported }
