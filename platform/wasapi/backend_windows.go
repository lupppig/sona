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

// reconcileDelay coalesces bursts of endpoint notifications: plugging in a
// device typically fires several state and property changes at once.
const reconcileDelay = 100 * time.Millisecond

// Backend plays an engine's outputs on Windows audio devices. Each active
// output device becomes a sona.Output whose ID is the endpoint ID, rendered
// by a dedicated thread registered with MMCSS.
//
// The backend follows device changes. When a device appears it is opened.
// When one disappears or changes format its output is closed, which keeps
// streams' routes to it so they resume when it returns.
type Backend struct {
	engine         *sona.Engine
	log            *slog.Logger
	bufferDuration time.Duration

	changed     chan struct{} // capacity 1: a pending reconcile request
	stopWatcher chan struct{}
	watcherDone chan struct{}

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

// Start opens every active output device, adds it to engine and begins
// following device changes. Devices that fail to open are logged and
// skipped; Start fails only if devices can't be enumerated or watched.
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
	b := &Backend{
		engine:         engine,
		log:            log,
		bufferDuration: opts.BufferDuration,
		changed:        make(chan struct{}, 1),
		stopWatcher:    make(chan struct{}),
		watcherDone:    make(chan struct{}),
		players:        make(map[sona.DeviceID]*player),
	}
	ready := make(chan error, 1)
	go b.watch(ready)
	if err := <-ready; err != nil {
		return nil, err
	}
	return b, nil
}

// signal requests a reconcile without blocking. Requests made while one is
// pending are merged into it.
func (b *Backend) signal() {
	select {
	case b.changed <- struct{}{}:
	default:
	}
}

// watch registers for endpoint notifications, performs the initial
// reconcile, and then reconciles after every burst of notifications until
// the backend closes. Registering before the first enumeration means no
// change can slip between the two.
func (b *Backend) watch(ready chan<- error) {
	defer close(b.watcherDone)
	leave, err := enterMTA()
	if err != nil {
		ready <- err
		return
	}
	defer leave()
	en, err := newEnumerator()
	if err != nil {
		ready <- err
		return
	}
	defer release(en)

	client := newNotificationClient(b.signal)
	if err := registerNotifications(en, client); err != nil {
		client.forget()
		ready <- err
		return
	}
	defer func() {
		if err := unregisterNotifications(en, client); err != nil {
			b.log.Warn("unregistering device notifications", "err", err)
		}
		client.forget()
	}()

	if err := b.reconcile(en); err != nil {
		ready <- err
		return
	}
	ready <- nil

	for {
		select {
		case <-b.stopWatcher:
			return
		case <-b.changed:
		}
		select {
		case <-b.stopWatcher:
			return
		case <-time.After(reconcileDelay):
		}
		// Drop requests that arrived during the delay; this reconcile
		// covers them.
		select {
		case <-b.changed:
		default:
		}
		if err := b.reconcile(en); err != nil {
			b.log.Warn("device reconcile failed", "err", err)
		}
	}
}

// reconcile makes the set of players match the active devices. It opens
// devices that have appeared, and stops players whose device has gone or
// changed format; a changed device is reopened in its new format.
func (b *Backend) reconcile(en comObject) error {
	devices, err := listOutputDevices(en)
	if err != nil {
		return err
	}
	active := make(map[sona.DeviceID]Device, len(devices))
	for _, d := range devices {
		active[d.ID] = d
	}

	var stale []*player
	b.mu.Lock()
	for id, p := range b.players {
		d, ok := active[id]
		if !ok || d.Format != p.device.Format {
			stale = append(stale, p)
			delete(b.players, id)
			continue
		}
		p.device.Default = d.Default
	}
	b.mu.Unlock()

	for _, p := range stale {
		b.stopPlayer(p)
		b.log.Info("output device closed", "device", p.device.Name, "id", p.device.ID)
	}
	for _, d := range devices {
		if err := b.open(d); err != nil {
			b.log.Warn("output device not opened", "device", d.Name, "id", d.ID, "err", err)
		}
	}
	return nil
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
//
// It also requests a reconcile: invalidation can mean the device's format
// changed rather than that it left, in which case it is reopened.
func (b *Backend) lost(p *player, err error) {
	b.mu.Lock()
	if b.players[p.device.ID] == p {
		delete(b.players, p.device.ID)
	}
	b.mu.Unlock()
	p.output.Close()
	if isHRESULT(err, audclntEDeviceInvalidated) {
		b.log.Info("output device invalidated", "device", p.device.Name, "id", p.device.ID)
	} else {
		b.log.Error("output device failed", "device", p.device.Name, "id", p.device.ID, "err", err)
	}
	b.signal()
}

// stopPlayer ends p's render loop, waits for its thread to release the
// device, and removes its output from the engine.
func (b *Backend) stopPlayer(p *player) error {
	p.stop.Store(true)
	p.wake()
	<-p.done
	return p.output.Close()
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
	b.mu.Unlock()

	// Stop the watcher first so no reconcile opens devices behind us.
	close(b.stopWatcher)
	<-b.watcherDone

	b.mu.Lock()
	players := b.players
	b.players = nil
	b.mu.Unlock()
	var errs []error
	for _, p := range players {
		errs = append(errs, b.stopPlayer(p))
	}
	return errors.Join(errs...)
}
