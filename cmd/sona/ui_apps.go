package main

import (
	"fmt"
	"image"
	"math"
	"slices"
	"strings"

	"gioui.org/font"
	"gioui.org/gesture"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// The Apps page is a patch bay: one row per application (and per routed
// browser tab under its browser), one column per output device, and a jack
// where they cross. See docs/DESIGN.md.

// Column widths of the routing grid, in dp. Device columns share what is
// left after the source and level columns, within these bounds.
const (
	sourceMinWidth = 220
	levelWidth     = 190
	deviceMinWidth = 100
	deviceMaxWidth = 132
)

// gridColumns is the layout of the routing grid for one frame.
type gridColumns struct {
	source, level, device int // pixels
}

func (u *ui) columns(gtx C, devices int) gridColumns {
	w := gtx.Constraints.Max.X
	dev := gtx.Dp(deviceMaxWidth)
	if devices > 0 {
		dev = (w - gtx.Dp(sourceMinWidth) - gtx.Dp(levelWidth)) / devices
		dev = max(gtx.Dp(deviceMinWidth), min(gtx.Dp(deviceMaxWidth), dev))
	}
	src := max(gtx.Dp(sourceMinWidth), w-gtx.Dp(levelWidth)-dev*devices)
	return gridColumns{source: src, level: gtx.Dp(levelWidth), device: dev}
}

func (u *ui) row(key string, volume float32) *rowState {
	r := u.rows[key]
	if r == nil {
		r = &rowState{jacks: map[string]*widget.Clickable{}}
		r.volume.Value = volume
		u.rows[key] = r
	}
	return r
}

func (r *rowState) jack(id string) *widget.Clickable {
	b := r.jacks[id]
	if b == nil {
		b = new(widget.Clickable)
		r.jacks[id] = b
	}
	return b
}

func tabKey(browserID, tab int) string { return fmt.Sprintf("tab %d/%d", browserID, tab) }

// pruneRows forgets widget state of apps and tabs that are gone.
func (u *ui) pruneRows(s snapshot) {
	live := map[string]bool{}
	for _, a := range s.Apps {
		live[a.Key] = true
		if a.Browser != nil {
			for _, t := range a.Browser.Tabs {
				live[tabKey(a.Browser.ID, t.ID)] = true
			}
		}
	}
	for k := range u.rows {
		if !live[k] {
			delete(u.rows, k)
		}
	}
}

func (u *ui) appsPage(gtx C, s snapshot) D {
	u.pruneRows(s)
	header := func(gtx C) D {
		return u.pageHeader(gtx, "Apps",
			"Patch each app into the outputs it should play on. The first jack is the app itself; "+
				"every other jack is a copy Sona plays, slightly later.",
			u.legend)
	}
	if len(s.Apps) == 0 {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(header),
			layout.Flexed(1, func(gtx C) D {
				return u.emptyState(gtx, "No apps are playing audio",
					"Apps appear here once they open an audio stream. Start playing something, such as music or a video.")
			}),
		)
	}
	cols := u.columns(gtx, len(s.Devices))
	var rows []func(gtx C) D
	for _, a := range s.Apps {
		rows = append(rows, func(gtx C) D { return u.appRow(gtx, s, cols, a) })
		if b := a.Browser; b != nil {
			for _, t := range b.Tabs {
				rows = append(rows, func(gtx C) D { return u.tabRow(gtx, s, cols, b.ID, t) })
			}
			if b.OtherAudible > 0 {
				rows = append(rows, func(gtx C) D { return u.otherTabs(gtx, a.Name, b.OtherAudible) })
			}
		}
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(header),
		layout.Flexed(1, func(gtx C) D {
			return u.grid(gtx, cols, len(s.Devices),
				func(gtx C) D {
					return layout.Inset{Top: 18}.Layout(gtx, func(gtx C) D { return u.gridHeader(gtx, s, cols) })
				},
				len(rows), func(gtx C, i int) D { return rows[i](gtx) })
		}),
	)
}

// grid lays out the routing grid's header and rows. When the columns
// don't fit the width, the grid scrolls sideways, header and rows
// together, with a scrollbar below it and Shift+wheel.
func (u *ui) grid(gtx C, cols gridColumns, devices int, header layout.Widget, n int, row layout.ListElement) D {
	view := gtx.Constraints.Max.X
	width := cols.source + cols.level + cols.device*devices
	overflow := max(0, width-view)
	if overflow > 0 {
		u.gridX += u.gridScroll.Update(gtx.Metric, gtx.Source, gtx.Now, gesture.Horizontal,
			pointer.ScrollRange{Min: -u.gridX, Max: overflow - u.gridX}, pointer.ScrollRange{})
		start := float32(u.gridX) / float32(width)
		u.gridBar.Update(gtx, layout.Horizontal, start, start+float32(view)/float32(width))
		u.gridX += int(math.Round(float64(u.gridBar.ScrollDistance()) * float64(width)))
	}
	u.gridX = max(0, min(overflow, u.gridX))
	shift := func(w layout.Widget) layout.Widget {
		if overflow == 0 {
			return w
		}
		return func(gtx C) D {
			gtx.Constraints.Min.X, gtx.Constraints.Max.X = width, width
			m := op.Record(gtx.Ops)
			d := w(gtx)
			call := m.Stop()
			defer clip.Rect{Max: image.Pt(view, d.Size.Y)}.Push(gtx.Ops).Pop()
			off := op.Offset(image.Pt(-u.gridX, 0)).Push(gtx.Ops)
			call.Add(gtx.Ops)
			off.Pop()
			return D{Size: image.Pt(view, d.Size.Y), Baseline: d.Baseline}
		}
	}
	// Shift+wheel anywhere on the grid scrolls it sideways; the rows'
	// controls and the vertical list sit inside this area and keep their
	// own input.
	defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
	if overflow > 0 {
		u.gridScroll.Add(gtx.Ops)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(shift(header)),
		layout.Flexed(1, func(gtx C) D {
			return u.scroll(gtx, n, func(gtx C, i int) D { return shift(func(gtx C) D { return row(gtx, i) })(gtx) })
		}),
		layout.Rigid(func(gtx C) D {
			if overflow == 0 {
				return D{}
			}
			bar := material.Scrollbar(u.th.Theme, &u.gridBar)
			bar.Track.Color = u.th.p.Line
			bar.Indicator.Color = u.th.p.Socket
			bar.Indicator.HoverColor = u.th.p.Muted
			bar.Indicator.CornerRadius = 0
			start := float32(u.gridX) / float32(width)
			return bar.Layout(gtx, layout.Horizontal, start, start+float32(view)/float32(width))
		}),
	)
}

// legend explains the jack states, beside the page title.
func (u *ui) legend(gtx C) D {
	th := u.th
	item := func(state jackState, txt string) layout.FlexChild {
		return layout.Rigid(func(gtx C) D {
			return layout.Inset{Left: 18}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						d := gtx.Dp(14)
						w := max(2, gtx.Dp(2))
						switch state {
						case jackMain:
							circle(gtx, th.p.Signal, d)
						case jackCopy:
							ring(gtx, th.p.Signal, d, w)
							s := op.Offset(image.Pt(d/2-gtx.Dp(2), d/2-gtx.Dp(2))).Push(gtx.Ops)
							circle(gtx, th.p.Signal, gtx.Dp(4))
							s.Pop()
						default:
							ring(gtx, th.p.Socket, d, w)
						}
						return D{Size: image.Pt(d, d)}
					}),
					layout.Rigid(func(gtx C) D {
						return layout.Inset{Left: 7}.Layout(gtx, th.mono(11, txt, th.p.Muted).Layout)
					}),
				)
			})
		})
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		item(jackMain, "Main"), item(jackCopy, "Copy"), item(jackOff, "Not patched"))
}

// gridHeader names the columns: source, level, then each device.
func (u *ui) gridHeader(gtx C, s snapshot, cols gridColumns) D {
	th := u.th
	children := []layout.FlexChild{
		layout.Rigid(fixedPx(cols.source, func(gtx C) D {
			return layout.S.Layout(gtx, th.mono(11, "Source", th.p.Muted).Layout)
		})),
		layout.Rigid(fixedPx(cols.level, func(gtx C) D {
			return layout.S.Layout(gtx, func(gtx C) D {
				return layout.W.Layout(gtx, th.mono(11, "Level · volume", th.p.Muted).Layout)
			})
		})),
	}
	for _, d := range s.Devices {
		children = append(children, layout.Rigid(fixedPx(cols.device, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					l := th.bold(12, shortDeviceName(d.Name))
					l.MaxLines = 2
					l.Alignment = text.Middle
					if !d.Connected {
						l.Color = th.p.Muted
					}
					return l.Layout(gtx)
				}),
				layout.Rigid(func(gtx C) D {
					note := ""
					switch {
					case !d.Connected:
						note = "Unplugged"
					case d.Default:
						note = "Default"
					}
					// Every column keeps the line, so that names align.
					if note == "" {
						note = " "
					}
					return layout.Inset{Top: 4}.Layout(gtx, th.mono(10, note, th.p.Muted).Layout)
				}),
			)
		})))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.End}.Layout(gtx, children...)
		}),
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 12}.Layout(gtx, func(gtx C) D { return hline(gtx, th.p.Line) })
		}),
	)
}

// shortDeviceName drops the generic part of Windows' device names, such as
// "Speakers (Logi USB Headset)" → "Logi USB Headset", so that columns stay
// narrow. The full name is in the jacks' descriptions.
func shortDeviceName(name string) string {
	open, close := strings.Index(name, "("), strings.LastIndex(name, ")")
	if open > 0 && close > open+1 {
		return strings.TrimSpace(name[open+1 : close])
	}
	return name
}

func (u *ui) appRow(gtx C, s snapshot, cols gridColumns, a appView) D {
	th := u.th
	r := u.row(a.Key, a.Volume)
	if r.mute.Clicked(gtx) {
		u.act.SetMuted(a.Key, !a.Muted)
	}
	u.updateVolume(gtx, r, a.Volume, func(v float32) { u.act.SetVolume(a.Key, v) })
	for _, d := range s.Devices {
		if r.jack(d.ID).Clicked(gtx) && !a.Detached {
			u.act.SetRoute(a.Key, toggleDevice(a.Route, d.ID))
		}
	}

	summary, summaryColor := appSummary(s, a), th.p.Muted
	switch {
	case a.Muted:
		summaryColor = th.p.HotText
	case len(a.Route) > 0:
		summaryColor = th.p.SignalText
	}
	children := []layout.FlexChild{
		layout.Rigid(fixedPx(cols.source, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx C) D { return th.appTile(gtx, u.iconOp(a), a.Name, 32) }),
				layout.Flexed(1, func(gtx C) D {
					return layout.Inset{Left: 12, Right: 12}.Layout(gtx, func(gtx C) D {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx C) D {
								l := th.bold(14, a.Name)
								l.MaxLines = 1
								return l.Layout(gtx)
							}),
							layout.Rigid(func(gtx C) D {
								return layout.Inset{Top: 3}.Layout(gtx, th.mono(11, summary, summaryColor).Layout)
							}),
						)
					})
				}),
			)
		})),
		layout.Rigid(fixedPx(cols.level, func(gtx C) D {
			if a.Detached {
				return D{}
			}
			return u.levelAndVolume(gtx, r, u.level(u.appLevels, a.Key), a.Muted, "Mute "+a.Name, "Unmute "+a.Name)
		})),
	}
	for _, d := range s.Devices {
		state := jackOff
		switch i := slices.Index(a.Route, d.ID); {
		case i == 0:
			state = jackMain
		case i > 0:
			state = jackCopy
		}
		children = append(children, layout.Rigid(fixedPx(cols.device, func(gtx C) D {
			if a.Detached {
				return D{}
			}
			return layout.Center.Layout(gtx, func(gtx C) D {
				return th.jack(gtx, r.jack(d.ID), state, jackDescription(a.Name, d.Name, state != jackOff))
			})
		})))
	}
	return u.gridRow(gtx, 12, children, a.Err)
}

func (u *ui) tabRow(gtx C, s snapshot, cols gridColumns, browserID int, t tabView) D {
	th := u.th
	r := u.row(tabKey(browserID, t.ID), t.Volume)
	title := t.Title
	if title == "" {
		title = t.Site
	}
	if r.mute.Clicked(gtx) {
		u.act.SetTabMuted(browserID, t.ID, !t.Muted)
	}
	u.updateVolume(gtx, r, t.Volume, func(v float32) { u.act.SetTabVolume(browserID, t.ID, v) })
	// Tabs are routed by device name, which is how the extension finds
	// devices.
	for _, d := range s.Devices {
		if r.jack(d.ID).Clicked(gtx) {
			u.act.SetTabRoute(browserID, t.ID, toggleDevice(t.Devices, d.Name))
		}
	}
	summary, summaryColor := "Plays with the browser", th.p.Muted
	switch {
	case t.Muted:
		summary, summaryColor = "Muted", th.p.HotText
	case len(t.Devices) > 0:
		summary, summaryColor = "Tab · "+t.Site, th.p.SignalText
	}
	children := []layout.FlexChild{
		layout.Rigid(fixedPx(cols.source, func(gtx C) D {
			return layout.Inset{Left: 16}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					// The branch from the browser's row, like a cable.
					layout.Rigid(func(gtx C) D {
						w, h := gtx.Dp(16), gtx.Dp(18)
						gtx.Constraints = layout.Exact(image.Pt(w, h))
						vgtx := gtx
						vgtx.Constraints.Min.Y = h / 2
						vline(vgtx, th.p.Socket)
						s := op.Offset(image.Pt(0, h/2)).Push(gtx.Ops)
						hgtx := gtx
						hgtx.Constraints.Max.X = w
						hline(hgtx, th.p.Socket)
						s.Pop()
						return D{Size: image.Pt(w, h)}
					}),
					layout.Flexed(1, func(gtx C) D {
						return layout.Inset{Left: 10, Right: 12}.Layout(gtx, func(gtx C) D {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(func(gtx C) D {
									l := th.label(13, title)
									l.Font.Weight = font.Medium
									l.MaxLines = 1
									return l.Layout(gtx)
								}),
								layout.Rigid(func(gtx C) D {
									return layout.Inset{Top: 2}.Layout(gtx, th.mono(11, summary, summaryColor).Layout)
								}),
							)
						})
					}),
				)
			})
		})),
		layout.Rigid(fixedPx(cols.level, func(gtx C) D {
			// The browser reports no level per tab.
			return u.levelAndVolume(gtx, r, u.tabLevel(tabKey(browserID, t.ID)), t.Muted, "Mute tab "+title, "Unmute tab "+title)
		})),
	}
	for _, d := range s.Devices {
		state := jackOff
		if slices.Contains(t.Devices, d.Name) {
			state = jackOn
		}
		children = append(children, layout.Rigid(fixedPx(cols.device, func(gtx C) D {
			return layout.Center.Layout(gtx, func(gtx C) D {
				return th.jack(gtx, r.jack(d.ID), state, jackDescription("tab "+title, d.Name, state != jackOff))
			})
		})))
	}
	return u.gridRow(gtx, 6, children, t.Err)
}

// otherTabs tells the user how to route tabs the app can't see yet.
func (u *ui) otherTabs(gtx C, browser string, n int) D {
	th := u.th
	msg := "Another tab is playing in " + browser + "."
	if n > 1 {
		msg = fmt.Sprintf("%d other tabs are playing in %s.", n, browser)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 12, Bottom: 12, Left: 42}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return th.tag(gtx, fmt.Sprintf("+%d %s", n, map[bool]string{true: "tab", false: "tabs"}[n == 1]), th.p.Signal, th.p.OnSignal, false)
					}),
					layout.Flexed(1, func(gtx C) D {
						return layout.Inset{Left: 12}.Layout(gtx, func(gtx C) D {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(th.label(13, msg).Layout),
								layout.Rigid(th.muted("To route one, open it and click Sona in the browser's toolbar, or press Alt+Shift+S.").Layout),
							)
						})
					}),
				)
			})
		}),
		layout.Rigid(func(gtx C) D { return hline(gtx, th.p.Line) }),
	)
}

// gridRow lays out a row's cells, an error under them if any, and the rule
// below.
func (u *ui) gridRow(gtx C, pad unit.Dp, cells []layout.FlexChild, errText string) D {
	th := u.th
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: pad, Bottom: pad}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx, cells...)
			})
		}),
		layout.Rigid(func(gtx C) D {
			if errText == "" {
				return D{}
			}
			return layout.Inset{Bottom: 10, Left: 44}.Layout(gtx, func(gtx C) D {
				l := th.label(13, errText)
				l.Color = th.p.HotText
				return l.Layout(gtx)
			})
		}),
		layout.Rigid(func(gtx C) D { return hline(gtx, th.p.Line) }),
	)
}

// level is the shown level of key in levels, or -1 if levels can't be
// read.
func (u *ui) level(levels map[string]float32, key string) float32 {
	if levels == nil {
		return -1
	}
	return levels[key]
}

// tabLevel is a tab's shown level, or -1 if its browser doesn't report
// levels.
func (u *ui) tabLevel(key string) float32 {
	if l, ok := u.appLevels[key]; ok {
		return l
	}
	return -1
}

// levelAndVolume is a row's meter above its mute key, fader and value.
// A level of -1 means there is none to show, and leaves the meter out.
func (u *ui) levelAndVolume(gtx C, r *rowState, level float32, muted bool, muteDesc, unmuteDesc string) D {
	th := u.th
	if muted && level > 0 {
		level = 0
	}
	desc := muteDesc
	if muted {
		desc = unmuteDesc
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			seg := image.Pt(gtx.Dp(7), gtx.Dp(6))
			if level < 0 {
				return D{Size: image.Pt(0, seg.Y)}
			}
			return th.meter(gtx, level, 16, seg, gtx.Dp(2), false)
		}),
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 7}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return th.muteButton(gtx, &r.mute, muted, desc) }),
					layout.Rigid(func(gtx C) D {
						return layout.Inset{Left: 8}.Layout(gtx, func(gtx C) D { return th.slider(gtx, &r.volume, 100, muted) })
					}),
					layout.Rigid(func(gtx C) D {
						return layout.Inset{Left: 6}.Layout(gtx, func(gtx C) D {
							return th.figure(11, fmt.Sprintf("%d", int(math.Round(float64(r.volume.Value)*100))), th.p.Muted).Layout(gtx)
						})
					}),
				)
			})
		}),
	)
}

// updateVolume sends the fader's value while the user moves it, and
// otherwise follows the snapshot, once a recent change has had time to
// arrive.
func (u *ui) updateVolume(gtx C, r *rowState, current float32, set func(float32)) {
	if r.volume.Update(gtx) {
		r.volumeSetAt = gtx.Now
		set(r.volume.Value)
	} else if !r.volume.Dragging() && gtx.Now.Sub(r.volumeSetAt) > volumeHold {
		r.volume.Value = current
	}
}

// jackDescription says what clicking a jack does.
func jackDescription(source, device string, patched bool) string {
	if patched {
		return "Stop playing " + source + " on " + device
	}
	return "Play " + source + " on " + device
}

// appSummary says, in a few words, where an application plays.
func appSummary(s snapshot, a appView) string {
	switch {
	case a.Detached:
		return "Its routed tabs are below"
	case a.Muted:
		return "Muted"
	case len(a.Route) > 0:
		msg := "→ " + shortDeviceName(deviceName(s, a.Route[0]))
		if n := len(a.Route) - 1; n > 0 {
			msg += " +" + copies(n)
		}
		if !a.Playing {
			msg += " · idle"
		}
		return msg
	case !a.Playing:
		return "Idle"
	case len(a.PlayingOn) > 0:
		return "Windows default · " + shortDeviceName(a.PlayingOn[0])
	default:
		return "Windows default"
	}
}

// fixedPx lays w out at exactly px wide.
func fixedPx(px int, w layout.Widget) layout.Widget {
	return func(gtx C) D {
		gtx.Constraints.Min.X, gtx.Constraints.Max.X = px, px
		return w(gtx)
	}
}
