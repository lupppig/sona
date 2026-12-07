// Package appicon loads applications' icons from their executables, for
// showing next to the application in the app's lists.
//
// Load is implemented on 64-bit Windows only; elsewhere it returns an
// error. Loading extracts the icon from the file each time, so callers
// should cache the result per executable.
package appicon

import "image"

// fromBGRA converts the top-down 32-bit BGRA pixels of an icon's color
// bitmap, w by h, to an image.
//
// Icons with an alpha channel carry straight (not premultiplied) alpha,
// which NRGBA stores as is. Older icons have no alpha channel: every alpha
// byte is 0, and transparency comes from the icon's AND mask instead.
// mask is that mask rendered to the same 32-bit layout, where black pixels
// are opaque and white ones transparent. It is only read for icons without
// alpha, and may then be nil to make every pixel opaque.
func fromBGRA(bgra, mask []byte, w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	n := w * h * 4
	hasAlpha := false
	for i := 3; i < n; i += 4 {
		if bgra[i] != 0 {
			hasAlpha = true
			break
		}
	}
	for i := 0; i < n; i += 4 {
		px := img.Pix[i : i+4 : i+4]
		px[0], px[1], px[2] = bgra[i+2], bgra[i+1], bgra[i]
		switch {
		case hasAlpha:
			px[3] = bgra[i+3]
		case mask == nil || mask[i]|mask[i+1]|mask[i+2] == 0:
			px[3] = 0xff
		default:
			px[3] = 0
		}
		if px[3] == 0 {
			// Fully transparent pixels carry no color; zero them so
			// scaling filters don't bleed it into neighbours.
			px[0], px[1], px[2] = 0, 0, 0
		}
	}
	return img
}
