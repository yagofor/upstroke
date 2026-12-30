//go:build !windows

package setup

import (
	"os"
	"path/filepath"
)

func candidates() []Place {
	home, _ := os.UserHomeDir()
	return []Place{{filepath.Join(home, "Documents", "Image-Line"), "documents"}}
}

func installedVersions() []string    { return nil }
func running() int                   { return 0 }
func loopMIDIPath() string           { return "" }
func createPort(func()) error        { return errNoDriver }
func linkPort() bool                 { return false }
func unlinkPort()                    {}
func portLinks() []map[string]string { return nil }
func removePort() bool               { return false }

// WindowTitle is only implemented on Windows.
func WindowTitle() (title, file string) { return "", "" }

func driverState() (installed, current bool) { return false, false }
func installDriver() error                   { return errNoDriver }
func removeDriver() error                    { return errNoDriver }
func elevated(string) error                  { return errNoDriver }
