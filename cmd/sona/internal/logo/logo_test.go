package logo

import (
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
		// The source dot is amber and opaque.
		if c := img.NRGBAAt(int(srcX*float64(size)), size/2); c != source {
			t.Errorf("size %d: source dot is %v, want %v", size, c, source)
		}
	}
	img := Draw(256)
	// Between the branches, near the right edge, is the tile.
	if c := img.NRGBAAt(230, 98); c != tile { // (0.9, 0.385)
		t.Errorf("background between branches is %v, want %v", c, tile)
	}
	// The middle output dot is light.
	if c := img.NRGBAAt(int(dstX*float64(img.Bounds().Dx())), 128); c != branch {
		t.Errorf("output dot is %v, want %v", c, branch)
	}
}
