// Package logo draws Sona's logo: one source branching to three outputs,
// in white on an indigo rounded square. It is drawn from geometry rather
// than stored as images, so every icon size is rendered sharp from the same
// definition.
package logo

import (
	"image"
	"image/color"
	"math"
)

// Colors of the background gradient, from the top left to the bottom
// right. The darker end is the app's accent color.
var (
	gradientFrom = color.NRGBA{R: 0x81, G: 0x78, B: 0xff, A: 0xff}
	gradientTo   = color.NRGBA{R: 0x4f, G: 0x46, B: 0xe5, A: 0xff}
)

// Geometry in a unit square.
const (
	margin      = 1.0 / 32 // transparent border, as Windows icons have
	cornerFrac  = 0.225    // corner radius of the square
	strokeWidth = 0.075
	dotRadius   = 0.085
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
			fg := coverage(glyphDistance(x, y, paths), px1)
			// Gradient along the diagonal, then the glyph over it.
			t := (float64(px) + float64(py)) / float64(2*size-2)
			r := lerp(lerp(float64(gradientFrom.R), float64(gradientTo.R), t), 255, fg)
			g := lerp(lerp(float64(gradientFrom.G), float64(gradientTo.G), t), 255, fg)
			b := lerp(lerp(float64(gradientFrom.B), float64(gradientTo.B), t), 255, fg)
			img.SetNRGBA(px, py, color.NRGBA{R: round8(r), G: round8(g), B: round8(b), A: round8(255 * bg)})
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

// glyphDistance is the signed distance from (x, y) to the glyph: the
// source dot, the output dots and the branches.
func glyphDistance(x, y float64, paths [][]point) float64 {
	d := math.Hypot(x-srcX, y-srcY) - dotRadius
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

func round8(v float64) uint8 { return uint8(math.Max(0, math.Min(255, math.Round(v)))) }
