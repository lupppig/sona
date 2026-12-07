//go:build windows && (amd64 || arm64)

package main

import (
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/lupppig/sona"
	"github.com/lupppig/sona/platform/wasapi"
)

// refreshInterval is how often the snapshot is rebuilt. The Router polls
// Windows on its own schedule; this only re-reads its state and the
// engine's statistics, which is cheap.
const refreshInterval = 500 * time.Millisecond

// controller owns the engine, the device backend and the router, and
// implements the UI's actions. Actions run on a worker goroutine because
// they make COM calls that can take tens of milliseconds; the UI never
// waits for them.
type controller struct {
	engine  *sona.Engine
	backend *wasapi.Backend
	router  *wasapi.Router
	log     *slog.Logger

	cfgPath, logPath string
	invalidate       func()

	work chan func()
	stop chan struct{}
	done sync.WaitGroup

	mu      sync.Mutex
	cfg     config
	snap    snapshot
	notice  string
	volumes map[string]float32 // pending volume changes, coalesced
}

func newController(cfg config, cfgPath, logPath string, log *slog.Logger) (*controller, error) {
	engine, err := sona.New(sona.Config{Logger: log})
	if err != nil {
		return nil, err
	}
	backend, err := wasapi.Start(engine, wasapi.Options{Logger: log})
	if err != nil {
		engine.Close()
		return nil, fmt.Errorf("opening output devices: %w", err)
	}
	routes := make(map[string][]sona.DeviceID, len(cfg.Routes))
	for exe, ids := range cfg.Routes {
		for _, id := range ids {
			routes[exe] = append(routes[exe], sona.DeviceID(id))
		}
	}
	router, err := wasapi.NewRouter(engine, wasapi.RouterOptions{Logger: log, Routes: routes})
	if err != nil {
		backend.Close()
		engine.Close()
		return nil, fmt.Errorf("reading application audio: %w", err)
	}
	c := &controller{
		engine: engine, backend: backend, router: router, log: log,
		cfgPath: cfgPath, logPath: logPath,
		invalidate: func() {},
		work:       make(chan func(), 64),
		stop:       make(chan struct{}),
		cfg:        cfg,
		volumes:    map[string]float32{},
	}
	c.refresh()
	c.done.Add(2)
	go c.worker()
	go c.refresher()
	return c, nil
}

// Snapshot returns the latest state for the UI.
func (c *controller) Snapshot() snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.snap
}

// Theme returns the configured theme.
func (c *controller) Theme() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg.Theme
}

// Close stops routing copies and releases the devices. Routes that move
// applications stay set in Windows; they belong to the user's setup, not
// to this process.
func (c *controller) Close() {
	close(c.stop)
	c.done.Wait()
	c.router.Close()
	c.backend.Close()
	c.engine.Close()
}

func (c *controller) refresher() {
	defer c.done.Done()
	t := time.NewTicker(refreshInterval)
	defer t.Stop()
	for {
		select {
		case <-c.stop:
			return
		case <-t.C:
			c.refresh()
		}
	}
}

func (c *controller) worker() {
	defer c.done.Done()
	for {
		select {
		case <-c.stop:
			return
		case f := <-c.work:
			f()
			c.refresh()
		}
	}
}

// do queues f on the worker. If the queue is full the UI is far ahead of
// Windows, and dropping the action with a notice is better than blocking
// the window.
func (c *controller) do(f func()) {
	select {
	case c.work <- f:
	default:
		c.fail("Sona is busy; please try again", nil)
	}
}

// fail records an error for the notice banner and the log.
func (c *controller) fail(msg string, err error) {
	if err != nil {
		msg = fmt.Sprintf("%s: %v", msg, err)
		c.log.Warn(msg)
	}
	c.mu.Lock()
	c.notice = msg
	c.mu.Unlock()
	c.refresh()
}

// refresh rebuilds the snapshot and asks the window to redraw.
func (c *controller) refresh() {
	devices := c.backend.Devices()
	sort.Slice(devices, func(i, j int) bool { return strings.ToLower(devices[i].Name) < strings.ToLower(devices[j].Name) })
	stats := c.engine.Stats()
	apps := c.router.Apps()

	c.mu.Lock()
	defer c.mu.Unlock()
	s := snapshot{
		Theme:            c.cfg.Theme,
		StartWithWindows: startupEnabled(),
		StartupSupported: startupCommand() != "",
		Version:          version,
		LogPath:          c.logPath,
		ConfigPath:       c.cfgPath,
		Notice:           c.notice,
	}
	names := map[sona.DeviceID]string{}
	namesChanged := false
	for _, d := range devices {
		names[d.ID] = d.Name
		if c.cfg.DeviceNames[string(d.ID)] != d.Name {
			c.cfg.DeviceNames[string(d.ID)] = d.Name
			namesChanged = true
		}
		v := deviceView{ID: string(d.ID), Name: d.Name, Format: describeFormat(d.Format.SampleRate, d.Format.Channels), Default: d.Default, Connected: true}
		for _, ds := range stats.Devices {
			if ds.ID == d.ID {
				v.Copies = ds.Routes
				v.Clipped = ds.ClippedSamples
			}
		}
		if d.Default {
			s.Default = d.Name
		}
		s.Devices = append(s.Devices, v)
	}
	// Devices that routes use but that are unplugged.
	for _, ids := range c.cfg.Routes {
		for _, id := range ids {
			if _, ok := names[sona.DeviceID(id)]; ok || slices.ContainsFunc(s.Devices, func(d deviceView) bool { return d.ID == id }) {
				continue
			}
			name := c.cfg.DeviceNames[id]
			if name == "" {
				name = "Unknown device"
			}
			s.Devices = append(s.Devices, deviceView{ID: id, Name: name})
		}
	}
	for _, a := range apps {
		v := appView{Key: a.Executable, Name: a.Name, Playing: a.Playing, Volume: a.Volume, Muted: a.Muted}
		for _, id := range a.PlayingOn {
			v.PlayingOn = append(v.PlayingOn, names[id])
		}
		for _, id := range a.Route {
			v.Route = append(v.Route, string(id))
		}
		if a.Err != nil {
			v.Err = "Couldn't apply this route: " + a.Err.Error()
		}
		s.Apps = append(s.Apps, v)
	}
	for _, st := range stats.Streams {
		sv := streamView{Name: st.Name}
		for _, r := range st.Routes {
			sv.Routes = append(sv.Routes, routeView{
				Device: string(r.Device), Connected: r.Connected, Buffered: r.BufferedFrames,
				Underruns: r.UnderrunFrames, Overruns: r.OverrunFrames, DriftPPM: r.RateAdjustmentPPM,
			})
		}
		s.Streams = append(s.Streams, sv)
	}
	c.snap = s
	if namesChanged {
		c.saveLocked()
	}
	c.invalidate()
}

// saveLocked persists the config. The caller holds c.mu.
func (c *controller) saveLocked() {
	if err := c.cfg.save(c.cfgPath); err != nil {
		c.log.Warn("saving settings failed", "err", err)
		c.notice = "Couldn't save settings: " + err.Error()
	}
}

func (c *controller) SetRoute(app string, devices []string) {
	c.do(func() {
		ids := make([]sona.DeviceID, len(devices))
		for i, d := range devices {
			ids[i] = sona.DeviceID(d)
		}
		err := c.router.SetRoute(app, ids...)
		// Keep the route even if applying it failed now (for example, the
		// device is unplugged): the router retries, and the card shows
		// the error meanwhile.
		c.mu.Lock()
		c.cfg.Routes = map[string][]string{}
		for exe, r := range c.router.Routes() {
			for _, id := range r {
				c.cfg.Routes[exe] = append(c.cfg.Routes[exe], string(id))
			}
		}
		c.saveLocked()
		c.mu.Unlock()
		if err != nil {
			c.log.Warn("route not applied yet", "app", app, "err", err)
		}
	})
}

func (c *controller) SetVolume(app string, v float32) {
	c.mu.Lock()
	_, queued := c.volumes[app]
	c.volumes[app] = v
	c.mu.Unlock()
	if queued {
		return // the queued job will pick up the latest value
	}
	c.do(func() {
		c.mu.Lock()
		v := c.volumes[app]
		delete(c.volumes, app)
		c.mu.Unlock()
		if err := c.router.SetVolume(app, v); err != nil {
			c.fail("Couldn't change the volume", err)
		}
	})
}

func (c *controller) SetMuted(app string, muted bool) {
	c.do(func() {
		if err := c.router.SetMuted(app, muted); err != nil {
			c.fail("Couldn't change mute", err)
		}
	})
}

func (c *controller) SetTheme(theme string) {
	c.mu.Lock()
	c.cfg.Theme = theme
	c.saveLocked()
	c.mu.Unlock()
	c.refresh()
}

func (c *controller) SetStartWithWindows(on bool) {
	c.do(func() {
		if err := setStartup(on); err != nil {
			c.fail("Couldn't change the startup setting", err)
		}
	})
}

func (c *controller) ResetRoutes() {
	c.do(func() {
		for exe := range c.router.Routes() {
			if err := c.router.SetRoute(exe); err != nil {
				c.log.Warn("route not reset yet", "app", exe, "err", err)
			}
		}
		c.mu.Lock()
		c.cfg.Routes = map[string][]string{}
		c.saveLocked()
		c.mu.Unlock()
	})
}

func (c *controller) DismissNotice() {
	c.mu.Lock()
	c.notice = ""
	c.mu.Unlock()
	c.refresh()
}
