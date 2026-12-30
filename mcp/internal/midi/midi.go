// Package midi sends the message that wakes the script inside FL Studio, and
// lists the MIDI ports that exist. It never listens to anything.
package midi

import "errors"

// ErrUnsupported is returned on systems other than Windows.
var ErrUnsupported = errors.New("MIDI is only implemented on Windows")

// wakeEvent is what our own MIDI port in FL Studio waits for.
const wakeEvent = `Local\UpstrokeMidiWake`

// wakeMessage is control change 119 on channel 16, an unassigned controller.
const wakeMessage = 0xBF | 119<<8 | 127<<16
