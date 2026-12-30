//go:build tools

// Package tools keeps the pinned Go mobile generator in the source module.
// This package is not linked into production binaries.
package tools

import _ "golang.org/x/mobile/bind"
