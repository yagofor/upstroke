package install

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yagofor/upstroke/internal/brand"
	"github.com/yagofor/upstroke/internal/paths"
)

func TestRemoveOnlyOurs(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "program")
	file := func(name string) string {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	exe := paths.Exe(brand.ID)
	ours := []string{file(exe), file(exe + ".old"), file("slots.json"), file(".slots.json.123"), file(filepath.Join("versions", "1.0.0", exe))}
	other := file("my song.flp")
	if err := removeOwn(dir); err != nil {
		t.Fatal(err)
	}
	for _, p := range ours {
		if _, err := os.Stat(p); err == nil {
			t.Error("still there:", p)
		}
	}
	if _, err := os.Stat(other); err != nil {
		t.Error("a file of the user is gone")
	}
	_ = os.Remove(other)
	if err := removeOwn(dir); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("the empty folder is still there")
	}
}
