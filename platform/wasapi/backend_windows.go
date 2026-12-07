//go:build windows && (amd64 || arm64)

package wasapi

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/lupppig/sona"
)

// DefaultBufferDuration is the device buffer requested when
// Options.BufferDuration is zero. It is twice the usual 10 ms shared-mode
// period, leaving one period of slack for scheduling delays.
const DefaultBufferDuration = 20 * time.Millisecond

// Options configures a Backend.
type Options struct {
	// Logger receives device lifecycle messages. Nil discards them.
	Logger *slog.Logger
	// BufferDuration is the playback buffer requested from Windows per
	// device. Longer buffers survive scheduling hiccups at the cost of
	// latency. Zero means DefaultBufferDuration.
	BufferDuration time.Duration
}

// Backend plays an engine's outputs on Windows audio devices. Each active
// output device becomes a sona.Output whose ID is the endpoint ID, rendered
// by a dedicated thread registered with MMCSS.
type Backend struct {
	engine         *sona.Engine
	log            *slog.Logger
	bufferDuration time.Duration

	mu      sync.Mutex
	closed  bool
	players map[sona.DeviceID]*player
}

// player drives one device.
type player struct {
	device Device
	output *sona.Output
	stop   atomic.Bool
	done   chan struct{}

	mu     sync.Mutex
	stream *audioStream // non-nil while open; guarded by mu
}

// wake unblocks the render loop so it notices stop. The mutex keeps it
// from signalling an event handle the render thread is closing.
func (p *player) wake() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stream != nil {
		p.stream.wake()
	}
}

// Start opens every active output device and adds it to engine. Devices
// that fail to open are logged and skipped; Start fails only if devices
// can't be enumerated at all.
func Start(engine *sona.Engine, opts Options) (*Backend, error) {
	if opts.BufferDuration == 0 {
		opts.BufferDuration = DefaultBufferDuration
	}
	if opts.BufferDuration < 0 {
		return nil, fmt.Errorf("wasapi: negative buffer duration %v", opts.BufferDuration)
	}
	log := opts.Logger
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	devices, err := OutputDevices()
	if err != nil {
		return nil, err
	}
	b := &Backend{
		engine:         engine,
		log:            log,
		bufferDuration: opts.BufferDuration,
		players:        make(map[sona.DeviceID]*player),
	}
	for _, d := range devices {
		if err := b.open(d); err != nil {
			log.Warn("output device not opened", "device", d.Name, "id", d.ID, "err", err)
		}
	}
	return b, nil
}

// Devices returns the devices currently being played to.
func (b *Backend) Devices() []Device {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]Device, 0, len(b.players))
	for _, p := range b.players {
		out = append(out, p.device)
	}
	return out
}

// open adds d to the engine and starts its render thread, returning once
// the device is playing or has failed to start.
func (b *Backend) open(d Device) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return sona.ErrClosed
	}
	if _, ok := b.players[d.ID]; ok {
		return nil
	}
	out, err := b.engine.AddOutput(sona.OutputConfig{ID: d.ID, Name: d.Name, Format: d.Format})
	if err != nil {
		return err
	}
	p := &player{device: d, output: out, done: make(chan struct{})}
	ready := make(chan error, 1)
	go b.run(p, ready)
	if err := <-ready; err != nil {
		out.Close()
		return err
	}
	b.players[d.ID] = p
	b.log.Info("output device opened", "device", d.Name, "id", d.ID, "format", d.Format)
	return nil
}

// run owns the device for its whole life on one locked OS thread.
func (b *Backend) run(p *player, ready chan<- error) {
	defer close(p.done)
	leave, err := enterMTA()
	if err != nil {
		ready <- err
		return
	}
	defer leave()

	s, err := openDeviceStream(p.device.ID, b.bufferDuration)
	if err != nil {
		ready <- err
		return
	}
	p.mu.Lock()
	p.stream = s
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		p.stream = nil
		p.mu.Unlock()
		s.close()
	}()
	if s.format != p.device.Format {
		// The mix format changed between enumeration and opening.
		ready <- fmt.Errorf("wasapi: device format changed to %v", s.format)
		return
	}
	revert := enterProAudio()
	defer revert()

	// Start with a buffer of silence so the first period isn't an
	// underrun while the loop gets going.
	if err := fillSilence(s); err != nil {
		ready <- err
		return
	}
	if err := s.start(); err != nil {
		ready <- err
		return
	}
	ready <- nil

	if err := renderLoop(s, p.output, &p.stop); err != nil {
		b.lost(p, err)
	}
}

func openDeviceStream(id sona.DeviceID, bufferDuration time.Duration) (*audioStream, error) {
	en, err := newEnumerator()
	if err != nil {
		return nil, err
	}
	defer release(en)
	dev, err := deviceByID(en, id)
	if err != nil {
		return nil, err
	}
	defer release(dev)
	return openRenderStream(dev, bufferDuration)
}

func fillSilence(s *audioStream) error {
	n, err := s.writable()
	if err != nil || n == 0 {
		return err
	}
	if _, err := s.renderBuffer(n); err != nil {
		return err
	}
	return s.releaseRender(n, true)
}

// renderLoop fills the device buffer each period until stop is set or the
// device fails. It does not allocate.
func renderLoop(s *audioStream, out *sona.Output, stop *atomic.Bool) error {
	for !stop.Load() {
		// The timeout only bounds how long a stalled device can delay
		// noticing stop; a healthy device signals every period.
		if ev, _ := syscall.WaitForSingleObject(s.event, 2000); ev == waitTimeout {
			continue
		}
		n, err := s.writable()
		if err != nil {
			return err
		}
		if n == 0 {
			continue
		}
		buf, err := s.renderBuffer(n)
		if err != nil {
			return err
		}
		out.Render(buf)
		if err := s.releaseRender(n, false); err != nil {
			return err
		}
	}
	return nil
}

// lost handles a device that failed while playing: its output is closed,
// which keeps routes to it requested so they come back with the device.
func (b *Backend) lost(p *player, err error) {
	b.mu.Lock()
	if b.players[p.device.ID] == p {
		delete(b.players, p.device.ID)
	}
	b.mu.Unlock()
	p.output.Close()
	if isHRESULT(err, audclntEDeviceInvalidated) {
		b.log.Info("output device removed", "device", p.device.Name, "id", p.device.ID)
	} else {
		b.log.Error("output device failed", "device", p.device.Name, "id", p.device.ID, "err", err)
	}
}

// Close stops all devices and removes their outputs from the engine. It
// does not close the engine.
func (b *Backend) Close() error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil
	}
	b.closed = true
	players := b.players
	b.players = nil
	b.mu.Unlock()

	var errs []error
	for _, p := range players {
		p.stop.Store(true)
		p.wake()
		<-p.done
		errs = append(errs, p.output.Close())
	}
	return errors.Join(errs...)
}
