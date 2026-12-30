package api

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yagofor/upstroke/internal/chat"
	"github.com/yagofor/upstroke/internal/gate"
	"github.com/yagofor/upstroke/internal/provider"
)

// Everything here is what the user does with the open project by hand. The
// page can use these few tools only; the rest goes through a model and the gate.

// projectName is a project file's name without its ending, and without the ending
// of our own changed copies: "song (AI 2).flp" is the same project to the user.
func projectName(file string) (name, shown string) {
	shown = strings.TrimSuffix(file, filepath.Ext(file))
	return copyRE.ReplaceAllString(shown, ""), shown
}

var copyRE = regexp.MustCompile(` \(AI [0-9]+\)$`)

// OpenProject names the project whose instructions apply now, or returns "" if
// FL Studio is closed or does not show the name.
func (a *API) OpenProject(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	p, err := a.project(ctx, none{})
	if err != nil {
		return ""
	}
	name, _ := p.(map[string]any)["name"].(string)
	return name
}

func (a *API) project(ctx context.Context, _ none) (any, error) {
	raw, err := a.tool(ctx, "status", nil)
	if err != nil {
		return nil, err
	}
	var s struct {
		FL      string  `json:"fl_studio"`
		File    string  `json:"project_file"`
		Unsaved bool    `json:"unsaved_changes"`
		Tempo   float64 `json:"tempo"`
		Playing bool    `json:"playing"`
	}
	if b, ok := raw.(json.RawMessage); !ok || json.Unmarshal(b, &s) != nil {
		return nil, &provider.Failure{Problem: "studio_unavailable"}
	}
	name, shown := projectName(s.File)
	return map[string]any{"name": name, "file": shown, "studio": s.FL, "tempo": s.Tempo, "playing": s.Playing, "unsaved": s.Unsaved}, nil
}

// openStudio starts FL Studio. A restart is needed once after the setup: FL
// Studio looks for our script and port only when it starts, and its settings
// can only be written while it is closed.
func (a *API) openStudio(ctx context.Context, p struct {
	Restart bool `json:"restart"`
}) (any, error) {
	if p.Restart {
		if a.Engine.Busy() {
			return nil, chat.ErrBusy
		}
		if err := a.Host.CloseStudio(ctx); err != nil {
			return nil, err
		}
		if _, _, err := a.studioReport(ctx, "setup"); err != nil {
			return nil, err
		}
	}
	return nil, a.Host.OpenStudio()
}

func (a *API) run() string {
	if r, ok := a.Tools.(interface{ Run() string }); ok {
		return r.Run()
	}
	return ""
}

// ofRun refuses numbers from an earlier start of the MCP server: the same
// number may be a different change now.
func (a *API) ofRun(run string) error {
	if run == "" || run != a.run() {
		return &provider.Failure{Problem: "change_gone"}
	}
	return nil
}

func (a *API) changes(ctx context.Context, _ none) (any, error) {
	r, err := a.tool(ctx, "changes_list", nil)
	if err != nil {
		return nil, err
	}
	return map[string]any{"run": a.run(), "list": r}, nil
}

type compareInput struct {
	Run    string `json:"run"`
	Change int    `json:"change"`
	Show   string `json:"show"`            // "before" or "after"
	Force  bool   `json:"force,omitempty"` // over a value that the user has changed since
}

func (a *API) compare(ctx context.Context, p compareInput) (any, error) {
	if err := a.ofRun(p.Run); err != nil {
		return nil, err
	}
	if p.Change < 1 { // the tool would take the last change instead
		return nil, errParams
	}
	ctx = gate.On(ctx, gate.Terms{Patience: 5 * time.Second})
	return a.tool(ctx, "change_compare", map[string]any{"change": p.Change, "show": p.Show, "force": p.Force})
}

// adjustable lists the values that have a control on the page, with the
// arguments that say what they belong to.
var adjustable = map[string]struct{ target, values []string }{
	"mixer_set":   {[]string{"track", "current_name"}, []string{"volume", "volume_db", "pan", "stereo_separation"}},
	"mixer_eq":    {[]string{"track", "current_name", "band"}, []string{"gain"}},
	"channel_set": {[]string{"channel", "current_name"}, []string{"volume", "pan"}},
}

func (a *API) adjust(ctx context.Context, p struct {
	Chat    string         `json:"chat"`
	Step    string         `json:"step"`
	Tool    string         `json:"tool"`
	Args    map[string]any `json:"args"`    // the target, as in the step's arguments
	Project string         `json:"project"` // the step's mark: only that project may change
	Name    string         `json:"name"`
	Value   float64        `json:"value"`
}) (any, error) {
	k, ok := adjustable[p.Tool]
	if !ok || p.Project == "" {
		return nil, errParams
	}
	ctx = gate.On(ctx, gate.Terms{Project: p.Project, Patience: 5 * time.Second})
	args := map[string]any{}
	for _, t := range k.target {
		if p.Args[t] == nil {
			return nil, errParams
		}
		args[t] = p.Args[t]
	}
	if name, _ := p.Args["name"].(string); name != "" && args["current_name"] != nil {
		args["current_name"] = name // the step has renamed it
	}
	for _, v := range k.values {
		if v == p.Name {
			args[v] = p.Value
			raw, err := a.tool(ctx, p.Tool, args)
			if f := (*provider.Failure)(nil); errors.As(err, &f) && f.Problem == outcomeUnknown {
				_ = a.Engine.Adjusted(p.Chat, p.Step, gate.Later{Name: v, Value: p.Value}) // it may not go back
			}
			if err != nil {
				return nil, err
			}
			var r struct {
				Change    int  `json:"change"`
				CanRevert bool `json:"can_revert"`
			}
			b, _ := raw.(json.RawMessage)
			_ = json.Unmarshal(b, &r)
			later := gate.Later{Name: v, Value: p.Value, Change: r.Change, Run: a.run(), CanRevert: r.CanRevert}
			return later, a.Engine.Adjusted(p.Chat, p.Step, later)
		}
	}
	return nil, errParams
}

// remind tells the user at a time, for example when a limit is renewed.
// A later reminder replaces it.
func (a *API) remind(_ context.Context, p struct {
	At   int64  `json:"at"` // Unix seconds
	Text string `json:"text"`
}) (any, error) {
	at := time.Unix(p.At, 0)
	if d := time.Until(at); d < 0 || d > 14*24*time.Hour || utf8.RuneCountInString(p.Text) > 200 {
		return nil, errParams
	}
	ctx, cancel := context.WithCancel(a.Ctx)
	a.mu.Lock()
	if a.reminder != nil {
		a.reminder()
	}
	a.reminder = cancel
	a.mu.Unlock()
	go func() {
		defer cancel()
		t := time.NewTicker(20 * time.Second) // follows the clock, also after sleep
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if !time.Now().Before(at) {
					a.Host.Notify(p.Text)
					return
				}
			}
		}
	}()
	return nil, nil
}
