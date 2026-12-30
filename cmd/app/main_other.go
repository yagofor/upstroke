//go:build !windows

package main

import (
	"fmt"
	"os"
)

func run([]string) {
	fmt.Fprintln(os.Stderr, "the window exists only on Windows; use cmd/devhost to work on the page")
	os.Exit(1)
}
