package settings

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestDamagedFileIsKeptAside(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "settings.json")
	for _, bad := range []string{"{", `{"mode":"everything"}`, `{"current":[{"id":"a","provider":"claude","model":"-x"}]}`} {
		if err := os.WriteFile(file, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		st, err := Open(dir)
		if !errors.Is(err, ErrDamaged) || errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		if s := st.Get(); s.Mode != "ask" || len(s.Current) != 0 {
			t.Errorf("%s: %+v", bad, s)
		}
		if b, _ := os.ReadFile(file + ".damaged"); string(b) != bad {
			t.Errorf("the old file is not kept: %q", b)
		}
	}
}

func TestChangeIsAllOrNothing(t *testing.T) {
	dir := t.TempDir()
	st, _ := Open(dir)
	if _, err := st.Change(func(s *Settings) error { s.Instructions = "short answers"; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Change(func(s *Settings) error { s.Instructions = strings.Repeat("ş", MaxInstructions+1); return nil }); err == nil {
		t.Error("too long, but accepted")
	}
	again, err := Open(dir)
	if err != nil || again.Get().Instructions != "short answers" {
		t.Errorf("%v %q", err, again.Get().Instructions)
	}
}

func TestChangesAtOnce(t *testing.T) {
	st, _ := Open(t.TempDir())
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			_, _ = st.Change(func(s *Settings) error {
				s.Teams = append(s.Teams, Team{ID: fmt.Sprint(i), Name: "x", Members: []Member{{ID: "a", Provider: "claude"}}})
				return nil
			})
		})
	}
	wg.Wait()
	s := st.Get()
	if len(s.Teams) != 20 {
		t.Error(len(s.Teams), "of 20 changes were kept")
	}
	s.Teams[0].Members[0].Model = "changed" // a copy
	if st.Get().Teams[0].Members[0].Model != "" {
		t.Error("the copy shares its members")
	}
}
