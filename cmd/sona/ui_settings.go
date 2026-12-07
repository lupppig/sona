package main

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"gioui.org/io/clipboard"
	"gioui.org/layout"
	"gioui.org/op"
)

// copiedFor is how long "Copied" shows after copying the diagnostics.
const copiedFor = 2 * time.Second

func (u *ui) settingsPage(gtx C, s snapshot) D {
	th := u.th
	themes := []string{themeSystem, themeLight, themeDark}
	for i := range u.themeBtns {
		if u.themeBtns[i].Clicked(gtx) {
			u.act.SetTheme(themes[i])
		}
	}
	if u.startup.Update(gtx) {
		u.act.SetStartWithWindows(u.startup.Value)
	} else {
		u.startup.Value = s.StartWithWindows
	}
	if u.browsers.Update(gtx) {
		u.act.SetBrowserIntegration(u.browsers.Value)
	} else {
		u.browsers.Value = s.BrowserIntegration
	}
	if u.reset.Clicked(gtx) {
		u.act.ResetRoutes()
	}
	if u.copyDiag.Clicked(gtx) {
		gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(diagnosticsText(s)))})
		u.copiedAt = gtx.Now
	}
	if u.openLogs.Clicked(gtx) {
		u.act.OpenLogFolder()
	}

	def := s.Default
	if def == "" {
		def = "none"
	}
	items := []layout.Widget{
		func(gtx C) D { return u.pageHeader(gtx, "Settings", "", nil) },
		func(gtx C) D { return u.groupTitle(gtx, "General") },
		func(gtx C) D {
			return u.setting(gtx, "Appearance", "Follow Windows, or always use light or dark.", func(gtx C) D {
				return th.segmented(gtx, u.themeBtns[:], []string{"System", "Light", "Dark"}, slices.Index(themes, s.Theme))
			})
		},
		func(gtx C) D {
			if !s.StartupSupported {
				return u.setting(gtx, "Start when I sign in", "Unavailable: this copy of Sona can't find its own executable.", nil)
			}
			return u.setting(gtx, "Start when I sign in",
				"Starts in the background, so routes and copies apply without opening Sona.",
				func(gtx C) D { return th.toggle(gtx, &u.startup, "Start when I sign in") })
		},
		func(gtx C) D { return u.groupTitle(gtx, "Browser tabs") },
		func(gtx C) D {
			if !s.BrowserSupported {
				return u.setting(gtx, "Connect the browser extension",
					"Unavailable: Sona couldn't set up its connection for browsers. See the log for details.", nil)
			}
			return u.setting(gtx, "Connect the browser extension",
				"Shows tabs routed with Sona's extension on the Apps page, under their browser. "+
					"Works with Brave, Chrome, Edge and Chromium.",
				func(gtx C) D { return th.toggle(gtx, &u.browsers, "Connect the browser extension") },
				func(gtx C) D { return u.browserStatus(gtx, s) })
		},
		func(gtx C) D { return u.groupTitle(gtx, "Routing") },
		func(gtx C) D {
			return u.setting(gtx, "Unpatched apps play on "+def,
				"The Windows default output. Change it in Windows Sound settings. "+
					"Resetting returns every app Sona routed to it.",
				func(gtx C) D { return th.button(gtx, &u.reset, "Reset all routes", buttonDanger) })
		},
		func(gtx C) D { return u.groupTitle(gtx, "Diagnostics") },
		func(gtx C) D { return u.diagnostics(gtx, s) },
	}
	return u.scroll(gtx, len(items), func(gtx C, i int) D {
		// Leave room for the scroll bar, which is drawn over the list.
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X-gtx.Dp(16), gtx.Dp(900))
		return items[i](gtx)
	})
}

func (u *ui) groupTitle(gtx C, title string) D {
	return layout.Inset{Top: 28, Bottom: 2}.Layout(gtx, u.th.mono(11, title, u.th.p.Muted).Layout)
}

// setting is one row: a title and description on the left, its control
// on the right, and optional extra lines under the description.
func (u *ui) setting(gtx C, title, desc string, control layout.Widget, extra ...layout.Widget) D {
	th := u.th
	text := []layout.FlexChild{
		layout.Rigid(th.bold(14, title).Layout),
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 3}.Layout(gtx, th.muted(desc).Layout)
		}),
	}
	for _, e := range extra {
		text = append(text, layout.Rigid(func(gtx C) D { return layout.Inset{Top: 10}.Layout(gtx, e) }))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 16, Bottom: 16}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx C) D {
						return layout.Inset{Right: 32}.Layout(gtx, func(gtx C) D {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx, text...)
						})
					}),
					layout.Rigid(func(gtx C) D {
						if control == nil {
							return D{}
						}
						return control(gtx)
					}),
				)
			})
		}),
		layout.Rigid(func(gtx C) D { return hline(gtx, th.p.Line) }),
	)
}

// browserStatus says whether a browser's extension is connected, so the
// user can tell the setting works.
func (u *ui) browserStatus(gtx C, s snapshot) D {
	th := u.th
	if !s.BrowserIntegration {
		return D{}
	}
	var connected []string
	for _, a := range s.Apps {
		if a.Browser != nil {
			connected = append(connected, fmt.Sprintf("%s · %s routed", a.Name, plural(len(a.Browser.Tabs), "tab")))
		}
	}
	if len(connected) == 0 {
		return th.tag(gtx, "Waiting for a browser", th.p.Socket, th.p.Muted, true)
	}
	items := []layout.FlexChild{
		layout.Rigid(func(gtx C) D { return th.tag(gtx, "Connected", th.p.Signal, th.p.OnSignal, false) }),
	}
	for _, c := range connected {
		items = append(items, layout.Rigid(func(gtx C) D {
			return layout.Inset{Left: 8}.Layout(gtx, func(gtx C) D { return th.tag(gtx, c, th.p.Line, th.p.Text, true) })
		}))
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, items...)
}

// diagnostics is a table of Sona's copies and the buttons to report a
// problem.
func (u *ui) diagnostics(gtx C, s snapshot) D {
	th := u.th
	cell := func(px int, txt string, right bool) layout.FlexChild {
		return layout.Rigid(fixedPx(px, func(gtx C) D {
			l := th.figure(11, txt, th.p.Text)
			if right {
				return layout.E.Layout(gtx, l.Layout)
			}
			return l.Layout(gtx)
		}))
	}
	var rows []layout.FlexChild
	row := func(header bool, cells ...string) {
		rows = append(rows, layout.Rigid(func(gtx C) D {
			w := gtx.Constraints.Max.X
			widths := []int{w * 22 / 100, w * 26 / 100, w * 16 / 100, w * 12 / 100, w * 12 / 100, w * 12 / 100}
			var cs []layout.FlexChild
			for i, c := range cells {
				l := cell(widths[i], c, i >= 3)
				if header {
					l = layout.Rigid(fixedPx(widths[i], func(gtx C) D {
						lb := th.mono(10, c, th.p.Muted)
						if i >= 3 {
							return layout.E.Layout(gtx, lb.Layout)
						}
						return lb.Layout(gtx)
					}))
				}
				cs = append(cs, l)
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx C) D {
					return layout.Inset{Top: 8, Bottom: 8}.Layout(gtx, func(gtx C) D { return layout.Flex{}.Layout(gtx, cs...) })
				}),
				layout.Rigid(func(gtx C) D { return hline(gtx, th.p.Line) }),
			)
		}))
	}
	row(true, "Copy", "To", "State", "Queued", "Underruns", "Clock")
	for _, st := range s.Streams {
		for _, r := range st.Routes {
			state := "Playing"
			if !r.Connected {
				state = "Waiting"
			}
			row(false, st.Name, shortDeviceName(deviceName(s, r.Device)), state,
				fmt.Sprintf("%d fr", r.Buffered), fmt.Sprint(r.Underruns), fmt.Sprintf("%+.0f ppm", r.DriftPPM))
		}
	}
	copyLabel := "Copy diagnostics"
	if !u.copiedAt.IsZero() && gtx.Now.Sub(u.copiedAt) < copiedFor {
		copyLabel = "Copied"
		gtx.Execute(op.InvalidateCmd{At: u.copiedAt.Add(copiedFor)})
	}
	rows = append(rows,
		layout.Rigid(func(gtx C) D {
			if len(s.Streams) > 0 {
				return D{}
			}
			return layout.Inset{Top: 10}.Layout(gtx, th.muted("Sona isn't playing any copies.").Layout)
		}),
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 16, Bottom: 24}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return th.button(gtx, &u.copyDiag, copyLabel, buttonNeutral) }),
					layout.Rigid(func(gtx C) D {
						return layout.Inset{Left: 10}.Layout(gtx, func(gtx C) D { return th.button(gtx, &u.openLogs, "Open log folder", buttonQuiet) })
					}),
					layout.Flexed(1, func(gtx C) D {
						return layout.E.Layout(gtx, th.figure(11, "Sona "+s.Version, th.p.Muted).Layout)
					}),
				)
			})
		}),
	)
	return layout.Inset{Top: 8}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
	})
}

// diagnosticsText is what "Copy diagnostics" puts on the clipboard: enough
// to describe a problem in a bug report, without the user's app titles.
func diagnosticsText(s snapshot) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Sona %s\n", s.Version)
	fmt.Fprintf(&b, "Log: %s\nSettings: %s\n\nOutputs:\n", s.LogPath, s.ConfigPath)
	for _, d := range s.Devices {
		state := "connected"
		if !d.Connected {
			state = "unplugged"
		}
		def := ""
		if d.Default {
			def = ", Windows default"
		}
		fmt.Fprintf(&b, "  %s: %s, %s%s, %s, %d clipped\n", d.Name, state, d.Format, def, copies(d.Copies), d.Clipped)
	}
	fmt.Fprintf(&b, "\nApps:\n")
	for _, a := range s.Apps {
		route := "Windows default"
		if len(a.Route) > 0 {
			var names []string
			for _, id := range a.Route {
				names = append(names, deviceName(s, id))
			}
			route = strings.Join(names, " + ")
		}
		fmt.Fprintf(&b, "  %s: %s, playing %v, volume %.0f%%, muted %v", a.Name, route, a.Playing, a.Volume*100, a.Muted)
		if a.Err != "" {
			fmt.Fprintf(&b, ", error: %s", a.Err)
		}
		if a.Browser != nil {
			fmt.Fprintf(&b, ", %s routed, %d other playing", plural(len(a.Browser.Tabs), "tab"), a.Browser.OtherAudible)
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "\nCopies:\n")
	for _, st := range s.Streams {
		for _, r := range st.Routes {
			fmt.Fprintf(&b, "  %s → %s: connected %v, %d frames queued, %d underruns, %d overruns, clock %+.0f ppm\n",
				st.Name, deviceName(s, r.Device), r.Connected, r.Buffered, r.Underruns, r.Overruns, r.DriftPPM)
		}
	}
	return b.String()
}
