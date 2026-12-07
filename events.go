package sona

import (
	"cmp"
	"math"
	"slices"
)

// EventKind identifies what changed in an Event.
type EventKind uint8

const (
	EventStreamOpened  EventKind = iota + 1 // Stream is set
	EventStreamClosed                       // Stream is set
	EventDeviceAdded                        // Device is set
	EventDeviceRemoved                      // Device is set
	EventRoutesChanged                      // Stream is set; Device is set when a device change caused it
)

func (k EventKind) String() string {
	switch k {
	case EventStreamOpened:
		return "stream-opened"
	case EventStreamClosed:
		return "stream-closed"
	case EventDeviceAdded:
		return "device-added"
	case EventDeviceRemoved:
		return "device-removed"
	case EventRoutesChanged:
		return "routes-changed"
	}
	return "unknown"
}

// Event reports a change in the engine's topology. Events carry IDs only;
// query the engine for current state.
type Event struct {
	Kind   EventKind
	Stream StreamID
	Device DeviceID
}

// Subscribe returns a channel that receives topology events in the order
// they happen, and a function that ends the subscription and closes the
// channel. The channel is also closed when the engine closes.
//
// The engine never blocks on a subscriber. If the channel's buffer (at least
// 1) is full, the event is dropped for that subscriber and counted in
// Stats.EventsDropped, so size the buffer for bursts and drain promptly.
func (e *Engine) Subscribe(buffer int) (<-chan Event, func()) {
	ch := make(chan Event, max(buffer, 1))
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		close(ch)
		return ch, func() {}
	}
	e.subs[ch] = struct{}{}
	return ch, func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		if _, ok := e.subs[ch]; ok {
			delete(e.subs, ch)
			close(ch)
		}
	}
}

// emit delivers ev to every subscriber without blocking. The caller holds
// e.mu, which also orders events and prevents sends on closed channels.
func (e *Engine) emit(ev Event) {
	for ch := range e.subs {
		select {
		case ch <- ev:
		default:
			e.eventsDropped++
		}
	}
}

// Stats is a point-in-time snapshot of engine counters. Counters are
// cumulative and only increase.
type Stats struct {
	Streams       []StreamStats // ordered by ID
	Devices       []DeviceStats // ordered by ID
	EventsDropped uint64
}

// StreamStats describes one stream.
type StreamStats struct {
	ID            StreamID
	Name          string
	Format        Format
	Volume        float32
	Muted         bool
	FramesWritten uint64
	Routes        []RouteStats // in SetOutputs order
}

// RouteStats describes one requested route. Counters persist across device
// reconnects.
type RouteStats struct {
	Device DeviceID
	// Connected is false while the device is absent or, after a reconnect,
	// has a format the stream can't be converted to.
	Connected bool
	Volume    float32
	Muted     bool
	// BufferedFrames is the audio queued for the device right now, which is
	// the latency the queue currently adds.
	BufferedFrames int
	// OverrunFrames counts stream frames dropped because the queue was
	// full.
	OverrunFrames uint64
	// UnderrunFrames counts output frames rendered as silence because the
	// queue was empty after the producer had started writing.
	UnderrunFrames uint64
	// RateAdjustmentPPM is the playback-rate correction currently applied
	// by drift compensation on a live stream, in parts per million. Once
	// settled it estimates the clock mismatch between source and device.
	// Always zero for streams without a TargetLatency.
	RateAdjustmentPPM float64
}

// DeviceStats describes one output.
type DeviceStats struct {
	ID             DeviceID
	Name           string
	Format         Format
	FramesRendered uint64
	// Routes is the number of streams currently routed to the output.
	Routes int
	// ClippedSamples counts samples clamped to [-1, 1] (or NaNs silenced)
	// after mixing.
	ClippedSamples uint64
}

// Stats returns a snapshot of the engine's streams, outputs and counters.
// Counters are read individually, so values in one snapshot may be a few
// frames apart.
func (e *Engine) Stats() Stats {
	e.mu.Lock()
	defer e.mu.Unlock()
	st := Stats{EventsDropped: e.eventsDropped}
	for _, s := range e.sortedStreams() {
		ss := StreamStats{
			ID:            s.id,
			Name:          s.name,
			Format:        s.format,
			Volume:        s.volume.Load(),
			Muted:         s.muted.Load(),
			FramesWritten: s.framesWritten.Load(),
		}
		for _, w := range s.wants {
			rs := RouteStats{
				Device:         w.device,
				Connected:      w.live != nil,
				Volume:         w.volume.Load(),
				Muted:          w.muted.Load(),
				OverrunFrames:  w.overrun.Load(),
				UnderrunFrames: w.underrun.Load(),
			}
			if w.live != nil {
				rs.BufferedFrames = w.live.ring.Len()
				rs.RateAdjustmentPPM = math.Float64frombits(w.live.rateAdjust.Load()) * 1e6
			}
			ss.Routes = append(ss.Routes, rs)
		}
		st.Streams = append(st.Streams, ss)
	}
	for _, o := range e.outputs {
		st.Devices = append(st.Devices, DeviceStats{
			ID:             o.id,
			Name:           o.name,
			Format:         o.format,
			FramesRendered: o.framesRendered.Load(),
			Routes:         len(*o.routes.Load()),
			ClippedSamples: o.clipped.Load(),
		})
	}
	slices.SortFunc(st.Devices, func(a, b DeviceStats) int { return cmp.Compare(a.ID, b.ID) })
	return st
}
