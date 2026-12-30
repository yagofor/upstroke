package setup

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yagofor/upstroke/mcp/internal/bridge"
)

func place(t *testing.T) Place {
	t.Helper()
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "Settings", "Hardware"), 0o755)
	t.Setenv("UPSTROKE_FL_USER_DATA", root)
	return Places()[0]
}

func TestInstallAndRemove(t *testing.T) {
	p := place(t)
	other := filepath.Join(p.Root, "Settings", "Hardware", "Other", "device_Other.py")
	os.MkdirAll(filepath.Dir(other), 0o755)
	os.WriteFile(other, []byte("x"), 0o644)

	if r := Install(false); !r.Changed || !r.Script.UpToDate {
		t.Fatalf("%+v", r)
	}
	b, _ := os.ReadFile(p.deviceFile())
	for _, want := range []string{"# name=Upstroke\n", "# supportedDevices=Upstroke\n"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(string(b), "@@") {
		t.Error("a placeholder is left")
	}
	// An old or damaged script is replaced.
	os.WriteFile(p.deviceFile(), []byte("old"), 0o644)
	if scripts([]Place{p}).UpToDate {
		t.Error("damaged script not noticed")
	}
	Install(false)
	if now := scripts([]Place{p}); !now.Installed || !now.UpToDate {
		t.Error("not repaired")
	}

	os.WriteFile(filepath.Join(p.Notes(), "mine.txt"), []byte("user"), 0o644)
	r := Remove(false)
	if len(r.Problems) != 1 || r.Problems[0] != RemoveIncluded {
		t.Errorf("%+v", r.Problems)
	}
	if _, err := os.Stat(filepath.Join(p.Notes(), "mine.txt")); err != nil {
		t.Error("a file of the user was deleted")
	}
	if _, err := os.Stat(other); err != nil {
		t.Error("another script was deleted")
	}
	if isDir(p.Device()) {
		t.Error("our folder is left")
	}
}

// Setup is only complete if every folder that FL Studio may use has the scripts.
func TestEveryFolderCounts(t *testing.T) {
	p := place(t)
	Install(false)
	other := Place{Root: t.TempDir()}
	if now := scripts([]Place{p, other}); now.Installed || now.UpToDate {
		t.Error("a folder without the scripts was not noticed")
	}
	if now := scripts(nil); now.Installed || now.UpToDate {
		t.Error("installed nowhere")
	}
}

func TestFolderNotWritable(t *testing.T) {
	p := place(t)
	// A file where a folder has to be.
	os.MkdirAll(filepath.Dir(p.Notes()), 0o755)
	os.WriteFile(p.Notes(), nil, 0o644)
	if r := Install(false); r.OK || r.Script.Installed || !slices.Contains(r.Problems, NotWritable) {
		t.Errorf("%+v", r)
	}
}

func TestPythonStrings(t *testing.T) {
	got := pyString("C:\\Users\\Çalgıcı\"\n+os.system('x')\\")
	if want := `"C:\\Users\\\U000000c7alg\U00000131c\U00000131\"\U0000000a+os.system('x')\\"`; got != want {
		t.Errorf("\n%s\n%s", got, want)
	}
}

func TestProjectFile(t *testing.T) {
	for title, want := range map[string]string{
		"Upstroke test (AI 2).flp - FL Studio 2026": "Upstroke test (AI 2).flp",
		"a - FL Studio 21.flp - FL Studio 21.2":     "a - FL Studio 21.flp",
		"*Şarkı.FLP - FL Studio":                    "Şarkı.FLP",
		"FL Studio 2026":                            "",
		"Fruity Limiter (Master) - FL Studio 2026":  "",
		"Song.flp - Notepad":                        "",
	} {
		if got := ProjectFile(title); got != want {
			t.Errorf("%q: %q, want %q", title, got, want)
		}
	}
}

func TestDoctorWithoutFL(t *testing.T) {
	place(t)
	r := Doctor(t.Context(), &bridge.Client{})
	if r.OK || r.Connected || r.Problems[0] != NoScript {
		t.Errorf("%+v", r)
	}
}
