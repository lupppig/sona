package main

import (
	"image"
	"math"
	"time"

	"gioui.org/op"
	"gioui.org/op/paint"
)

// Meter ballistics. Windows reports instantaneous peaks; a meter that
// showed them directly would flicker. Displayed levels rise at once and
// fall at a fixed rate, as hardware peak meters do, on a decibel scale.
const (
	meterFloorDB  = -48.0 // the bottom of the scale; quieter is unlit
	meterFallDBps = 36.0  // fall rate, in dB per second
	// How often to read levels while something is moving, and while
	// everything is silent, which only needs to notice new audio.
	meterActiveFrame = time.Second / 30
	meterIdleFrame   = time.Second / 8
)

// meterPosition maps a linear peak in [0, 1] onto the meter's scale, also
// [0, 1]: 0 at meterFloorDB and below, 1 at full scale.
func meterPosition(peak float32) float32 {
	if peak <= 0 {
		return 0
	}
	db := 20 * math.Log10(float64(peak))
	return float32(max(0, min(1, (db-meterFloorDB)/-meterFloorDB)))
}

// meterState is what the meters show between frames.
type meterState struct {
	shown map[string]float32 // by app key or "device " + ID
	at    time.Time
}

// update moves the shown level for key towards peak and returns it.
func (m *meterState) update(key string, peak float32, now time.Time) float32 {
	if m.shown == nil {
		m.shown = map[string]float32{}
	}
	target := meterPosition(peak)
	shown := m.shown[key]
	if !m.at.IsZero() {
		dt := float32(now.Sub(m.at).Seconds())
		shown -= dt * meterFallDBps / -meterFloorDB
	}
	shown = max(shown, target, 0)
	m.shown[key] = shown
	return shown
}

// levelsFrame updates every meter for this frame and schedules the next
// read. It returns the shown levels: apps and tabs by key, devices by ID.
// Tabs whose browser doesn't report levels are left out.
func (u *ui) levelsFrame(gtx C, s snapshot) (apps, devices map[string]float32) {
	if s.Levels.Apps == nil && s.Levels.Devices == nil && s.Levels.Tabs == nil {
		return nil, nil
	}
	apps = make(map[string]float32, len(s.Apps))
	devices = make(map[string]float32, len(s.Devices))
	moving := false
	for _, a := range s.Apps {
		apps[a.Key] = u.meters.update(a.Key, s.Levels.Apps[a.Key], gtx.Now)
		moving = moving || apps[a.Key] > 0
	}
	for key, peak := range s.Levels.Tabs {
		apps[key] = u.meters.update(key, peak, gtx.Now)
		moving = moving || apps[key] > 0
	}
	for _, d := range s.Devices {
		devices[d.ID] = u.meters.update("device "+d.ID, s.Levels.Devices[d.ID], gtx.Now)
		moving = moving || devices[d.ID] > 0
	}
	u.meters.at = gtx.Now
	next := meterIdleFrame
	if moving {
		next = meterActiveFrame
	}
	gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(next)})
	return apps, devices
}

// iconOp returns an app's icon ready to draw, uploading it once.
func (u *ui) iconOp(a appView) *paint.ImageOp {
	if a.Icon == nil {
		return nil
	}
	c, ok := u.icons[a.Key]
	if !ok || c.src != a.Icon {
		c = cachedIcon{src: a.Icon, op: paint.NewImageOp(a.Icon)}
		u.icons[a.Key] = c
	}
	return &c.op
}

type cachedIcon struct {
	src image.Image
	op  paint.ImageOp
}
