package install

import (
	"archive/zip"

	"github.com/yagofor/upstroke/internal/brand"
	"github.com/yagofor/upstroke/internal/paths"
	"github.com/yagofor/upstroke/internal/update"
)

// Slots is where the versions of the app are. A package has to bring both of
// our programs.
func Slots() update.Slots {
	return update.Slots{Dir: paths.Program(), Need: []string{paths.Exe(brand.ID), paths.Exe(brand.ID + "-mcp")}}
}

// HasPayload tells whether a program file carries a package at its end. The
// setup file is the app itself with the release package appended, so there is
// no second installer program to trust or to maintain.
func HasPayload(file string) bool {
	z, err := zip.OpenReader(file)
	if err != nil {
		return false
	}
	defer z.Close()
	for _, f := range z.File {
		if f.Name == paths.Exe(brand.ID) {
			return true
		}
	}
	return false
}
