package testonly

import (
	"os"
	"path/filepath"
	"testing"
)

// probe records what a test would do.
type probe struct {
	testing.TB
	skipped, stopped bool
}

func (p *probe) Helper()               {}
func (p *probe) Skip(...any)           { p.skipped = true; panic(p) }
func (p *probe) Fatal(...any)          { p.stopped = true; panic(p) }
func (p *probe) Fatalf(string, ...any) { p.stopped = true; panic(p) }

func try(f func(testing.TB)) (p *probe) {
	p = &probe{}
	defer func() { _ = recover() }()
	f(p)
	return p
}

func TestOnlyOnThrowawayMachines(t *testing.T) {
	machine := func(p testing.TB) { Machine(p, "E2E_PROBE") }
	t.Setenv("E2E_PROBE", "")
	if !try(machine).skipped {
		t.Error("not skipped")
	}
	t.Setenv("E2E_PROBE", "1")
	for _, x := range []struct {
		actions, runner string
		stopped         bool
	}{{"", "", true}, {"true", "", true}, {"true", "self-hosted", true}, {"", "github-hosted", true}, {"true", "github-hosted", false}} {
		t.Setenv("GITHUB_ACTIONS", x.actions)
		t.Setenv("RUNNER_ENVIRONMENT", x.runner)
		if p := try(machine); p.stopped != x.stopped || p.skipped {
			t.Errorf("%+v: %+v", x, p)
		}
	}
	here := t.TempDir()
	if p := try(func(p testing.TB) { Absent(p, filepath.Join(here, "no")) }); p.stopped {
		t.Error("stopped without a reason")
	}
	_ = os.WriteFile(filepath.Join(here, "project.flp"), nil, 0o600)
	if p := try(func(p testing.TB) { Absent(p, here) }); !p.stopped {
		t.Error("would delete what is there")
	}
}
