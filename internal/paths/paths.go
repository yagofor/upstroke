// Package paths decides where the app keeps its files. Everything lives under
// the user's own profile, so nothing needs administrator rights.
package paths

import (
	"os"
	"path/filepath"
	"runtime"

	"github.com/yagofor/upstroke/internal/brand"
)

// Data is the folder for settings, conversations and logs. An uninstall leaves
// it alone unless the user asks to remove it.
func Data() string {
	if d := os.Getenv("APP_DATA_DIR"); d != "" && brand.Version == "0.0.0" {
		return filepath.Join(d, brand.ID) // tests and development builds only; a folder of our own, because removal deletes it
	}
	return filepath.Join(local(), brand.ID, "data")
}

// Program is the folder that holds the launcher and the installed versions.
func Program() string {
	if d := os.Getenv("APP_PROGRAM_DIR"); d != "" && brand.Version == "0.0.0" {
		return filepath.Join(d, brand.ID)
	}
	return filepath.Join(local(), "Programs", brand.ID)
}

// Workspace is an empty folder that the CLIs are started in. They never see
// the user's documents as their "project".
func Workspace() string { return filepath.Join(Data(), "workspace") }

// Empty is the workspace, made if it is missing. Tools are not started in the
// temporary folder: they would pick up settings and programs that others left there.
func Empty() string {
	d := Workspace()
	_ = os.MkdirAll(d, 0o700)
	return d
}

func local() string {
	if runtime.GOOS == "windows" {
		if d := os.Getenv("LOCALAPPDATA"); d != "" {
			return d
		}
	}
	if d, err := os.UserConfigDir(); err == nil {
		return d
	}
	return os.TempDir()
}

// Exe adds the platform's program suffix.
func Exe(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}
