package install

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/yagofor/upstroke/internal/brand"
	"github.com/yagofor/upstroke/internal/paths"
	"github.com/yagofor/upstroke/internal/update"
)

// The setup file is the program with the package behind it.
func TestSetupFileInstalls(t *testing.T) {
	dir := t.TempDir()
	program := bytes.Repeat([]byte("PK\x03\x04 not a zip "), 5000)
	plain := filepath.Join(dir, "plain")
	_ = os.WriteFile(plain, program, 0o755)
	if HasPayload(plain) {
		t.Error("the plain program looks like a setup file")
	}
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	w, _ := z.Create(paths.Exe(brand.ID))
	_, _ = w.Write([]byte("the app"))
	z.Close()
	setup := filepath.Join(dir, "setup")
	// Bytes after the package stand for a code signature.
	_ = os.WriteFile(setup, append(append(program, b.Bytes()...), make([]byte, 9000)...), 0o755)
	if !HasPayload(setup) {
		t.Fatal("the setup file is not recognized")
	}
	s := update.Slots{Dir: filepath.Join(dir, "program")}
	for i := range 2 { // the second time is a repair, which has to prove itself
		if err := s.Install(t.Context(), "1.0.0", setup, true); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(filepath.Join(s.Version("1.0.0"), paths.Exe(brand.ID))); string(got) != "the app" {
			t.Errorf("%q", got)
		}
		if st, _ := s.Read(); st.Current != "1.0.0" || st.Trial != i || st.Previous != "" {
			t.Errorf("%+v", st)
		}
	}
}
