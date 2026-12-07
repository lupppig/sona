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

// idleGrace is how long a device keeps playing silence after its last
// route is removed before it is closed. It avoids reopening the device when
// a route is replaced, as when a stream moves between devices.
const idleGrace = 3 * time.Second

// errIdle ends a render loop whose output has had no routes for idleGrace.
var errIdle = errors.New("wasapi: output idle")

// Backend plays an engine's outputs on Windows audio devices. Each active
// output device becomes a sona.Output whose ID is the endpoint ID, rendered
// by a dedicated thread registered with MMCSS.
//
// A device is only open while streams are routed to it. Idle devices are
// closed, so Sona doesn't keep the audio engine busy or stop the computer
// sleeping by playing silence. Routing a stream to an idle device opens it
// within a few milliseconds; a live stream's prebuffering covers the gap.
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
	unsubscribe func() // ends the engine event subscription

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
	poke   chan struct{} // capacity 1: routes may have changed, or stop

	mu     sync.Mutex
	stream *audioStream // non-nil while open; guarded by mu
}

// wake unblocks the player, whether it is rendering or idle, so it
// notices stop or new routes. The mutex keeps it from signalling an event
// handle the render thread is closing.
func (p *player) wake() {
	select {
	case p.poke <- struct{}{}:
	default:
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stream != nil {
		p.stream.wake()
	}
}

// waitRouted blocks while the output has no routes. It returns false if
// the player is stopped meanwhile. Route changes poke it; the timeout is a
// fallback in case an engine event was dropped.
func (p *player) waitRouted() bool {
	for {
		if p.stop.Load() {
			return false
		}
		if p.output.Routed() {
			return true
		}
		select {
		case <-p.poke:
		case <-time.After(time.Second):
		}
	}
}

// Start adds every active output device to engine as an output and begins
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
	events, unsubscribe := engine.Subscribe(64)
	b.unsubscribe = unsubscribe
	go b.forwardRouteChanges(events)
	ready := make(chan error, 1)
	go b.watch(ready)
	if err := <-ready; err != nil {
		unsubscribe()
		return nil, err
	}
	return b, nil
}

// forwardRouteChanges wakes idle players when routes change, so a device
// opens as soon as a stream is routed to it.
func (b *Backend) forwardRouteChanges(events <-chan sona.Event) {
	for ev := range events {
		if ev.Kind != sona.EventRoutesChanged && ev.Kind != sona.EventDeviceAdded {
			continue
		}
		b.mu.Lock()
		for _, p := range b.players {
			p.wake()
		}
		b.mu.Unlock()
	}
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
	p := &player{device: d, output: out, done: make(chan struct{}), poke: make(chan struct{}, 1)}
	ready := make(chan error, 1)
	go b.run(p, ready)
	if err := <-ready; err != nil {
		out.Close()
		return err
	}
	b.players[d.ID] = p
	b.log.Info("output device added", "device", d.Name, "id", d.ID, "format", d.Format)
	return nil
}

// run owns the device for its whole life on one locked OS thread. It
// first checks that the device opens in the expected format, which is
// what open reports, and then plays it whenever it has routes.
func (b *Backend) run(p *player, ready chan<- error) {
	defer close(p.done)
	leave, err := enterMTA()
	if err != nil {
		ready <- err
		return
	}
	defer leave()

	s, err := openDeviceStream(p.device.ID, b.bufferDuration)
	if err == nil && s.format != p.device.Format {
		// The mix format changed between enumeration and opening.
		err = fmt.Errorf("wasapi: device format changed to %v", s.format)
	}
	if s != nil {
		s.close()
	}
	ready <- err
	if err != nil {
		return
	}

	revert := enterProAudio()
	defer revert()
	for p.waitRouted() {
		err := b.play(p)
		switch {
		case err == nil:
			return // stopped
		case errors.Is(err, errIdle):
			b.log.Debug("output device idle", "device", p.device.Name)
		default:
			b.lost(p, err)
			return
		}
	}
}

// play opens the device and renders until the player is stopped (nil),
// the output goes idle (errIdle) or the device fails.
func (b *Backend) play(p *player) error {
	s, err := openDeviceStream(p.device.ID, b.bufferDuration)
	if err != nil {
		return err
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
		return fmt.Errorf("wasapi: device format changed to %v", s.format)
	}
	// Start with a buffer of silence so the first period isn't an
	// underrun while the loop gets going.
	if err := fillSilence(s); err != nil {
		return err
	}
	if err := s.start(); err != nil {
		return err
	}
	return renderLoop(s, p.output, &p.stop)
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

// renderLoop fills the device buffer each period until stop is set, the
// output has had no routes for idleGrace, or the device fails. It does not
// allocate.
func renderLoop(s *audioStream, out *sona.Output, stop *atomic.Bool) error {
	var idleSince time.Time
	for !stop.Load() {
		if out.Routed() {
			idleSince = time.Time{}
		} else if now := time.Now(); idleSince.IsZero() {
			idleSince = now
		} else if now.Sub(idleSince) > idleGrace {
			return errIdle
		}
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
	b.unsubscribe()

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
