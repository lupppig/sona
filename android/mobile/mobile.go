// Package mobile is the gomobile binding of platform/android, for Kotlin
// and Java apps: gomobile bind turns it into the classes of
// io.github.lupppig.sona.mobile, which the android/sona library ships.
// gomobile binds only simple types, so lists are wrapped in Devices and
// Apps, and a route is a single device ID, "" for none.
//
// Go programs use platform/android directly.
package mobile

import (
	"github.com/lupppig/sona"
	"github.com/lupppig/sona/platform/android"
)

// Router is android.Router. Its methods block for up to a few seconds:
// call them off the main thread.
type Router struct {
	r *android.Router
}

// NewRouter returns a Router keeping its settings in dir, for the app
// with package pkg.
func NewRouter(dir, pkg string) (*Router, error) {
	r, err := android.NewRouter(android.Options{Dir: dir, Package: pkg})
	if err != nil {
		return nil, err
	}
	return &Router{r: r}, nil
}

// HelperCommand returns the adb shell command that starts the helper of
// the app with package pkg.
func HelperCommand(pkg string) string { return android.HelperCommand(pkg) }

// HelperStarted records the helper's port and token and sends it the
// settings kept in dir. The library's receiver calls it.
func HelperStarted(dir, pkg string, port int, token string) error {
	r, err := android.NewRouter(android.Options{Dir: dir, Package: pkg})
	if err != nil {
		return err
	}
	defer r.Close()
	return r.HelperStarted(port, token)
}

// HelperRunning reports whether the helper is running and answering.
func (r *Router) HelperRunning() bool { return r.r.HelperRunning() }

// Device is an output apps can be routed to.
type Device struct {
	ID   string
	Name string
}

// Devices is a list of devices.
type Devices struct{ list []Device }

func (d *Devices) Len() int          { return len(d.list) }
func (d *Devices) Get(i int) *Device { c := d.list[i]; return &c }

// Devices returns the outputs apps can be routed to, connected now.
func (r *Router) Devices() (*Devices, error) {
	devices, err := r.r.Devices()
	if err != nil {
		return nil, err
	}
	out := &Devices{}
	for _, d := range devices {
		out.list = append(out.list, Device{ID: string(d.ID), Name: d.Name})
	}
	return out, nil
}

// App is an app that plays audio, or may.
type App struct {
	// ID is its package name.
	ID      string
	Name    string
	Playing bool
	// PlayingOn is the device it plays on now, "" if not playing or not
	// known.
	PlayingOn string
	// Route is the device it is set to play on, "" for Android's choice.
	Route  string
	Volume float32
	Muted  bool
}

// Apps is a list of apps.
type Apps struct{ list []App }

func (a *Apps) Len() int       { return len(a.list) }
func (a *Apps) Get(i int) *App { c := a.list[i]; return &c }

// Apps returns the apps playing now, then the apps likely to play.
func (r *Router) Apps() (*Apps, error) {
	apps, err := r.r.Apps()
	if err != nil {
		return nil, err
	}
	out := &Apps{}
	for _, a := range apps {
		m := App{ID: a.ID, Name: a.Name, Playing: a.Playing, Volume: a.Volume, Muted: a.Muted}
		if len(a.PlayingOn) > 0 {
			m.PlayingOn = string(a.PlayingOn[0])
		}
		if len(a.Route) > 0 {
			m.Route = string(a.Route[0])
		}
		out.list = append(out.list, m)
	}
	return out, nil
}

// SetRoute plays the app on device, or where Android sends it for "".
func (r *Router) SetRoute(app, device string) error {
	if device == "" {
		return r.r.SetRoute(app)
	}
	return r.r.SetRoute(app, sona.DeviceID(device))
}

// SetVolume sets an app's volume, a slider's position in [0, 1].
func (r *Router) SetVolume(app string, volume float32) error { return r.r.SetVolume(app, volume) }

// SetMuted mutes or unmutes an app.
func (r *Router) SetMuted(app string, muted bool) error { return r.r.SetMuted(app, muted) }

// Reset gives an app back to Android.
func (r *Router) Reset(app string) error { return r.r.Reset(app) }

// PlayTogether reports whether apps play together.
func (r *Router) PlayTogether() bool { return r.r.PlayTogether() }

// SetPlayTogether sets whether apps play together, rather than pausing
// each other.
func (r *Router) SetPlayTogether(on bool) error { return r.r.SetPlayTogether(on) }

// Listener hears about changes.
type Listener interface {
	// Changed is called, on a background thread, after outputs connect or
	// disconnect, an app starts or stops playing, or the helper starts or
	// stops.
	Changed()
}

// Subscription is a Listener's registration.
type Subscription struct{ stop func() }

// Stop stops the listener's calls.
func (s *Subscription) Stop() { s.stop() }

// Listen calls l on each change until the subscription is stopped.
func (r *Router) Listen(l Listener) *Subscription {
	ch, stop := r.r.Subscribe()
	go func() {
		for range ch {
			l.Changed()
		}
	}()
	return &Subscription{stop: stop}
}

// Close stops the Router's listeners. Settings stay in effect.
func (r *Router) Close() error { return r.r.Close() }
