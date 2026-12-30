package setup

import (
	"context"
	"time"

	"github.com/yagofor/upstroke/mcp/internal/bridge"
)

// Doctor checks everything and changes nothing.
func Doctor(ctx context.Context, c *bridge.Client) Report {
	r, places := look()
	if len(places) > 0 {
		r.Script = scripts(places)
		if !r.Script.Installed {
			r.problem(NoScript)
		} else if !r.Script.UpToDate {
			r.problem(OldScript)
		}
	}
	code := ""
	if c != nil && r.Script.Installed {
		begin := time.Now()
		_, err := c.Read(ctx, []bridge.Call{bridge.C("ui.getVersion")})
		code = bridge.Code(err)
		if err == nil {
			r.Connected = true
			r.LatencyMS = float64(time.Since(begin).Microseconds()) / 1000
			r.Probe, _ = c.Probe(ctx)
		}
	}
	if !r.Connected {
		if !r.MIDI.Port {
			r.problem(NoPort)
		}
		switch {
		case code == bridge.ErrCodeOutdated:
			r.problem(RestartFL) // it has loaded the script that was there before
		case r.FL.Running == 0:
			r.problem(NotRunning)
		case r.FL.Running > 1:
			r.problem(ManyRunning)
		case r.MIDI.Driver == "upstroke" && !r.MIDI.Listening:
			r.problem(InputOff)
		case code == bridge.ErrCodeBusy:
			r.problem(Busy)
		default:
			r.problem(NotAnswering)
		}
	}
	r.OK = r.Connected && len(r.Problems) == 0
	return r
}
