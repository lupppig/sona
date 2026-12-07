package sona

import (
	"cmp"
	"fmt"
	"io"
	"log/slog"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/lupppig/sona/internal/buffer"
	"github.com/lupppig/sona/internal/clock"
	"github.com/lupppig/sona/internal/dsp"
)

// DefaultBufferFrames is the per-route queue capacity used when neither
// Config nor StreamConfig sets one: about 43 ms at 48 kHz.
const DefaultBufferFrames = 2048

const (
	minBufferFrames = 64
	maxBufferFrames = 1 << 20
)

// Config configures an Engine. The zero value is valid.
type Config struct {
	// Logger receives control-plane events such as streams opening and
	// devices disappearing. The render path never logs. Nil discards logs.
	Logger *slog.Logger

	// BufferFrames is the default capacity, in frames, of each route's
	// queue. Larger values tolerate more producer jitter at the cost of
	// potential latency. Zero means DefaultBufferFrames.
	BufferFrames int
}

// Engine owns a set of streams and outputs and the routes between them.
// Create one with New and release it with Close. Multiple engines can exist
// in one process; they share no state.
type Engine struct {
	log          *slog.Logger
	bufferFrames int

	// mu guards the topology below. It is held only by control-plane calls
	// and never by Stream.Write or Output.Render.
	mu            sync.Mutex
	closed        bool
	nextStream    StreamID
	streams       map[StreamID]*Stream
	outputs       map[DeviceID]*Output
	subs          map[chan Event]struct{}
	eventsDropped uint64
}

// New returns a running engine.
func New(cfg Config) (*Engine, error) {
	if cfg.BufferFrames == 0 {
		cfg.BufferFrames = DefaultBufferFrames
	}
	if err := validateBufferFrames(cfg.BufferFrames); err != nil {
		return nil, err
	}
	log := cfg.Logger
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &Engine{
		log:          log,
		bufferFrames: cfg.BufferFrames,
		streams:      make(map[StreamID]*Stream),
		outputs:      make(map[DeviceID]*Output),
		subs:         make(map[chan Event]struct{}),
	}, nil
}

func validateBufferFrames(n int) error {
	if n < minBufferFrames || n > maxBufferFrames {
		return fmt.Errorf("%w: buffer of %d frames out of range [%d, %d]", ErrInvalidConfig, n, minBufferFrames, maxBufferFrames)
	}
	return nil
}

// Close closes every stream and output and every event subscription.
// Subsequent writes fail with ErrClosed and renders produce silence. Close
// is idempotent.
func (e *Engine) Close() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return nil
	}
	e.closed = true
	for _, s := range e.streams {
		s.closed.Store(true)
		s.live.Store(&[]*route{})
	}
	for _, o := range e.outputs {
		o.closed.Store(true)
		o.routes.Store(&[]*route{})
	}
	for ch := range e.subs {
		close(ch)
	}
	clear(e.streams)
	clear(e.outputs)
	clear(e.subs)
	e.log.Debug("engine closed")
	return nil
}

// StreamConfig describes a stream to open.
type StreamConfig struct {
	// Name is a human-readable label, e.g. the source application.
	Name string
	// Format is the format of the samples that will be written.
	Format Format
	// BufferFrames overrides Config.BufferFrames for this stream's routes.
	BufferFrames int

	// TargetLatency marks the stream as a live source: one whose producer
	// runs on its own clock, such as a capture device or a network
	// receiver, rather than writing whenever it is asked to.
	//
	// For a live stream each route waits until this much audio is queued
	// before playing, and again after any underrun. While playing, it
	// continuously adjusts its playback rate (by at most 0.2%) to hold the
	// queue at this level, which absorbs the clock mismatch between the
	// source and the output device. Zero disables this, and the producer
	// is responsible for pacing.
	//
	// If BufferFrames is zero, the queue is sized to at least twice the
	// target; otherwise BufferFrames must be at least twice the target.
	TargetLatency time.Duration
}

// OpenStream registers a new stream. It starts unrouted, at volume 1 and
// unmuted; audio written before it is routed is discarded.
func (e *Engine) OpenStream(cfg StreamConfig) (*Stream, error) {
	if err := cfg.Format.Validate(); err != nil {
		return nil, err
	}
	if cfg.TargetLatency < 0 {
		return nil, fmt.Errorf("%w: negative target latency %v", ErrInvalidConfig, cfg.TargetLatency)
	}
	target := int(math.Round(cfg.TargetLatency.Seconds() * float64(cfg.Format.SampleRate)))
	if cfg.TargetLatency > 0 && target < 1 {
		return nil, fmt.Errorf("%w: target latency %v is shorter than one frame", ErrInvalidConfig, cfg.TargetLatency)
	}
	switch {
	case cfg.BufferFrames == 0:
		cfg.BufferFrames = max(e.bufferFrames, 2*target)
		if err := validateBufferFrames(cfg.BufferFrames); err != nil {
			return nil, fmt.Errorf("target latency %v: %w", cfg.TargetLatency, err)
		}
	case 2*target > cfg.BufferFrames:
		return nil, fmt.Errorf("%w: buffer of %d frames is less than twice the target latency (%d frames)",
			ErrInvalidConfig, cfg.BufferFrames, target)
	default:
		if err := validateBufferFrames(cfg.BufferFrames); err != nil {
			return nil, err
		}
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return nil, ErrClosed
	}
	e.nextStream++
	s := newStream(e, e.nextStream, cfg, target)
	e.streams[s.id] = s
	e.emit(Event{Kind: EventStreamOpened, Stream: s.id})
	e.log.Debug("stream opened", "stream", s.id, "name", s.name, "format", s.format)
	return s, nil
}

// OutputConfig describes an output to add.
type OutputConfig struct {
	// ID must be unique within the engine. Routes refer to outputs by ID,
	// so reusing the ID of a removed output restores routes to it.
	ID DeviceID
	// Name is a human-readable label.
	Name string
	// Format is the format Render will produce.
	Format Format
}

// AddOutput registers an output whose audio is pulled with Output.Render.
//
// Any stream that was routed to an output with the same ID before it was
// removed is reconnected, keeping its route volume and mute state.
func (e *Engine) AddOutput(cfg OutputConfig) (*Output, error) {
	if cfg.ID == "" {
		return nil, fmt.Errorf("%w: output ID is empty", ErrInvalidConfig)
	}
	if err := cfg.Format.Validate(); err != nil {
		return nil, err
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return nil, ErrClosed
	}
	if _, ok := e.outputs[cfg.ID]; ok {
		return nil, fmt.Errorf("%w: %q", ErrDeviceExists, cfg.ID)
	}
	o := newOutput(e, cfg)
	e.outputs[o.id] = o
	e.emit(Event{Kind: EventDeviceAdded, Device: o.id})
	e.log.Debug("output added", "device", o.id, "name", o.name, "format", o.format)

	for _, s := range e.sortedStreams() {
		reattached := false
		for _, w := range s.wants {
			if w.device == o.id && e.attach(s, w) {
				reattached = true
			}
		}
		if reattached {
			s.publishLive()
			e.emit(Event{Kind: EventRoutesChanged, Stream: s.id, Device: o.id})
		}
	}
	return o, nil
}

// Devices returns the outputs currently registered, ordered by ID.
func (e *Engine) Devices() []DeviceInfo {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]DeviceInfo, 0, len(e.outputs))
	for _, o := range e.outputs {
		out = append(out, DeviceInfo{ID: o.id, Name: o.name, Format: o.format})
	}
	slices.SortFunc(out, func(a, b DeviceInfo) int { return cmp.Compare(a.ID, b.ID) })
	return out
}

// DeviceInfo describes a registered output.
type DeviceInfo struct {
	ID     DeviceID
	Name   string
	Format Format
}

// checkRoutable reports whether audio in stream format sf can be rendered
// to an output in format of.
// Sample rates always can be; channel layouts are more restricted.
func checkRoutable(sf, of Format) error {
	if !dsp.CanConvertChannels(sf.Channels, of.Channels) {
		return fmt.Errorf("%w: cannot convert %d channels to %d", ErrFormatMismatch, sf.Channels, of.Channels)
	}
	return nil
}

// attach connects w to its output if the output is present and compatible,
// and reports whether it did. The caller must hold e.mu and publish the
// stream's live routes afterwards.
func (e *Engine) attach(s *Stream, w *routeWant) bool {
	o := e.outputs[w.device]
	if o == nil || w.live != nil {
		return false
	}
	if err := checkRoutable(s.format, o.format); err != nil {
		// Only reachable on reconnect: the device came back with a different
		// format. Keep the route requested so a later reconnect can restore it.
		e.log.Warn("route not restored", "stream", s.id, "device", o.id, "err", err)
		return false
	}
	r := &route{
		want:   w,
		stream: s,
		output: o,
		ring:   buffer.NewRing(s.bufferFrames, s.format.Channels),
	}
	if s.format.SampleRate != o.format.SampleRate || s.targetFrames > 0 {
		r.ratio = float64(s.format.SampleRate) / float64(o.format.SampleRate)
		r.rs = dsp.NewResampler(s.format.Channels, r.ratio, renderChunkFrames)
	}
	if s.targetFrames > 0 {
		r.drift = clock.NewDriftController(s.targetFrames, float64(s.format.SampleRate))
		r.prebuffering = true
	}
	w.live = r
	o.setRoutes(append(slices.Clone(*o.routes.Load()), r))
	return true
}

// detach disconnects w from its output. The caller must hold e.mu.
func (e *Engine) detach(w *routeWant) {
	r := w.live
	if r == nil {
		return
	}
	w.live = nil
	o := r.output
	o.setRoutes(slices.DeleteFunc(slices.Clone(*o.routes.Load()), func(x *route) bool { return x == r }))
}

func (e *Engine) sortedStreams() []*Stream {
	ss := make([]*Stream, 0, len(e.streams))
	for _, s := range e.streams {
		ss = append(ss, s)
	}
	slices.SortFunc(ss, func(a, b *Stream) int { return cmp.Compare(a.id, b.id) })
	return ss
}
