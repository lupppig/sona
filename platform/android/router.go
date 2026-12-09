package android

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lupppig/sona"
)

var _ sona.AppRouter = (*Router)(nil)

// Options configures a Router.
type Options struct {
	// Dir is a directory private to the app, where the Router keeps its
	// settings: the app's files directory (Context.getFilesDir, or Gio's
	// app.DataDir) or a folder in it. Required.
	Dir string
	// Package is the package of the app whose helper to use. In an app,
	// empty means the app's own. With ADB it is required.
	Package string
	// ADB, if set, reaches the helper on a phone from this computer,
	// through adb, instead of from the app on the phone. The Router's
	// settings are then this computer's: whichever router changes a
	// setting last sets them all.
	ADB *ADB
	// Logger receives routing messages. Nil discards them.
	Logger *slog.Logger
}

// Router routes Android apps through Sona's helper. It implements
// sona.AppRouter:
//
//   - Devices lists the outputs apps can be routed to. A device's ID is
//     its type and address, which stay the same when it reconnects, where
//     Android's own device IDs change.
//   - Apps lists the apps playing now, then apps likely to play: media
//     players, apps in the audio, video and game categories, apps seen
//     playing before and apps with settings. An app's ID is its package
//     name.
//   - SetRoute, SetVolume and SetMuted are saved, and applied by the
//     helper to every player the app creates, now or when it next plays.
//     A route has one device: Android Sona can't copy an app to more.
//     Volume is a slider's position; players get its square, so half way
//     sounds about half as loud (-12 dB).
//
// Settings changed while the helper isn't running are saved and applied
// when it starts. Methods that talk to the helper block for up to a few
// seconds. A Router is safe for concurrent use.
type Router struct {
	dir string
	pkg string
	t   transport
	log *slog.Logger

	mu       sync.Mutex
	settings settings
	pushMu   sync.Mutex // keeps pushes in the order changes were made
	closed   bool
	stops    []chan struct{}
}

// NewRouter returns a Router keeping its settings in opts.Dir. It doesn't
// need the helper to be running.
func NewRouter(opts Options) (*Router, error) {
	if opts.Dir == "" {
		return nil, fmt.Errorf("%w: android: Options.Dir is required", sona.ErrInvalidConfig)
	}
	if err := os.MkdirAll(opts.Dir, 0o700); err != nil {
		return nil, err
	}
	log := opts.Logger
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	pkg := opts.Package
	var t transport
	if opts.ADB != nil {
		if pkg == "" {
			return nil, fmt.Errorf("%w: android: Options.Package is required with ADB", sona.ErrInvalidConfig)
		}
		t = opts.ADB.transport(pkg)
	} else {
		if pkg == "" {
			var err error
			if pkg, err = ownPackage(); err != nil {
				return nil, err
			}
		}
		t = onPhone{pkg}
	}
	r := &Router{dir: opts.Dir, pkg: pkg, t: t, log: log}
	s, err := loadSettings(opts.Dir)
	if err != nil {
		return nil, err
	}
	r.settings = s
	return r, nil
}

// HelperRunning reports whether the helper is running and answering.
func (r *Router) HelperRunning() bool {
	return call(r.t, map[string]any{"cmd": "hello"}, nil) == nil
}

// HelperCommand returns the adb shell command that starts the helper of
// the Router's app; see the package function HelperCommand.
func (r *Router) HelperCommand() string { return HelperCommand(r.pkg) }

type output struct {
	Type    int    `json:"type"`
	Address string `json:"address"`
	Name    string `json:"name"`
	ID      int    `json:"id"`
}

// DeviceID returns the sona.DeviceID of the Android output with the given
// AudioDeviceInfo type and address.
func DeviceID(typ int, address string) sona.DeviceID {
	return sona.DeviceID(strconv.Itoa(typ) + ":" + address)
}

// parseDeviceID returns the type and address of id.
func parseDeviceID(id sona.DeviceID) (typ int, address string, err error) {
	t, a, ok := strings.Cut(string(id), ":")
	if typ, err = strconv.Atoi(t); !ok || err != nil {
		return 0, "", fmt.Errorf("%w: %q is not an Android device ID", sona.ErrUnknownDevice, id)
	}
	return typ, a, nil
}

func (r *Router) outputs() ([]output, error) {
	var reply struct {
		Outputs []output `json:"outputs"`
	}
	err := call(r.t, map[string]any{"cmd": "outputs"}, &reply)
	return reply.Outputs, err
}

// Devices returns the outputs apps can be routed to, connected now.
func (r *Router) Devices() ([]sona.OutputDevice, error) {
	outs, err := r.outputs()
	if err != nil {
		return nil, err
	}
	devices := make([]sona.OutputDevice, len(outs))
	for i, o := range outs {
		devices[i] = sona.OutputDevice{ID: DeviceID(o.Type, o.Address), Name: o.Name}
	}
	return devices, nil
}

// playerStarted is AudioPlaybackConfiguration.PLAYER_STATE_STARTED.
const playerStarted = 2

// Apps returns the apps playing now, in the order Android lists their
// players, then the apps likely to play, by name. It needs the helper,
// which alone can see which app each player belongs to.
func (r *Router) Apps() ([]sona.App, error) {
	var apps struct {
		Apps []struct {
			Package string `json:"package"`
			Label   string `json:"label"`
			UID     int    `json:"uid"`
			Likely  bool   `json:"likely"`
		} `json:"apps"`
	}
	if err := call(r.t, map[string]any{"cmd": "apps"}, &apps); err != nil {
		return nil, err
	}
	var players struct {
		Players []struct {
			UID      int `json:"uid"`
			State    int `json:"state"`
			DeviceID int `json:"deviceId"`
		} `json:"players"`
	}
	if err := call(r.t, map[string]any{"cmd": "players"}, &players); err != nil {
		return nil, err
	}
	outs, err := r.outputs()
	if err != nil {
		return nil, err
	}
	onDevice := make(map[int]sona.DeviceID, len(outs))
	for _, o := range outs {
		onDevice[o.ID] = DeviceID(o.Type, o.Address)
	}

	byUID := make(map[int]int) // to the app's index in apps.Apps
	for i, a := range apps.Apps {
		if a.Package != r.self() {
			byUID[a.UID] = i
		}
	}
	// Apps sharing a UID are listed under the first.
	var playing []int
	playingOn := make(map[int][]sona.DeviceID)
	for _, p := range players.Players {
		i, ok := byUID[p.UID]
		if !ok || p.State != playerStarted {
			continue
		}
		if _, seen := playingOn[i]; !seen {
			playing = append(playing, i)
		}
		if id, ok := onDevice[p.DeviceID]; ok && !slices.Contains(playingOn[i], id) {
			playingOn[i] = append(playingOn[i], id)
		} else if !ok && playingOn[i] == nil {
			playingOn[i] = []sona.DeviceID{}
		}
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	app := func(i int) sona.App {
		a := apps.Apps[i]
		s := r.settings.app(a.Package)
		out := sona.App{ID: a.Package, Name: a.Label, Volume: s.Volume, Muted: s.Muted}
		if s.Output != "" {
			out.Route = []sona.DeviceID{s.Output}
		}
		if on, ok := playingOn[i]; ok {
			out.Playing = true
			out.PlayingOn = on
		}
		return out
	}
	var list []sona.App
	newlySeen := false
	for _, i := range playing {
		list = append(list, app(i))
		if pkg := apps.Apps[i].Package; !slices.Contains(r.settings.Seen, pkg) {
			r.settings.Seen = append(r.settings.Seen, pkg)
			newlySeen = true
		}
	}
	var others []sona.App
	for i, a := range apps.Apps {
		if _, isPlaying := playingOn[i]; isPlaying || a.Package == r.self() {
			continue
		}
		if _, has := r.settings.Apps[a.Package]; a.Likely || has || slices.Contains(r.settings.Seen, a.Package) {
			others = append(others, app(i))
		}
	}
	sort.SliceStable(others, func(i, j int) bool { return strings.ToLower(others[i].Name) < strings.ToLower(others[j].Name) })
	if newlySeen {
		if err := r.settings.save(r.dir); err != nil {
			r.log.Warn("saving the apps seen playing failed", "err", err)
		}
	}
	return append(list, others...), nil
}

// SetRoute plays the app with the given package on device, or where
// Android sends it with no device. Android can't copy an app, so more
// than one device returns an error wrapping errors.ErrUnsupported.
func (r *Router) SetRoute(pkg string, devices ...sona.DeviceID) error {
	if len(devices) > 1 {
		return fmt.Errorf("android: playing an app on %d devices at once: %w", len(devices), errors.ErrUnsupported)
	}
	var device sona.DeviceID
	if len(devices) == 1 {
		if _, _, err := parseDeviceID(devices[0]); err != nil {
			return err
		}
		device = devices[0]
	}
	return r.update(pkg, func(s *appSettings) { s.Output = device })
}

// SetVolume sets an app's volume, a slider's position in [0, 1].
func (r *Router) SetVolume(pkg string, volume float32) error {
	if !(volume >= 0 && volume <= 1) {
		return fmt.Errorf("%w: volume %v is outside [0, 1]", sona.ErrInvalidConfig, volume)
	}
	return r.update(pkg, func(s *appSettings) { s.Volume = volume })
}

// SetMuted mutes or unmutes an app, keeping its volume.
func (r *Router) SetMuted(pkg string, muted bool) error {
	return r.update(pkg, func(s *appSettings) { s.Muted = muted })
}

// Reset gives an app back to Android: its own output, full volume,
// unmuted.
func (r *Router) Reset(pkg string) error {
	return r.update(pkg, func(s *appSettings) { *s = defaultApp })
}

// PlayTogether reports whether apps play together; see SetPlayTogether.
func (r *Router) PlayTogether() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.settings.PlayTogether
}

// SetPlayTogether sets whether apps play together. Android pauses an app
// when another starts playing, which is wrong when they play on different
// devices. With this on, media apps keep playing; calls, ringtones,
// alarms and the assistant still pause them until they end.
func (r *Router) SetPlayTogether(on bool) error {
	r.mu.Lock()
	r.settings.PlayTogether = on
	err := r.settings.save(r.dir)
	r.mu.Unlock()
	if err != nil {
		return err
	}
	return r.push()
}

func (r *Router) update(pkg string, change func(*appSettings)) error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return sona.ErrClosed
	}
	s := r.settings.app(pkg)
	change(&s)
	r.settings.set(pkg, s)
	err := r.settings.save(r.dir)
	r.mu.Unlock()
	if err != nil {
		return err
	}
	return r.push()
}

// push sends the settings to the helper, by UID. Without the helper it
// does nothing: they are sent when it starts.
func (r *Router) push() error {
	r.pushMu.Lock()
	defer r.pushMu.Unlock()
	var apps struct {
		Apps []struct {
			Package string `json:"package"`
			UID     int    `json:"uid"`
		} `json:"apps"`
	}
	err := call(r.t, map[string]any{"cmd": "apps"}, &apps)
	if errors.Is(err, ErrHelperNotRunning) {
		return nil
	}
	if err != nil {
		return err
	}
	uids := make(map[string]int, len(apps.Apps))
	for _, a := range apps.Apps {
		uids[a.Package] = a.UID
	}
	r.mu.Lock()
	req := applyRequest(r.settings, uids)
	r.mu.Unlock()
	if err := call(r.t, req, nil); err != nil {
		return err
	}
	r.log.Info("settings sent to the helper", "apps", len(req["apps"].([]map[string]any)))
	return nil
}

// applyRequest is the helper's apply request for s, with packages
// resolved to UIDs. Apps not installed are left out.
func applyRequest(s settings, uids map[string]int) map[string]any {
	pkgs := make([]string, 0, len(s.Apps))
	for pkg := range s.Apps {
		pkgs = append(pkgs, pkg)
	}
	sort.Strings(pkgs)
	apps := []map[string]any{}
	for _, pkg := range pkgs {
		a := s.Apps[pkg]
		uid, ok := uids[pkg]
		if !ok || a == defaultApp {
			continue
		}
		entry := map[string]any{"uid": uid, "gain": gain(a)}
		if a.Output != "" {
			if typ, addr, err := parseDeviceID(a.Output); err == nil {
				entry["output"] = map[string]any{"type": typ, "address": addr}
			}
		}
		apps = append(apps, entry)
	}
	return map[string]any{"cmd": "apply", "apps": apps, "playTogether": s.PlayTogether}
}

// gain is what an app's players are set to: the square of its volume
// slider's position, or 0 when muted.
func gain(a appSettings) float64 {
	if a.Muted {
		return 0
	}
	return float64(a.Volume) * float64(a.Volume)
}

// self is the package Apps leaves out: the app itself, which isn't one
// to route. From a computer, every app is listed.
func (r *Router) self() string {
	if _, ok := r.t.(adbTransport); ok {
		return ""
	}
	return r.pkg
}

// Subscribe returns a channel that receives a value after outputs
// connect or disconnect, an app starts or stops playing, or the helper
// starts or stops, and a function that stops it. Changes that come
// faster than they are received are merged.
//
// While subscribed, the Router sends its settings to the helper each
// time it connects to one, such as after the helper is started again.
// A helper also applies the last settings it was sent when it starts.
func (r *Router) Subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	stop := make(chan struct{})
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		close(ch)
		return ch, func() {}
	}
	r.stops = append(r.stops, stop)
	r.mu.Unlock()
	go func() {
		changed := func() {
			select {
			case ch <- struct{}{}:
			default:
			}
		}
		connected := func() {
			if err := r.push(); err != nil {
				r.log.Warn("sending the settings to the helper failed", "err", err)
			}
			changed()
		}
		watch(r.t, time.Second, stop, connected, changed)
		close(ch)
	}()
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			r.mu.Lock()
			if i := slices.Index(r.stops, stop); i >= 0 {
				r.stops = slices.Delete(r.stops, i, i+1)
				close(stop)
			}
			r.mu.Unlock()
		})
	}
}

// Close stops the Router's subscriptions. Settings stay saved and in
// effect while the helper runs.
func (r *Router) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.closed {
		r.closed = true
		for _, stop := range r.stops {
			close(stop)
		}
		r.stops = nil
	}
	return nil
}

// --- Saved settings --------------------------------------------------

const settingsFile = "settings.json"

type appSettings struct {
	Output sona.DeviceID `json:"output,omitempty"`
	Volume float32       `json:"volume"`
	Muted  bool          `json:"muted,omitempty"`
}

var defaultApp = appSettings{Volume: 1}

type settings struct {
	Apps         map[string]appSettings `json:"apps"`
	PlayTogether bool                   `json:"playTogether,omitempty"`
	// Seen are the apps seen playing, listed by Apps from then on.
	Seen []string `json:"seen,omitempty"`
}

func (s *settings) app(pkg string) appSettings {
	if a, ok := s.Apps[pkg]; ok {
		return a
	}
	return defaultApp
}

func (s *settings) set(pkg string, a appSettings) {
	if a == defaultApp {
		delete(s.Apps, pkg)
		return
	}
	s.Apps[pkg] = a
}

func loadSettings(dir string) (settings, error) {
	s := settings{Apps: map[string]appSettings{}}
	b, err := os.ReadFile(filepath.Join(dir, settingsFile))
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return s, fmt.Errorf("android: reading settings: %w", err)
	}
	if s.Apps == nil {
		s.Apps = map[string]appSettings{}
	}
	for pkg, a := range s.Apps {
		a.Volume = min(max(a.Volume, 0), 1)
		s.Apps[pkg] = a
	}
	return s, nil
}

func (s settings) save(dir string) error {
	b, err := json.MarshalIndent(s, "", "\t")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dir, settingsFile), b)
}
