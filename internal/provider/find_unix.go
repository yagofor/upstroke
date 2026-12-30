//go:build !windows

package provider

import "os"

func searchPath() string { return os.Getenv("PATH") }
