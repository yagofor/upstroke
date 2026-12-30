package setup

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// showWindow plays FL Studio's window until the program is stopped.
func showWindow(title string) {
	runtime.LockOSThread()
	class, _ := windows.UTF16PtrFromString("STATIC")
	text, _ := windows.UTF16PtrFromString(title)
	const overlappedVisible = 0x10CF0000
	h, _, err := user32.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(text)),
		overlappedVisible, 0, 0, 200, 100, 0, 0, 0, 0)
	if h == 0 {
		fmt.Println(err)
		os.Exit(1)
	}
	fmt.Println("shown")
	time.Sleep(time.Minute)
	os.Exit(0)
}

func TestWindowTitle(t *testing.T) {
	if running() > 0 {
		t.Skip("FL Studio is running")
	}
	b, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(t.TempDir(), "FL64.exe")
	if err := os.WriteFile(exe, b, 0o755); err != nil {
		t.Fatal(err)
	}
	const want = "Şarkı (AI 2).flp - FL Studio 2026"
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), "UPSTROKE_TEST_WINDOW="+want)
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Wait()
	defer cmd.Process.Kill()
	line := make([]byte, 100)
	n, _ := out.Read(line)
	if string(line[:n]) != "shown\n" {
		t.Fatalf("no window: %s", line[:n])
	}
	for range 3000 { // more than the number of callbacks that Windows allows
		if got, file := WindowTitle(); got != want || file != "Şarkı (AI 2).flp" {
			t.Fatalf("%q", got)
		}
	}
}
