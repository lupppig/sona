package main

import (
	"image"
	"slices"
)

// snapshot is everything the UI draws, built by the controller from the
// engine and Windows a few times a second. The UI only reads it and calls
// the controller's actions, so it never touches audio APIs on the UI
// goroutine.
type snapshot struct {
	Apps    []appView
	Devices []deviceView
	Streams []streamView // capture streams, for diagnostics
	// Default is the name of the Windows default output device.
	Default string

	Theme            string
	StartWithWindows bool
	StartupSupported bool
	// BrowserIntegration is whether browsers may start Sona to connect
	// its extension; BrowserSupported is false if they can't (Sona can't
	// locate its own executable).
	BrowserIntegration bool
	BrowserSupported   bool
	Version            string
	LogPath            string
	ConfigPath         string
	// Notice is an error to show until dismissed.
	Notice string

	// Levels are live peak levels, read for each frame rather than with
	// the rest of the snapshot.
	Levels levels
}

// levels are peak levels, linear in [0, 1], of applications by key and of
// devices by ID. Nil maps mean levels can't be read: meters stay dark.
// Tabs is keyed by tabKey and holds only the tabs of browsers whose
// extension reports levels; other tabs have no meter.
type levels struct {
	Apps    map[string]float32
	Devices map[string]float32
	Tabs    map[string]float32
}

type appView struct {
	Key     string // executable path
	Name    string
	Icon    image.Image // the executable's icon, or nil
	Playing bool
	Volume  float32
	Muted   bool
	// PlayingOn names the devices the application is playing on.
	PlayingOn []string
	// Route lists the device IDs Sona plays it on; empty means it is left
	// on the Windows default.
	Route []string
	Err   string
	// Browser is set for a browser whose Sona extension is connected.
	Browser *browserView
	// Detached marks a browser known only through its extension: it isn't
	// playing audio itself, so only its tabs can be controlled.
	Detached bool
}

type browserView struct {
	ID   int // the extension's connection, for tab actions
	Tabs []tabView
	// OtherAudible counts tabs playing that the user hasn't routed.
	OtherAudible int
}

// tabView is a browser tab the user routed with the extension.
type tabView struct {
	ID     int
	Title  string
	Site   string
	Volume float32
	Muted  bool
	// Devices names the devices it plays on; empty means the browser
	// plays it normally.
	Devices []string
	Err     string
}

type deviceView struct {
	ID        string
	Name      string
	Format    string
	Default   bool
	Connected bool
	// Copies is how many streams Sona is playing there, and Clipped how
	// many samples it had to clip when mixing them.
	Copies  int
	Clipped uint64
}

type streamView struct {
	Name   string
	Routes []routeView
}

type routeView struct {
	Device    string
	Connected bool
	Buffered  int
	Underruns uint64
	Overruns  uint64
	DriftPPM  float64
}

// actions are what the UI can ask for. Implementations must not block:
// they queue work and report failures through snapshot.Notice.
type actions interface {
	SetRoute(app string, devices []string)
	SetVolume(app string, v float32)
	SetMuted(app string, muted bool)
	// Tab actions apply to tabs routed in the browser; devices are named
	// as Windows names them, which is how the extension matches them.
	SetTabRoute(browser, tab int, devices []string)
	SetTabVolume(browser, tab int, v float32)
	SetTabMuted(browser, tab int, muted bool)
	SetBrowserIntegration(on bool)
	SetTheme(theme string)
	SetStartWithWindows(on bool)
	ResetRoutes()
	// OpenLogFolder shows the log file in File Explorer.
	OpenLogFolder()
	DismissNotice()
}

// toggleDevice returns the route after the user selects or deselects
// device id. The first device in an application's route plays the
// application itself and the others play copies, so selecting appends a
// copy and deselecting the first promotes the next one. Tabs use it with
// device names, where the order doesn't matter.
func toggleDevice(route []string, id string) []string {
	if i := slices.Index(route, id); i >= 0 {
		return slices.Delete(slices.Clone(route), i, i+1)
	}
	return append(slices.Clone(route), id)
}
