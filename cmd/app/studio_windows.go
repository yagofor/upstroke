package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// studioProgram finds FL Studio, the newest version if there are several.
func studioProgram() string {
	for _, root := range []registry.Key{registry.CURRENT_USER, registry.LOCAL_MACHINE} {
		k, err := registry.OpenKey(root, `Software\Image-Line\Shared\Paths`, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		v, _, err := k.GetStringValue("FL Studio")
		k.Close()
		if err == nil && strings.EqualFold(filepath.Base(v), "FL64.exe") && filepath.IsAbs(v) {
			if st, err := os.Stat(v); err == nil && !st.IsDir() {
				return v
			}
		}
	}
	var found []string
	if dir := os.Getenv("ProgramFiles"); dir != "" {
		found, _ = filepath.Glob(filepath.Join(dir, "Image-Line", "FL Studio*", "FL64.exe"))
	}
	if len(found) == 0 {
		return ""
	}
	slices.Sort(found)
	return found[len(found)-1]
}

func (h *host) OpenStudio() error {
	h.mu.Lock()
	exe := h.studio
	h.mu.Unlock()
	if exe == "" {
		exe = studioProgram()
	}
	if exe == "" {
		return errors.New("FL Studio was not found")
	}
	verb, _ := windows.UTF16PtrFromString("open")
	p, _ := windows.UTF16PtrFromString(exe)
	dir, _ := windows.UTF16PtrFromString(filepath.Dir(exe))
	return windows.ShellExecute(0, verb, p, nil, dir, windows.SW_SHOWNORMAL)
}

func (h *host) CloseStudio(ctx context.Context) error {
	pid, exe := h.w.CloseStudio()
	if pid == 0 {
		return nil
	}
	h.mu.Lock()
	h.studio = exe
	h.mu.Unlock()
	p, err := windows.OpenProcess(windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return nil // it is gone already
	}
	defer windows.CloseHandle(p)
	for range 600 { // the user may be choosing where to save
		if s, _ := windows.WaitForSingleObject(p, 500); s == windows.WAIT_OBJECT_0 {
			time.Sleep(500 * time.Millisecond)
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return errors.New("FL Studio is still open")
}
