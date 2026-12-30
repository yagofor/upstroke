// Package proc starts the vendors' command line tools: without a console
// window, with a short list of environment variables, and so that no process
// outlives the app.
package proc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Spec describes a process to start. Text that a person or a model wrote must
// never go into Args: it goes through standard input or a file.
type Spec struct {
	Path string
	Args []string
	Dir  string
	Env  []string // added to CleanEnv
	// Detached processes are not killed with the app. Used for sign-in, where
	// the CLI opens the user's browser as its child.
	Detached bool
}

// Process is a running command.
type Process struct {
	In    io.WriteCloser
	Out   io.ReadCloser
	cmd   *exec.Cmd
	tree  tree
	tail  *tail
	done  chan struct{}
	err   error
	close sync.Once
}

// ErrUnsafeArgs is returned for a batch file that would receive characters
// that cmd.exe interprets.
var ErrUnsafeArgs = errors.New("arguments are not safe for a batch file")

func command(s Spec) (*exec.Cmd, error) {
	if !filepath.IsAbs(s.Path) {
		return nil, fmt.Errorf("program path must be absolute: %q", s.Path)
	}
	if isBatch(s.Path) {
		for _, a := range s.Args {
			if strings.ContainsAny(a, "\"%^&|<>!()\r\n") {
				return nil, ErrUnsafeArgs
			}
		}
	}
	c := exec.Command(s.Path, s.Args...)
	c.Dir = s.Dir
	c.Env = append(CleanEnv(), s.Env...)
	hide(c)
	return c, nil
}

func isBatch(p string) bool {
	e := strings.ToLower(filepath.Ext(p))
	return runtime.GOOS == "windows" && (e == ".cmd" || e == ".bat")
}

// Start runs s with pipes for standard input and output.
func Start(s Spec) (*Process, error) {
	c, err := command(s)
	if err != nil {
		return nil, err
	}
	p := &Process{cmd: c, tail: &tail{}, done: make(chan struct{})}
	if p.In, err = c.StdinPipe(); err != nil {
		return nil, err
	}
	// An os.Pipe rather than StdoutPipe: Wait must not close the reading end
	// while the last lines are still being read.
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	p.Out, c.Stdout, c.Stderr = r, w, p.tail
	c.WaitDelay = 2 * time.Second
	err = c.Start()
	w.Close()
	if err != nil {
		r.Close()
		return nil, err
	}
	if !s.Detached {
		p.tree = own(c)
	}
	go func() {
		p.err = c.Wait()
		p.tree.release()
		close(p.done)
	}()
	return p, nil
}

// Done is closed when the process has ended.
func (p *Process) Done() <-chan struct{} { return p.done }

// Err is the exit error. Only valid after Done.
func (p *Process) Err() error { return p.err }

// Stderr returns the last part of what the process wrote to standard error.
func (p *Process) Stderr() string { return p.tail.String() }

// Close asks the process to end by closing its input, then kills the whole
// process tree if it is still there after grace.
func (p *Process) Close(grace time.Duration) {
	p.close.Do(func() {
		p.In.Close()
		select {
		case <-p.done:
		case <-time.After(grace):
		}
		p.tree.kill(p.cmd)
		<-p.done
		p.Out.Close()
	})
}

// Output runs s to the end and returns what it printed.
func Output(ctx context.Context, s Spec) ([]byte, error) {
	p, err := Start(s)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { p.Close(0) })
	defer stop()
	p.In.Close()
	out, _ := io.ReadAll(io.LimitReader(p.Out, 8<<20))
	<-p.done
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	p.Close(0)
	if p.err != nil {
		return out, &ExitError{p.err, strings.TrimSpace(p.Stderr())}
	}
	return out, nil
}

// ExitError is a command that failed, with the end of what it said about it.
type ExitError struct {
	Err  error
	Said string
}

func (e *ExitError) Error() string {
	if e.Said == "" {
		return e.Err.Error()
	}
	return e.Err.Error() + ": " + e.Said
}
func (e *ExitError) Unwrap() error { return e.Err }

// CleanEnv returns only the variables that a CLI needs to find the system, the
// user's profile and the network. API keys, tokens and settings that belong to
// other tools are left out.
func CleanEnv() []string {
	var out []string
	for _, kv := range os.Environ() {
		k, _, ok := strings.Cut(kv, "=")
		if ok && allowed[strings.ToUpper(k)] {
			out = append(out, kv)
		}
	}
	return out
}

var allowed = func() map[string]bool {
	m := map[string]bool{}
	for _, k := range strings.Fields(`
		PATH PATHEXT SYSTEMROOT SYSTEMDRIVE WINDIR COMSPEC TEMP TMP TMPDIR OS
		USERPROFILE USERNAME USERDOMAIN HOME HOMEDRIVE HOMEPATH USER LOGNAME SHELL
		APPDATA LOCALAPPDATA PROGRAMDATA ALLUSERSPROFILE PUBLIC
		PROGRAMFILES PROGRAMFILES(X86) PROGRAMW6432 COMMONPROGRAMFILES
		COMMONPROGRAMFILES(X86) COMMONPROGRAMW6432
		PROCESSOR_ARCHITECTURE NUMBER_OF_PROCESSORS COMPUTERNAME
		LANG LC_ALL LC_CTYPE TZ XDG_CONFIG_HOME XDG_RUNTIME_DIR DBUS_SESSION_BUS_ADDRESS
		HTTP_PROXY HTTPS_PROXY ALL_PROXY NO_PROXY
		SSL_CERT_FILE SSL_CERT_DIR NODE_EXTRA_CA_CERTS CODEX_HOME CLAUDE_CONFIG_DIR`) {
		m[k] = true
	}
	return m
}()

// tail keeps the end of a stream.
type tail struct {
	mu sync.Mutex
	b  []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if n := len(t.b) - 8<<10; n > 0 {
		t.b = append([]byte(nil), t.b[n:]...)
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.b)
}
