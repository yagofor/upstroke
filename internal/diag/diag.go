// Package diag keeps a small local record of what the app did, for finding
// faults. It never holds messages, project content, tool arguments, names of
// files or accounts. Nothing leaves the computer unless the user sends it.
package diag

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/yagofor/upstroke/internal/brand"
)

const maxFile = 1 << 20

// Entry is one line of the record. The fields are the whole list of what can
// be recorded.
type Entry struct {
	At      time.Time `json:"at"`
	Event   string    `json:"event"`
	Tool    string    `json:"tool,omitempty"`
	State   string    `json:"state,omitempty"`
	Risk    string    `json:"risk,omitempty"`
	Source  string    `json:"source,omitempty"` // which model tool or part of the app
	Version string    `json:"version,omitempty"`
	Code    string    `json:"code,omitempty"`
	Millis  int64     `json:"millis,omitempty"`
}

// Log writes entries to two files that replace each other.
type Log struct {
	Dir string
	mu  sync.Mutex
}

// Only plain identifiers get through, so that a message, a path or a name
// cannot slip into the record by mistake.
var word = regexp.MustCompile(`^[A-Za-z0-9_.:-]{0,64}$`)

func clean(s string) string {
	if word.MatchString(s) {
		return s
	}
	return "(removed)"
}

// Add records e. Errors are ignored: a full disk must not stop the app.
func (l *Log) Add(e Entry) {
	if l == nil {
		return
	}
	e.At = time.Now().UTC().Truncate(time.Second)
	for _, p := range []*string{&e.Event, &e.Tool, &e.State, &e.Risk, &e.Source, &e.Version, &e.Code} {
		*p = clean(*p)
	}
	b, _ := json.Marshal(e)
	l.mu.Lock()
	defer l.mu.Unlock()
	path := filepath.Join(l.Dir, "events.jsonl")
	if fi, err := os.Stat(path); err == nil && fi.Size() > maxFile {
		_ = os.Remove(path + ".1")
		_ = os.Rename(path, path+".1")
	}
	_ = os.MkdirAll(l.Dir, 0o700)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(b, '\n'))
}

// Report is what the user sees before sending, and exactly what is sent.
type Report struct {
	App     string          `json:"app"`
	Version string          `json:"version"`
	System  string          `json:"system"`
	Studio  json.RawMessage `json:"studio,omitempty"` // from the MCP server's doctor
	Events  []Entry         `json:"events"`
}

// Report collects the last entries.
func (l *Log) Report(studio json.RawMessage) Report {
	r := Report{App: brand.ID, Version: brand.Version, System: runtime.GOOS + "/" + runtime.GOARCH, Studio: studio, Events: []Entry{}}
	l.mu.Lock()
	defer l.mu.Unlock()
	b, _ := os.ReadFile(filepath.Join(l.Dir, "events.jsonl"))
	for line := range strings.Lines(string(b)) {
		var e Entry
		if json.Unmarshal([]byte(line), &e) == nil {
			r.Events = append(r.Events, e)
		}
	}
	if n := len(r.Events) - 500; n > 0 {
		r.Events = r.Events[n:]
	}
	return r
}
