//go:build windows

// Package windows_test installs the real setup file and uses the app as a
// person would. It changes the computer it runs on, so it only runs where
// E2E names a folder with the built files, and only on GitHub's own machines
// (see .github/workflows/check.yml): it deletes what it finds.
package windows_test

import (
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/yagofor/upstroke/internal/testonly"
)

var (
	user32 = windows.NewLazySystemDLL("user32.dll")
	gdi32  = windows.NewLazySystemDLL("gdi32.dll")
)

type rect struct{ L, T, R, B int32 }

func window(class string) uintptr {
	c, _ := windows.UTF16PtrFromString(class)
	h, _, _ := user32.NewProc("FindWindowW").Call(uintptr(unsafe.Pointer(c)), 0)
	return h
}

func place(h uintptr) (r rect, visible bool) {
	user32.NewProc("GetWindowRect").Call(h, uintptr(unsafe.Pointer(&r)))
	v, _, _ := user32.NewProc("IsWindowVisible").Call(h)
	return r, v != 0
}

func eventually(t *testing.T, what string, f func() bool) {
	t.Helper()
	for range 120 {
		if f() {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	shot(t, "failed")
	t.Log(strings.Join(presses, "\n"))
	t.Fatal("did not happen: ", what)
}

// under describes what the mouse would hit.
func under(x, y int32) string {
	h, _, _ := user32.NewProc("WindowFromPoint").Call(uintptr(uint32(x)) | uintptr(uint32(y))<<32)
	root, _, _ := user32.NewProc("GetAncestor").Call(h, 2)
	name := func(h uintptr) string {
		b := make([]uint16, 100)
		user32.NewProc("GetClassNameW").Call(h, uintptr(unsafe.Pointer(&b[0])), 100)
		return windows.UTF16ToString(b)
	}
	front, _, _ := user32.NewProc("GetForegroundWindow").Call()
	return name(h) + " in " + name(root) + ", in front " + name(front)
}

// presses is what press saw, for a failed test.
var presses []string

func press(x, y int32, toX, toY int32) {
	move := user32.NewProc("SetCursorPos")
	mouse := user32.NewProc("mouse_event")
	move.Call(uintptr(x), uintptr(y))
	time.Sleep(150 * time.Millisecond)
	note := fmt.Sprintf("%s press at %d,%d on %s", time.Now().Format("05.000"), x, y, under(x, y))
	mouse.Call(2, 0, 0, 0, 0)
	time.Sleep(100 * time.Millisecond)
	down, _, _ := user32.NewProc("GetAsyncKeyState").Call(1)
	presses = append(presses, fmt.Sprintf("%s, down %v, then %s", note, down&0x8000 != 0, under(x, y)))
	if toX != x || toY != y {
		for i := int32(1); i <= 10; i++ {
			move.Call(uintptr(x+(toX-x)*i/10), uintptr(y+(toY-y)*i/10))
			time.Sleep(30 * time.Millisecond)
		}
	}
	mouse.Call(4, 0, 0, 0, 0)
	time.Sleep(200 * time.Millisecond)
}

func shot(t *testing.T, name string) {
	w, _, _ := user32.NewProc("GetSystemMetrics").Call(0)
	h, _, _ := user32.NewProc("GetSystemMetrics").Call(1)
	dc, _, _ := user32.NewProc("GetDC").Call(0)
	mem, _, _ := gdi32.NewProc("CreateCompatibleDC").Call(dc)
	info := struct {
		size       uint32
		w, h       int32
		planes, bc uint16
		rest       [6]uint32
	}{size: 40, w: int32(w), h: -int32(h), planes: 1, bc: 32}
	var bits unsafe.Pointer
	bmp, _, _ := gdi32.NewProc("CreateDIBSection").Call(dc, uintptr(unsafe.Pointer(&info)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	gdi32.NewProc("SelectObject").Call(mem, bmp)
	gdi32.NewProc("BitBlt").Call(mem, 0, 0, w, h, dc, 0, 0, 0x40CC0020)
	img := image.NewRGBA(image.Rect(0, 0, int(w), int(h)))
	src := unsafe.Slice((*byte)(bits), int(w*h*4))
	for i := 0; i < len(src); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = src[i+2], src[i+1], src[i], 255
	}
	f, err := os.Create(filepath.Join(os.Getenv("E2E"), "shot-"+name+".png"))
	if err != nil {
		t.Log(err)
		return
	}
	defer f.Close()
	_ = png.Encode(f, img)
}

type slots struct {
	Current, Previous, Bad string
	Trial                  int
}

func readSlots(program string) (s slots) {
	b, _ := os.ReadFile(filepath.Join(program, "slots.json"))
	_ = json.Unmarshal(b, &s)
	return
}

func running(exe string) (n int) {
	out, _ := exec.Command("tasklist", "/fo", "csv", "/nh", "/fi", "imagename eq "+exe).Output()
	return strings.Count(strings.ToLower(string(out)), strings.ToLower(`"`+exe+`"`))
}

// installedHere: the data that the next test finds is from this one.
var installedHere bool

func TestInstallUseUpdateRemove(t *testing.T) {
	dir := testonly.Machine(t, "E2E")
	program := filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "upstroke")
	data := filepath.Join(os.Getenv("LOCALAPPDATA"), "upstroke", "data")
	testonly.Absent(t, program, filepath.Dir(data))
	installedHere = true
	launcher := filepath.Join(program, "upstroke.exe")
	run := func(name string, args ...string) {
		t.Helper()
		began := time.Now()
		if out, err := exec.Command(filepath.Join(dir, name), args...).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v %s", name, err, out)
		}
		t.Log(name, "took", time.Since(began).Round(time.Millisecond))
	}
	loaded := func(version string) bool { // the page has asked the app for something
		b, _ := os.ReadFile(filepath.Join(data, "log", "events.jsonl"))
		return strings.Contains(string(b), `"event":"page","version":"`+version+`"`)
	}

	// First install: one start of the file, nothing to answer.
	run("setup-1.exe")
	eventually(t, "the chat window opens", func() bool { _, v := place(window("upstroke-panel")); return v })
	eventually(t, "the page loads", func() bool { return loaded("0.1.0") })
	if s := readSlots(program); s.Current != "0.1.0" || s.Trial != 0 {
		t.Errorf("%+v", s)
	}
	link := filepath.Join(os.Getenv("APPDATA"), `Microsoft\Windows\Start Menu\Programs\Upstroke.lnk`)
	if _, err := os.Stat(link); err != nil {
		t.Error(err)
	}
	if k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Uninstall\upstroke`, registry.QUERY_VALUE); err != nil {
		t.Error(err)
	} else {
		v, _, _ := k.GetStringValue("DisplayVersion")
		k.Close()
		if v != "0.1.0" {
			t.Error("listed version", v)
		}
	}
	time.Sleep(2 * time.Second)
	shot(t, "1-first-start")
	if n := running("upstroke.exe"); n != 1 {
		t.Errorf("%d copies are running", n)
	}
	// A second start shows the same copy.
	_ = exec.Command(launcher).Run()
	time.Sleep(2 * time.Second)
	if n := running("upstroke.exe"); n != 1 {
		t.Errorf("%d copies after a second start", n)
	}

	// The button on the (pretend) studio.
	button := window("upstroke-button")
	if _, v := place(button); v {
		t.Error("the button is visible without FL Studio")
	}
	fl := exec.Command(filepath.Join(dir, "FL64.exe"))
	if err := fl.Start(); err != nil {
		t.Fatal(err)
	}
	defer fl.Process.Kill()
	eventually(t, "the button appears", func() bool { _, v := place(button); return v })
	studio := window("TFruityLoopsMainForm")
	inside := func() bool {
		b, _ := place(button)
		s, _ := place(studio)
		return b.L >= s.L && b.T >= s.T && b.R <= s.R && b.B <= s.B
	}
	if !inside() {
		t.Error("the button is outside the studio window")
	}
	user32.NewProc("SetForegroundWindow").Call(studio)
	panel := window("upstroke-panel")
	if _, v := place(panel); v { // closed by the button
		b, _ := place(button)
		press((b.L+b.R)/2, (b.T+b.B)/2, (b.L+b.R)/2, (b.T+b.B)/2)
		time.Sleep(500 * time.Millisecond)
	}
	shot(t, "2-button")
	before, _ := place(button)
	user32.NewProc("SetWindowPos").Call(studio, 0, 100, 60, 800, 640, 0x14)
	eventually(t, "the button follows", func() bool { now, _ := place(button); return now != before && inside() })
	b, _ := place(button)
	press((b.L+b.R)/2, (b.T+b.B)/2, (b.L+b.R)/2-660, (b.T+b.B)/2+300) // beside the open window, which would cover it
	eventually(t, "the dragged place is kept", func() bool {
		raw, _ := os.ReadFile(filepath.Join(data, "settings.json"))
		now, _ := place(button)
		return strings.Contains(string(raw), `"button"`) && now.L < b.L-200 && now.T > b.T+200 && inside()
	})
	_, was := place(panel)
	b, _ = place(button)
	press((b.L+b.R)/2, (b.T+b.B)/2, (b.L+b.R)/2, (b.T+b.B)/2)
	eventually(t, "a click opens or closes the chat window", func() bool { _, now := place(panel); return now != was })
	if was {
		press((b.L+b.R)/2, (b.T+b.B)/2, (b.L+b.R)/2, (b.T+b.B)/2)
	}
	time.Sleep(time.Second)
	shot(t, "3-open")
	user32.NewProc("ShowWindow").Call(studio, 6)
	eventually(t, "both hide with the studio", func() bool { _, x := place(button); _, y := place(panel); return !x && !y })
	user32.NewProc("ShowWindow").Call(studio, 9)
	eventually(t, "both come back", func() bool { _, x := place(button); _, y := place(panel); return x && y })
	shot(t, "4-back")
	fl.Process.Kill()
	eventually(t, "the button leaves with the studio", func() bool { _, v := place(button); return !v })

	// A newer version over the running one.
	run("setup-2.exe")
	eventually(t, "the new version proves itself", func() bool { s := readSlots(program); return s.Current == "0.2.0" && s.Trial == 0 })
	if s := readSlots(program); s.Previous != "0.1.0" {
		t.Errorf("%+v", s)
	}
	// A setup file with a lower number, started by hand, counts too.
	run("setup-1.exe")
	eventually(t, "the lower version runs", func() bool { s := readSlots(program); return s.Current == "0.1.0" && s.Trial == 0 })
	// And the same version again is a repair.
	run("setup-1.exe")
	eventually(t, "the repaired version proves itself", func() bool {
		s := readSlots(program)
		_, err := os.Stat(filepath.Join(program, "versions", ".old-0.1.0"))
		return s.Current == "0.1.0" && s.Trial == 0 && os.IsNotExist(err)
	})
	run("setup-2.exe")
	eventually(t, "the new version is back", func() bool { s := readSlots(program); return s.Current == "0.2.0" && s.Trial == 0 })

	// An update that does not start: the previous version comes back alone.
	eventually(t, "the app closes", func() bool {
		c, _ := windows.UTF16PtrFromString("upstroke-host")
		h, _, _ := user32.NewProc("FindWindowExW").Call(^uintptr(2), 0, uintptr(unsafe.Pointer(c)), 0)
		user32.NewProc("PostMessageW").Call(h, 0x8003, 0, 0)
		return running("upstroke.exe") == 0
	})
	// From here on the first-run steps count as finished.
	kept, _ := os.ReadFile(filepath.Join(data, "settings.json"))
	var all map[string]any
	if err := json.Unmarshal(kept, &all); err != nil {
		t.Fatal(err)
	}
	all["ready"] = true
	kept, _ = json.Marshal(all)
	_ = os.WriteFile(filepath.Join(data, "settings.json"), kept, 0o600)
	broken := filepath.Join(program, "versions", "0.3.0")
	_ = os.MkdirAll(broken, 0o755)
	raw, _ := os.ReadFile(filepath.Join(dir, "broken.exe"))
	_ = os.WriteFile(filepath.Join(broken, "upstroke.exe"), raw, 0o755)
	_ = os.WriteFile(filepath.Join(program, "slots.json"), []byte(`{"current":"0.3.0","previous":"0.2.0","trial":1}`), 0o644)
	if err := exec.Command(launcher).Start(); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the previous version comes back", func() bool {
		s := readSlots(program)
		_, v := place(window("upstroke-panel"))
		return s.Current == "0.2.0" && s.Bad == "0.3.0" && v
	})

	// The chat, and the same window as one thin line.
	fl = exec.Command(filepath.Join(dir, "FL64.exe"))
	if err := fl.Start(); err != nil {
		t.Fatal(err)
	}
	defer fl.Process.Kill()
	button = window("upstroke-button")
	eventually(t, "the button is there again", func() bool { _, v := place(button); return v })
	panel = window("upstroke-panel")
	if _, v := place(panel); !v {
		b, _ := place(button)
		press((b.L+b.R)/2, (b.T+b.B)/2, (b.L+b.R)/2, (b.T+b.B)/2)
	}
	eventually(t, "the chat is there", func() bool { r, v := place(panel); return v && r.B-r.T > 600 })
	time.Sleep(4 * time.Second)
	shot(t, "5-chat")
	r, _ := place(panel)
	press(r.R-32, r.T+34, r.R-32, r.T+34)
	eventually(t, "the window becomes a thin line", func() bool { r, v := place(panel); return v && r.B-r.T < 60 })
	time.Sleep(time.Second)
	shot(t, "6-line")

	// Removal keeps the user's data unless they say otherwise.
	// It starts in a version's folder, as when the launcher hands it over.
	remove := exec.Command(launcher, "uninstall", "--quiet")
	remove.Dir = filepath.Join(program, "versions", "0.2.0")
	if err := remove.Run(); err != nil {
		t.Error("uninstall:", err)
	}
	eventually(t, "the program is gone", func() bool { _, err := os.Stat(program); return os.IsNotExist(err) })
	if _, err := os.Stat(filepath.Join(data, "settings.json")); err != nil {
		t.Error("the user's settings are gone:", err)
	}
	if _, err := os.Stat(link); err == nil {
		t.Error("the shortcut is still there")
	}
	if k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Run`, registry.QUERY_VALUE); err == nil {
		if _, _, err := k.GetStringValue("upstroke"); err == nil {
			t.Error("it still starts with Windows")
		}
		k.Close()
	}
	if n := running("upstroke.exe"); n != 0 {
		t.Error("still running")
	}
}
