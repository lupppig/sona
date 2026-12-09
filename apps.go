package sona

// AppRouter routes other applications' audio, on platforms that allow it:
// it lists the applications that play audio, moves them to output
// devices, and sets their volume and mute. platform/wasapi implements it
// on Windows and platform/android on Android, so a program can manage
// applications the same way on both.
//
// What each platform can do differs, and is documented by its router:
// Windows can also copy an application to more devices, and Android can
// set an application up before it first plays. An operation a platform
// doesn't support returns an error wrapping errors.ErrUnsupported.
type AppRouter interface {
	// Devices returns the output devices applications can be routed to.
	Devices() ([]OutputDevice, error)
	// Apps returns the applications that play audio, or may.
	Apps() ([]App, error)
	// SetRoute routes the application with the given ID to devices: it
	// plays on the first, and platforms that can copy it play it on the
	// rest too. With no devices, the platform chooses again.
	SetRoute(app string, devices ...DeviceID) error
	// SetVolume sets an application's volume as a volume slider shows
	// it, in [0, 1].
	SetVolume(app string, volume float32) error
	// SetMuted mutes or unmutes an application.
	SetMuted(app string, muted bool) error
	// Close stops the router. What remains in effect is platform
	// specific.
	Close() error
}

// App is an application that plays audio, as an AppRouter sees it.
type App struct {
	// ID identifies the application across restarts: its executable's
	// path on Windows, its package name on Android.
	ID string
	// Name is its user-visible name.
	Name string
	// Playing reports whether it is playing now.
	Playing bool
	// PlayingOn lists the devices it plays on now.
	PlayingOn []DeviceID
	// Route is the route the router manages for it, nil if none.
	Route []DeviceID
	// Volume, in [0, 1], and Muted are its current settings.
	Volume float32
	Muted  bool
	// Err is the last error applying its route, or nil.
	Err error
}

// OutputDevice is a device of the platform an AppRouter can route
// applications to (unlike DeviceInfo, an output registered in an Engine).
type OutputDevice struct {
	// ID is stable across reconnects and restarts, so routes keyed by it
	// survive a device going away and coming back.
	ID DeviceID
	// Name is its user-visible name.
	Name string
	// Default reports whether the platform plays new audio there by
	// default, where it has such a device.
	Default bool
}
