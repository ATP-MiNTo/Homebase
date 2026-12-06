// Package server embeds the built HomeBase page. The directory web/ is filled by the start script
// and holds only a .gitkeep placeholder until the page is built.
package server

import (
	"embed"
	"io/fs"
)

//go:embed all:web
var embedded embed.FS

// WebFS returns the built page rooted at its index.
func WebFS() fs.FS {
	sub, err := fs.Sub(embedded, "web")
	if err != nil {
		panic(err)
	}
	return sub
}
