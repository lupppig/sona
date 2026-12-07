package appicon

import (
	"image/color"
	"testing"
)

func TestFromBGRAWithAlpha(t *testing.T) {
	// Opaque red, half-transparent green, fully transparent with stray
	// color. The mask must be ignored when alpha is present.
	bgra := []byte{
		0, 0, 255, 255,
		0, 200, 0, 128,
		9, 9, 9, 0,
	}
	mask := []byte{255, 255, 255, 0, 255, 255, 255, 0, 0, 0, 0, 0}
	img := fromBGRA(bgra, mask, 3, 1)
	want := []color.NRGBA{{255, 0, 0, 255}, {0, 200, 0, 128}, {0, 0, 0, 0}}
	for x, w := range want {
		if got := img.NRGBAAt(x, 0); got != w {
			t.Errorf("pixel %d = %v, want %v", x, got, w)
		}
	}
}

func TestFromBGRAWithMask(t *testing.T) {
	// No alpha anywhere: black mask pixels are opaque, white transparent.
	bgra := []byte{
		255, 0, 0, 0,
		0, 0, 0, 0,
	}
	mask := []byte{0, 0, 0, 0, 255, 255, 255, 0}
	img := fromBGRA(bgra, mask, 1, 2)
	if got, want := img.NRGBAAt(0, 0), (color.NRGBA{0, 0, 255, 255}); got != want {
		t.Errorf("masked-in pixel = %v, want %v", got, want)
	}
	if got := img.NRGBAAt(0, 1); got.A != 0 {
		t.Errorf("masked-out pixel = %v, want transparent", got)
	}
	if img := fromBGRA(bgra, nil, 1, 2); img.NRGBAAt(0, 1).A != 255 {
		t.Error("without alpha or mask, pixels should be opaque")
	}
}
