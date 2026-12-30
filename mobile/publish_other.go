//go:build !android

package mobile

import "errors"

func publishPrivate(dir, stageBase, kind, relative string) error {
	return errors.New("Android private publication unavailable on this platform")
}
