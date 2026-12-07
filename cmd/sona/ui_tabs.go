package main

import (
	"fmt"
	"math"
	"slices"
	"time"

	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// tabCard is the widget state of one routed browser tab.
type tabCard struct {
	mute        widget.Clickable
	volume      widget.Float
	volumeSetAt time.Time
	defaultChip widget.Clickable
	chips       map[string]*widget.Clickable // by device name
}

func tabKey(browserID, tab int) string { return fmt.Sprintf("%d/%d", browserID, tab) }

// pruneTabs forgets widget state of tabs that are no longer routed.
func (u *ui) pruneTabs(s snapshot) {
	live := map[string]bool{}
	for _, a := range s.Apps {
		if a.Browser != nil {
			for _, t := range a.Browser.Tabs {
				live[tabKey(a.Browser.ID, t.ID)] = true
			}
		}
	}
	for k := range u.tabs {
		if !live[k] {
			delete(u.tabs, k)
		}
	}
}

// browserTabs lists a browser's routed tabs and how many others play.
func (u *ui) browserTabs(gtx C, s snapshot, b *browserView) D {
	var rows []layout.FlexChild
	for _, t := range b.Tabs {
		rows = append(rows, layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 10}.Layout(gtx, func(gtx C) D { return u.tabRow(gtx, s, b.ID, t) })
		}))
	}
	if b.OtherAudible > 0 {
		msg := "1 other tab is playing"
		if b.OtherAudible > 1 {
			msg = fmt.Sprintf("%d other tabs are playing", b.OtherAudible)
		}
		msg += " in this browser. To route one, click Sona in the browser's toolbar on that tab."
		rows = append(rows, layout.Rigid(func(gtx C) D {
			return layout.Inset{Top: 10}.Layout(gtx, u.th.muted(msg).Layout)
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
}

// tabChoices lists the device names a tab can play on: every connected
// output, plus devices it plays on that Sona doesn't list.
func tabChoices(s snapshot, t tabView) []string {
	var names []string
	for _, d := range s.Devices {
		if d.Connected {
			names = append(names, d.Name)
		}
	}
	for _, n := range t.Devices {
		if !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	return names
}

func (u *ui) tabRow(gtx C, s snapshot, browserID int, t tabView) D {
	th := u.th
	key := tabKey(browserID, t.ID)
	c := u.tabs[key]
	if c == nil {
		c = &tabCard{chips: map[string]*widget.Clickable{}}
		c.volume.Value = t.Volume
		u.tabs[key] = c
	}
	if c.mute.Clicked(gtx) {
		u.act.SetTabMuted(browserID, t.ID, !t.Muted)
	}
	if c.volume.Update(gtx) {
		c.volumeSetAt = gtx.Now
		u.act.SetTabVolume(browserID, t.ID, c.volume.Value)
	} else if !c.volume.Dragging() && gtx.Now.Sub(c.volumeSetAt) > volumeHold {
		c.volume.Value = t.Volume
	}
	if c.defaultChip.Clicked(gtx) && len(t.Devices) > 0 {
		u.act.SetTabRoute(browserID, t.ID, nil)
	}
	names := tabChoices(s, t)
	for _, n := range names {
		btn := c.chips[n]
		if btn == nil {
			btn = new(widget.Clickable)
			c.chips[n] = btn
		}
		if btn.Clicked(gtx) {
			u.act.SetTabRoute(browserID, t.ID, toggleDevice(t.Devices, n))
		}
	}

	title := t.Title
	if title == "" {
		title = t.Site
	}
	return th.surface(gtx, th.p.Raised, 12, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx C) D {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx C) D {
								l := th.bold(14, title)
								l.MaxLines = 1
								return l.Layout(gtx)
							}),
							layout.Rigid(th.muted("Tab · "+t.Site).Layout),
						)
					}),
					layout.Rigid(func(gtx C) D {
						icon, desc := u.iconVolume, "Mute tab "+title
						if t.Muted {
							icon, desc = u.iconMuted, "Unmute tab "+title
						}
						return th.iconButton(gtx, &c.mute, icon, desc, t.Muted)
					}),
					layout.Rigid(func(gtx C) D {
						return layout.Inset{Left: 8}.Layout(gtx, func(gtx C) D {
							gtx.Constraints.Min.X = gtx.Dp(120)
							gtx.Constraints.Max.X = gtx.Constraints.Min.X
							sl := material.Slider(th.Theme, &c.volume)
							sl.Color = th.p.Accent
							if t.Muted {
								sl.Color = th.p.Muted
							}
							return sl.Layout(gtx)
						})
					}),
					layout.Rigid(func(gtx C) D {
						gtx.Constraints.Min.X = gtx.Dp(44)
						return layout.E.Layout(gtx, th.label(13, fmt.Sprintf("%d%%", int(math.Round(float64(c.volume.Value)*100)))).Layout)
					}),
				)
			}),
			layout.Rigid(func(gtx C) D {
				chips := []layout.FlexChild{layout.Rigid(func(gtx C) D {
					return layout.Inset{Right: 8}.Layout(gtx, func(gtx C) D {
						off := len(t.Devices) == 0
						return th.chip(gtx, &c.defaultChip, "Browser default", "", off, off)
					})
				})}
				for _, n := range names {
					on := slices.Contains(t.Devices, n)
					label := n
					if !slices.ContainsFunc(s.Devices, func(d deviceView) bool { return d.Name == n && d.Connected }) {
						label += " (not connected)"
					}
					chips = append(chips, layout.Rigid(func(gtx C) D {
						return layout.Inset{Right: 8}.Layout(gtx, func(gtx C) D {
							return th.chip(gtx, c.chips[n], label, "", on, on)
						})
					}))
				}
				return layout.Inset{Top: 10}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx, chips...)
				})
			}),
			layout.Rigid(func(gtx C) D {
				if t.Err == "" {
					return D{}
				}
				return layout.Inset{Top: 8}.Layout(gtx, func(gtx C) D {
					l := th.label(13, t.Err)
					l.Color = th.p.Danger
					return l.Layout(gtx)
				})
			}),
		)
	})
}
