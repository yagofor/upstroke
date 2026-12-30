//go:build !windows

package proc

import (
	"os/exec"
	"syscall"
)

type tree struct{ pid int }

func hide(c *exec.Cmd) { c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

func own(c *exec.Cmd) tree { return tree{c.Process.Pid} }

func (t tree) kill(c *exec.Cmd) {
	if t.pid > 0 {
		_ = syscall.Kill(-t.pid, syscall.SIGKILL)
	}
	_ = c.Process.Kill()
}

func (tree) release() {}
