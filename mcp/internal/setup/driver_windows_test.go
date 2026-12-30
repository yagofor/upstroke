package setup

import (
	"crypto/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/yagofor/upstroke/mcp/internal/midi"
	"github.com/yagofor/upstroke/mcp/internal/testonly"
)

func TestMain(m *testing.M) {
	if title := os.Getenv("UPSTROKE_TEST_WINDOW"); title != "" {
		showWindow(title)
	}
	if exit, ok := Helper(os.Args[1:]); ok {
		os.Exit(exit)
	}
	os.Exit(m.Run())
}

func slots(t *testing.T) string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, drivers32, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	var out []string
	for _, n := range []string{"midi", "midi1", "midi2", "midi3", "midi4", "midi5", "midi6", "midi7", "midi8", "midi9"} {
		v, _, err := k.GetStringValue(n)
		if err == nil {
			out = append(out, n+"="+v)
		}
	}
	return strings.Join(out, " ")
}

// TestOwnPort installs the real driver and uses it as a music program would.
func TestOwnPort(t *testing.T) {
	exe := testonly.Machine(t)
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Fatal("needs administrator rights")
	}
	if installed, _ := driverState(); installed {
		t.Fatal("the driver is installed already; this test would remove it")
	}
	other := filepath.Join(t.TempDir(), "other.exe")
	b, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, b, 0o755); err != nil {
		t.Fatal(err)
	}

	before := slots(t)
	// The way setup takes without administrator rights: the program starts itself again.
	if err := runAsAdmin("midi-port-install"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { removeDriver() })
	t.Logf("before %s\nafter  %s", before, slots(t))
	if in, cur := driverState(); !in || !cur {
		t.Fatal("not installed")
	}
	if err := installDriver(); err != nil || strings.Count(slots(t), driverName) != 1 {
		t.Error("a second install changed something", err, slots(t))
	}
	// A driver of another version is still ours, but setup has to replace it.
	path, _ := driverPath()
	if err := os.WriteFile(path, append(driverDLL(), 0), 0o644); err != nil {
		t.Fatal(err)
	}
	if m := midiState(); m.Driver != "upstroke" || m.Port {
		t.Errorf("an older driver: %+v", m)
	}
	if err := installDriver(); err != nil || !midiState().Port {
		t.Error("not replaced", err)
	}

	out, err := exec.Command(other, "0").CombinedOutput()
	t.Logf("another program: %s", out)
	if err != nil || strings.Contains(string(out), "input 0: Upstroke") {
		t.Error("another program sees the port", err)
	}

	if midi.Listening() {
		t.Error("listening although nobody opened the port")
	}
	cmd := exec.Command(exe, "20")
	stop := make(chan bool)
	go func() {
		w := midi.Waker(PortName)
		for {
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Millisecond):
				if midi.Listening() {
					w.Wake()
				}
			}
		}
	}()
	out, err = cmd.CombinedOutput()
	close(stop)
	t.Logf("music program: %s", out)
	if err != nil || !strings.Contains(string(out), "race: ok") {
		t.Error(err)
	}

	if err := runAsAdmin("midi-port-remove"); err != nil {
		t.Error(err)
	}
	if now := slots(t); now != before {
		t.Errorf("not as before: %s", now)
	}
	if installed, _ := driverState(); installed {
		t.Error("the driver is left behind")
	}
}

// The program must not be exchanged while Windows asks for administrator rights.
func TestHoldFile(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(self)
	dir := t.TempDir()
	sub := filepath.Join(dir, "app")
	os.Mkdir(sub, 0o755)
	exe := filepath.Join(sub, "a.exe")
	os.WriteFile(exe, b, 0o755)
	h, err := holdFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if os.WriteFile(exe, []byte("x"), 0o755) == nil || os.Rename(exe, exe+".old") == nil || os.Remove(exe) == nil || os.Rename(sub, sub+"2") == nil {
		t.Error("the held program could be exchanged")
	}
	if out, err := exec.Command(exe, "-test.run", "^$").CombinedOutput(); err != nil {
		t.Errorf("the held program does not start: %v %s", err, out)
	}
	windows.CloseHandle(h)
	if err := os.Remove(exe); err != nil {
		t.Error(err)
	}
}

// The ordinary tests run setup on the computer of whoever works on this program.
// They must not touch its settings. This test proves it with the settings of a
// made-up FL Studio, in a place of their own.
func TestSandboxLeavesRegistry(t *testing.T) {
	testonly.Machine(t)
	was := flSettings
	flSettings = `Software\Upstroke test ` + rand.Text()
	fl := flSettings + `\FL Studio 9999`
	with, without := fl+`\Devices\MIDI input\`+PortName, fl+`\Devices\MIDI input`
	open := func(path string) bool {
		k, err := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE)
		if err == nil {
			k.Close()
		}
		return err == nil
	}
	t.Cleanup(func() {
		for _, p := range []string{with, without, fl + `\Devices`, fl, flSettings} {
			registry.DeleteKey(registry.CURRENT_USER, p)
		}
		flSettings = was
	})
	place(t)
	k, _, err := registry.CreateKey(registry.CURRENT_USER, without, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	k.Close()
	if Install(false); open(with) {
		t.Error("setup wrote to the registry")
	}
	if !linkPort() || !open(with) {
		t.Fatal("the port was not linked") // else the next check would prove nothing
	}
	if Remove(false); !open(with) {
		t.Error("remove deleted from the registry")
	}
	// The user gave the port to another script.
	k, _ = registry.OpenKey(registry.CURRENT_USER, with, registry.SET_VALUE)
	k.SetStringValue("ScriptFolder", "Another")
	if unlinkPort(); !open(with) {
		t.Error("deleted a choice of the user")
	}
	k.SetStringValue("ScriptFolder", Folder)
	k.Close()
	if unlinkPort(); open(with) {
		t.Error("not unlinked")
	}
}
