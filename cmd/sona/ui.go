package main

import (
	"fmt"
	"image"
	"strconv"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/gesture"
	"gioui.org/layout"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/lupppig/sona/cmd/sona/internal/logo"
)

type page int

const (
	pageApps page = iota
	pageOutputs
	pageSettings
)

var pageNames = [...]string{"Apps", "Outputs", "Settings"}

// pageByName finds a page by name, ignoring case. "Devices", the old name
// of Outputs, still works for the -page flag.
func pageByName(name string) (page, bool) {
	if strings.EqualFold(name, "devices") {
		return pageOutputs, true
	}
	for i, n := range pageNames {
		if strings.EqualFold(n, name) {
			return page(i), true
		}
	}
	return 0, false
}

// volumeHold is how long a volume the user set wins over the value in
// snapshots, which lag the change by up to one refresh.
const volumeHold = 1500 * time.Millisecond

// sidebarWidth is the width of the navigation column.
const sidebarWidth = 200

// ui holds widget state between frames and lays out a snapshot. It runs
// on the window's goroutine only.
type ui struct {
	act  actions
	base *material.Theme
	th   *theme

	page    page
	nav     [len(pageNames)]widget.Clickable
	dismiss widget.Clickable
	list    widget.List
	// The routing grid's horizontal scroll, when its columns don't fit:
	// the offset in pixels, the scrollbar and Shift+wheel.
	gridX      int
	gridBar    widget.Scrollbar
	gridScroll gesture.Scroll
	logo       paint.ImageOp
	logoPx     int

	rows   map[string]*rowState // by app key or tab key
	icons  map[string]cachedIcon
	meters meterState
	// Shown meter levels for this frame, by app key and device ID; nil
	// when levels can't be read.
	appLevels, deviceLevels map[string]float32

	themeBtns [3]widget.Clickable
	startup   widget.Bool
	browsers  widget.Bool
	reset     widget.Clickable
	copyDiag  widget.Clickable
	openLogs  widget.Clickable
	copiedAt  time.Time
}

// rowState is the widget state of one row of the routing grid: an app or
// a browser tab.
type rowState struct {
	mute        widget.Clickable
	volume      widget.Float
	volumeSetAt time.Time
	jacks       map[string]*widget.Clickable // by device ID
}

func newUI(base *material.Theme, act actions) *ui {
	th := *base
	th.Shaper = newShaper()
	u := &ui{act: act, base: &th, rows: map[string]*rowState{}, icons: map[string]cachedIcon{}}
	u.list.Axis = layout.Vertical
	return u
}

// Layout draws the window. dark selects the palette.
func (u *ui) Layout(gtx C, s snapshot, dark bool) D {
	if u.th == nil || u.th.dark != dark {
		u.th = newTheme(u.base, dark)
	}
	th := u.th
	for i := range u.nav {
		if u.nav[i].Clicked(gtx) {
			u.page = page(i)
			u.list.Position = layout.Position{}
		}
	}
	if u.dismiss.Clicked(gtx) {
		u.act.DismissNotice()
	}
	u.appLevels, u.deviceLevels = u.levelsFrame(gtx, s)

	paint.Fill(gtx.Ops, th.p.Bg)
	return layout.Flex{}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return u.sidebar(gtx, s) }),
		layout.Flexed(1, func(gtx C) D {
			return layout.Inset{Top: 28, Bottom: 20, Left: 36, Right: 28}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						if s.Notice == "" {
							return D{}
						}
						return layout.Inset{Bottom: 16}.Layout(gtx, func(gtx C) D { return u.notice(gtx, s.Notice) })
					}),
					layout.Flexed(1, func(gtx C) D {
						switch u.page {
						case pageOutputs:
							return u.outputsPage(gtx, s)
						case pageSettings:
							return u.settingsPage(gtx, s)
						default:
							return u.appsPage(gtx, s)
						}
					}),
				)
			})
		}),
	)
}

// sidebar is the navigation column: the logo, the pages and a status
// footer.
func (u *ui) sidebar(gtx C, s snapshot) D {
	th := u.th
	w := gtx.Dp(sidebarWidth)
	gtx.Constraints = layout.Exact(image.Pt(w, gtx.Constraints.Max.Y))
	fillRRect(gtx, th.p.Side, 0)
	return layout.Flex{}.Layout(gtx,
		layout.Flexed(1, func(gtx C) D {
			return layout.Inset{Top: 22, Bottom: 18}.Layout(gtx, func(gtx C) D {
				items := []layout.FlexChild{
					layout.Rigid(func(gtx C) D {
						return layout.Inset{Left: 20, Right: 20, Bottom: 26}.Layout(gtx, func(gtx C) D {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx C) D { return u.drawLogo(gtx, 28) }),
								layout.Rigid(func(gtx C) D {
									return layout.Inset{Left: 10}.Layout(gtx, func(gtx C) D {
										l := th.label(18, "Sona")
										l.Font.Weight = font.Bold
										return l.Layout(gtx)
									})
								}),
							)
						})
					}),
				}
				for i := range pageNames {
					items = append(items, layout.Rigid(func(gtx C) D { return u.navItem(gtx, i) }))
				}
				items = append(items,
					layout.Flexed(1, func(gtx C) D { return D{Size: gtx.Constraints.Min} }),
					layout.Rigid(func(gtx C) D { return u.sidebarStatus(gtx, s) }),
				)
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, items...)
			})
		}),
		layout.Rigid(func(gtx C) D { return vline(gtx, th.p.Line) }),
	)
}

func (u *ui) navItem(gtx C, i int) D {
	th := u.th
	selected := page(i) == u.page
	return u.nav[i].Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.Background{}.Layout(gtx,
			func(gtx C) D {
				if u.nav[i].Hovered() && !selected {
					fillRRect(gtx, th.p.Raised, 0)
				}
				return D{Size: gtx.Constraints.Min}
			},
			func(gtx C) D {
				return layout.Inset{Top: 10, Bottom: 10, Left: 20, Right: 20}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							sz := gtx.Dp(6)
							gtx.Constraints = layout.Exact(image.Pt(sz, sz))
							if selected {
								fillRRect(gtx, th.p.Signal, 0)
							}
							return D{Size: gtx.Constraints.Min}
						}),
						layout.Rigid(func(gtx C) D {
							return layout.Inset{Left: 10}.Layout(gtx, func(gtx C) D {
								l := th.label(14, pageNames[i])
								if selected {
									l.Font.Weight = font.SemiBold
								} else {
									l.Color = th.p.Muted
								}
								return l.Layout(gtx)
							})
						}),
					)
				})
			})
	})
}

// sidebarStatus summarizes what Sona is doing, at the foot of the sidebar.
func (u *ui) sidebarStatus(gtx C, s snapshot) D {
	th := u.th
	playing, outputs := 0, 0
	for _, a := range s.Apps {
		if a.Playing {
			playing++
		}
	}
	for _, d := range s.Devices {
		if d.Connected {
			outputs++
		}
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D { return hline(gtx, th.p.Line) }),
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 14, Left: 20, Right: 20}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx C) D {
								sz := gtx.Dp(6)
								gtx.Constraints = layout.Exact(image.Pt(sz, sz))
								c := th.p.LedOff
								if playing > 0 {
									c = th.p.Signal
								}
								fillRRect(gtx, c, 0)
								return D{Size: gtx.Constraints.Min}
							}),
							layout.Rigid(func(gtx C) D {
								return layout.Inset{Left: 8}.Layout(gtx, th.mono(11, fmt.Sprintf("%d playing", playing), th.p.Muted).Layout)
							}),
						)
					}),
					layout.Rigid(func(gtx C) D {
						return layout.Inset{Top: 4}.Layout(gtx, th.mono(11, plural(outputs, "output"), th.p.Muted).Layout)
					}),
					layout.Rigid(func(gtx C) D {
						return layout.Inset{Top: 4}.Layout(gtx, th.figure(11, s.Version, th.p.Muted).Layout)
					}),
				)
			})
		}),
	)
}

// drawLogo draws the app's mark at size dp, rasterized once per size.
func (u *ui) drawLogo(gtx C, size int) D {
	px := gtx.Dp(unit.Dp(size))
	if u.logoPx != px {
		u.logo = paint.NewImageOp(logo.Draw(px))
		u.logoPx = px
	}
	u.logo.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
	return D{Size: image.Pt(px, px)}
}

// pageHeader is a page's title and description above a rule.
func (u *ui) pageHeader(gtx C, title, desc string, right layout.Widget) D {
	th := u.th
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.End}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(th.bold(26, title).Layout),
						layout.Rigid(func(gtx C) D {
							if desc == "" {
								return D{}
							}
							return layout.Inset{Top: 6}.Layout(gtx, func(gtx C) D {
								gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(600))
								return th.muted(desc).Layout(gtx)
							})
						}),
					)
				}),
				layout.Rigid(func(gtx C) D {
					if right == nil {
						return D{}
					}
					return layout.Inset{Left: 16}.Layout(gtx, right)
				}),
			)
		}),
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 18}.Layout(gtx, func(gtx C) D { return hline(gtx, th.p.Line) })
		}),
	)
}

// notice shows an error until dismissed.
func (u *ui) notice(gtx C, msg string) D {
	th := u.th
	return layout.Background{}.Layout(gtx,
		func(gtx C) D { strokeRRect(gtx, th.p.Hot, radius); return D{Size: gtx.Constraints.Min} },
		func(gtx C) D {
			return layout.UniformInset(12).Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return layout.Inset{Right: 12}.Layout(gtx, func(gtx C) D {
							return th.tag(gtx, "Error", th.p.Hot, th.p.OnHot, false)
						})
					}),
					layout.Flexed(1, th.label(13, msg).Layout),
					layout.Rigid(func(gtx C) D { return th.button(gtx, &u.dismiss, "Dismiss", buttonQuiet) }),
				)
			})
		})
}

// scroll lays out n rows in the shared scrolling list.
func (u *ui) scroll(gtx C, n int, row func(gtx C, i int) D) D {
	l := material.List(u.th.Theme, &u.list)
	l.AnchorStrategy = material.Overlay
	l.Track.Color = u.th.p.Line
	l.Indicator.Color = u.th.p.Socket
	return l.Layout(gtx, n, row)
}

func (u *ui) emptyState(gtx C, title, body string) D {
	th := u.th
	return layout.Center.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(420))
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(th.bold(17, title).Layout),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: 8}.Layout(gtx, func(gtx C) D {
					l := th.muted(body)
					l.Alignment = text.Middle
					return l.Layout(gtx)
				})
			}),
		)
	})
}

// deviceName returns the name of id, also for devices that are unplugged.
func deviceName(s snapshot, id string) string {
	for _, d := range s.Devices {
		if d.ID == id {
			return d.Name
		}
	}
	return "Unknown device"
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func copies(n int) string {
	if n == 1 {
		return "1 copy"
	}
	return fmt.Sprintf("%d copies", n)
}

// describeFormat names a device format the way sound settings do, for
// example "48 kHz · stereo".
func describeFormat(rate, channels int) string {
	khz := strconv.FormatFloat(float64(rate)/1000, 'f', -1, 64)
	var layout string
	switch channels {
	case 1:
		layout = "mono"
	case 2:
		layout = "stereo"
	case 6:
		layout = "5.1"
	case 8:
		layout = "7.1"
	default:
		layout = fmt.Sprintf("%d channels", channels)
	}
	return khz + " kHz · " + layout
}
