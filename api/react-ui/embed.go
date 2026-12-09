// Package reactui embeds the built web UI. It is a separate package so that
// the Go packages other programs import, such as api, do not depend on a
// bundle that only exists after the npm build.
package reactui

import (
	"embed"
	"io/fs"
)

//go:embed dist/*
var dist embed.FS

// FS returns the built bundle with index.html at its root.
func FS() (fs.FS, error) {
	return fs.Sub(dist, "dist")
}
