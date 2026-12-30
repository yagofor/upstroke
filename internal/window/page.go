package window

import (
	"mime"
	"path"
)

// Policy is the page's content security policy: own files only, no network (connect-src
// falls back to default-src).
const Policy = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; font-src 'self'; " +
	"frame-src 'none'; form-action 'none'; base-uri 'none'; frame-ancestors 'none'"

// MIME is the content type of one of the page's files.
func MIME(name string) string {
	switch path.Ext(name) { // not from the registry, which other programs change
	case ".html":
		return "text/html; charset=utf-8"
	case ".js":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".woff2":
		return "font/woff2"
	case ".json":
		return "application/json"
	}
	if t := mime.TypeByExtension(path.Ext(name)); t != "" {
		return t
	}
	return "application/octet-stream"
}
