package ui

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var embeddedFS embed.FS

func DistFS() fs.FS {
	sub, err := fs.Sub(embeddedFS, "dist")
	if err != nil {
		return embeddedFS
	}
	return sub
}
