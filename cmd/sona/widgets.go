package main

import (
	"image"
	"image/color"
	"unicode"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
)

// The controls in this file are drawn in the app's own style (see
// docs/DESIGN.md). Each one describes itself to assistive technology, and
// the UI tests find them through those descriptions.

// jackState is a cell of the routing grid: whether an app is patched into
// a device, and how.
type jackState int

const (
	jackOff  jackState = iota // not patched
	jackMain                  // the app itself plays there
	jackCopy                  // Sona plays a copy there
	jackOn                    // patched, where main and copy don't apply (tabs)
)

// jack draws a patch-bay socket with its state written beside it, so the
// state never depends on colour alone. desc is what the jack does when
// clicked, for screen readers.
func (t *theme) jack(gtx C, btn *widget.Clickable, state jackState, desc string) D {
	return btn.Layout(gtx, func(gtx C) D {
		semantic.Button.Add(gtx.Ops)
		semantic.DescriptionOp(desc).Add(gtx.Ops)
		semantic.SelectedOp(state != jackOff).Add(gtx.Ops)
		size := image.Pt(gtx.Dp(96), gtx.Dp(40))
		gtx.Constraints = layout.Exact(size)
		if btn.Hovered() || gtx.Focused(btn) {
			fillRRect(gtx, t.p.Raised, radius)
		}
		d := gtx.Dp(22)
		label := map[jackState]string{jackMain: "Main", jackCopy: "Copy", jackOn: "On"}[state]
		labelW := 0
		if label != "" {
			labelW = gtx.Dp(8 + 30)
		}
		x := (size.X - d - labelW) / 2
		off := op.Offset(image.Pt(x, (size.Y-d)/2)).Push(gtx.Ops)
		dot := gtx.Dp(8)
		dotAt := op.Offset(image.Pt((d-dot)/2, (d-dot)/2))
		ringW := max(2, gtx.Dp(2))
		switch state {
		case jackOff:
			circle(gtx, t.p.Bg, d)
			ringColor := t.p.Socket
			if btn.Hovered() {
				ringColor = t.p.Muted
			}
			ring(gtx, ringColor, d, ringW)
		case jackMain, jackOn:
			circle(gtx, t.p.Signal, d)
			s := dotAt.Push(gtx.Ops)
			circle(gtx, t.p.OnSignal, dot)
			s.Pop()
		case jackCopy:
			circle(gtx, t.p.Bg, d)
			ring(gtx, t.p.Signal, d, ringW)
			s := dotAt.Push(gtx.Ops)
			circle(gtx, t.p.Signal, dot)
			s.Pop()
		}
		off.Pop()
		if label != "" {
			l := t.mono(10, label, t.p.SignalText)
			l.Font.Weight = font.SemiBold
			m := op.Record(gtx.Ops)
			lgtx := gtx
			lgtx.Constraints.Min = image.Point{}
			dims := l.Layout(lgtx)
			call := m.Stop()
			s := op.Offset(image.Pt(x+d+gtx.Dp(8), (size.Y-dims.Size.Y)/2)).Push(gtx.Ops)
			call.Add(gtx.Ops)
			s.Pop()
		}
		return D{Size: size}
	})
}

// toggle draws a switch for b. Its label is the visible text beside it,
// given separately so that the click area covers the switch only.
func (t *theme) toggle(gtx C, b *widget.Bool, desc string) D {
	return b.Layout(gtx, func(gtx C) D {
		semantic.Switch.Add(gtx.Ops)
		semantic.DescriptionOp(desc).Add(gtx.Ops)
		size := image.Pt(gtx.Dp(44), gtx.Dp(24))
		gtx.Constraints = layout.Exact(size)
		track, border, knob := color.NRGBA{}, t.p.Socket, t.p.Muted
		if b.Value {
			track, border, knob = t.p.Signal, t.p.Signal, t.p.OnSignal
		}
		fillRRect(gtx, track, 12)
		strokeRRect(gtx, border, 12)
		if b.Hovered() || gtx.Focused(b) {
			strokeRRect(gtx, t.p.Text, 12)
		}
		k := gtx.Dp(16)
		x := gtx.Dp(4)
		if b.Value {
			x = size.X - k - gtx.Dp(4)
		}
		s := op.Offset(image.Pt(x, (size.Y-k)/2)).Push(gtx.Ops)
		circle(gtx, knob, k)
		s.Pop()
		return D{Size: size}
	})
}

// segmented draws mutually exclusive options as one strip of mono labels.
func (t *theme) segmented(gtx C, btns []widget.Clickable, labels []string, selected int) D {
	children := make([]layout.FlexChild, len(btns))
	for i := range btns {
		children[i] = layout.Rigid(func(gtx C) D {
			return btns[i].Layout(gtx, func(gtx C) D {
				semantic.SelectedOp(i == selected).Add(gtx.Ops)
				semantic.DescriptionOp(labels[i]).Add(gtx.Ops)
				fg := t.p.Muted
				if i == selected {
					fg = t.p.Bg
				}
				return layout.Background{}.Layout(gtx,
					func(gtx C) D {
						switch {
						case i == selected:
							fillRRect(gtx, t.p.Text, 0)
						case btns[i].Hovered():
							fillRRect(gtx, t.p.Raised, 0)
						}
						return D{Size: gtx.Constraints.Min}
					},
					func(gtx C) D {
						return layout.Inset{Top: 7, Bottom: 7, Left: 14, Right: 14}.Layout(gtx, func(gtx C) D {
							l := t.mono(11, labels[i], fg)
							l.Font.Weight = font.SemiBold
							return l.Layout(gtx)
						})
					})
			})
		})
	}
	m := op.Record(gtx.Ops)
	dims := layout.Flex{}.Layout(gtx, children...)
	call := m.Stop()
	defer clip.UniformRRect(image.Rectangle{Max: dims.Size}, gtx.Dp(radius)).Push(gtx.Ops).Pop()
	call.Add(gtx.Ops)
	bgtx := gtx
	bgtx.Constraints.Min = dims.Size
	strokeRRect(bgtx, t.p.Line, radius)
	return dims
}

// buttonKind is how prominent a button is.
type buttonKind int

const (
	buttonNeutral buttonKind = iota // filled with Raised
	buttonQuiet                     // outlined
	buttonDanger                    // outlined in Hot, for destructive actions
)

// button is a text button with a mono label.
func (t *theme) button(gtx C, btn *widget.Clickable, txt string, kind buttonKind) D {
	return btn.Layout(gtx, func(gtx C) D {
		semantic.Button.Add(gtx.Ops)
		// The label is drawn in capitals; screen readers get it as written.
		semantic.DescriptionOp(txt).Add(gtx.Ops)
		bg, border, fg := t.p.Raised, t.p.Line, t.p.Text
		switch kind {
		case buttonQuiet:
			bg = color.NRGBA{}
		case buttonDanger:
			bg, border, fg = color.NRGBA{}, t.p.Hot, t.p.HotText
		}
		if btn.Hovered() || gtx.Focused(btn) {
			bg = t.p.Raised
			if kind == buttonDanger {
				bg, fg = t.p.Hot, t.p.OnHot
			}
		}
		return layout.Background{}.Layout(gtx,
			func(gtx C) D {
				fillRRect(gtx, bg, radius)
				strokeRRect(gtx, border, radius)
				return D{Size: gtx.Constraints.Min}
			},
			func(gtx C) D {
				return layout.Inset{Top: 8, Bottom: 8, Left: 14, Right: 14}.Layout(gtx, func(gtx C) D {
					l := t.mono(11, txt, fg)
					l.Font.Weight = font.SemiBold
					return l.Layout(gtx)
				})
			})
	})
}

// muteButton is a small square "M" key, lit when muted, as on a mixer.
func (t *theme) muteButton(gtx C, btn *widget.Clickable, muted bool, desc string) D {
	return btn.Layout(gtx, func(gtx C) D {
		semantic.Button.Add(gtx.Ops)
		semantic.DescriptionOp(desc).Add(gtx.Ops)
		semantic.SelectedOp(muted).Add(gtx.Ops)
		gtx.Constraints = layout.Exact(image.Pt(gtx.Dp(26), gtx.Dp(24)))
		bg, border, fg := color.NRGBA{}, t.p.Line, t.p.Muted
		if btn.Hovered() || gtx.Focused(btn) {
			bg, fg = t.p.Raised, t.p.Text
		}
		if muted {
			bg, border, fg = t.p.Hot, t.p.Hot, t.p.OnHot
		}
		fillRRect(gtx, bg, radius)
		strokeRRect(gtx, border, radius)
		return layout.Center.Layout(gtx, func(gtx C) D {
			l := t.mono(10, "M", fg)
			l.Font.Weight = font.SemiBold
			return l.Layout(gtx)
		})
	})
}

// slider is a horizontal volume fader: a hairline track, filled in the
// signal colour up to the value (or in Socket when off), and a flat cap
// like a mixing desk's fader.
func (t *theme) slider(gtx C, f *widget.Float, width unit.Dp, off bool) D {
	w, h := gtx.Dp(width), gtx.Dp(24)
	capW, capH := gtx.Dp(8), gtx.Dp(16)
	// The value maps to the cap's centre, which stays inside the track.
	travel := w - capW
	s := op.Offset(image.Pt(capW/2, 0)).Push(gtx.Ops)
	fgtx := gtx
	fgtx.Constraints = layout.Exact(image.Pt(travel, h))
	f.Layout(fgtx, layout.Horizontal, unit.Dp(float32(capW)/2/gtx.Metric.PxPerDp))
	s.Pop()

	fill := t.p.Signal
	if off {
		fill = t.p.Socket
	}
	x := capW/2 + int(f.Value*float32(travel))
	line := max(1, gtx.Dp(2))
	y := (h - line) / 2
	paint.FillShape(gtx.Ops, t.p.Line, clip.Rect{Min: image.Pt(capW/2, y), Max: image.Pt(w-capW/2, y+line)}.Op())
	paint.FillShape(gtx.Ops, fill, clip.Rect{Min: image.Pt(capW/2, y), Max: image.Pt(x, y+line)}.Op())
	capRect := image.Rect(x-capW/2, (h-capH)/2, x+capW/2, (h+capH)/2)
	capColor := t.p.Text
	if f.Dragging() || gtx.Focused(f) {
		capColor = t.p.Signal
	}
	paint.FillShape(gtx.Ops, capColor, clip.UniformRRect(capRect, gtx.Dp(1)).Op(gtx.Ops))
	// The cap's centre line, as on a fader knob.
	mid := image.Rect(capRect.Min.X+gtx.Dp(2), h/2, capRect.Max.X-gtx.Dp(2), h/2+max(1, gtx.Dp(1)))
	paint.FillShape(gtx.Ops, t.p.Bg, clip.Rect(mid).Op())
	return D{Size: image.Pt(w, h)}
}

// tag is a small mono label on a fill, for states such as CONNECTED.
func (t *theme) tag(gtx C, txt string, bg, fg color.NRGBA, outlined bool) D {
	return layout.Background{}.Layout(gtx,
		func(gtx C) D {
			if outlined {
				strokeRRect(gtx, bg, radiusSmall)
			} else {
				fillRRect(gtx, bg, radiusSmall)
			}
			return D{Size: gtx.Constraints.Min}
		},
		func(gtx C) D {
			return layout.Inset{Top: 2, Bottom: 2, Left: 7, Right: 7}.Layout(gtx, func(gtx C) D {
				l := t.mono(11, txt, fg)
				l.Font.Weight = font.SemiBold
				return l.Layout(gtx)
			})
		})
}

// meter draws n LED segments lit up to level in [0, 1], horizontally or
// bottom to top. The top two segments light in Hot, for levels near
// clipping.
func (t *theme) meter(gtx C, level float32, n int, seg image.Point, gap int, vertical bool) D {
	lit := int(level*float32(n) + 0.5)
	var size image.Point
	for i := range n {
		c := t.p.LedOff
		if i < lit {
			c = t.p.Signal
			if i >= n-2 {
				c = t.p.Hot
			}
		}
		at := image.Pt(i*(seg.X+gap), 0)
		if vertical {
			at = image.Pt(0, (n-1-i)*(seg.Y+gap))
		}
		paint.FillShape(gtx.Ops, c, clip.Rect{Min: at, Max: at.Add(seg)}.Op())
		size = image.Pt(max(size.X, at.X+seg.X), max(size.Y, at.Y+seg.Y))
	}
	return D{Size: size}
}

// appTile draws an application's icon, or its initial on a tile when it
// has none.
func (t *theme) appTile(gtx C, icon *paint.ImageOp, name string, size unit.Dp) D {
	px := gtx.Dp(size)
	gtx.Constraints = layout.Exact(image.Pt(px, px))
	if icon != nil {
		b := icon.Size()
		scale := float32(px) / float32(max(b.X, b.Y))
		defer clip.Rect{Max: image.Pt(px, px)}.Push(gtx.Ops).Pop()
		defer op.Affine(f32Scale(scale)).Push(gtx.Ops).Pop()
		icon.Add(gtx.Ops)
		paint.PaintOp{}.Add(gtx.Ops)
		return D{Size: image.Pt(px, px)}
	}
	fillRRect(gtx, t.p.Raised, radius)
	strokeRRect(gtx, t.p.Line, radius)
	return layout.Center.Layout(gtx, func(gtx C) D {
		l := t.label(unit.Sp(float32(size)*0.44), initial(name))
		l.Font.Weight = font.Bold
		return l.Layout(gtx)
	})
}

// initial is the first letter or digit of name, as a capital.
func initial(name string) string {
	for _, r := range name {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return string(unicode.ToUpper(r))
		}
	}
	return "?"
}

// f32Scale scales by s about the origin.
func f32Scale(s float32) f32.Affine2D {
	return f32.Affine2D{}.Scale(f32.Point{}, f32.Pt(s, s))
}
