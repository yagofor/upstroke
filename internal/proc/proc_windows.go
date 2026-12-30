package proc

import (
	"os/exec"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// tree is a job object: closing or terminating it ends every process that the
// CLI started, also when this app itself crashes.
type tree struct{ job *job }

type job struct {
	mu sync.Mutex
	h  windows.Handle
}

func hide(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
}

func own(c *exec.Cmd) tree {
	h, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return tree{}
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	var pin runtime.Pinner // the next call takes a plain number, which does not keep info in place
	pin.Pin(&info)
	at := uintptr(unsafe.Pointer(&info)) // pinned
	_, err = windows.SetInformationJobObject(h, windows.JobObjectExtendedLimitInformation, at, uint32(unsafe.Sizeof(info)))
	pin.Unpin()
	if err == nil {
		var p windows.Handle
		p, err = windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(c.Process.Pid))
		if err == nil {
			err = windows.AssignProcessToJobObject(h, p)
			windows.CloseHandle(p)
		}
	}
	if err != nil {
		windows.CloseHandle(h)
		return tree{}
	}
	return tree{&job{h: h}}
}

func (t tree) kill(c *exec.Cmd) {
	if t.job != nil {
		t.job.mu.Lock()
		if t.job.h != 0 {
			_ = windows.TerminateJobObject(t.job.h, 1)
		}
		t.job.mu.Unlock()
	}
	_ = c.Process.Kill()
}

func (t tree) release() {
	if t.job != nil {
		t.job.mu.Lock()
		if t.job.h != 0 {
			windows.CloseHandle(t.job.h)
			t.job.h = 0
		}
		t.job.mu.Unlock()
	}
}
