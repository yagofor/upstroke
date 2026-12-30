// Package core puts the parts together. The app window and the development
// host both start it, so they behave the same.
package core

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/yagofor/upstroke/internal/api"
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

// Core is the running app without its window.
type Core struct {
	*api.API
	Slots update.Slots

	cancel context.CancelFunc
	gate   *gate.Gate
	studio *gate.Studio
}

// StudioFile is the MCP server's file name inside a version's folder.
func StudioFile() string { return paths.Exe(brand.ID + "-mcp") }

// Start builds everything. version is the folder of the running version.
func Start(host api.Host, version string) (*Core, error) {
	data := paths.Data()
	for _, d := range []string{data, paths.Workspace()} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	// Left over if the app did not end properly: instructions and an expired token.
	_ = os.RemoveAll(filepath.Join(data, "sessions"))
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	st, err := settings.Open(data)
	log := &diag.Log{Dir: filepath.Join(data, "log")}
	if err != nil { // the defaults are in use
		log.Add(diag.Entry{Event: "settings_damaged"})
	}
	server := filepath.Join(version, StudioFile())
	studio := &gate.Studio{Spec: proc.Spec{Path: server, Dir: paths.Workspace()}}
	g, err := gate.New(studio)
	if err != nil {
		return nil, err
	}
	tools := map[string]provider.Provider{
		"antigravity": &provider.Antigravity{},
		"codex":       &provider.Codex{},
		"claude":      &provider.Claude{},
	}
	ctx, cancel := context.WithCancel(context.Background())
	c := &Core{Slots: install.Slots(), cancel: cancel, gate: g, studio: studio}
	engine := &chat.Engine{Providers: tools, Gate: g, Settings: st, Data: data, Workspace: paths.Workspace(),
		Bridge: []string{self, "bridge"},
		OnUpdate: func(u chat.Update) {
			if u.Type == "end" {
				e := diag.Entry{Event: "turn", Source: u.Provider, State: "done"}
				if u.Message.Failure != nil {
					e.State, e.Code = "failed", string(u.Message.Failure.Problem)
				} else if u.Message.Stopped {
					e.State = "stopped"
				}
				log.Add(e)
			}
			host.Emit("chat", u)
		},
		OnStep: func(_, _ string, s gate.Step) {
			log.Add(diag.Entry{Event: "step", Tool: s.Tool, State: string(s.State), Risk: string(s.Risk), Millis: s.Millis})
		}}
	updates := &update.Service{Source: update.GitHub(brand.RepoOwner, brand.RepoName), Slots: c.Slots,
		Keys: brand.UpdateKeys, Settings: st, Data: data,
		OnChange: func(i update.Info) {
			if i.Phase == update.Failed {
				log.Add(diag.Entry{Event: "update", Code: i.Error, Version: i.Version})
			}
			host.Emit("update", i)
		}}
	c.API = &api.API{Host: host, Engine: engine, Settings: st, Providers: tools, Updates: updates, Log: log,
		Data: data, Studio: server, Tools: studio, Alone: studio.Alone, Ctx: ctx}
	engine.OpenProject = c.API.OpenProject
	log.Add(diag.Entry{Event: "start", Version: brand.Version})
	updates.Start(ctx)
	go c.Renew(ctx)
	return c, nil
}

// Stop ends all turns and every process that the app started.
func (c *Core) Stop() {
	c.cancel()
	c.Engine.Close()
	c.gate.Close()
	c.studio.Close()
	for _, p := range c.Providers {
		p.Close()
	}
}

type request struct {
	ID     int64           `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type reply struct {
	ID     int64        `json:"id"`
	Result any          `json:"result"`
	Error  *api.Failure `json:"error,omitempty"`
}

// Handle runs one request of the page and returns the answer to send back.
func (c *Core) Handle(raw []byte) ([]byte, error) {
	var r request
	if len(raw) > api.MaxRequest || json.Unmarshal(raw, &r) != nil || r.Method == "" {
		return nil, errors.New("not a request")
	}
	res, fail := c.Call(r.Method, r.Params)
	b, err := json.Marshal(reply{ID: r.ID, Result: res, Error: fail})
	if err != nil {
		return json.Marshal(reply{ID: r.ID, Error: &api.Failure{Code: "unknown", Detail: err.Error()}})
	}
	return b, nil
}

// Event encodes something that the page did not ask for.
func Event(name string, data any) []byte {
	b, err := json.Marshal(map[string]any{"event": name, "data": data})
	if err != nil {
		return nil
	}
	return b
}
