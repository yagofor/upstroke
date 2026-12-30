// Package wire speaks JSON-RPC 2.0 as one JSON object per line. Codex's app
// server, the Agent Client Protocol and MCP over stdio all use this framing.
package wire

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"
)

// MaxLine bounds one message. A peer that sends more is disconnected.
const MaxLine = 32 << 20

// ErrClosed is returned by calls whose connection ended.
var ErrClosed = errors.New("connection closed")

// Error is a JSON-RPC error object.
type Error struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *Error) Error() string { return fmt.Sprintf("%s (%d)", e.Message, e.Code) }

// Standard error codes.
const (
	CodeParse    = -32700
	CodeMethod   = -32601
	CodeParams   = -32602
	CodeInternal = -32603
)

type message struct {
	JSONRPC string          `json:"jsonrpc,omitempty"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

// Handler answers what the other side sends.
type Handler struct {
	// Request runs in its own goroutine. Its context ends with the connection.
	Request func(ctx context.Context, id string, method string, params json.RawMessage) (any, error)
	// Notify runs on the read loop, so notifications keep their order and are
	// all handled before a response that was sent after them.
	Notify func(method string, params json.RawMessage)
	// Abandoned is called when the context of a Call ended before its answer,
	// so that a protocol can tell the other side to stop.
	Abandoned func(id int64)
}

// Conn is one JSON-RPC connection.
type Conn struct {
	w       io.Writer
	wmu     sync.Mutex
	h       Handler
	next    atomic.Int64
	mu      sync.Mutex
	pending map[string]chan message
	done    chan struct{}
	err     error
	ctx     context.Context
	cancel  context.CancelFunc
}

// New starts reading from r. Close the reader to end the connection.
func New(r io.Reader, w io.Writer, h Handler) *Conn {
	c := &Conn{w: w, h: h, pending: map[string]chan message{}, done: make(chan struct{})}
	c.ctx, c.cancel = context.WithCancel(context.Background())
	go c.read(r)
	return c
}

// Done is closed when the connection ends.
func (c *Conn) Done() <-chan struct{} { return c.done }

// Err says why the connection ended.
func (c *Conn) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

// Call sends a request and waits for its response.
func (c *Conn) Call(ctx context.Context, method string, params, result any) error {
	return c.CallPatient(ctx, 0, method, params, result)
}

// CallPatient is Call for something that must not be left in doubt: when ctx
// ends, it tells the other side to stop and waits a while longer for the answer.
func (c *Conn) CallPatient(ctx context.Context, patience time.Duration, method string, params, result any) error {
	n := c.next.Add(1)
	id := fmt.Sprint(n)
	ch := make(chan message, 1)
	c.mu.Lock()
	if c.pending == nil {
		c.mu.Unlock()
		return ErrClosed
	}
	c.pending[id] = ch
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}()
	if err := c.send(message{ID: json.RawMessage(id), Method: method}, params); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		if c.h.Abandoned != nil {
			c.h.Abandoned(n)
		}
		if patience > 0 {
			t := time.NewTimer(patience)
			defer t.Stop()
			select {
			case m := <-ch:
				return finish(m, result)
			case <-c.done:
			case <-t.C:
			}
		}
		return ctx.Err()
	case <-c.done:
		// The response may have arrived together with the end of the stream.
		select {
		case m := <-ch:
			return finish(m, result)
		default:
			return ErrClosed
		}
	case m := <-ch:
		return finish(m, result)
	}
}

func finish(m message, result any) error {
	if m.Error != nil {
		return m.Error
	}
	if result == nil || len(m.Result) == 0 {
		return nil
	}
	return json.Unmarshal(m.Result, result)
}

// Notify sends a notification.
func (c *Conn) Notify(method string, params any) error {
	return c.send(message{Method: method}, params)
}

func (c *Conn) send(m message, params any) error {
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return err
		}
		m.Params = b
	}
	return c.write(m)
}

func (c *Conn) write(m message) error {
	m.JSONRPC = "2.0"
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_, err = c.w.Write(append(b, '\n'))
	return err
}

func (c *Conn) read(r io.Reader) {
	err := Lines(r, func(line []byte) {
		var m message
		if json.Unmarshal(line, &m) != nil {
			return // some CLIs print a stray log line; it is not ours to act on
		}
		hasID := len(m.ID) > 0 && string(m.ID) != "null"
		switch {
		case m.Method != "" && hasID:
			go c.answer(m)
		case m.Method != "":
			if c.h.Notify != nil {
				c.h.Notify(m.Method, m.Params)
			}
		case hasID:
			c.mu.Lock()
			ch := c.pending[trimQuotes(m.ID)]
			c.mu.Unlock()
			if ch != nil {
				select {
				case ch <- m:
				default:
				}
			}
		}
	})
	if err == nil {
		err = io.EOF
	}
	c.mu.Lock()
	c.err, c.pending = err, nil
	c.mu.Unlock()
	c.cancel()
	close(c.done)
}

func (c *Conn) answer(m message) {
	out := message{ID: m.ID}
	var res any
	err := error(&Error{Code: CodeMethod, Message: "method not found"})
	if c.h.Request != nil {
		res, err = c.h.Request(c.ctx, trimQuotes(m.ID), m.Method, m.Params)
	}
	if err != nil {
		var e *Error
		if !errors.As(err, &e) {
			e = &Error{Code: CodeInternal, Message: err.Error()}
		}
		out.Error = e
	} else if out.Result, err = json.Marshal(res); err != nil {
		out.Result, out.Error = nil, &Error{Code: CodeInternal, Message: "response could not be encoded"}
	}
	_ = c.write(out)
}

func trimQuotes(id json.RawMessage) string {
	s := string(id)
	if len(s) > 1 && s[0] == '"' {
		_ = json.Unmarshal(id, &s)
	}
	return s
}

// Lines calls f for every non-empty line of r. The slice is only valid during
// the call.
func Lines(r io.Reader, f func([]byte)) error {
	s := bufio.NewScanner(r)
	s.Buffer(make([]byte, 64<<10), MaxLine)
	for s.Scan() {
		if b := s.Bytes(); len(b) > 0 {
			f(b)
		}
	}
	return s.Err()
}
