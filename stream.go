package sona

import (
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/lupppig/sona/internal/buffer"
	"github.com/lupppig/sona/internal/clock"
	"github.com/lupppig/sona/internal/dsp"
)

// int16ScratchFrames bounds the conversion buffer used by WriteInt16. Larger
// writes are converted in chunks of this size.
const int16ScratchFrames = 1024

// Stream is a source of audio inside the engine. Audio written to it is
// delivered to every output it is routed to.
type Stream struct {
	engine       *Engine
	id           StreamID
	name         string
	format       Format
	bufferFrames int
	targetFrames int // queue level held by drift correction; 0 if not live

	volume atomicFloat32
	muted  atomic.Bool
	closed atomic.Bool

	// live is the set of routes Write delivers to. It is replaced, never
	// mutated, so Write can use a snapshot without locking.
	live atomic.Pointer[[]*route]

	// wants are the outputs this stream should play on, including ones that
	// are currently disconnected. Guarded by engine.mu.
	wants []*routeWant

	// writeMu serializes producers so each route's ring has one writer.
	writeMu       sync.Mutex
	int16Scratch  []float32 // guarded by writeMu
	framesWritten atomic.Uint64
}

// routeWant is a stream's request to play on a device. It outlives the
// device: when an output is removed the want remains, and the route is
// restored if an output with the same ID is added again.
//
// Volume, mute and counters live here rather than on route so that they
// survive reconnects.
type routeWant struct {
	device   DeviceID
	volume   atomicFloat32
	muted    atomic.Bool
	overrun  atomic.Uint64
	underrun atomic.Uint64

	live *route // guarded by Engine.mu; nil while disconnected
}

// route is a live connection between a stream and an output. Each route has
// its own queue so a stalled output cannot back up the stream's other
// outputs.
type route struct {
	want   *routeWant
	stream *Stream
	output *Output
	ring   *buffer.Ring

	// The fields below are owned by the output's render path, apart from
	// being set up before the route is published.
	//
	// rs converts from the stream's sample rate to the output's at a
	// nominal ratio. It is nil when the rates match and the stream isn't
	// live, so those routes stay bit-exact.
	rs    *dsp.Resampler
	ratio float64
	// drift trims rs's ratio to hold a live stream's queue at its target
	// latency. prebuffering is set while the route waits for the queue to
	// reach that target, initially and after an underrun.
	drift        *clock.DriftController
	prebuffering bool
	// rateAdjust publishes drift's correction (float64 bits) for Stats.
	rateAdjust atomic.Uint64

	// primed is set on the first write, so frames missing before the
	// producer has started aren't reported as underruns.
	primed atomic.Bool

	// gain is the gain applied at the end of the previous render block.
	// Only the owning output's render path touches it.
	gain float32
}

func newStream(e *Engine, id StreamID, cfg StreamConfig, targetFrames int) *Stream {
	s := &Stream{
		engine:       e,
		id:           id,
		name:         cfg.Name,
		format:       cfg.Format,
		bufferFrames: cfg.BufferFrames,
		targetFrames: targetFrames,
		int16Scratch: make([]float32, int16ScratchFrames*cfg.Format.Channels),
	}
	s.volume.Store(1)
	s.live.Store(&[]*route{})
	return s
}

// ID returns the stream's identifier.
func (s *Stream) ID() StreamID { return s.id }

// Name returns the name the stream was opened with.
func (s *Stream) Name() string { return s.name }

// Format returns the format of samples accepted by Write.
func (s *Stream) Format() Format { return s.format }

// Write queues interleaved float32 samples for every output the stream is
// routed to. len(samples) must be a multiple of the channel count.
//
// Write never blocks waiting for outputs. If a route's queue is full, the
// frames that don't fit are dropped for that route and counted as an
// overrun; other routes are unaffected. Producers should pace themselves to
// the stream's sample rate. Write does not retain samples after returning.
func (s *Stream) Write(samples []float32) error {
	if len(samples)%s.format.Channels != 0 {
		return fmt.Errorf("%w: %d samples for %d channels", ErrBufferLength, len(samples), s.format.Channels)
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.closed.Load() {
		return fmt.Errorf("stream %d: %w", s.id, ErrClosed)
	}
	s.push(samples)
	return nil
}

// WriteInt16 is like Write for signed 16-bit PCM samples, which are
// converted to float32 before queueing.
func (s *Stream) WriteInt16(samples []int16) error {
	if len(samples)%s.format.Channels != 0 {
		return fmt.Errorf("%w: %d samples for %d channels", ErrBufferLength, len(samples), s.format.Channels)
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.closed.Load() {
		return fmt.Errorf("stream %d: %w", s.id, ErrClosed)
	}
	for len(samples) > 0 {
		n := min(len(samples), len(s.int16Scratch))
		dsp.Int16ToFloat32(s.int16Scratch, samples[:n])
		s.push(s.int16Scratch[:n])
		samples = samples[n:]
	}
	return nil
}

// push delivers whole frames to every live route. The caller holds writeMu.
func (s *Stream) push(samples []float32) {
	frames := len(samples) / s.format.Channels
	for _, r := range *s.live.Load() {
		n := r.ring.Write(samples)
		if !r.primed.Load() {
			r.primed.Store(true)
		}
		if lost := frames - n; lost > 0 {
			r.want.overrun.Add(uint64(lost))
		}
	}
	s.framesWritten.Add(uint64(frames))
}

// SetVolume sets the stream's linear gain in [0, MaxVolume]. It applies to
// every route and multiplies with each route's own volume. Changes are
// ramped over the next render block to avoid clicks.
func (s *Stream) SetVolume(v float32) error {
	if err := validateVolume(v); err != nil {
		return err
	}
	s.volume.Store(v)
	return nil
}

// Volume returns the stream's linear gain.
func (s *Stream) Volume() float32 { return s.volume.Load() }

// SetMuted mutes or unmutes the stream on every route. Muting does not stop
// the stream's queues from filling; muted audio is consumed and discarded.
func (s *Stream) SetMuted(muted bool) { s.muted.Store(muted) }

// Muted reports whether the stream is muted.
func (s *Stream) Muted() bool { return s.muted.Load() }

// SetOutputs replaces the set of outputs the stream plays on. Routes to
// outputs that remain in the set keep their volume, mute state and queued
// audio; new routes start at volume 1. Passing no IDs unroutes the stream.
//
// Every ID must name a registered output whose format the stream can be
// converted to; otherwise nothing changes and an error is returned.
func (s *Stream) SetOutputs(ids ...DeviceID) error {
	e := s.engine
	e.mu.Lock()
	defer e.mu.Unlock()
	if s.closed.Load() {
		return fmt.Errorf("stream %d: %w", s.id, ErrClosed)
	}

	// Validate everything before changing anything so the call is atomic.
	wanted := make(map[DeviceID]bool, len(ids))
	unique := ids[:0:0]
	for _, id := range ids {
		if wanted[id] {
			continue
		}
		o := e.outputs[id]
		if o == nil {
			return fmt.Errorf("%w: %q", ErrUnknownDevice, id)
		}
		if err := checkRoutable(s.format, o.format); err != nil {
			return fmt.Errorf("route stream %d to %q: %w", s.id, id, err)
		}
		wanted[id] = true
		unique = append(unique, id)
	}

	existing := make(map[DeviceID]*routeWant, len(s.wants))
	for _, w := range s.wants {
		if wanted[w.device] {
			existing[w.device] = w
		} else {
			e.detach(w)
		}
	}
	wants := make([]*routeWant, 0, len(unique))
	for _, id := range unique {
		w := existing[id]
		if w == nil {
			w = &routeWant{device: id}
			w.volume.Store(1)
		}
		e.attach(s, w)
		wants = append(wants, w)
	}
	s.wants = wants
	s.publishLive()
	e.emit(Event{Kind: EventRoutesChanged, Stream: s.id})
	e.log.Debug("stream routed", "stream", s.id, "devices", unique)
	return nil
}

// Outputs returns the IDs of the outputs the stream is routed to, in the
// order given to SetOutputs. It includes outputs that are currently
// disconnected; Engine.Stats reports which routes are live.
func (s *Stream) Outputs() []DeviceID {
	s.engine.mu.Lock()
	defer s.engine.mu.Unlock()
	ids := make([]DeviceID, len(s.wants))
	for i, w := range s.wants {
		ids[i] = w.device
	}
	return ids
}

// SetRouteVolume sets the linear gain of the route to one output, in
// [0, MaxVolume]. It multiplies with the stream volume.
func (s *Stream) SetRouteVolume(id DeviceID, v float32) error {
	if err := validateVolume(v); err != nil {
		return err
	}
	return s.withWant(id, func(w *routeWant) { w.volume.Store(v) })
}

// SetRouteMuted mutes or unmutes the route to one output without affecting
// the stream's other routes.
func (s *Stream) SetRouteMuted(id DeviceID, muted bool) error {
	return s.withWant(id, func(w *routeWant) { w.muted.Store(muted) })
}

func (s *Stream) withWant(id DeviceID, f func(*routeWant)) error {
	s.engine.mu.Lock()
	defer s.engine.mu.Unlock()
	if s.closed.Load() {
		return fmt.Errorf("stream %d: %w", s.id, ErrClosed)
	}
	for _, w := range s.wants {
		if w.device == id {
			f(w)
			return nil
		}
	}
	return fmt.Errorf("stream %d, device %q: %w", s.id, id, ErrNotRouted)
}

// Close unroutes and unregisters the stream. Audio still queued for its
// outputs is discarded. Close is idempotent.
func (s *Stream) Close() error {
	e := s.engine
	e.mu.Lock()
	defer e.mu.Unlock()
	if s.closed.Load() {
		return nil
	}
	s.closed.Store(true)
	for _, w := range s.wants {
		e.detach(w)
	}
	s.wants = nil
	s.live.Store(&[]*route{})
	delete(e.streams, s.id)
	e.emit(Event{Kind: EventStreamClosed, Stream: s.id})
	e.log.Debug("stream closed", "stream", s.id)
	return nil
}

// publishLive rebuilds the snapshot used by Write. The caller holds
// engine.mu.
func (s *Stream) publishLive() {
	live := make([]*route, 0, len(s.wants))
	for _, w := range s.wants {
		if w.live != nil {
			live = append(live, w.live)
		}
	}
	s.live.Store(&live)
}

// targetGain is the gain the route should reach by the end of the current
// render block.
func (r *route) targetGain() float32 {
	if r.stream.muted.Load() || r.want.muted.Load() {
		return 0
	}
	return r.stream.volume.Load() * r.want.volume.Load()
}
