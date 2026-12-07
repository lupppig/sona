//go:build !(windows && (amd64 || arm64))

package appicon

import (
	"errors"
	"image"
)

// Load returns an error: application icons are only available on 64-bit
// Windows.
func Load(exe string, size int) (image.Image, error) {
	return nil, errors.New("appicon: application icons need 64-bit Windows")
}
