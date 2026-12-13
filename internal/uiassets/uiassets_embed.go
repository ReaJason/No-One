//go:build embedui

package uiassets

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var embeddedDist embed.FS

// FS returns the embedded frontend dist filesystem built into standalone cross-platform binaries.
func FS() fs.FS {
	sub, err := fs.Sub(embeddedDist, "dist")
	if err != nil {
		return nil
	}
	return sub
}
