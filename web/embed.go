package web

import (
	"embed"
	"io/fs"
)

//go:embed dist
var bundle embed.FS

func Assets() (fs.FS, error) {
	return fs.Sub(bundle, "dist")
}
