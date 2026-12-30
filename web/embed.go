// Package web contains the self-contained, offline OfflineBridge interface.
package web

import (
	"embed"
	"io/fs"
)

//go:embed assets
var bundle embed.FS

// Files is rooted at index.html. No test fixtures are embedded.
var Files = func() fs.FS {
	f, err := fs.Sub(bundle, "assets")
	if err != nil {
		panic(err)
	}
	return f
}()
