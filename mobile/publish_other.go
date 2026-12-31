//go:build !android && !ios

package mobile

import "errors"

func publishPrivate(dir, stageBase, kind, relative string) error {
	return errors.New("mobile private publication unavailable on this platform")
}
