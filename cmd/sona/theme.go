package main

import (
	"image"
	"image/color"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// palette is the app's color scheme. Text on Surface and Bg meets WCAG AA
// contrast in both schemes; Muted text is for secondary information only.
type palette struct {
	Bg, Surface, Raised, Border color.NRGBA
	Text, Muted                 color.NRGBA
	Accent, AccentText          color.NRGBA // filled controls and their text
	AccentSoft                  color.NRGBA // selected-but-secondary controls
	Danger, DangerSoft, Success color.NRGBA
}

func rgb(c uint32) color.NRGBA {
	return color.NRGBA{R: uint8(c >> 16), G: uint8(c >> 8), B: uint8(c), A: 0xff}
}

var (
	lightPalette = palette{
		Bg: rgb(0xf4f5f7), Surface: rgb(0xffffff), Raised: rgb(0xeef0f3), Border: rgb(0xdfe2e7),
		Text: rgb(0x15171a), Muted: rgb(0x5d6470),
		Accent: rgb(0x4f46e5), AccentText: rgb(0xffffff), AccentSoft: rgb(0xe6e4fc),
		Danger: rgb(0xc62828), DangerSoft: rgb(0xfde8e8), Success: rgb(0x1f8a5b),
	}
	darkPalette = palette{
		Bg: rgb(0x111316), Surface: rgb(0x1a1d21), Raised: rgb(0x23272d), Border: rgb(0x2e333a),
		Text: rgb(0xeceef1), Muted: rgb(0xa0a7b1),
		Accent: rgb(0x8b85ff), AccentText: rgb(0x0f0e24), AccentSoft: rgb(0x2c2a52),
		Danger: rgb(0xff7b7b), DangerSoft: rgb(0x3a1f22), Success: rgb(0x52d18f),
	}
)

// theme pairs a Gio material theme, used for text shaping and stock
// widgets, with the app's palette.
type theme struct {
	*material.Theme
	p    palette
	dark bool
}

func newTheme(base *material.Theme, dark bool) *theme {
	p := lightPalette
	if dark {
		p = darkPalette
	}
	th := *base
	th.Palette = material.Palette{Bg: p.Bg, Fg: p.Text, ContrastBg: p.Accent, ContrastFg: p.AccentText}
	th.TextSize = 14
	return &theme{Theme: &th, p: p, dark: dark}
}

type (
	C = layout.Context
	D = layout.Dimensions
)

// label returns a text label in the palette's text color.
func (t *theme) label(size unit.Sp, txt string) material.LabelStyle {
	l := material.Label(t.Theme, size, txt)
	l.Color = t.p.Text
	return l
}

func (t *theme) muted(txt string) material.LabelStyle {
	l := material.Label(t.Theme, 13, txt)
	l.Color = t.p.Muted
	return l
}

func (t *theme) bold(size unit.Sp, txt string) material.LabelStyle {
	l := t.label(size, txt)
	l.Font.Weight = font.SemiBold
	return l
}

// rrect returns a rounded rectangle filling rect. The radius is clamped to
// half the shorter side: larger radii produce a self-intersecting path.
func rrect(rect image.Rectangle, radius int) clip.RRect {
	radius = min(radius, rect.Dx()/2, rect.Dy()/2)
	return clip.UniformRRect(rect, radius)
}

// fillRRect fills the context's minimum size with a rounded rectangle.
// Use radius pillRadius for fully rounded ends.
func fillRRect(gtx C, c color.NRGBA, radius unit.Dp) {
	rect := image.Rectangle{Max: gtx.Constraints.Min}
	paint.FillShape(gtx.Ops, c, rrect(rect, gtx.Dp(radius)).Op(gtx.Ops))
}

// pillRadius rounds the ends of a shape fully, whatever its height.
const pillRadius unit.Dp = 1000

// outlined draws w on bg with a one-pixel border, both rounded.
func outlined(gtx C, bg, border color.NRGBA, radius unit.Dp, w layout.Widget) D {
	return layout.Background{}.Layout(gtx,
		func(gtx C) D {
			outer := image.Rectangle{Max: gtx.Constraints.Min}
			paint.FillShape(gtx.Ops, border, rrect(outer, gtx.Dp(radius)).Op(gtx.Ops))
			inner := outer.Inset(max(1, gtx.Dp(1)))
			paint.FillShape(gtx.Ops, bg, rrect(inner, gtx.Dp(radius)-1).Op(gtx.Ops))
			return D{Size: gtx.Constraints.Min}
		}, w)
}

// surface draws w on a rounded, bordered panel.
func (t *theme) surface(gtx C, bg color.NRGBA, inset unit.Dp, w layout.Widget) D {
	return outlined(gtx, bg, t.p.Border, 10, func(gtx C) D {
		return layout.UniformInset(inset).Layout(gtx, w)
	})
}

// pill draws a small rounded label.
func (t *theme) pill(gtx C, bg, fg color.NRGBA, txt string) D {
	return layout.Background{}.Layout(gtx,
		func(gtx C) D { fillRRect(gtx, bg, pillRadius); return D{Size: gtx.Constraints.Min} },
		func(gtx C) D {
			return layout.Inset{Top: 2, Bottom: 2, Left: 8, Right: 8}.Layout(gtx, func(gtx C) D {
				l := material.Label(t.Theme, 12, txt)
				l.Color = fg
				l.MaxLines = 1
				return l.Layout(gtx)
			})
		})
}

// chip is a toggle button. Selected chips are filled; primary marks the
// device an application itself plays on.
func (t *theme) chip(gtx C, btn *widget.Clickable, txt, badge string, selected, primary bool) D {
	bg, fg, border := t.p.Surface, t.p.Text, t.p.Border
	switch {
	case primary:
		bg, fg, border = t.p.Accent, t.p.AccentText, t.p.Accent
	case selected:
		bg, fg, border = t.p.AccentSoft, t.p.Text, t.p.Accent
	}
	if btn.Hovered() && !selected {
		bg = t.p.Raised
	}
	return btn.Layout(gtx, func(gtx C) D {
		return outlined(gtx, bg, border, pillRadius, func(gtx C) D {
			return layout.Inset{Top: 6, Bottom: 6, Left: 12, Right: 12}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						l := material.Label(t.Theme, 13, txt)
						l.Color = fg
						l.MaxLines = 1
						return l.Layout(gtx)
					}),
					layout.Rigid(func(gtx C) D {
						if badge == "" {
							return D{}
						}
						return layout.Inset{Left: 6}.Layout(gtx, func(gtx C) D {
							l := material.Label(t.Theme, 11, badge)
							l.Color = fg
							l.Font.Weight = font.SemiBold
							return l.Layout(gtx)
						})
					}),
				)
			})
		})
	})
}

// button is a text button; filled for the main action of a section.
func (t *theme) button(gtx C, btn *widget.Clickable, txt string, filled bool) D {
	b := material.Button(t.Theme, btn, txt)
	b.TextSize = 13
	b.CornerRadius = 8
	b.Inset = layout.Inset{Top: 8, Bottom: 8, Left: 14, Right: 14}
	if filled {
		b.Background, b.Color = t.p.Accent, t.p.AccentText
	} else {
		b.Background, b.Color = t.p.Raised, t.p.Text
	}
	return b.Layout(gtx)
}

// iconButton draws an icon in a round hit area, highlighted when active.
func (t *theme) iconButton(gtx C, btn *widget.Clickable, icon *widget.Icon, description string, active bool) D {
	b := material.IconButton(t.Theme, btn, icon, description)
	b.Size = 20
	b.Inset = layout.UniformInset(8)
	b.Background, b.Color = t.p.Raised, t.p.Text
	if active {
		b.Background, b.Color = t.p.DangerSoft, t.p.Danger
	}
	return b.Layout(gtx)
}

// avatar draws a circle with an application's initial, colored by name so
// each application keeps its color between runs.
func (t *theme) avatar(gtx C, name string) D {
	hues := []uint32{0x4f46e5, 0x0e9f6e, 0xd97706, 0xdb2777, 0x0284c7, 0x7c3aed, 0x059669, 0xdc2626}
	var h uint32
	for _, r := range name {
		h = h*31 + uint32(r)
	}
	size := gtx.Dp(40)
	gtx.Constraints = layout.Exact(image.Pt(size, size))
	fillRRect(gtx, rgb(hues[h%uint32(len(hues))]), 20)
	initial := "?"
	for _, r := range name {
		initial = string(r)
		break
	}
	return layout.Center.Layout(gtx, func(gtx C) D {
		l := material.Label(t.Theme, 17, initial)
		l.Color = rgb(0xffffff)
		l.Font.Weight = font.Bold
		return l.Layout(gtx)
	})
}
