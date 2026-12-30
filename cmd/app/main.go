// The app. One program plays every part, chosen by where it lies and by its
// first argument:
//
//	setup file (carries a package)   installs itself, then starts the app
//	<program>/upstroke.exe           the launcher: starts the right version
//	<program>/versions/X/upstroke.exe  the app
//	upstroke bridge                  the pipe between a model tool and the app
//	upstroke works                   does nothing, successfully
//	upstroke uninstall               removes the app
package main

import (
	"fmt"
	"os"

	"github.com/yagofor/upstroke/internal/gate"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "bridge" {
		if err := gate.Bridge(os.Getenv("APP_GATE_ADDRESS"), os.Getenv("APP_GATE_TOKEN"), os.Stdin, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "works" { // setup asks whether this file starts at all
		return
	}
	run(os.Args[1:])
}
