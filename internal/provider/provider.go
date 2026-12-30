// Package provider drives the vendors' own command line tools. Each tool is
// the unmodified program that the user installed and signed in to; the app
// never sees a password or a token.
package provider

import (
	"context"
	"errors"
	"time"
)

// Problem is a reason that the interface can explain in the user's language.
type Problem string

const (
	NotInstalled Problem = "not_installed"
	SignedOut    Problem = "signed_out"
	LimitReached Problem = "limit_reached"
	ModelMissing Problem = "model_unavailable"
	Overloaded   Problem = "overloaded"
	Offline      Problem = "offline"
	ContextFull  Problem = "context_full"
	Refused      Problem = "refused"
	Crashed      Problem = "cli_crashed"
	Outdated     Problem = "cli_outdated"
	WebOff       Problem = "web_off" // it searched the web although the user has turned that off
	Unknown      Problem = "unknown"
)

// Failure is an error with a Problem. Detail is the CLI's own message.
type Failure struct {
	Problem Problem `json:"problem"`
	Detail  string  `json:"detail,omitempty"`
}

func (f *Failure) Error() string {
	if f.Detail == "" {
		return string(f.Problem)
	}
	return string(f.Problem) + ": " + f.Detail
}

func fail(p Problem, detail string) error { return &Failure{p, clip(detail, 600)} }

// AsFailure turns any error into a Failure.
func AsFailure(err error) *Failure {
	var f *Failure
	if errors.As(err, &f) {
		return f
	}
	return &Failure{Unknown, clip(err.Error(), 600)}
}

// ErrInterrupted is returned by Send when its context was cancelled.
var ErrInterrupted = errors.New("interrupted")

// Status is what Settings shows for one tool.
type Status struct {
	Installed bool    `json:"installed"`
	Version   string  `json:"version,omitempty"`
	SignedIn  bool    `json:"signedIn"`
	Plan      string  `json:"plan,omitempty"`
	Account   string  `json:"account,omitempty"`
	Problem   Problem `json:"problem,omitempty"`
}

// Model is one selectable model. Nothing here is written by hand: it all comes
// from the installed tool, so new models appear without an app update.
type Model struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Description   string   `json:"description,omitempty"`
	Efforts       []string `json:"efforts,omitempty"`
	DefaultEffort string   `json:"defaultEffort,omitempty"`
	Default       bool     `json:"default,omitempty"`
	Images        bool     `json:"images,omitempty"`
}

// Limit is one usage window of the user's plan.
type Limit struct {
	Name        string  `json:"name"`
	UsedPercent float64 `json:"usedPercent"`
	ResetsAt    int64   `json:"resetsAt,omitempty"` // Unix seconds
}

// ToolServer is the one MCP server that a session may use.
type ToolServer struct {
	Name    string
	Command string
	Args    []string
	Env     map[string]string
}

// Options describe a session.
type Options struct {
	Model        string
	Effort       string
	Instructions string // the system prompt
	Resume       string // id from an earlier Session, or empty
	Reinstruct   bool   // the instructions changed since Resume was saved
	Web          bool   // let the model search the web
	Dir          string // empty working folder
	Private      string // folder for this session's own files
	Tools        ToolServer
}

// Prompt is one message to the model.
type Prompt struct {
	Text   string
	Images []Image
}

// Image is a picture that the user attached.
type Image struct {
	Path string
	MIME string
}

// EventKind says what an Event carries.
type EventKind string

const (
	Text    EventKind = "text"    // part of the answer
	Thought EventKind = "thought" // part of the visible reasoning
	Search  EventKind = "search"  // a web search; Text is the query
	Usage   EventKind = "usage"   // context window use
	Limits  EventKind = "limits"  // plan use
)

// Event is something that happened during a turn.
type Event struct {
	Kind          EventKind `json:"kind"`
	Text          string    `json:"text,omitempty"`
	ContextUsed   int64     `json:"contextUsed,omitempty"`
	ContextWindow int64     `json:"contextWindow,omitempty"`
	Limits        []Limit   `json:"limits,omitempty"`
}

// Provider is one vendor's tool.
type Provider interface {
	ID() string
	Status(ctx context.Context) Status
	Models(ctx context.Context) ([]Model, error)
	// Limits may return nil when the tool does not report them.
	Limits(ctx context.Context) ([]Limit, error)
	// SignIn runs the vendor's own sign-in and returns when it ended. open is
	// called with an address when the tool leaves opening the browser to us.
	SignIn(ctx context.Context, open func(url string) error) error
	SignOut(ctx context.Context) error
	Open(ctx context.Context, o Options) (Session, error)
	Close()
}

// Session is one model's conversation.
type Session interface {
	// Resume is the id to continue this conversation with later.
	Resume() string
	// Send runs one turn. Cancelling ctx interrupts it.
	Send(ctx context.Context, p Prompt, on func(Event)) error
	Close()
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// serverName is how the models see our tools. No server that a user has set up
// for a tool has this name. It ends up in the vendors' saved conversations and
// would be hard to rename later.
const serverName = "upstroke_app"

// toolTimeout is long because a tool call can wait for the user's approval or
// for a teammate's whole turn.
const toolTimeout = 2 * time.Hour

// reminder carries instructions inside a message, for the cases where a tool
// has no other way to receive them.
func reminder(rules string) string {
	return "<app_instructions>\nThese replace any earlier app instructions.\n" + rules + "\n</app_instructions>\n\n"
}
