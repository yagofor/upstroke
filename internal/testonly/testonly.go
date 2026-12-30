// Package testonly keeps tests that change the computer away from computers
// that somebody uses.
package testonly

import (
	"os"
	"testing"
)

// Machine skips the test unless the variable is set, and stops it unless this
// is one of GitHub's own machines, which are thrown away after the job. Such a
// test installs programs, writes to the registry and deletes folders, also
// FL Studio's: on a computer with projects it would destroy them.
func Machine(t testing.TB, variable string) (value string) {
	t.Helper()
	if value = os.Getenv(variable); value == "" {
		t.Skip(variable + " is not set")
	}
	if os.Getenv("GITHUB_ACTIONS") != "true" || os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" {
		t.Fatal("this test changes and deletes things on the computer, so it runs only on GitHub's own machines")
	}
	return value
}

// Absent stops the test if something that it would delete is there already.
func Absent(t testing.TB, paths ...string) {
	t.Helper()
	for _, p := range paths {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Fatalf("%s is there already (%v); this test would delete it", p, err)
		}
	}
}
