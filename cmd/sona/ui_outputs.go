package main

import (
	"fmt"
	"image"
	"slices"

	"gioui.org/layout"
)

// The Outputs page shows each device as a channel strip: its state, a
// meter, what is patched into it, and how Sona's copies to it are doing.

const stripMinWidth = 230

// patch is one source playing on a device, for its strip.
type patch struct {
	name, role string
	main       bool // the source itself plays there, rather than a copy
}

// devicePatches lists what plays on device d: apps routed there (as their
// main device or a copy), apps on the Windows default, and routed tabs.
func devicePatches(s snapshot, d deviceView) []patch {
	var out []patch
	for _, a := range s.Apps {
		switch i := slices.Index(a.Route, d.ID); {
		case i == 0:
			out = append(out, patch{a.Name, "Main", true})
		case i > 0:
			out = append(out, patch{a.Name, "Copy", false})
		case len(a.Route) == 0 && a.Playing && slices.Contains(a.PlayingOn, d.Name):
			out = append(out, patch{a.Name, "Default", true})
		}
		if a.Browser != nil {
			for _, t := range a.Browser.Tabs {
				if slices.Contains(t.Devices, d.Name) {
					name := t.Title
					if name == "" {
						name = t.Site
					}
					out = append(out, patch{name, "Tab", true})
				}
			}
		}
	}
	return out
}

// deviceUnderruns totals the underruns of Sona's copies to device id.
func deviceUnderruns(s snapshot, id string) uint64 {
	var n uint64
	for _, st := range s.Streams {
		for _, r := range st.Routes {
			if r.Device == id {
				n += r.Underruns
			}
		}
	}
	return n
}

func (u *ui) outputsPage(gtx C, s snapshot) D {
	header := func(gtx C) D {
		return u.pageHeader(gtx, "Outputs", "Each device, what is patched into it, and how Sona's copies are keeping up.", nil)
	}
	if len(s.Devices) == 0 {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(header),
			layout.Flexed(1, func(gtx C) D {
				return u.emptyState(gtx, "No output devices",
					"Windows reports no active audio outputs. Connect speakers or headphones, or enable a device in Windows Sound settings.")
			}),
		)
	}
	perRow := max(1, gtx.Constraints.Max.X/gtx.Dp(stripMinWidth))
	perRow = min(perRow, len(s.Devices))
	rows := (len(s.Devices) + perRow - 1) / perRow
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(header),
		layout.Flexed(1, func(gtx C) D {
			return layout.Inset{Top: 20}.Layout(gtx, func(gtx C) D {
				return u.scroll(gtx, rows, func(gtx C, row int) D {
					var strips []layout.FlexChild
					for i := row * perRow; i < min(len(s.Devices), (row+1)*perRow); i++ {
						strips = append(strips, layout.Flexed(1, func(gtx C) D { return u.strip(gtx, s, s.Devices[i]) }))
					}
					// Keep strip widths equal in a short last row.
					for range perRow - len(strips) {
						strips = append(strips, layout.Flexed(1, func(gtx C) D { return D{} }))
					}
					return layout.Inset{Bottom: 24}.Layout(gtx, func(gtx C) D {
						return layout.Flex{}.Layout(gtx, strips...)
					})
				})
			})
		}),
	)
}

// strip draws one device: a rule on its left, like the divisions of a
// mixing console.
func (u *ui) strip(gtx C, s snapshot, d deviceView) D {
	th := u.th
	state, stateColor := "Connected", th.p.SignalText
	if !d.Connected {
		state, stateColor = "Unplugged", th.p.Muted
	}
	kind := "Output"
	if d.Default {
		kind = "Windows default"
	}
	patches := devicePatches(s, d)
	level := float32(0)
	body := func(gtx C) D {
		return layout.Inset{Left: 18, Right: 18}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return layout.Flex{}.Layout(gtx,
						layout.Flexed(1, th.mono(11, kind, th.p.Muted).Layout),
						layout.Rigid(th.mono(11, state, stateColor).Layout),
					)
				}),
				layout.Rigid(func(gtx C) D {
					return layout.Inset{Top: 12}.Layout(gtx, func(gtx C) D {
						gtx.Constraints.Min.Y = gtx.Dp(40)
						l := th.bold(15, d.Name)
						l.MaxLines = 2
						if !d.Connected {
							l.Color = th.p.Muted
						}
						return l.Layout(gtx)
					})
				}),
				layout.Rigid(func(gtx C) D {
					return layout.Inset{Top: 14}.Layout(gtx, func(gtx C) D {
						seg := image.Pt(gtx.Dp(22), gtx.Dp(5))
						gap := gtx.Dp(3)
						return layout.Flex{}.Layout(gtx,
							layout.Rigid(func(gtx C) D { return th.meter(gtx, level, 20, seg, gap, true) }),
							layout.Rigid(func(gtx C) D {
								return layout.Inset{Left: 6}.Layout(gtx, func(gtx C) D { return th.meter(gtx, level, 20, seg, gap, true) })
							}),
						)
					})
				}),
				layout.Rigid(func(gtx C) D {
					return layout.Inset{Top: 16}.Layout(gtx, func(gtx C) D { return u.patchList(gtx, patches) })
				}),
				layout.Rigid(func(gtx C) D {
					return layout.Inset{Top: 16}.Layout(gtx, func(gtx C) D { return hline(gtx, th.p.Line) })
				}),
				layout.Rigid(func(gtx C) D {
					format := d.Format
					if format == "" {
						format = "—"
					}
					return layout.Inset{Top: 12}.Layout(gtx, func(gtx C) D {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx C) D { return u.stat(gtx, "Format", format) }),
							layout.Rigid(func(gtx C) D { return u.stat(gtx, "Copies", fmt.Sprint(d.Copies)) }),
							layout.Rigid(func(gtx C) D { return u.stat(gtx, "Dropouts", fmt.Sprint(deviceUnderruns(s, d.ID))) }),
							layout.Rigid(func(gtx C) D { return u.stat(gtx, "Clipped", fmt.Sprint(d.Clipped)) }),
						)
					})
				}),
			)
		})
	}
	return layout.Stack{}.Layout(gtx,
		layout.Stacked(func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return body(gtx)
		}),
		layout.Expanded(func(gtx C) D { return vline(gtx, th.p.Line) }),
	)
}

// patchList lists what plays on a device, or says nothing does.
func (u *ui) patchList(gtx C, patches []patch) D {
	th := u.th
	if len(patches) == 0 {
		return th.muted("Nothing patched in.").Layout(gtx)
	}
	var items []layout.FlexChild
	for _, p := range patches {
		items = append(items, layout.Rigid(func(gtx C) D {
			return layout.Inset{Bottom: 8}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						d := gtx.Dp(9)
						if p.main {
							circle(gtx, th.p.Signal, d)
						} else {
							ring(gtx, th.p.Signal, d, max(2, gtx.Dp(2)))
						}
						return D{Size: image.Pt(d, d)}
					}),
					layout.Flexed(1, func(gtx C) D {
						return layout.Inset{Left: 9, Right: 8}.Layout(gtx, func(gtx C) D {
							l := th.label(13, p.name)
							l.MaxLines = 1
							return l.Layout(gtx)
						})
					}),
					layout.Rigid(th.mono(10, p.role, th.p.SignalText).Layout),
				)
			})
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, items...)
}

// stat is one labelled figure at the foot of a strip.
func (u *ui) stat(gtx C, label, value string) D {
	th := u.th
	return layout.Inset{Bottom: 4}.Layout(gtx, func(gtx C) D {
		return layout.Flex{}.Layout(gtx,
			layout.Flexed(1, th.mono(10, label, th.p.Muted).Layout),
			layout.Rigid(th.figure(11, value, th.p.Text).Layout),
		)
	})
}
