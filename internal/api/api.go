// Package api is everything the interface can ask for. The page has no other
// way to reach the computer: each request names a method in this file.
package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/yagofor/upstroke/internal/brand"
	"github.com/yagofor/upstroke/internal/chat"
	"github.com/yagofor/upstroke/internal/diag"
	"github.com/yagofor/upstroke/internal/gate"
	"github.com/yagofor/upstroke/internal/install"
	"github.com/yagofor/upstroke/internal/paths"
	"github.com/yagofor/upstroke/internal/proc"
	"github.com/yagofor/upstroke/internal/provider"
	"github.com/yagofor/upstroke/internal/settings"
	"github.com/yagofor/upstroke/internal/update"
)

// Host is what the window around the page can do.
type Host interface {
	Emit(event string, data any) // sends an event to the page
	OpenURL(address string) error
	Ready() // the page has drawn itself without an error
	Hide()
	Shape(name string) // "panel", "bar" (one line) or "setup"
	OpenStudio() error
	// CloseStudio asks FL Studio to close and waits. FL Studio asks the user
	// about unsaved work; if they cancel, the error is studio_still_open.
	CloseStudio(ctx context.Context) error
	Notify(text string)     // a Windows notification
	Copy(text string) error // to the clipboard
	Uninstall() error       // asks the user, then removes the app
	Drag(edge string)       // moves the window, or resizes it by an edge
	Quit()
	Restart() error // starts the launcher and ends this process
	ButtonMoved()   // the settings for the FL Studio button changed
}

// API answers the page.
type API struct {
	Host      Host
	Engine    *chat.Engine
	Settings  *settings.Store
	Providers map[string]provider.Provider
	Updates   *update.Service
	Log       *diag.Log
	Data      string
	Studio    string            // path of the MCP server program
	Tools     gate.Upstream     // the running MCP server
	Alone     func(func()) bool // runs something while no tool uses FL Studio
	Ctx       context.Context

	mu       sync.Mutex
	signIns  map[string]context.CancelFunc
	reminder context.CancelFunc
	methods  map[string]method
}

type method func(ctx context.Context, params json.RawMessage) (any, error)

// MaxRequest bounds one request from the page (images are the large ones).
const MaxRequest = 80 << 20

var errParams = errors.New("invalid_input")

// typed makes a method with its own parameter type. Unknown fields are an
// error, so that a mistake in the page shows at once.
func typed[T any](f func(context.Context, T) (any, error)) method {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		var p T
		if len(raw) > 0 && string(raw) != "null" {
			if err := strict(raw, &p); err != nil {
				return nil, errParams
			}
		}
		return f(ctx, p)
	}
}

func strict(raw []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(v)
}

type none struct{}
type byID struct {
	ID string `json:"id"`
}

type messageInput struct {
	ID     string   `json:"id"`
	Text   string   `json:"text"`
	Images [][]byte `json:"images"` // base64
}

// Failure is how an error reaches the page: a word to translate, and at most
// a technical detail to show on request.
type Failure struct {
	Code   string `json:"code"`
	Detail string `json:"detail,omitempty"`
}

// Call runs one method.
func (a *API) Call(name string, params json.RawMessage) (any, *Failure) {
	a.mu.Lock()
	if a.methods == nil {
		a.methods = a.table()
		a.signIns = map[string]context.CancelFunc{}
	}
	m := a.methods[name]
	a.mu.Unlock()
	if m == nil {
		return nil, &Failure{Code: "unknown_method"}
	}
	res, err := m(a.Ctx, params)
	if err == nil {
		return res, nil
	}
	return nil, failure(err)
}

func failure(err error) *Failure {
	var pf *provider.Failure
	var ce *codeError
	switch {
	case errors.As(err, &ce):
		return &Failure{Code: ce.code, Detail: ce.err.Error()}
	case errors.As(err, &pf):
		return &Failure{Code: string(pf.Problem), Detail: pf.Detail}
	case errors.Is(err, provider.ErrInterrupted), errors.Is(err, context.Canceled):
		return &Failure{Code: "interrupted"}
	case errors.Is(err, chat.ErrBusy), errors.Is(err, chat.ErrNoModel), errors.Is(err, errParams), errors.Is(err, install.ErrUnsupported), errors.Is(err, install.ErrDeclined), errors.Is(err, install.ErrMIDIFull):
		return &Failure{Code: err.Error()}
	case errors.Is(err, chat.ErrInput):
		return &Failure{Code: "invalid_input"}
	case errors.Is(err, chat.ErrNotFound):
		return &Failure{Code: "not_found"}
	}
	if c := update.Code(err); c != "unknown" {
		return &Failure{Code: c}
	}
	return &Failure{Code: "unknown", Detail: err.Error()}
}

func (a *API) provider(id string) (provider.Provider, error) {
	if p := a.Providers[id]; p != nil {
		return p, nil
	}
	return nil, errParams
}

func (a *API) table() map[string]method {
	return map[string]method{
		"app.info": typed(func(context.Context, none) (any, error) {
			return map[string]any{"name": brand.Name, "version": brand.Version, "settings": a.Settings.Get(),
				"update": a.Updates.Info(), "providers": []string{"antigravity", "codex", "claude"},
				"canSendReports": brand.DiagnosticsURL != ""}, nil
		}),
		"app.ready": typed(func(context.Context, none) (any, error) { a.Host.Ready(); return nil, nil }),
		"app.hide":  typed(func(context.Context, none) (any, error) { a.Host.Hide(); return nil, nil }),
		"app.quit":  typed(func(context.Context, none) (any, error) { a.Host.Quit(); return nil, nil }),
		"app.shape": typed(func(_ context.Context, p struct {
			Name string `json:"name"`
		}) (any, error) {
			if p.Name != "panel" && p.Name != "bar" && p.Name != "setup" {
				return nil, errParams
			}
			a.Host.Shape(p.Name)
			return nil, nil
		}),
		"app.uninstall": typed(func(context.Context, none) (any, error) { return nil, a.Host.Uninstall() }),
		"app.remind":    typed(a.remind),
		"app.drag": typed(func(_ context.Context, p struct {
			Edge string `json:"edge"`
		}) (any, error) {
			a.Host.Drag(p.Edge)
			return nil, nil
		}),
		"app.restart": typed(func(context.Context, none) (any, error) { return nil, a.Host.Restart() }),
		"app.openLink": typed(func(_ context.Context, p struct {
			URL string `json:"url"`
		}) (any, error) {
			if !SafeLink(p.URL) {
				return nil, errParams
			}
			return nil, a.Host.OpenURL(p.URL)
		}),

		"settings.change": func(_ context.Context, raw json.RawMessage) (any, error) {
			before := a.Settings.Get()
			s, err := a.Settings.Change(func(s *settings.Settings) error {
				// Only the fields that were sent change. A list is replaced as a whole:
				// decoded into the old one, a member would keep what is not sent.
				current, teams := s.Current, s.Teams
				s.Current, s.Teams = nil, nil
				if err := strict(raw, s); err != nil {
					return errParams
				}
				if s.Current == nil {
					s.Current = current
				}
				if s.Teams == nil {
					s.Teams = teams
				}
				return nil
			})
			if err != nil {
				return nil, &codeError{"invalid_input", err}
			}
			if s.Button != before.Button || s.Autostart != before.Autostart {
				a.Host.ButtonMoved()
			}
			if s.Updates.Channel != before.Updates.Channel {
				a.Updates.Forget()
			}
			a.Host.Emit("settings", s)
			return s, nil
		},

		"provider.status": typed(func(ctx context.Context, p byID) (any, error) {
			pv, err := a.provider(p.ID)
			if err != nil {
				return nil, err
			}
			st := pv.Status(ctx)
			if st.SignedIn { // connected before this app was installed
				a.firstModel(ctx, pv)
			}
			return st, nil
		}),
		"provider.models": typed(func(ctx context.Context, p byID) (any, error) {
			pv, err := a.provider(p.ID)
			if err != nil {
				return nil, err
			}
			return pv.Models(ctx)
		}),
		"provider.limits": typed(func(ctx context.Context, p byID) (any, error) {
			pv, err := a.provider(p.ID)
			if err != nil {
				return nil, err
			}
			l, err := pv.Limits(ctx)
			if l == nil {
				l = []provider.Limit{}
			}
			return l, err
		}),
		"provider.install": typed(a.installTool),
		"provider.signIn":  typed(a.signIn),
		"provider.cancelSignIn": typed(func(_ context.Context, p byID) (any, error) {
			a.mu.Lock()
			defer a.mu.Unlock()
			if c := a.signIns[p.ID]; c != nil {
				c()
			}
			return nil, nil
		}),
		"provider.signOut": typed(func(ctx context.Context, p byID) (any, error) {
			pv, err := a.provider(p.ID)
			if err != nil {
				return nil, err
			}
			return nil, pv.SignOut(ctx)
		}),

		"chat.list": typed(func(context.Context, none) (any, error) { return a.Engine.List(), nil }),
		"chat.get":  typed(func(_ context.Context, p byID) (any, error) { return a.Engine.Load(p.ID) }),
		"chat.save": typed(func(_ context.Context, p byID) (any, error) { return nil, a.Engine.Save(p.ID) }),
		"chat.create": typed(func(_ context.Context, p struct {
			Project string `json:"project"`
		}) (any, error) {
			return a.Engine.Create(p.Project)
		}),
		"chat.configure": typed(func(_ context.Context, p struct {
			ID      string            `json:"id"`
			Members []settings.Member `json:"members"`
			Mode    gate.Mode         `json:"mode"`
		}) (any, error) {
			return nil, a.Engine.Configure(p.ID, p.Members, p.Mode)
		}),
		"chat.send": typed(func(_ context.Context, p messageInput) (any, error) {
			return nil, a.Engine.Send(p.ID, p.Text, p.Images)
		}),
		"chat.steer": typed(func(_ context.Context, p messageInput) (any, error) {
			return nil, a.Engine.Steer(p.ID, p.Text, p.Images)
		}),
		"chat.stop":   typed(func(_ context.Context, p byID) (any, error) { a.Engine.Stop(p.ID); return nil, nil }),
		"chat.delete": typed(func(_ context.Context, p byID) (any, error) { return nil, a.Engine.Delete(p.ID) }),
		"chat.answer": typed(func(_ context.Context, p struct {
			ID       string `json:"id"`
			Step     string `json:"step"`
			Allow    bool   `json:"allow"`
			Remember bool   `json:"remember"`
		}) (any, error) {
			return nil, a.Engine.Answer(p.ID, p.Step, gate.Answer{Allow: p.Allow, Remember: p.Remember})
		}),
		"chat.image": typed(a.image),

		"update.info": typed(func(context.Context, none) (any, error) { return a.Updates.Info(), nil }),
		"update.check": typed(func(ctx context.Context, _ none) (any, error) {
			err := a.Updates.Check(ctx, true)
			return a.Updates.Info(), quietNone(err)
		}),
		"update.install": typed(func(ctx context.Context, _ none) (any, error) { return a.Updates.Info(), a.Updates.Install(ctx) }),
		"update.cancel":  typed(func(context.Context, none) (any, error) { a.Updates.Cancel(); return nil, nil }),
		"update.goBack":  typed(func(context.Context, none) (any, error) { return nil, a.Updates.GoBack() }),

		"studio.status":   typed(func(ctx context.Context, _ none) (any, error) { return a.studio(ctx, "doctor") }),
		"studio.setup":    typed(func(ctx context.Context, _ none) (any, error) { return a.studio(ctx, "setup") }),
		"studio.prepare":  typed(a.prepare),
		"studio.open":     typed(a.openStudio),
		"studio.project":  typed(a.project),
		"studio.overview": typed(func(ctx context.Context, _ none) (any, error) { return a.tool(ctx, "project_overview", nil) }),
		"studio.changes":  typed(a.changes),
		"studio.compare":  typed(a.compare),
		"studio.adjust":   typed(a.adjust),
		// Tries the tools on the open project and puts everything back. Only
		// ever started by the user.
		"studio.selftest": typed(func(ctx context.Context, _ none) (any, error) { return a.studio(ctx, "selftest") }),

		"report.preview": typed(func(ctx context.Context, _ none) (any, error) { return a.report(ctx), nil }),
		"report.copy": typed(func(ctx context.Context, _ none) (any, error) {
			b, err := json.MarshalIndent(a.report(ctx), "", " ")
			if err != nil {
				return nil, err
			}
			return nil, a.Host.Copy(string(b))
		}),
		"report.send": typed(a.sendReport),
	}
}

type codeError struct {
	code string
	err  error
}

func (e *codeError) Error() string { return e.code + ": " + e.err.Error() }
func (e *codeError) Unwrap() error { return errParams }

func quietNone(err error) error {
	if errors.Is(err, update.ErrNone) {
		return nil
	}
	return err
}

// SafeLink allows ordinary web addresses only: a link in an answer must not
// be able to start a program.
func SafeLink(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && u.User == nil && !strings.ContainsAny(s, "\"\r\n\\ ") && len(s) < 2000
}

func (a *API) signIn(ctx context.Context, p byID) (any, error) {
	pv, err := a.provider(p.ID)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	a.mu.Lock()
	if old := a.signIns[p.ID]; old != nil {
		old() // a second press starts over
	}
	a.signIns[p.ID] = cancel
	a.mu.Unlock()
	err = pv.SignIn(ctx, func(u string) error {
		if !SafeLink(u) || !strings.HasPrefix(u, "https://") {
			return errParams
		}
		return a.Host.OpenURL(u)
	})
	a.Log.Add(diag.Entry{Event: "sign_in", Source: p.ID, Code: code(err)})
	if err != nil {
		return nil, err
	}
	st := pv.Status(ctx)
	if st.SignedIn {
		a.firstModel(ctx, pv)
	}
	return st, nil
}

// firstModel lets a new user write at once: the first connected tool's own
// default model is chosen.
func (a *API) firstModel(ctx context.Context, pv provider.Provider) {
	if len(a.Settings.Get().Current) > 0 {
		return
	}
	ms, err := pv.Models(ctx)
	if err != nil || len(ms) == 0 {
		return
	}
	m := ms[0]
	for _, x := range ms {
		if x.Default {
			m = x
			break
		}
	}
	s, err := a.Settings.Change(func(s *settings.Settings) error {
		if len(s.Current) > 0 { // another tool was quicker
			return nil
		}
		s.Current = []settings.Member{{ID: "main", Provider: pv.ID(), Model: m.ID, Effort: m.DefaultEffort}}
		return nil
	})
	if err == nil {
		a.Host.Emit("settings", s)
	}
}

func code(err error) string {
	if err == nil {
		return ""
	}
	return failure(err).Code
}

func (a *API) installTool(ctx context.Context, p byID) (any, error) {
	pv, err := a.provider(p.ID)
	if err != nil {
		return nil, err
	}
	err = install.Add(ctx, p.ID, func() bool { return pv.Status(ctx).Installed })
	a.Log.Add(diag.Entry{Event: "install_tool", Source: p.ID, Code: code(err)})
	if err != nil {
		return nil, err
	}
	return pv.Status(ctx), nil
}

var imageRE = regexp.MustCompile(`^[0-9a-f]{16}\.(png|jpg|webp|gif)$`)
var chatRE = regexp.MustCompile(`^[0-9a-f]{16}$`)

func (a *API) image(_ context.Context, p struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}) (any, error) {
	if !chatRE.MatchString(p.ID) || !imageRE.MatchString(p.Name) {
		return nil, errParams
	}
	b, err := os.ReadFile(filepath.Join(a.Data, "images", p.ID, p.Name))
	if err != nil {
		return nil, chat.ErrNotFound
	}
	mime := map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".webp": "image/webp", ".gif": "image/gif"}[filepath.Ext(p.Name)]
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(b), nil
}

// studio runs one of the MCP server's setup commands and passes its JSON on.
func (a *API) studio(ctx context.Context, cmd string) (any, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	args := []string{cmd, "--json"}
	if cmd == viaLoopMIDI {
		args = []string{"setup", "--json", "--loopmidi"}
	}
	if cmd == "selftest" {
		args = args[:1] // always JSON
	} else if cmd == "setup" {
		args = append(args, "--no-admin") // prepare asks for that itself, when the user expects it
	}
	// Problems are part of the answer: the exit code only repeats them.
	var out []byte
	var err error
	spec := proc.Spec{Path: a.Studio, Args: args, Dir: paths.Empty(), Detached: cmd == viaLoopMIDI} // it starts loopMIDI, which has to stay
	if !a.Alone(func() { out, err = proc.Output(ctx, spec) }) {
		return nil, chat.ErrBusy
	}
	if !json.Valid(out) || len(out) == 0 {
		if err == nil {
			err = errors.New("no answer")
		}
		return nil, &provider.Failure{Problem: "studio_unavailable", Detail: err.Error()}
	}
	return json.RawMessage(out), nil
}

// tool runs one MCP tool for the user and returns its data.
func (a *API) tool(ctx context.Context, name string, args any) (any, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	raw := json.RawMessage("{}")
	if args != nil {
		raw, _ = json.Marshal(args)
	}
	res, err := a.Tools.Call(ctx, name, raw, nil)
	var early gate.NotSent
	if err != nil && gate.TermsOf(ctx).Patience > 0 && !errors.As(err, &early) { // it was a change
		return nil, &provider.Failure{Problem: outcomeUnknown, Detail: err.Error()}
	}
	if err != nil {
		return nil, &provider.Failure{Problem: "studio_unavailable", Detail: err.Error()}
	}
	var r struct {
		IsError bool `json:"isError"`
		Meta    struct {
			Applied string `json:"upstroke/applied"`
		} `json:"_meta"`
		Data    json.RawMessage `json:"structuredContent"`
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(res, &r); err != nil {
		return nil, err
	}
	if r.IsError {
		text := ""
		if len(r.Content) > 0 {
			text = r.Content[0].Text
		}
		if r.Meta.Applied == "some" || r.Meta.Applied == "unknown" {
			return nil, &provider.Failure{Problem: outcomeUnknown, Detail: text}
		}
		return nil, toolFailure(text)
	}
	return r.Data, nil
}

// outcomeUnknown: the change failed, but a part of it or all may be in the project.
const outcomeUnknown = provider.Problem("outcome_unknown")

var toolCode = regexp.MustCompile(`^[a-z]+(_[a-z]+)+`)

// toolFailure reads the code that the MCP server puts first in its errors.
func toolFailure(text string) error {
	if c := toolCode.FindString(text); c != "" {
		return &provider.Failure{Problem: provider.Problem(c), Detail: text}
	}
	return &provider.Failure{Problem: provider.Unknown, Detail: text}
}

func (a *API) report(ctx context.Context) diag.Report {
	st, _ := a.studio(ctx, "doctor")
	raw, _ := st.(json.RawMessage)
	return a.Log.Report(raw)
}
