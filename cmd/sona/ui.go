package main

import (
	"fmt"
	"image"
	"math"
	"slices"
	"strconv"
	"time"

	"gioui.org/layout"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/widget"
	"gioui.org/widget/material"
	"golang.org/x/exp/shiny/materialdesign/icons"
)

type page int

const (
	pageApps page = iota
	pageDevices
	pageSettings
)

var pageNames = [...]string{"Apps", "Devices", "Settings"}

// volumeHold is how long a volume the user set wins over the value in
// snapshots, which lag the change by up to one refresh.
const volumeHold = 1500 * time.Millisecond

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

	cards map[string]*appCard
	tabs  map[string]*tabCard

	themeBtns [3]widget.Clickable
	startup   widget.Bool
	browsers  widget.Bool
	reset     widget.Clickable

	iconVolume, iconMuted *widget.Icon
}

// appCard is the widget state of one application's card.
type appCard struct {
	mute        widget.Clickable
	volume      widget.Float
	volumeSetAt time.Time
	defaultChip widget.Clickable
	chips       map[string]*widget.Clickable
}

func newUI(base *material.Theme, act actions) *ui {
	u := &ui{act: act, base: base, cards: map[string]*appCard{}, tabs: map[string]*tabCard{}}
	u.list.Axis = layout.Vertical
	u.iconVolume, _ = widget.NewIcon(icons.AVVolumeUp)
	u.iconMuted, _ = widget.NewIcon(icons.AVVolumeOff)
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

	paint.Fill(gtx.Ops, th.p.Bg)
	return layout.Inset{Top: 16, Bottom: 16, Left: 24, Right: 24}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return u.header(gtx, s) }),
			layout.Rigid(func(gtx C) D {
				if s.Notice == "" {
					return D{}
				}
				return layout.Inset{Top: 12}.Layout(gtx, func(gtx C) D { return u.notice(gtx, s.Notice) })
			}),
			layout.Flexed(1, func(gtx C) D {
				return layout.Inset{Top: 16}.Layout(gtx, func(gtx C) D {
					switch u.page {
					case pageDevices:
						return u.devicesPage(gtx, s)
					case pageSettings:
						return u.settingsPage(gtx, s)
					default:
						return u.appsPage(gtx, s)
					}
				})
			}),
		)
	})
}

func (u *ui) header(gtx C, s snapshot) D {
	th := u.th
	playing := 0
	for _, a := range s.Apps {
		if a.Playing {
			playing++
		}
	}
	connected := 0
	for _, d := range s.Devices {
		if d.Connected {
			connected++
		}
	}
	status := fmt.Sprintf("%s playing · %s", plural(playing, "app"), plural(connected, "output"))
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(th.bold(22, "Sona").Layout),
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Left: 12, Top: 4}.Layout(gtx, th.muted(status).Layout)
		}),
		layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
		layout.Rigid(func(gtx C) D { return u.segmented(gtx, u.nav[:], pageNames[:], int(u.page)) }),
	)
}

// segmented draws a row of mutually exclusive buttons.
func (u *ui) segmented(gtx C, btns []widget.Clickable, labels []string, selected int) D {
	th := u.th
	return layout.Background{}.Layout(gtx,
		func(gtx C) D { fillRRect(gtx, th.p.Raised, 10); return D{Size: gtx.Constraints.Min} },
		func(gtx C) D {
			return layout.UniformInset(3).Layout(gtx, func(gtx C) D {
				children := make([]layout.FlexChild, len(btns))
				for i := range btns {
					children[i] = layout.Rigid(func(gtx C) D {
						return btns[i].Layout(gtx, func(gtx C) D {
							return layout.Background{}.Layout(gtx,
								func(gtx C) D {
									if i == selected {
										fillRRect(gtx, th.p.Surface, 8)
									}
									return D{Size: gtx.Constraints.Min}
								},
								func(gtx C) D {
									return layout.Inset{Top: 6, Bottom: 6, Left: 14, Right: 14}.Layout(gtx, func(gtx C) D {
										l := th.label(13, labels[i])
										if i != selected {
											l.Color = th.p.Muted
										}
										return l.Layout(gtx)
									})
								})
						})
					})
				}
				return layout.Flex{}.Layout(gtx, children...)
			})
		})
}

func (u *ui) notice(gtx C, msg string) D {
	th := u.th
	return th.surface(gtx, th.p.DangerSoft, 12, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D {
				l := th.label(13, msg)
				l.Color = th.p.Danger
				return l.Layout(gtx)
			}),
			layout.Rigid(func(gtx C) D { return th.button(gtx, &u.dismiss, "Dismiss", false) }),
		)
	})
}

// scroll lays out n rows in the shared scrolling list.
func (u *ui) scroll(gtx C, n int, row func(gtx C, i int) D) D {
	l := material.List(u.th.Theme, &u.list)
	l.AnchorStrategy = material.Overlay
	return l.Layout(gtx, n, func(gtx C, i int) D {
		return layout.Inset{Bottom: 12, Right: 8}.Layout(gtx, func(gtx C) D { return row(gtx, i) })
	})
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

func (u *ui) appsPage(gtx C, s snapshot) D {
	// Forget widget state of applications that are gone.
	for key := range u.cards {
		if !slices.ContainsFunc(s.Apps, func(a appView) bool { return a.Key == key }) {
			delete(u.cards, key)
		}
	}
	u.pruneTabs(s)
	if len(s.Apps) == 0 {
		return u.emptyState(gtx, "No apps are playing audio",
			"Apps appear here once they open an audio stream. Start playing something, such as music or a video.")
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Bottom: 12}.Layout(gtx, u.th.muted(
				"Choose where each app plays. The first device you pick plays the app itself; "+
					"each further device plays a copy through Sona, which adds a little delay.").Layout)
		}),
		layout.Flexed(1, func(gtx C) D {
			return u.scroll(gtx, len(s.Apps), func(gtx C, i int) D { return u.appCard(gtx, s, s.Apps[i]) })
		}),
	)
}

func (u *ui) appCard(gtx C, s snapshot, a appView) D {
	th := u.th
	c := u.cards[a.Key]
	if c == nil {
		c = &appCard{chips: map[string]*widget.Clickable{}}
		c.volume.Value = a.Volume
		u.cards[a.Key] = c
	}

	// Handle input before drawing so this frame shows its effect.
	if c.mute.Clicked(gtx) {
		u.act.SetMuted(a.Key, !a.Muted)
	}
	if c.volume.Update(gtx) {
		c.volumeSetAt = gtx.Now
		u.act.SetVolume(a.Key, c.volume.Value)
	} else if !c.volume.Dragging() && gtx.Now.Sub(c.volumeSetAt) > volumeHold {
		c.volume.Value = a.Volume
	}
	if c.defaultChip.Clicked(gtx) && len(a.Route) > 0 {
		u.act.SetRoute(a.Key, nil)
	}
	devices := routeChoices(s, a)
	for _, id := range devices {
		btn := c.chips[id]
		if btn == nil {
			btn = new(widget.Clickable)
			c.chips[id] = btn
		}
		if btn.Clicked(gtx) {
			u.act.SetRoute(a.Key, toggleDevice(a.Route, id))
		}
	}

	status := appStatus(s, a)
	if a.Detached {
		status = "Not playing audio itself. Its routed tabs:"
	}
	// A browser known only through its extension has no audio of its own
	// to control.
	controls := func(w layout.Widget) layout.Widget {
		return func(gtx C) D {
			if a.Detached {
				return D{}
			}
			return w(gtx)
		}
	}
	return th.surface(gtx, th.p.Surface, 16, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return th.avatar(gtx, a.Name) }),
					layout.Flexed(1, func(gtx C) D {
						return layout.Inset{Left: 12, Right: 12}.Layout(gtx, func(gtx C) D {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(th.bold(15, a.Name).Layout),
								layout.Rigid(th.muted(status).Layout),
							)
						})
					}),
					layout.Rigid(controls(func(gtx C) D {
						icon, desc := u.iconVolume, "Mute "+a.Name
						if a.Muted {
							icon, desc = u.iconMuted, "Unmute "+a.Name
						}
						return th.iconButton(gtx, &c.mute, icon, desc, a.Muted)
					})),
					layout.Rigid(controls(func(gtx C) D {
						return layout.Inset{Left: 8}.Layout(gtx, func(gtx C) D {
							gtx.Constraints.Min.X = gtx.Dp(160)
							gtx.Constraints.Max.X = gtx.Constraints.Min.X
							sl := material.Slider(th.Theme, &c.volume)
							sl.Color = th.p.Accent
							if a.Muted {
								sl.Color = th.p.Muted
							}
							return sl.Layout(gtx)
						})
					})),
					layout.Rigid(controls(func(gtx C) D {
						gtx.Constraints.Min.X = gtx.Dp(44)
						return layout.E.Layout(gtx, th.label(13, fmt.Sprintf("%d%%", int(math.Round(float64(c.volume.Value)*100)))).Layout)
					})),
				)
			}),
			layout.Rigid(controls(func(gtx C) D {
				return layout.Inset{Top: 14}.Layout(gtx, func(gtx C) D { return u.routeChips(gtx, s, a, c, devices) })
			})),
			layout.Rigid(func(gtx C) D {
				if a.Err == "" {
					return D{}
				}
				return layout.Inset{Top: 10}.Layout(gtx, func(gtx C) D {
					l := th.label(13, a.Err)
					l.Color = th.p.Danger
					return l.Layout(gtx)
				})
			}),
			layout.Rigid(func(gtx C) D {
				if a.Browser == nil {
					return D{}
				}
				return layout.Inset{Top: 4}.Layout(gtx, func(gtx C) D { return u.browserTabs(gtx, s, a.Browser) })
			}),
		)
	})
}

// routeChoices lists the devices an application can be routed to: every
// connected output, plus devices in its route that are unplugged.
func routeChoices(s snapshot, a appView) []string {
	var ids []string
	for _, d := range s.Devices {
		if d.Connected {
			ids = append(ids, d.ID)
		}
	}
	for _, id := range a.Route {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids
}

func (u *ui) routeChips(gtx C, s snapshot, a appView, c *appCard, devices []string) D {
	th := u.th
	chips := []layout.FlexChild{
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Right: 8}.Layout(gtx, func(gtx C) D {
				return th.chip(gtx, &c.defaultChip, "Windows default", "", len(a.Route) == 0, len(a.Route) == 0)
			})
		}),
	}
	for _, id := range devices {
		i := slices.Index(a.Route, id)
		badge := ""
		switch {
		case i == 0:
			badge = "MAIN"
		case i > 0:
			badge = "COPY"
		}
		name := deviceName(s, id)
		if !slices.ContainsFunc(s.Devices, func(d deviceView) bool { return d.ID == id && d.Connected }) {
			name += " (unplugged)"
		}
		chips = append(chips, layout.Rigid(func(gtx C) D {
			return layout.Inset{Right: 8}.Layout(gtx, func(gtx C) D {
				return th.chip(gtx, c.chips[id], name, badge, i >= 0, i == 0)
			})
		}))
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, chips...)
}

// appStatus describes where an application plays.
func appStatus(s snapshot, a appView) string {
	if len(a.Route) > 0 {
		msg := "Sona plays it on " + deviceName(s, a.Route[0])
		if n := len(a.Route) - 1; n > 0 {
			msg += fmt.Sprintf(" and copies it to %s", plural(n, "more device"))
		}
		if !a.Playing {
			msg += " · idle"
		}
		return msg
	}
	if !a.Playing {
		return "Idle"
	}
	if len(a.PlayingOn) == 0 {
		return "Playing"
	}
	msg := "Playing on " + a.PlayingOn[0]
	if len(a.PlayingOn) > 1 {
		msg += fmt.Sprintf(" and %d more", len(a.PlayingOn)-1)
	}
	return msg
}

func (u *ui) devicesPage(gtx C, s snapshot) D {
	th := u.th
	if len(s.Devices) == 0 {
		return u.emptyState(gtx, "No output devices",
			"Windows reports no active audio outputs. Connect speakers or headphones, or enable a device in Windows Sound settings.")
	}
	return u.scroll(gtx, len(s.Devices), func(gtx C, i int) D {
		d := s.Devices[i]
		return th.surface(gtx, th.p.Surface, 16, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(th.bold(15, d.Name).Layout),
								layout.Rigid(func(gtx C) D {
									if !d.Default {
										return D{}
									}
									return layout.Inset{Left: 8}.Layout(gtx, func(gtx C) D {
										return th.pill(gtx, th.p.AccentSoft, th.p.Text, "Windows default")
									})
								}),
							)
						}),
						layout.Rigid(func(gtx C) D {
							detail := d.Format
							switch {
							case !d.Connected:
								detail = "An app is routed here; it plays again when the device is plugged in"
							case d.Copies > 0:
								detail += fmt.Sprintf(" · Sona is playing %s here", copies(d.Copies))
								if d.Clipped > 0 {
									detail += fmt.Sprintf(" · %d samples clipped", d.Clipped)
								}
							}
							return th.muted(detail).Layout(gtx)
						}),
					)
				}),
				layout.Rigid(func(gtx C) D {
					if d.Connected {
						return th.pill(gtx, th.p.Raised, th.p.Success, "Connected")
					}
					return th.pill(gtx, th.p.Raised, th.p.Muted, "Unplugged")
				}),
			)
		})
	})
}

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

	sections := []layout.Widget{
		func(gtx C) D {
			return u.section(gtx, "Appearance", "Follow Windows, or always use a light or dark theme.", func(gtx C) D {
				return u.segmented(gtx, u.themeBtns[:], []string{"System", "Light", "Dark"}, slices.Index(themes, s.Theme))
			})
		},
		func(gtx C) D {
			desc := "Start Sona in the background when you sign in to Windows, so copies to extra devices keep playing."
			if !s.StartupSupported {
				desc = "Unavailable: this copy of Sona can't find its own executable."
			}
			return u.section(gtx, "Startup", desc, func(gtx C) D {
				if !s.StartupSupported {
					return D{}
				}
				return u.switchRow(gtx, &u.startup, "Start Sona when I sign in")
			})
		},
		func(gtx C) D {
			desc := "Browsers play all tabs as one app. With Sona's browser extension, route single tabs: " +
				"click Sona in the browser's toolbar on a tab. Turn this on to see and control routed tabs here."
			if !s.BrowserSupported {
				desc = "Unavailable: Sona couldn't set up its connection for browsers. See the log for details."
			}
			return u.section(gtx, "Browser tabs", desc, func(gtx C) D {
				if !s.BrowserSupported {
					return D{}
				}
				return u.switchRow(gtx, &u.browsers, "Connect the browser extension")
			})
		},
		func(gtx C) D {
			def := s.Default
			if def == "" {
				def = "none"
			}
			return u.section(gtx, "Routing",
				"Apps without a route play on the Windows default output: "+def+". Change it in Windows Sound settings. "+
					"Resetting returns every app Sona routed to the Windows default.",
				func(gtx C) D { return th.button(gtx, &u.reset, "Reset all routes", false) })
		},
		func(gtx C) D {
			return u.section(gtx, "Diagnostics", "Copies Sona is playing, and where its files are.", func(gtx C) D {
				return u.diagnostics(gtx, s)
			})
		},
	}
	return u.scroll(gtx, len(sections), func(gtx C, i int) D { return sections[i](gtx) })
}

// switchRow is a switch with its label beside it.
func (u *ui) switchRow(gtx C, b *widget.Bool, label string) D {
	th := u.th
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			sw := material.Switch(th.Theme, b, label)
			sw.Color.Enabled = th.p.Accent
			sw.Color.Disabled = th.p.Muted
			sw.Color.Track = th.p.Border
			return sw.Layout(gtx)
		}),
		layout.Rigid(func(gtx C) D {
			return layout.Inset{Left: 10}.Layout(gtx, th.label(14, label).Layout)
		}),
	)
}

func (u *ui) section(gtx C, title, desc string, body layout.Widget) D {
	th := u.th
	return th.surface(gtx, th.p.Surface, 16, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(th.bold(15, title).Layout),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Top: 4, Bottom: 12}.Layout(gtx, th.muted(desc).Layout)
			}),
			layout.Rigid(func(gtx C) D {
				gtx.Constraints.Min.X = 0 // controls keep their natural width
				return body(gtx)
			}),
		)
	})
}

func (u *ui) diagnostics(gtx C, s snapshot) D {
	th := u.th
	var rows []layout.FlexChild
	line := func(txt string, muted bool) {
		rows = append(rows, layout.Rigid(func(gtx C) D {
			l := th.label(13, txt)
			if muted {
				l.Color = th.p.Muted
			}
			return layout.Inset{Bottom: 4}.Layout(gtx, l.Layout)
		}))
	}
	if len(s.Streams) == 0 {
		line("No copies are playing.", true)
	}
	for _, st := range s.Streams {
		line(st.Name, false)
		for _, r := range st.Routes {
			state := "connected"
			if !r.Connected {
				state = "waiting for device"
			}
			line(fmt.Sprintf("    → %s: %s, %d frames queued, %d underrun, %d overrun, clock %+.0f ppm",
				deviceName(s, r.Device), state, r.Buffered, r.Underruns, r.Overruns, r.DriftPPM), true)
		}
	}
	line("", true)
	line("Sona "+s.Version, true)
	line("Log: "+s.LogPath, true)
	line("Settings: "+s.ConfigPath, true)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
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
