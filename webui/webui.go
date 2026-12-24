// Package webui embeds the built dashboard. `make web` builds web/ and copies
// web/dist here before `go build`. Without it, dist/ holds only .gitkeep and the
// server shows placeholder.html, so the module always compiles and git stays clean.
package webui

import (
	"embed"
	"io/fs"
	"testing/fstest"
)

//go:embed all:dist
var FS embed.FS

//go:embed placeholder.html
var placeholder []byte

// Dist is the dashboard with index.html at its root (the placeholder when not built).
func Dist() fs.FS {
	sub, err := fs.Sub(FS, "dist")
	if err != nil {
		panic(err) // "dist" is embedded at compile time
	}
	if _, err := fs.Stat(sub, "index.html"); err != nil {
		return fstest.MapFS{"index.html": &fstest.MapFile{Data: placeholder, Mode: 0o444}}
	}
	return sub
}

// Built reports whether the real dashboard (not the placeholder) is embedded.
func Built() bool {
	_, err := fs.Stat(FS, "dist/assets")
	return err == nil
}
