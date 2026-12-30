// Package ui is the page. It is part of the program, so nothing on the disk
// can change it.
package ui

import "embed"

//go:embed *.html *.js *.css *.woff2
var Files embed.FS
