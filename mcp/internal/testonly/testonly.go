// Package testonly keeps tests that change the computer away from computers in use.
package testonly

import (
	"os"
	"testing"
)

// Machine skips a test unless it runs on a computer that GitHub starts for one run
// and then throws away, and unless it was asked for with UPSTROKE_PORTTEST. It
// returns the value of that variable: the test program made from driver/porttest.c.
func Machine(t *testing.T) string {
	t.Helper()
	exe := os.Getenv("UPSTROKE_PORTTEST")
	if exe == "" || os.Getenv("GITHUB_ACTIONS") != "true" || os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" {
		t.Skip("changes the computer: only on a runner hosted by GitHub, with UPSTROKE_PORTTEST")
	}
	return exe
}
