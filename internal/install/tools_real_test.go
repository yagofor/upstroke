package install

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yagofor/upstroke/internal/proc"
	"github.com/yagofor/upstroke/internal/provider"
	"github.com/yagofor/upstroke/internal/testonly"
)

// TestAddTools installs the vendors' real tools the way the app does. It
// changes the computer, so it runs only on GitHub's own machines, where
// E2E_TOOLS is set. The log is public: it names no account.
func TestAddTools(t *testing.T) {
	testonly.Machine(t, "E2E_TOOLS")
	for id, p := range map[string]provider.Provider{"antigravity": &provider.Antigravity{}, "codex": &provider.Codex{}, "claude": &provider.Claude{}} {
		t.Run(id, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			defer cancel()
			began := time.Now()
			if err := Add(ctx, id, func() bool { return p.Status(ctx).Installed }); err != nil {
				t.Fatal(err)
			}
			st := p.Status(ctx)
			t.Logf("%s after %s: installed %v, version %q, problem %q", id, time.Since(began).Round(time.Second), st.Installed, st.Version, st.Problem)
			if st.SignedIn {
				t.Error("signed in without an account")
			}
			ms, err := p.Models(ctx)
			t.Logf("models without an account: %d, %v", len(ms), err)
			if id == "antigravity" { // for comparing with the documentation
				for _, args := range []string{"--help", "acp --help", "login --help"} {
					c, stop := context.WithTimeout(ctx, 20*time.Second)
					out, err := proc.Output(c, proc.Spec{Path: provider.Find("agy"), Args: strings.Fields(args), Dir: t.TempDir()})
					stop()
					t.Logf("agy %s: %v\n%s", args, err, out)
				}
			}
			p.Close()
		})
	}
}
