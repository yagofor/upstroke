//go:build windows

package windows_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/yagofor/upstroke/internal/testonly"
)

func midiPorts() (n int) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows NT\CurrentVersion\Drivers32`, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return -1
	}
	defer k.Close()
	names, _ := k.ReadValueNames(0)
	for _, name := range names {
		if v, _, err := k.GetStringValue(name); err == nil && v == "upstroke_midi.dll" {
			n++
		}
	}
	return n
}

// TestSetupWithTheRealServer presses the one button of the first run, with the
// real MCP server and the folders that FL Studio leaves for a user.
func TestSetupWithTheRealServer(t *testing.T) {
	dir := testonly.Machine(t, "E2E")
	local := os.Getenv("LOCALAPPDATA")
	program, data := filepath.Join(local, "Programs", "upstroke"), filepath.Join(local, "upstroke", "data")
	if !installedHere {
		testonly.Absent(t, program, filepath.Join(local, "upstroke"))
	}
	eventually(t, "the last test's app is gone", func() bool {
		_ = os.RemoveAll(data)
		_, a := os.Stat(data)
		_, b := os.Stat(program)
		return os.IsNotExist(a) && os.IsNotExist(b)
	})
	documents, err := windows.KnownFolderPath(windows.FOLDERID_Documents, 0)
	if err != nil {
		t.Fatal(err)
	}
	testonly.Absent(t, filepath.Join(documents, "Image-Line"))
	fl := filepath.Join(documents, "Image-Line", "FL Studio")
	defer os.RemoveAll(filepath.Join(documents, "Image-Line"))
	if err := os.MkdirAll(filepath.Join(fl, "Settings", "Hardware"), 0o755); err != nil {
		t.Fatal(err)
	}
	const inputs = `Software\Image-Line\FL Studio 26\Devices\MIDI input`
	k, existed, err := registry.CreateKey(registry.CURRENT_USER, inputs, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	if existed {
		t.Fatal("FL Studio's settings are there already; this test would delete them")
	}
	k.Close()
	defer registry.DeleteKey(registry.CURRENT_USER, inputs)

	if out, err := exec.Command(filepath.Join(dir, "setup-real.exe")).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	log := func() string {
		b, _ := os.ReadFile(filepath.Join(data, "log", "events.jsonl"))
		return string(b)
	}
	panel := uintptr(0)
	eventually(t, "the first run is there", func() bool {
		panel = window("upstroke-panel")
		r, v := place(panel)
		return v && r.R-r.L == 640 && strings.Contains(log(), `"event":"page"`)
	})
	time.Sleep(2 * time.Second)
	r, _ := place(panel)
	began := time.Now()
	press(r.L+353, r.T+406, r.L+353, r.T+406)
	eventually(t, "the setup ends", func() bool { return strings.Contains(log(), `"state":"introduce"`) })
	t.Log("the setup took", time.Since(began).Round(100*time.Millisecond))
	time.Sleep(3 * time.Second)
	shot(t, "7-account")
	if n := midiPorts(); n != 1 {
		t.Errorf("%d MIDI ports", n)
	}
	device := filepath.Join(fl, "Settings", "Hardware", "Upstroke", "device_Upstroke.py")
	if _, err := os.Stat(device); err != nil {
		t.Error("FL Studio does not get the script:", err)
	}
	if k, err := registry.OpenKey(registry.CURRENT_USER, inputs+`\Upstroke`, registry.QUERY_VALUE); err != nil {
		t.Error("the port is not chosen in FL Studio's settings:", err)
	} else {
		k.Close()
	}
	t.Log(log())

	if err := exec.Command(filepath.Join(program, "upstroke.exe"), "uninstall", "--quiet").Run(); err != nil {
		t.Error("uninstall:", err)
	}
	eventually(t, "the program is gone", func() bool { _, err := os.Stat(program); return os.IsNotExist(err) })
	if n := midiPorts(); n != 0 {
		t.Errorf("%d MIDI ports are left", n)
	}
	if _, err := os.Stat(device); err == nil {
		t.Error("the script is left in FL Studio's folder")
	}
}
