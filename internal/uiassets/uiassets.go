//go:build !embedui

package uiassets

import "io/fs"

// FS returns the embedded frontend dist filesystem when built with -tags embedui, or nil otherwise.
func FS() fs.FS {
	return nil
}
