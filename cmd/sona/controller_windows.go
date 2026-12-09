//go:build windows && (amd64 || arm64)

package main

import (
	"errors"
	"fmt"
	"image"
	"log/slog"
	"os"
	"os/exec"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/lupppig/sona"
	"github.com/lupppig/sona/cmd/sona/internal/appicon"
	"github.com/lupppig/sona/cmd/sona/internal/browser"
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
	engine   *sona.Engine
	backend  *wasapi.Backend
	router   *wasapi.Router
	browsers *browser.Server // nil if browsers can't connect
	meters   *wasapi.Meters  // nil if levels can't be read
	log      *slog.Logger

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
	tabVols map[[2]int]float32 // pending tab volume changes, by browser and tab

	iconsMu sync.Mutex
	icons   map[string]image.Image // by executable; nil if it has none
}

// iconSize is the size icons are loaded at: twice their size in the UI, so
// that they stay sharp on displays scaled up to 200%.
const iconSize = 64

// newController starts the engine, devices and router, and listens for
// browser extensions on browserSocket if it isn't empty.
func newController(cfg config, cfgPath, logPath, browserSocket string, log *slog.Logger) (*controller, error) {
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
		tabVols:    map[[2]int]float32{},
		icons:      map[string]image.Image{},
	}
	// Meters are a display nicety; Sona routes without them.
	if c.meters, err = wasapi.NewMeters(); err != nil {
		log.Warn("levels can't be read", "err", err)
	}
	if browserSocket != "" {
		// Browser integration is an extra; Sona works without it.
		if c.browsers, err = browser.Listen(browserSocket, c.refresh, log); err != nil {
			log.Warn("browser extensions can't connect", "err", err)
		}
	}
	if cfg.BrowserIntegration {
		if exe, err := os.Executable(); err == nil && !browserHostRegistered(exe) {
			// Sona moved since integration was turned on.
			if err := registerBrowserHost(exe); err != nil {
				log.Warn("registering with browsers failed", "err", err)
			}
		}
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
	if c.browsers != nil {
		c.browsers.Close()
	}
	if c.meters != nil {
		c.meters.Close()
	}
	c.router.Close()
	c.backend.Close()
	c.engine.Close()
}

// Levels reads the current peak levels of the applications and devices in
// s. It takes about a millisecond, so the UI calls it for each frame.
func (c *controller) Levels(s snapshot) levels {
	var out levels
	if c.meters != nil {
		if lv, err := c.meters.Read(); err == nil {
			out.Apps = make(map[string]float32, len(s.Apps))
			out.Devices = make(map[string]float32, len(s.Devices))
			for _, a := range s.Apps {
				out.Apps[a.Key] = lv.App(a.Key)
			}
			for _, d := range s.Devices {
				out.Devices[d.ID] = lv.Device(sona.DeviceID(d.ID))
			}
		}
	}
	if c.browsers != nil {
		for _, a := range s.Apps {
			b := a.Browser
			if b == nil {
				continue
			}
			tl := c.browsers.TabLevels(b.ID)
			if tl == nil {
				continue
			}
			if out.Tabs == nil {
				out.Tabs = map[string]float32{}
			}
			for _, t := range b.Tabs {
				out.Tabs[tabKey(b.ID, t.ID)] = tl[t.ID]
			}
		}
	}
	return out
}

// icon returns the icon of executable exe, or nil while it loads or if it
// has none. Reading icons touches the disk, so the first request starts a
// load in the background and a later refresh picks the result up; it never
// delays a refresh.
func (c *controller) icon(exe string) image.Image {
	c.iconsMu.Lock()
	defer c.iconsMu.Unlock()
	if img, ok := c.icons[exe]; ok {
		return img
	}
	c.icons[exe] = nil // loading
	go func() {
		img, err := appicon.Load(exe, iconSize)
		if err != nil {
			return // shown as the app's initial
		}
		c.iconsMu.Lock()
		c.icons[exe] = img
		c.iconsMu.Unlock()
	}()
	return nil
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
	apps, _ := c.router.Apps() // Windows' router doesn't fail here

	c.mu.Lock()
	defer c.mu.Unlock()
	s := snapshot{
		Theme:              c.cfg.Theme,
		StartWithWindows:   startupEnabled(),
		StartupSupported:   startupCommand() != "",
		BrowserIntegration: c.cfg.BrowserIntegration,
		BrowserSupported:   c.browsers != nil && startupCommand() != "",
		Version:            version,
		LogPath:            c.logPath,
		ConfigPath:         c.cfgPath,
		Notice:             c.notice,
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
		v := appView{Key: a.ID, Name: a.Name, Icon: c.icon(a.ID), Playing: a.Playing, Volume: a.Volume, Muted: a.Muted}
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
	c.addBrowsers(&s)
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

// addBrowsers attaches each connected browser's tabs to the browser's own
// card, or adds a card for a browser that isn't playing audio itself.
func (c *controller) addBrowsers(s *snapshot) {
	if c.browsers == nil {
		return
	}
	for _, b := range c.browsers.Browsers() {
		bv := &browserView{ID: b.ID, OtherAudible: b.State.OtherAudible}
		for _, t := range b.State.Tabs {
			bv.Tabs = append(bv.Tabs, tabView{
				ID: t.ID, Title: t.Title, Site: t.Site, Volume: float32(t.Volume), Muted: t.Muted,
				Devices: t.Devices, Err: t.Error,
			})
		}
		i := slices.IndexFunc(s.Apps, func(a appView) bool {
			return b.Executable != "" && strings.EqualFold(a.Key, b.Executable)
		})
		if i < 0 {
			key := b.Executable
			if key == "" {
				key = fmt.Sprintf("browser:%d", b.ID)
			}
			s.Apps = append(s.Apps, appView{Key: key, Name: b.State.Browser, Detached: true})
			i = len(s.Apps) - 1
		}
		s.Apps[i].Browser = bv
	}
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

// sendTab sends a command to a browser's extension.
func (c *controller) sendTab(browserID int, cmd browser.Command) {
	if c.browsers == nil {
		return
	}
	if err := c.browsers.Send(browserID, cmd); err != nil {
		c.fail("Couldn't change the tab", err)
	}
}

func (c *controller) SetTabRoute(browserID, tab int, devices []string) {
	c.do(func() { c.sendTab(browserID, browser.Command{Type: browser.RouteTab, TabID: tab, Devices: devices}) })
}

func (c *controller) SetTabVolume(browserID, tab int, v float32) {
	key := [2]int{browserID, tab}
	c.mu.Lock()
	_, queued := c.tabVols[key]
	c.tabVols[key] = v
	c.mu.Unlock()
	if queued {
		return // the queued job will send the latest value
	}
	c.do(func() {
		c.mu.Lock()
		v := c.tabVols[key]
		delete(c.tabVols, key)
		c.mu.Unlock()
		c.sendTab(browserID, browser.Command{Type: browser.SetVolume, TabID: tab, Volume: float64(v)})
	})
}

func (c *controller) SetTabMuted(browserID, tab int, muted bool) {
	c.do(func() { c.sendTab(browserID, browser.Command{Type: browser.SetMuted, TabID: tab, Muted: muted}) })
}

// SetBrowserIntegration registers or unregisters Sona with browsers, so
// that its extension can start Sona's native messaging host.
func (c *controller) SetBrowserIntegration(on bool) {
	c.do(func() {
		var err error
		if on {
			var exe string
			if exe, err = os.Executable(); err == nil {
				err = registerBrowserHost(exe)
			}
		} else {
			err = unregisterBrowserHost()
		}
		if err != nil {
			c.fail("Couldn't change browser integration", err)
			return
		}
		c.mu.Lock()
		c.cfg.BrowserIntegration = on
		c.saveLocked()
		c.mu.Unlock()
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

// OpenLogFolder shows the log in File Explorer, selected.
func (c *controller) OpenLogFolder() {
	if c.logPath == "" {
		c.fail("Sona isn't writing a log", errors.New("its folder couldn't be created"))
		return
	}
	// Explorer reports failure through its exit code even when it opened
	// the window, so only a failure to start it is an error.
	if err := exec.Command("explorer.exe", "/select,", c.logPath).Start(); err != nil {
		c.fail("Couldn't open File Explorer", err)
	}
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
