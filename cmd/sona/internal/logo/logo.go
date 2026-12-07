// Package logo draws Sona's logo: one source branching to three outputs.
// The source is an amber dot, the branches and outputs are light, on a
// graphite square: flat colours from the app's palette (docs/DESIGN.md). It is drawn from geometry rather
// than stored as images, so every icon size is rendered sharp from the same
// definition.
package logo

import (
	"image"
	"image/color"
	"math"
)

// Colours, from the app's dark palette: the page, the text and the signal
// amber.
var (
	tile   = color.NRGBA{R: 0x1b, G: 0x1a, B: 0x17, A: 0xff}
	branch = color.NRGBA{R: 0xed, G: 0xe8, B: 0xdc, A: 0xff}
	source = color.NRGBA{R: 0xf2, G: 0xa5, B: 0x16, A: 0xff}
)

// Geometry in a unit square.
const (
	margin      = 1.0 / 32 // transparent border, as Windows icons have
	cornerFrac  = 0.14     // corner radius of the square
	strokeWidth = 0.075
	dotRadius   = 0.085
	srcRadius   = 0.11 // the source dot is larger than the outputs
	srcX, srcY  = 0.28, 0.5
	dstX        = 0.74
)

var dstY = [3]float64{0.27, 0.5, 0.73}

// Draw renders the logo at size×size pixels. Edges are anti-aliased from
// the distance between each pixel's center and the shape's outline.
func Draw(size int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	paths := branches()
	px1 := 1 / float64(size) // one pixel, in the unit square
	for py := 0; py < size; py++ {
		for px := 0; px < size; px++ {
			x := (float64(px) + 0.5) * px1
			y := (float64(py) + 0.5) * px1
			bg := coverage(squareDistance(x, y), px1)
			if bg == 0 {
				continue
			}
			// The tile, the branches over it, then the source dot on top.
			c := over(tile, branch, coverage(glyphDistance(x, y, paths), px1))
			c = over(c, source, coverage(math.Hypot(x-srcX, y-srcY)-srcRadius, px1))
			c.A = round8(255 * bg)
			img.SetNRGBA(px, py, c)
		}
	}
	return img
}

// coverage is the fraction of a pixel covered by a shape whose outline is
// d away from the pixel's center (negative inside).
func coverage(d, pixel float64) float64 { return math.Max(0, math.Min(1, 0.5-d/pixel)) }

// squareDistance is the signed distance from (x, y) to the rounded square.
func squareDistance(x, y float64) float64 {
	half := 0.5 - margin
	r := cornerFrac * 2 * half
	qx := math.Abs(x-0.5) - (half - r)
	qy := math.Abs(y-0.5) - (half - r)
	outside := math.Hypot(math.Max(qx, 0), math.Max(qy, 0))
	return outside + math.Min(math.Max(qx, qy), 0) - r
}

// glyphDistance is the signed distance from (x, y) to the light part of
// the glyph: the output dots and the branches.
func glyphDistance(x, y float64, paths [][]point) float64 {
	d := math.Inf(1)
	for _, dy := range dstY {
		d = math.Min(d, math.Hypot(x-dstX, y-dy)-dotRadius)
	}
	for _, p := range paths {
		for i := 1; i < len(p); i++ {
			d = math.Min(d, segmentDistance(x, y, p[i-1], p[i])-strokeWidth/2)
		}
	}
	return d
}

type point struct{ x, y float64 }

// branches returns each branch as a polyline: an S-curve (cubic Bézier)
// from the source to an output, flat at both ends.
func branches() [][]point {
	const steps = 48
	var out [][]point
	for _, dy := range dstY {
		p0, p1 := point{srcX, srcY}, point{(srcX + dstX) / 2, srcY}
		p2, p3 := point{(srcX + dstX) / 2, dy}, point{dstX, dy}
		var path []point
		for i := 0; i <= steps; i++ {
			t := float64(i) / steps
			u := 1 - t
			path = append(path, point{
				x: u*u*u*p0.x + 3*u*u*t*p1.x + 3*u*t*t*p2.x + t*t*t*p3.x,
				y: u*u*u*p0.y + 3*u*u*t*p1.y + 3*u*t*t*p2.y + t*t*t*p3.y,
			})
		}
		out = append(out, path)
	}
	return out
}

func segmentDistance(x, y float64, a, b point) float64 {
	dx, dy := b.x-a.x, b.y-a.y
	t := ((x-a.x)*dx + (y-a.y)*dy) / (dx*dx + dy*dy)
	t = math.Max(0, math.Min(1, t))
	return math.Hypot(x-(a.x+t*dx), y-(a.y+t*dy))
}

func lerp(a, b, t float64) float64 { return a + (b-a)*t }

// over blends c over base by coverage t, in opaque colours.
func over(base, c color.NRGBA, t float64) color.NRGBA {
	return color.NRGBA{
		R: round8(lerp(float64(base.R), float64(c.R), t)),
		G: round8(lerp(float64(base.G), float64(c.G), t)),
		B: round8(lerp(float64(base.B), float64(c.B), t)),
		A: 0xff,
	}
}

func round8(v float64) uint8 { return uint8(math.Max(0, math.Min(255, math.Round(v)))) }
