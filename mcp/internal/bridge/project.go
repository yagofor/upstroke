package bridge

import (
	"context"
	"strconv"
	"strings"
)

// Project says which project is open: the running FL Studio, and how many
// projects it had loaded before.
type Project struct {
	Session    string
	Generation int
}

// String is the form given to clients, who only keep it and hand it back.
func (p Project) String() string { return p.Session + "." + strconv.Itoa(p.Generation) }

// ParseProject reads what String wrote.
func ParseProject(s string) (Project, bool) {
	session, n, ok := strings.Cut(s, ".")
	g, err := strconv.Atoi(n)
	return Project{session, g}, ok && err == nil
}

// Codes of a refusal because of the project.
const (
	ErrCodeChanged = "project_changed" // not the one that was read before
	ErrCodeOther   = "other_project"   // not the one that the caller named
)

// Pin ties everything done with one context to one project. The script in FL
// Studio compares it in the same moment in which it runs the request, so nothing
// can come in between. An empty pin takes the project of the first answer.
type Pin struct {
	Project Project
	Set     bool
	Code    string // the refusal, ErrCodeChanged if empty
}

type pinKey struct{}

// WithPin returns a context whose requests all go to the pin's project. A pin
// belongs to one goroutine.
func WithPin(ctx context.Context, p *Pin) context.Context {
	return context.WithValue(ctx, pinKey{}, p)
}

// PinOf returns the pin of a context, or nil.
func PinOf(ctx context.Context) *Pin {
	p, _ := ctx.Value(pinKey{}).(*Pin)
	return p
}

func (p *Pin) refusal() error {
	if p.Code == ErrCodeOther {
		return &Error{ErrCodeOther, "another project is open now, or FL Studio was started again; nothing was changed"}
	}
	return &Error{ErrCodeChanged, "another project was opened; nothing was changed; read it with project_overview first"}
}
