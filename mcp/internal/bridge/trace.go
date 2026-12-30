package bridge

import (
	"context"
	"sync"
	"time"
)

// Trace follows what one call of a tool did to the project, so that an answer
// that is an error can say it too.
type Trace struct {
	mu    sync.Mutex
	state string
}

// What is known about a change, from good to bad.
const (
	None    = "none"    // the project is as it was
	Some    = "some"    // at least a part of the change was made
	Unknown = "unknown" // nobody can tell
)

type traceKey struct{}

// WithTrace returns a context whose changes are noted in t.
func WithTrace(ctx context.Context, t *Trace) context.Context {
	return context.WithValue(ctx, traceKey{}, t)
}

// State returns None, Some or Unknown.
func (t *Trace) State() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.state == "" {
		return None
	}
	return t.state
}

// Mark notes what a request did. A worse state is never replaced by a better one.
func Mark(ctx context.Context, state string) {
	t, _ := ctx.Value(traceKey{}).(*Trace)
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if state == Unknown || state == Some && t.state != Unknown {
		t.state = state
	}
}

// Linger returns a context that goes on for a second after ctx is cancelled. It is
// for finding out what a change did that was already made.
func Linger(ctx context.Context) (context.Context, func()) {
	out, cancel := context.WithCancel(context.WithoutCancel(ctx))
	stop := context.AfterFunc(ctx, func() { time.AfterFunc(time.Second, cancel) })
	return out, func() { stop(); cancel() }
}
