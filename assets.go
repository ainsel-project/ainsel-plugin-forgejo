// Package forgejo embeds the files the plugin serves verbatim: the manifest
// it describes itself with, and the built UI bundle the AInsel console loads
// at runtime. They live at the repo root so the go:embed patterns here can
// reach them.
package forgejo

import (
	"embed"
	"io/fs"
)

// ManifestJSON is the shipped plugin manifest, the source of truth served
// at GET /ainsel-plugin.json.
//
//go:embed ainsel-plugin.json
var ManifestJSON []byte

// uiDist holds the built UI bundle (ui/dist after `make ui`). The all:
// prefix keeps dotfiles so the directory is never empty for the embedder.
//
//go:embed all:ui/dist
var uiDist embed.FS

// UI returns the embedded UI bundle as a filesystem rooted at ui/dist,
// ready to serve with http.FS.
func UI() fs.FS {
	sub, err := fs.Sub(uiDist, "ui/dist")
	if err != nil {
		// Unreachable: the "ui/dist" directory is embedded, so fs.Sub
		// cannot fail for it.
		panic("forgejo: embedded ui/dist missing: " + err.Error())
	}
	return sub
}
