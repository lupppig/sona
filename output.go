package sona

import (
	"math"
	"sync"
	"sync/atomic"

	"github.com/lupppig/sona/internal/dsp"
)

// renderChunkFrames is the largest block mixed in one pass. Render splits
// larger requests, which keeps the per-output scratch buffer small and fixed.
// It also caps the gain-ramp length at about 5 ms at 48 kHz.
const renderChunkFrames = 256

// Output is a mix destination. Everything routed to it is mixed when Render
// is called.
type Output struct {
	engine *Engine
	id     DeviceID
	name   string
	format Format

	closed atomic.Bool
	routes atomic.Pointer[[]*route] // replaced, never mutated

	renderMu sync.Mutex // serializes Render calls; see Render
	scratch  []float32  // one chunk of stream audio; guarded by renderMu

	framesRendered atomic.Uint64
	clipped        atomic.Uint64
}

func newOutput(e *Engine, cfg OutputConfig) *Output {
	o := &Output{
		engine:  e,
		id:      cfg.ID,
		name:    cfg.Name,
		format:  cfg.Format,
		scratch: make([]float32, renderChunkFrames*MaxChannels),
	}
	o.routes.Store(&[]*route{})
	return o
}

// ID returns the output's identifier.
func (o *Output) ID() DeviceID { return o.id }

// Format returns the format Render produces.
func (o *Output) Format() Format { return o.format }

// Render fills dst with the next len(dst)/channels frames of mixed audio,
// overwriting whatever it held. Streams without enough queued audio
// contribute silence for the missing frames. The mix is clamped to [-1, 1].
// A trailing partial frame in dst is set to zero.
//
// Render does not allocate and never waits on producers or control-plane
// calls, so it is suitable for a real-time audio callback. It should be
// called by one goroutine at a time; overlapping calls on the same Output
// are serialized, which would add latency to the callback.
//
// After the Output or its Engine is closed, Render produces silence.
func (o *Output) Render(dst []float32) {
	clear(dst)
	if o.closed.Load() {
		return
	}
	o.renderMu.Lock()
	defer o.renderMu.Unlock()

	ch := o.format.Channels
	frames := len(dst) / ch
	routes := *o.routes.Load()
	for off := 0; off < frames; off += renderChunkFrames {
		n := min(renderChunkFrames, frames-off)
		out := dst[off*ch : (off+n)*ch]
		for _, r := range routes {
			r.render(out, ch, n, o.scratch)
		}
	}
	if c := dsp.Clamp(dst[:frames*ch]); c > 0 {
		o.clipped.Add(uint64(c))
	}
	o.framesRendered.Add(uint64(frames))
}

// render mixes up to frames output frames from the route's queue into out.
func (r *route) render(out []float32, outCh, frames int, scratch []float32) {
	srcCh := r.stream.format.Channels
	if r.drift != nil {
		fill := r.ring.Len()
		if r.prebuffering {
			if fill < r.stream.targetFrames {
				// Still filling: silence by design, not an underrun.
				r.gain = 0
				return
			}
			r.prebuffering = false
			r.drift.Reset()
		}
		// Stream frames consumed per block, for the controller's time base.
		consumed := int(math.Round(float64(frames) * r.ratio))
		r.rs.SetRatio(r.ratio * r.drift.Update(fill, consumed))
		r.rateAdjust.Store(math.Float64bits(r.drift.Adjustment()))
	}

	var got int
	if r.rs == nil {
		got = r.ring.Read(scratch[:frames*srcCh])
	} else {
		in := r.rs.Input(r.rs.Need(frames))
		r.rs.Commit(r.ring.Read(in))
		got = r.rs.Process(scratch, frames)
	}
	if got < frames {
		if r.primed.Load() {
			r.want.underrun.Add(uint64(frames - got))
		}
		if r.drift != nil {
			// Rebuild the latency cushion rather than playing whatever
			// trickles in, which would underrun again immediately.
			r.prebuffering = true
		}
	}
	target := r.targetGain()
	dsp.MixInto(out, outCh, scratch, srcCh, got, r.gain, target)
	if got < frames {
		// The block ended in silence. Restart from zero so the next audio
		// fades in instead of jumping straight to full level.
		r.gain = 0
	} else {
		r.gain = target
	}
}

// setRoutes publishes a new route list. The caller holds engine.mu.
func (o *Output) setRoutes(rs []*route) { o.routes.Store(&rs) }

// Routed reports whether any stream is currently routed to the output.
// Platform backends use it to keep a device closed while nothing would be
// played on it. It does not allocate or block, so it can be called from a
// render callback.
func (o *Output) Routed() bool { return len(*o.routes.Load()) > 0 }

// Close removes the output from the engine, e.g. because the device was
// unplugged. Streams routed to it keep the route requested and are
// reconnected if an output with the same ID is added later. Close is
// idempotent.
func (o *Output) Close() error {
	e := o.engine
	e.mu.Lock()
	defer e.mu.Unlock()
	if o.closed.Load() {
		return nil
	}
	o.closed.Store(true)
	delete(e.outputs, o.id)
	for _, s := range e.sortedStreams() {
		changed := false
		for _, w := range s.wants {
			if w.live != nil && w.live.output == o {
				e.detach(w)
				changed = true
			}
		}
		if changed {
			s.publishLive()
			e.emit(Event{Kind: EventRoutesChanged, Stream: s.id, Device: o.id})
		}
	}
	o.routes.Store(&[]*route{})
	e.emit(Event{Kind: EventDeviceRemoved, Device: o.id})
	e.log.Debug("output removed", "device", o.id)
	return nil
}
