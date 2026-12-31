//go:build !ios

package mobile

import "context"

func prepareMobileTransient(string) error { return nil }

func registerCopyCancellation(context.CancelFunc) {}
