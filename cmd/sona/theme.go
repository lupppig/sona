package main

import (
	"image"
	"image/color"
	"strings"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget/material"

	"github.com/lupppig/sona/cmd/sona/internal/fonts"
)

// palette is the app's colour scheme: warm graphite (or paper) with one
// signal colour, amber, for whatever is live or selected, and a hot red
// for clipping, mute and destructive actions. See docs/DESIGN.md.
//
// Text, Muted and SignalText meet WCAG AA (4.5:1) on Bg, Side and Raised.
type palette struct {
	Bg     color.NRGBA // the page
	Side   color.NRGBA // the sidebar
	Raised color.NRGBA // tiles, selected rows, neutral buttons
	Line   color.NRGBA // hairlines between rows and panels
	Socket color.NRGBA // the ring of an unpatched jack, quiet borders
	LedOff color.NRGBA // an unlit meter segment

	Text, Muted color.NRGBA

	Signal     color.NRGBA // amber: fills of patched jacks, lit LEDs, switches on
	SignalText color.NRGBA // amber that is readable as text on Bg
	OnSignal   color.NRGBA // text and marks drawn on Signal

	Hot     color.NRGBA // clipping LEDs, mute on, destructive buttons
	HotText color.NRGBA // hot that is readable as text on Bg
	OnHot   color.NRGBA
}

func rgb(c uint32) color.NRGBA {
	return color.NRGBA{R: uint8(c >> 16), G: uint8(c >> 8), B: uint8(c), A: 0xff}
}

var (
	darkPalette = palette{
		Bg: rgb(0x12110f), Side: rgb(0x171613), Raised: rgb(0x24221e), Line: rgb(0x2f2c27),
		Socket: rgb(0x4a463e), LedOff: rgb(0x2a2823),
		Text: rgb(0xede8dc), Muted: rgb(0xa8a193),
		Signal: rgb(0xf2a516), SignalText: rgb(0xf2b440), OnSignal: rgb(0x1a1406),
		Hot: rgb(0xff5a36), HotText: rgb(0xff7a5c), OnHot: rgb(0x1a0d08),
	}
	lightPalette = palette{
		Bg: rgb(0xf1eee6), Side: rgb(0xe8e4d9), Raised: rgb(0xe2ddd0), Line: rgb(0xd3cdbe),
		Socket: rgb(0xa39c8b), LedOff: rgb(0xd9d3c4),
		Text: rgb(0x1b1a17), Muted: rgb(0x5a5549),
		Signal: rgb(0xf2a516), SignalText: rgb(0x8a5200), OnSignal: rgb(0x1a1406),
		Hot: rgb(0xd93a12), HotText: rgb(0xb52f0c), OnHot: rgb(0xffffff),
	}
)

// theme pairs a Gio material theme, used for text shaping and the slider,
// with the app's palette.
type theme struct {
	*material.Theme
	p    palette
	dark bool
}

// newShaper returns a text shaper with the app's fonts only, so the app
// looks the same on every machine.
func newShaper() *text.Shaper {
	faces, err := fonts.Collection()
	if err != nil {
		// The fonts are embedded and tested; this can't happen in a build
		// that passed its tests.
		panic(err)
	}
	return text.NewShaper(text.NoSystemFonts(), text.WithCollection(faces))
}

func newTheme(base *material.Theme, dark bool) *theme {
	p := lightPalette
	if dark {
		p = darkPalette
	}
	th := *base
	th.Palette = material.Palette{Bg: p.Bg, Fg: p.Text, ContrastBg: p.Signal, ContrastFg: p.OnSignal}
	th.TextSize = 13
	th.Face = fonts.Sans
	return &theme{Theme: &th, p: p, dark: dark}
}

type (
	C = layout.Context
	D = layout.Dimensions
)

// label is body text in Plex Sans.
func (t *theme) label(size unit.Sp, txt string) material.LabelStyle {
	l := material.Label(t.Theme, size, txt)
	l.Color = t.p.Text
	l.Font.Typeface = fonts.Sans
	return l
}

// muted is secondary body text.
func (t *theme) muted(txt string) material.LabelStyle {
	l := t.label(13, txt)
	l.Color = t.p.Muted
	return l
}

// bold is a semibold heading or name.
func (t *theme) bold(size unit.Sp, txt string) material.LabelStyle {
	l := t.label(size, txt)
	l.Font.Weight = font.SemiBold
	return l
}

// mono is a label in Plex Mono capitals, like the printing on audio
// hardware: column headings, states and button labels.
func (t *theme) mono(size unit.Sp, txt string, c color.NRGBA) material.LabelStyle {
	return t.figure(size, strings.ToUpper(txt), c)
}

// figure is a value in Plex Mono, as written: numbers, units ("48 kHz"),
// versions and names in tables.
func (t *theme) figure(size unit.Sp, txt string, c color.NRGBA) material.LabelStyle {
	l := material.Label(t.Theme, size, txt)
	l.Font.Typeface = fonts.Mono
	l.Color = c
	l.MaxLines = 1
	return l
}

// Corner radii: shapes are nearly square, as on hardware.
const (
	radiusSmall unit.Dp = 2 // tags
	radius      unit.Dp = 3 // buttons, tiles
)

// rrect returns a rounded rectangle filling rect. The radius is clamped to
// half the shorter side: larger radii produce a self-intersecting path.
func rrect(rect image.Rectangle, radius int) clip.RRect {
	radius = min(radius, rect.Dx()/2, rect.Dy()/2)
	return clip.UniformRRect(rect, radius)
}

// fillRRect fills the context's minimum size with a rounded rectangle.
func fillRRect(gtx C, c color.NRGBA, r unit.Dp) {
	rect := image.Rectangle{Max: gtx.Constraints.Min}
	paint.FillShape(gtx.Ops, c, rrect(rect, gtx.Dp(r)).Op(gtx.Ops))
}

// strokeRRect draws a one-pixel border along the context's minimum size.
func strokeRRect(gtx C, c color.NRGBA, r unit.Dp) {
	rect := image.Rectangle{Max: gtx.Constraints.Min}
	paint.FillShape(gtx.Ops, c, clip.Stroke{Path: rrect(rect, gtx.Dp(r)).Path(gtx.Ops), Width: float32(max(1, gtx.Dp(1)))}.Op())
}

// hline is a one-pixel rule across the available width.
func hline(gtx C, c color.NRGBA) D {
	size := image.Pt(gtx.Constraints.Max.X, max(1, gtx.Dp(1)))
	paint.FillShape(gtx.Ops, c, clip.Rect{Max: size}.Op())
	return D{Size: size}
}

// vline is a one-pixel rule down the minimum height.
func vline(gtx C, c color.NRGBA) D {
	size := image.Pt(max(1, gtx.Dp(1)), gtx.Constraints.Min.Y)
	paint.FillShape(gtx.Ops, c, clip.Rect{Max: size}.Op())
	return D{Size: size}
}

// circle fills a circle of diameter d at the origin.
func circle(gtx C, c color.NRGBA, d int) {
	paint.FillShape(gtx.Ops, c, clip.Ellipse{Max: image.Pt(d, d)}.Op(gtx.Ops))
}

// ring draws a circle outline of diameter d and stroke width w.
func ring(gtx C, c color.NRGBA, d, w int) {
	e := clip.Ellipse{Min: image.Pt(w/2, w/2), Max: image.Pt(d-w/2, d-w/2)}
	paint.FillShape(gtx.Ops, c, clip.Stroke{Path: e.Path(gtx.Ops), Width: float32(w)}.Op())
}

// fixed lays w out at exactly width x, whatever w asks for.
func fixed(x unit.Dp, w layout.Widget) layout.Widget {
	return func(gtx C) D {
		px := gtx.Dp(x)
		gtx.Constraints.Min.X, gtx.Constraints.Max.X = px, px
		return w(gtx)
	}
}
