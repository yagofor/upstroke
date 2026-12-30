// Package setup finds FL Studio, installs the bridge scripts and reports what
// is missing. It returns codes; the app turns them into words.
package setup

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/yagofor/upstroke/mcp/internal/bridge"
	"github.com/yagofor/upstroke/mcp/internal/midi"
)

//go:embed assets/device_bridge.py
var deviceScript string

//go:embed assets/notes.pyscript
var notesScript string

// Place is one FL Studio user data folder, the one that holds "Settings".
type Place struct {
	Root   string
	Source string // how it was found
}

func (p Place) Device() string { return filepath.Join(p.Root, "Settings", "Hardware", Folder) }
func (p Place) Notes() string {
	return filepath.Join(p.Root, "Settings", "Piano roll scripts", Folder)
}
func (p Place) Projects() string { return filepath.Join(p.Root, "Projects") }

func (p Place) deviceFile() string { return filepath.Join(p.Device(), "device_"+Folder+".py") }
func (p Place) notesFile() string  { return filepath.Join(p.Notes(), NotesScript+".pyscript") }

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// sandboxVar names a folder that stands in for FL Studio's in tests. With it,
// nothing outside that folder is changed: not the registry, no MIDI port.
const sandboxVar = "UPSTROKE_FL_USER_DATA"

func sandbox() bool { return os.Getenv(sandboxVar) != "" }

// Places lists the user data folders that exist, the most likely one first.
func Places() []Place {
	var out []Place
	add := func(root, source string) {
		if root == "" {
			return
		}
		root = filepath.Clean(root)
		if !isDir(filepath.Join(root, "Settings")) ||
			slices.ContainsFunc(out, func(p Place) bool { return strings.EqualFold(p.Root, root) }) {
			return
		}
		out = append(out, Place{root, source})
	}
	if dir := os.Getenv(sandboxVar); dir != "" {
		add(dir, "override")
		return out
	}
	for _, c := range candidates() {
		add(c.Root, c.Source)
		add(filepath.Join(c.Root, "FL Studio"), c.Source)
	}
	return out
}

// pyString writes a path as a Python literal. ASCII JSON strings are valid
// Python strings, so no path can break out of the quotes.
func pyString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r >= 0x20 && r < 0x7f:
			b.WriteRune(r)
		default:
			b.WriteString(pyEscape(r))
		}
	}
	b.WriteByte('"')
	return b.String()
}

func pyEscape(r rune) string {
	const hex = "0123456789abcdef"
	out := []byte(`\U00000000`)
	for i := range 8 {
		out[9-i] = hex[r>>(4*i)&15]
	}
	return string(out)
}

func fill(script, home string) []byte {
	return []byte(strings.NewReplacer(
		"@@HOME@@", pyString(home+string(filepath.Separator)),
		"@@DISPLAY_NAME@@", DisplayName, "@@PORT_NAME@@", PortName,
	).Replace(script))
}

func (p Place) files() map[string][]byte {
	return map[string][]byte{
		p.deviceFile(): fill(deviceScript, p.Device()),
		p.notesFile():  fill(notesScript, p.Notes()),
	}
}

// scripts tells whether both scripts are in every folder that FL Studio may use.
func scripts(places []Place) ScriptState {
	s := ScriptState{len(places) > 0, len(places) > 0}
	for _, p := range places {
		for name, want := range p.files() {
			got, err := os.ReadFile(name)
			s.Installed = s.Installed && err == nil
			s.UpToDate = s.UpToDate && err == nil && bytes.Equal(got, want)
		}
	}
	return s
}

// Report is the answer of setup, remove and doctor. It holds no paths, project
// names or account data, so it can be shown and shared as it is.
type Report struct {
	Version   string          `json:"version"`
	OK        bool            `json:"ok"`
	Problems  []string        `json:"problems"`
	Changed   bool            `json:"changed"`
	FL        FLState         `json:"fl_studio"`
	Script    ScriptState     `json:"script"`
	MIDI      MIDIState       `json:"midi"`
	Connected bool            `json:"connected"`
	LatencyMS float64         `json:"latency_ms,omitempty"`
	Probe     json.RawMessage `json:"probe,omitempty"`
}

type FLState struct {
	Installed bool     `json:"installed"`
	Versions  []string `json:"versions"`
	Running   int      `json:"running"`
	UserData  string   `json:"user_data"` // how the folder was found, not where it is
}

// ScriptState is true only if it is true for every folder found.
type ScriptState struct {
	Installed bool `json:"installed"`
	UpToDate  bool `json:"up_to_date"`
}

type MIDIState struct {
	Port bool `json:"port"`
	// Our own port is open in FL Studio at this moment.
	Listening bool `json:"listening"`
	// What FL Studio's settings say about our port.
	Links    []map[string]string `json:"links,omitempty"`
	Driver   string              `json:"driver"`   // "upstroke", "loopmidi" or ""
	Loopback bool                `json:"loopback"` // Windows offers a loopback port of its own
}

// Problem codes, most basic first.
const (
	NoFL           = "fl_studio_not_found"
	NoUserData     = "fl_user_data_not_found"
	NoScript       = "script_missing"
	OldScript      = "script_outdated"
	NoPort         = "midi_port_missing"
	PortDeclined   = "midi_port_declined"
	PortsFull      = "midi_slots_full"
	InputOff       = "fl_midi_input_off"
	RestartLoop    = "loopmidi_restart_needed"
	NotRunning     = "fl_studio_not_running"
	ManyRunning    = "fl_studio_running_twice"
	RestartFL      = "fl_studio_restart_needed"
	NotAnswering   = "bridge_not_answering"
	Busy           = bridge.ErrCodeBusy
	NotWritable    = "folder_not_writable"
	RemoveIncluded = "files_left_behind"
)

func (r *Report) problem(code string) {
	if !slices.Contains(r.Problems, code) {
		r.Problems = append(r.Problems, code)
	}
}

// hasLoopPort looks for a port with our name that another program made.
func hasLoopPort() bool {
	same := func(n string) bool { return strings.EqualFold(n, PortName) }
	return slices.ContainsFunc(midi.Inputs(), same) && slices.ContainsFunc(midi.Outputs(), same)
}

func look() (Report, []Place) {
	r := Report{Version: Version, Problems: []string{}}
	r.FL.Versions = installedVersions()
	r.FL.Installed = len(r.FL.Versions) > 0
	r.FL.Running = running()
	places := Places()
	if !r.FL.Installed && r.FL.Running == 0 && len(places) == 0 {
		r.problem(NoFL)
	}
	if len(places) > 0 {
		r.FL.UserData = places[0].Source
	} else {
		r.problem(NoUserData)
	}
	r.MIDI = midiState()
	return r, places
}

func midiState() MIDIState {
	s := MIDIState{Links: portLinks(), Listening: midi.Listening()}
	// An older driver of ours is still ours: setup replaces it, and remove takes it out.
	if installed, current := driverState(); installed {
		s.Port, s.Driver = current, "upstroke"
	} else if hasLoopPort() {
		s.Port, s.Driver = true, "loopmidi"
	}
	for _, n := range midi.Inputs() {
		if n != "" && !strings.EqualFold(n, PortName) && strings.Contains(strings.ToLower(n), "loopback") {
			s.Loopback = true
		}
	}
	return s
}

// Install writes the scripts and makes sure the MIDI port exists. It can be run
// again at any time and only touches files of its own. Without admin it never
// asks for administrator rights: the app does that itself, in front of its window.
func Install(admin bool) Report {
	r, places := look()
	for _, p := range places {
		for name, data := range p.files() {
			if got, err := os.ReadFile(name); err == nil && bytes.Equal(got, data) {
				continue
			}
			err := os.MkdirAll(filepath.Dir(name), 0o755)
			if err == nil {
				err = bridge.WriteFile(name, data)
			}
			if err != nil {
				r.problem(NotWritable)
				continue
			}
			r.Changed = true
		}
	}
	r.Script = scripts(places)
	// Without FL Studio there is no reason to ask for administrator rights.
	if !r.MIDI.Port && len(places) > 0 && !sandbox() {
		err := errNoAdmin
		if admin {
			err = elevated("midi-port-install")
		}
		if err == nil {
			r.Changed = true
			r.MIDI = midiState()
		} else if admin && loopMIDIPath() != "" { // else two ports, once the app adds ours
			r.loopPort(places)
		} else if errors.Is(err, errDeclined) {
			r.problem(PortDeclined)
		} else if errors.Is(err, errSlotsFull) {
			r.problem(PortsFull)
		}
	}
	if !r.MIDI.Port && !slices.ContainsFunc(r.Problems, func(p string) bool {
		return p == RestartLoop || p == PortDeclined || p == PortsFull
	}) {
		r.problem(NoPort)
	}
	// FL Studio writes its settings when it closes, so they are only touched while it is not running.
	if r.FL.Running == 0 && !sandbox() && linkPort() {
		r.Changed = true
	}
	if r.Changed && r.FL.Running > 0 {
		r.problem(RestartFL) // FL Studio looks for scripts and ports when it starts
	}
	r.OK = len(r.Problems) == 0
	return r
}

// loopMark is a file that says that we made the port in loopMIDI.
func (p Place) loopMark() string { return filepath.Join(p.Device(), "loopmidi-port") }

// InstallLoopPort is the way out if FL Studio does not see our own port: it makes
// one with loopMIDI, if that is installed.
func InstallLoopPort() Report {
	r, places := look()
	if !sandbox() {
		r.loopPort(places)
	}
	if !hasLoopPort() {
		r.problem(NoPort)
	}
	r.OK = len(r.Problems) == 0
	return r
}

// loopPort makes the port with loopMIDI, if our own could not be installed.
func (r *Report) loopPort(places []Place) {
	switch createPort(func() {
		for _, p := range places {
			os.MkdirAll(p.Device(), 0o755) // the scripts come after the port
			os.WriteFile(p.loopMark(), nil, 0o644)
		}
	}) {
	case nil:
		r.Changed = true
		for range 20 { // loopMIDI needs a moment to open the port
			if hasLoopPort() {
				break
			}
			time.Sleep(250 * time.Millisecond)
		}
		r.MIDI = midiState()
	case errRestartLoop:
		r.problem(RestartLoop)
	}
}

var (
	errRestartLoop = errors.New("loopMIDI is running and must be restarted")
	errNoDriver    = errors.New("no virtual MIDI driver")
)

// Remove deletes the bridge's own files. Folders go only if nothing else is in them.
func Remove(admin bool) Report {
	r, places := look()
	r.Problems = []string{}
	loop := false // a loopMIDI port that the user made with our name stays
	for _, p := range places {
		if _, err := os.Stat(p.loopMark()); err == nil {
			loop = true
		}
		bridge.Sweep(p.Device(), 0)
		bridge.Sweep(p.Notes(), 0)
		for _, name := range []string{
			p.deviceFile(), p.notesFile(),
			filepath.Join(p.Device(), "request.json"), filepath.Join(p.Device(), "response.json"),
			filepath.Join(p.Notes(), "notes_request.json"), filepath.Join(p.Notes(), "notes_response.json"),
			filepath.Join(p.Device(), bridge.LockName), filepath.Join(p.Notes(), bridge.LockName),
			p.loopMark(),
		} {
			switch err := os.Remove(name); {
			case err == nil:
				r.Changed = true
			case !errors.Is(err, fs.ErrNotExist):
				r.problem(NotWritable)
			}
		}
		for _, dir := range []string{p.Device(), p.Notes()} {
			os.RemoveAll(filepath.Join(dir, "__pycache__")) // made by Python from our script
			if os.Remove(dir); isDir(dir) {
				r.problem(RemoveIncluded)
			}
		}
	}
	if sandbox() {
		r.OK = len(r.Problems) == 0
		return r
	}
	if installed, _ := driverState(); installed {
		if admin && elevated("midi-port-remove") == nil {
			r.Changed = true
		} else {
			r.problem(PortDeclined)
		}
	}
	if loop && removePort() {
		r.Changed = true
	}
	if r.FL.Running == 0 {
		unlinkPort()
	}
	r.MIDI = midiState()
	r.OK = len(r.Problems) == 0
	return r
}
