package api

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/yagofor/upstroke/internal/brand"
	"github.com/yagofor/upstroke/internal/diag"
	"github.com/yagofor/upstroke/internal/fsx"
	"github.com/yagofor/upstroke/internal/install"
)

// studioReport is the part of the MCP server's report that decides what the
// setup does next.
type studioReport struct {
	OK       bool     `json:"ok"`
	Problems []string `json:"problems"`
	FL       struct {
		Versions []string `json:"versions"`
		Running  int      `json:"running"`
	} `json:"fl_studio"`
	MIDI struct {
		Port bool `json:"port"`
	} `json:"midi"`
	Script struct {
		Installed bool `json:"installed"`
		Current   bool `json:"up_to_date"`
	} `json:"script"`
}

func (r *studioReport) has(code string) bool { return slices.Contains(r.Problems, code) }

func (a *API) studioReport(ctx context.Context, cmd string) (json.RawMessage, *studioReport, error) {
	v, err := a.studio(ctx, cmd)
	if err != nil {
		return nil, nil, err
	}
	raw, _ := v.(json.RawMessage)
	r := &studioReport{}
	return raw, r, json.Unmarshal(raw, r)
}

// viaLoopMIDI is the setup with a port from loopMIDI instead of ours.
const viaLoopMIDI = "loopmidi"

// Renew puts this version's scripts into FL Studio's folder, once after an
// update of the app. FL Studio reads them when it starts next.
func (a *API) Renew(ctx context.Context) {
	file := filepath.Join(a.Data, "scripts.json")
	var last struct {
		Version string `json:"version"`
	}
	if !a.Settings.Get().Ready || (fsx.ReadJSON(file, &last) == nil && last.Version == brand.Version) {
		return
	}
	_ = os.Remove(file) // if this is cut off, whichever version starts next does it again
	_, r, err := a.studioReport(ctx, "setup")
	if err == nil && !r.Script.Current {
		err = &codeError{"folder_not_writable", errors.New("the scripts are not in FL Studio's folder")}
	}
	a.Log.Add(diag.Entry{Event: "setup", State: "renew", Code: code(err)})
	if err == nil {
		last.Version = brand.Version
		_ = fsx.WriteJSON(file, last)
	}
}

// addMIDI is replaced in tests.
var addMIDI = install.AddMIDI

// prepare connects FL Studio from start to end: it finds FL Studio, installs
// what is missing, and introduces the app to FL Studio. The page shows the
// three steps from the "setup" events, whose detail says what was found: the
// newest FL Studio, or "ready" when nothing had to be installed. It can be repeated at any time.
//
// If our MIDI port cannot be added, the page names loopMIDI as a way around.
// Loop says that the user tries again after reading that.
func (a *API) prepare(ctx context.Context, p struct {
	Loop bool `json:"loopmidi"`
}) (any, error) {
	detail := ""
	step := func(name, state string) {
		a.Host.Emit("setup", map[string]string{"step": name, "state": state, "detail": detail})
		detail = ""
	}
	run := func(name string, f func() error) error {
		step(name, "running")
		err := f()
		c := code(err)
		a.Log.Add(diag.Entry{Event: "setup", State: name, Code: c})
		if err != nil {
			step(name, "failed")
			return err
		}
		step(name, "done")
		return nil
	}
	var raw json.RawMessage
	var r *studioReport
	err := run("find", func() (err error) {
		raw, r, err = a.studioReport(ctx, "doctor")
		if err == nil && (r.has("fl_studio_not_found") || r.has("fl_user_data_not_found")) {
			err = &codeError{r.Problems[0], errors.New("FL Studio's folder was not found")}
		}
		if err == nil && len(r.FL.Versions) > 0 {
			detail = r.FL.Versions[len(r.FL.Versions)-1]
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	if err := run("connect", func() error {
		if r.MIDI.Port {
			detail = "ready"
			return nil
		}
		if p.Loop { // our own port failed before; without loopMIDI it is still the only way
			switch _, r, err := a.studioReport(ctx, viaLoopMIDI); {
			case err != nil:
				return err
			case r.MIDI.Port:
				return nil
			case r.has("loopmidi_restart_needed"):
				return &codeError{"loopmidi_restart_needed", errors.New("loopMIDI shows its new port only after a restart")}
			}
		}
		return addMIDI(ctx, a.Studio)
	}); err != nil {
		return nil, err
	}
	// Without the port or our scripts nothing works, so that ends here. What the
	// user can still do later, such as reopening FL Studio, is in the report.
	err = run("introduce", func() (err error) {
		raw, r, err = a.studioReport(ctx, "setup")
		if err == nil && r.has("midi_port_missing") {
			err = &codeError{"midi_port_missing", errors.New("Windows does not show the new MIDI port")}
		}
		if err == nil && (r.has("folder_not_writable") || !r.Script.Installed || !r.Script.Current) {
			err = &codeError{"folder_not_writable", errors.New("the scripts are not in FL Studio's folder")}
		}
		return err
	})
	return raw, err
}
