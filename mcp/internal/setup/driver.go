package setup

import (
	"embed"
	"errors"
)

// The MIDI port of our own, built from driver/upstroke_midi.c. See that file for
// what it does and does not do.
//
//go:embed assets/driver
var driverFiles embed.FS

func driverDLL() []byte {
	b, _ := driverFiles.ReadFile("assets/driver/upstroke_midi.dll")
	return b
}

var (
	errDeclined  = errors.New("the user did not allow the change")
	errNoAdmin   = errors.New("administrator rights were not wanted")
	errSlotsFull = errors.New("no free place for a MIDI driver")
)

// Helper runs the step of setup that needs administrator rights, if args ask for
// it. Every program that calls Install must call Helper first, because Install
// starts the same program again with these arguments. They name no files, so
// nobody can use the elevated program for anything else.
func Helper(args []string) (exit int, handled bool) {
	if len(args) != 1 {
		return 0, false
	}
	var err error
	switch args[0] {
	case "midi-port-install":
		err = installDriver()
	case "midi-port-remove":
		err = removeDriver()
	default:
		return 0, false
	}
	switch {
	case err == nil:
		return 0, true
	case errors.Is(err, errSlotsFull):
		return 3, true
	}
	return 1, true
}
