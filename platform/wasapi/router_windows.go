//go:build windows && (amd64 || arm64)

package wasapi

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/lupppig/sona"
)

// DefaultPollInterval is how often a Router checks for applications
// starting, stopping and restarting when RouterOptions.PollInterval is zero.
const DefaultPollInterval = time.Second

// RouterOptions configures a Router.
type RouterOptions struct {
	// Logger receives routing messages. Nil discards them.
	Logger *slog.Logger
	// PollInterval is how often audio sessions are re-read. Zero means
	// DefaultPollInterval.
	PollInterval time.Duration
	// Routes are routes to restore, keyed by executable path, as returned
	// by Router.Routes. They are applied when each application has audio.
	Routes map[string][]sona.DeviceID
}

// App is an application with audio sessions, as a Router sees it.
type App struct {
	// Executable is the full path of the application's executable. Windows
	// keys per-application settings by it, so the Router does too.
	Executable string
	// Name is the application's display name, see AppName.
	Name string
	// ProcessIDs are the processes of the application that have audio
	// sessions.
	ProcessIDs []uint32
	// Playing reports whether any of its sessions is active.
	Playing bool
	// Volume and Muted are its settings in the Windows volume mixer (of its
	// first session, if they differ).
	Volume float32
	Muted  bool
	// PlayingOn lists the devices it has active sessions on.
	PlayingOn []sona.DeviceID
	// Route is the routing Sona manages for it, nil if none. See
	// Router.SetRoute.
	Route []sona.DeviceID
	// Err is the last error applying its route, or nil.
	Err error
}

// Router routes applications to output devices with the two mechanisms
// Windows allows. For a route [A, B, C], the application is moved to A
// with SetAppOutput, and CaptureProcess plays a copy on B and C through
// the engine. A one-device route therefore adds no latency, and the
// capture is used only for the extra devices.
//
// The Router reconciles every poll: it applies routes to applications as
// they appear, captures new processes of a routed application (for
// example after it restarts), and releases captures of processes that
// have gone. It leaves applications without a route alone, including
// per-application devices a user chose in Windows Settings.
//
// Output devices are not the Router's concern: run a Backend on the same
// engine so the captured copies are played.
type Router struct {
	engine   *sona.Engine
	log      *slog.Logger
	interval time.Duration

	refreshMu sync.Mutex // serializes refresh, which makes slow COM calls

	mu       sync.Mutex
	closed   bool
	routes   map[string][]sona.DeviceID // key: lower-case executable
	applied  map[string]sona.DeviceID   // primary device last set, "" for cleared
	errs     map[string]error
	captures map[uint32]*routerCapture
	apps     []App

	stop chan struct{}
	done chan struct{}
}

type routerCapture struct {
	key     string // executable of the captured process
	capture *Capture
}

// NewRouter starts routing applications in engine. It returns once the
// first poll is done, so Apps is populated.
func NewRouter(engine *sona.Engine, opts RouterOptions) (*Router, error) {
	if opts.PollInterval == 0 {
		opts.PollInterval = DefaultPollInterval
	}
	log := opts.Logger
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	r := &Router{
		engine:   engine,
		log:      log,
		interval: opts.PollInterval,
		routes:   make(map[string][]sona.DeviceID),
		applied:  make(map[string]sona.DeviceID),
		errs:     make(map[string]error),
		captures: make(map[uint32]*routerCapture),
		stop:     make(chan struct{}),
		done:     make(chan struct{}),
	}
	for exe, devices := range opts.Routes {
		if len(devices) > 0 {
			r.routes[appKey(exe)] = slices.Clone(devices)
		}
	}
	if err := r.refresh(); err != nil {
		return nil, err
	}
	go r.poll()
	return r, nil
}

func appKey(executable string) string { return strings.ToLower(executable) }

// Apps returns the applications with audio sessions, sorted by name, as of
// the last poll or change.
func (r *Router) Apps() []App {
	r.mu.Lock()
	defer r.mu.Unlock()
	apps := make([]App, len(r.apps))
	for i, a := range r.apps {
		a.ProcessIDs = slices.Clone(a.ProcessIDs)
		a.PlayingOn = slices.Clone(a.PlayingOn)
		a.Route = slices.Clone(a.Route)
		apps[i] = a
	}
	return apps
}

// Routes returns the routes the Router manages, keyed by executable, for
// saving and passing back in RouterOptions.Routes.
func (r *Router) Routes() map[string][]sona.DeviceID {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string][]sona.DeviceID, len(r.routes))
	for k, v := range r.routes {
		out[k] = slices.Clone(v)
	}
	return out
}

// SetRoute routes the application with the given executable to devices:
// the first plays its own audio, the rest play a captured copy. With no
// devices the application is returned to the Windows default device and
// the Router stops managing it.
//
// The route is applied before SetRoute returns if the application has
// audio sessions, and otherwise when it does. The returned error is the
// result of applying it now.
func (r *Router) SetRoute(executable string, devices ...sona.DeviceID) error {
	key := appKey(executable)
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return sona.ErrClosed
	}
	if len(devices) == 0 {
		// A route restored from RouterOptions may have been applied by an
		// earlier Router; make sure the setting is cleared once the
		// application runs, even if this Router never applied it.
		if old, ok := r.routes[key]; ok {
			if _, applied := r.applied[key]; !applied {
				r.applied[key] = old[0]
			}
		}
		delete(r.routes, key)
	} else {
		r.routes[key] = slices.Clone(devices)
	}
	r.mu.Unlock()
	if err := r.refresh(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.errs[key]
}

// SetVolume sets an application's volume in the Windows volume mixer,
// linear in [0, 1]. It applies to the application's own audio and, since
// capture follows it, to its copies.
func (r *Router) SetVolume(executable string, v float32) error {
	return r.eachProcess(executable, func(pid uint32) error { return SetProcessVolume(pid, v) })
}

// SetMuted mutes or unmutes an application in the Windows volume mixer,
// including its copies.
func (r *Router) SetMuted(executable string, muted bool) error {
	return r.eachProcess(executable, func(pid uint32) error { return SetProcessMuted(pid, muted) })
}

func (r *Router) eachProcess(executable string, fn func(pid uint32) error) error {
	key := appKey(executable)
	var pids []uint32
	r.mu.Lock()
	for _, a := range r.apps {
		if appKey(a.Executable) == key {
			pids = a.ProcessIDs
		}
	}
	r.mu.Unlock()
	if len(pids) == 0 {
		return fmt.Errorf("wasapi: %s has no audio sessions", executable)
	}
	var errs []error
	for _, pid := range pids {
		errs = append(errs, fn(pid))
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	return r.refresh()
}

// Close stops the Router and its captures. It does not undo routes:
// per-application devices stay set in Windows, and are restored by a new
// Router given the same routes. Use SetRoute with no devices to undo one.
func (r *Router) Close() error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	r.closed = true
	r.mu.Unlock()
	close(r.stop)
	<-r.done

	r.refreshMu.Lock()
	defer r.refreshMu.Unlock()
	r.mu.Lock()
	captures := r.captures
	r.captures = nil
	r.mu.Unlock()
	for _, c := range captures {
		c.capture.Close()
	}
	return nil
}

func (r *Router) poll() {
	defer close(r.done)
	t := time.NewTicker(r.interval)
	defer t.Stop()
	for {
		select {
		case <-r.stop:
			return
		case <-t.C:
		}
		if err := r.refresh(); err != nil && !errors.Is(err, sona.ErrClosed) {
			r.log.Warn("reading audio sessions failed", "err", err)
		}
	}
}

// refresh re-reads sessions, reconciles routes and captures with them, and
// publishes the new App list.
func (r *Router) refresh() error {
	r.refreshMu.Lock()
	defer r.refreshMu.Unlock()
	sessions, err := Sessions()
	if err != nil {
		return err
	}
	apps := groupSessions(sessions)

	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return sona.ErrClosed
	}
	routes := make(map[string][]sona.DeviceID, len(r.routes))
	for k, v := range r.routes {
		routes[k] = v
	}
	r.mu.Unlock()

	// Applying routes makes COM calls and starts captures, so it runs
	// without r.mu; refreshMu keeps refreshes from interleaving.
	errs := make(map[string]error)
	wantCapture := make(map[uint32]string)
	for i := range apps {
		a := &apps[i]
		key := appKey(a.Executable)
		route, managed := routes[key]
		a.Route = route
		var primary sona.DeviceID
		if managed {
			primary = route[0]
			for _, pid := range a.ProcessIDs {
				if len(route) > 1 {
					wantCapture[pid] = key
				}
			}
		}
		r.mu.Lock()
		applied, wasApplied := r.applied[key]
		r.mu.Unlock()
		if managed && (!wasApplied || applied != primary) || !managed && wasApplied {
			err := SetAppOutput(a.ProcessIDs[0], primary)
			r.mu.Lock()
			switch {
			case err != nil:
				errs[key] = err
				if prev := r.errs[key]; prev == nil || prev.Error() != err.Error() {
					r.log.Warn("routing application failed", "app", a.Name, "device", primary, "err", err)
				}
			case managed:
				r.applied[key] = primary
				r.log.Info("application moved", "app", a.Name, "device", primary)
			default:
				delete(r.applied, key)
				r.log.Info("application returned to the default device", "app", a.Name)
			}
			r.mu.Unlock()
		}
	}
	// Routes of applications that aren't running stay pending; clearing a
	// route for one that isn't running can't be applied until it runs, so
	// its applied state is kept until then.

	if err := r.reconcileCaptures(wantCapture, routes, errs); err != nil {
		return err
	}
	for i := range apps {
		apps[i].Err = errs[appKey(apps[i].Executable)]
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.errs = errs
	r.apps = apps
	return nil
}

// reconcileCaptures starts captures for processes in want, points every
// capture at its route's extra devices, and closes the rest.
func (r *Router) reconcileCaptures(want map[uint32]string, routes map[string][]sona.DeviceID, errs map[string]error) error {
	r.mu.Lock()
	current := r.captures
	r.mu.Unlock()
	if current == nil {
		return sona.ErrClosed
	}
	next := make(map[uint32]*routerCapture, len(want))
	for pid, c := range current {
		select {
		case <-c.capture.Done():
			continue // the process exited or the stream was closed
		default:
		}
		if key, ok := want[pid]; ok && key == c.key {
			next[pid] = c
			continue
		}
		c.capture.Close()
		r.log.Info("stopped copying application", "pid", pid)
	}
	for pid, key := range want {
		c := next[pid]
		if c == nil {
			cap, err := CaptureProcess(r.engine, pid, CaptureOptions{Logger: r.log})
			if err != nil {
				errs[key] = errors.Join(errs[key], err)
				continue
			}
			c = &routerCapture{key: key, capture: cap}
			next[pid] = c
			r.log.Info("copying application", "stream", cap.Stream().Name(), "pid", pid)
		}
		if extra := routes[key][1:]; !slices.Equal(c.capture.Stream().Outputs(), extra) {
			if err := c.capture.Stream().SetOutputs(extra...); err != nil {
				errs[key] = errors.Join(errs[key], err)
			}
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.captures == nil {
		// Closed meanwhile; Close waits for refreshMu, so it hasn't
		// released these yet.
		for _, c := range next {
			c.capture.Close()
		}
		return sona.ErrClosed
	}
	r.captures = next
	return nil
}

// groupSessions turns sessions into applications keyed by executable,
// leaving out this process and sessions whose executable is unknown.
func groupSessions(sessions []Session) []App {
	self := uint32(os.Getpid())
	byKey := make(map[string]*App)
	var order []string
	for _, s := range sessions {
		if s.ProcessID == self || s.Executable == "" {
			continue
		}
		key := appKey(s.Executable)
		a := byKey[key]
		if a == nil {
			a = &App{Executable: s.Executable, Name: AppName(s.Executable), Volume: s.Volume, Muted: s.Muted}
			byKey[key] = a
			order = append(order, key)
		}
		if !slices.Contains(a.ProcessIDs, s.ProcessID) {
			a.ProcessIDs = append(a.ProcessIDs, s.ProcessID)
		}
		if s.Active {
			a.Playing = true
			if !slices.Contains(a.PlayingOn, s.Device) {
				a.PlayingOn = append(a.PlayingOn, s.Device)
			}
		}
	}
	apps := make([]App, 0, len(order))
	for _, k := range order {
		apps = append(apps, *byKey[k])
	}
	sort.SliceStable(apps, func(i, j int) bool { return strings.ToLower(apps[i].Name) < strings.ToLower(apps[j].Name) })
	return apps
}
