package logo

import (
	"image/color"
	"testing"
)

func TestDraw(t *testing.T) {
	for _, size := range []int{16, 32, 256} {
		img := Draw(size)
		if b := img.Bounds(); b.Dx() != size || b.Dy() != size {
			t.Fatalf("Draw(%d) is %v", size, b)
		}
		if a := img.NRGBAAt(0, 0).A; a != 0 {
			t.Errorf("size %d: corner alpha %d, want transparent", size, a)
		}
		// The source dot is white and opaque.
		if c := img.NRGBAAt(int(srcX*float64(size)), size/2); c != (color.NRGBA{R: 255, G: 255, B: 255, A: 255}) {
			t.Errorf("size %d: source dot is %v, want white", size, c)
		}
	}
	// Between the branches, near the right edge, is background: indigo.
	img := Draw(256)
	c := img.NRGBAAt(230, 98) // (0.9, 0.385)
	if c.A != 255 || c.B < 200 || c.R > 120 {
		t.Errorf("background between branches is %v, want opaque indigo", c)
	}
}
