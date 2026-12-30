package setup

import (
	"path/filepath"
	"regexp"
	"strings"
)

var titleRE = regexp.MustCompile(`^(.+) - FL Studio( [0-9.]+)?$`)

// ProjectFile returns the name of the project file in a title of FL Studio's main
// window, such as "Song.flp - FL Studio 2026", or "" if there is none.
func ProjectFile(title string) string {
	m := titleRE.FindStringSubmatch(title)
	if m == nil {
		return ""
	}
	name := strings.TrimLeft(m[1], "* ") // no file name can start with these
	if ext := strings.ToLower(filepath.Ext(name)); ext != ".flp" && ext != ".zip" {
		return "" // the window of a plugin, for example
	}
	return name
}
