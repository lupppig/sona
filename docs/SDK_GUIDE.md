# Sona SDK guide

This guide is for developers adding Sona to an existing Go program. For
design background see [TECHNICAL_DESIGN.md](TECHNICAL_DESIGN.md).

```sh
go get github.com/lupppig/sona
```

Sona needs Go 1.22+, has no dependencies outside the standard library and
does not use cgo.

## Concepts

| Type      | What it is                                                                 |
| --------- | -------------------------------------------------------------------------- |
| `Engine`  | Owns streams, outputs and routes. Create with `sona.New`, release with `Close`. |
| `Stream`  | Audio you produce. You `Write` PCM into it.                                |
| `Output`  | A mix destination. You (or a platform backend) `Render` from it.           |
| route     | A stream playing on an output, with its own volume, mute and queue.        |
| `Format`  | Sample rate and channel count of interleaved float32 PCM.                  |

## Integrating with an audio stack you already have

Sona does not need to open audio devices itself. If your program already has
an audio callback (PortAudio, miniaudio, oto, a native render thread), add an
output for it and call `Render` from that callback:

```go
engine, err := sona.New(sona.Config{Logger: slog.Default()})
if err != nil {
	return err
}
defer engine.Close()

format := sona.Format{SampleRate: 48000, Channels: 2}
main, err := engine.AddOutput(sona.OutputConfig{ID: "main", Name: "Main mix", Format: format})
if err != nil {
	return err
}

// In your existing device callback, where out is the device's interleaved
// float32 buffer:
func onAudio(out []float32) {
	main.Render(out)
}
```

If your device wants int16, render into a preallocated float32 buffer and
convert it in the callback. Don't allocate a new buffer per callback.

Each part of your program that makes sound opens its own stream:

```go
music, err := engine.OpenStream(sona.StreamConfig{Name: "music", Format: format})
if err != nil {
	return err
}
defer music.Close()

if err := music.SetOutputs("main"); err != nil {
	return err
}

// Producer goroutine:
for block := range decodedBlocks {
	if err := music.Write(block); err != nil { // or WriteInt16
		return err
	}
}
```

Sending the same stream to several outputs is one call:
`music.SetOutputs("main", "headphones")`. Each route has independent volume
and mute: `music.SetRouteVolume("headphones", 0.6)`.

## Pacing producers

`Write` never blocks. Each route holds at most `BufferFrames` frames
(default 2048, about 43 ms at 48 kHz). Audio beyond that is dropped and
counted as an overrun. Producers that generate audio faster than real time
(file decoders, synthesizers) must pace themselves, for example by writing
one block per device period, or by checking `RouteStats.BufferedFrames`
from `engine.Stats()` and waiting while the queue is more than about half
full.

### Live sources

A microphone, a captured device or a network receiver is paced by its own
clock, and that clock never runs at exactly the output device's rate.
Open such streams with a target latency:

```go
mic, err := engine.OpenStream(sona.StreamConfig{
	Name:          "microphone",
	Format:        sona.Format{SampleRate: 48000, Channels: 1},
	TargetLatency: 20 * time.Millisecond,
})
```

Each route then waits until 20 ms of audio is queued before playing. It
continuously adjusts its playback rate by a few hundred ppm at most to
stay there, and it re-buffers after a dropout. `RouteStats.RateAdjustmentPPM`
shows the correction being applied. Choose a target larger than the
source's delivery interval plus its jitter. Don't set `TargetLatency` for
producers you pace yourself: the engine would treat your pacing as clock
drift.

The queue size trades latency for tolerance of producer jitter. Set it per
engine (`Config.BufferFrames`) or per stream (`StreamConfig.BufferFrames`).

## Formats

- Internally everything is interleaved float32 in [-1, 1].
  `WriteInt16` converts 16-bit PCM for you.
- A stream can be routed to an output with the same channel count, from mono
  to any channel count, or from any channel count down to mono.
- Any stream sample rate can be routed to any output sample rate. Routes
  that need conversion resample with high quality, at the cost of 32 frames
  of extra latency and some CPU. Opening the stream at the device's rate
  avoids both.

## Volume, mute and clicks

`SetVolume` and `SetRouteVolume` take linear gain in [0, 4]. They multiply,
and mute on either the stream or the route silences the route. Every change
is ramped over the next render block (at most 256 frames), so you can call
these from UI handlers without causing clicks. The mixed output is clamped
to [-1, 1]. `DeviceStats.ClippedSamples` tells you if that is happening.

## Device changes

Call `Output.Close()` when a device goes away. Streams keep their request to
play there. When you `AddOutput` again with the same `DeviceID`, routes come
back with their volume and mute settings. Use a stable identifier for the ID
(for example the OS endpoint ID), not an index.

## Windows: devices and other applications

If you don't have an audio stack, `platform/wasapi` drives the engine's
outputs on Windows. It adds every active output device, using its endpoint
ID as the `DeviceID`, and follows devices as they come and go:

```go
backend, err := wasapi.Start(engine, wasapi.Options{Logger: slog.Default()})
if err != nil {
	return err
}
defer backend.Close()
```

It can also capture another application's audio into a stream. `Sessions`
lists the applications playing audio, and `CaptureProcess` captures one by
process ID, including its child processes:

```go
c, err := wasapi.CaptureProcess(engine, pid, wasapi.CaptureOptions{})
if err != nil {
	return err
}
defer c.Close()
err = c.Stream().SetOutputs(headphonesID)
```

The capture ends by itself when the application exits (`c.Done()`,
`c.Err()` is `wasapi.ErrProcessExited`) and closes its stream. A capture is
a copy: the application keeps playing on its own device, and muting it
there mutes the capture too.

To move an application instead of copying it, set its per-application
default device:

```go
err := wasapi.SetAppOutput(pid, headphonesID) // "" sends it back to the default
```

Windows applies this to every process of the application's executable and
remembers it after Sona exits, so clear it when the user removes the
route. It relies on an undocumented Windows interface. See
`docs/PLATFORM_SUPPORT.md` for what was verified.

`SetProcessVolume` and `SetProcessMuted` change an application's level in
the Windows volume mixer. Windows remembers them for the application.

Most programs want `Router`, which does all of this per application
rather than per process. A route is an ordered list of devices: the
application moves to the first, and is captured and copied to the
others. The Router follows the application across restarts and applies
a route when it next plays:

```go
router, err := wasapi.NewRouter(engine, wasapi.RouterOptions{Routes: saved})
if err != nil {
	return err
}
defer router.Close()

apps, _ := router.Apps() // it doesn't fail on Windows
for _, app := range apps {
	fmt.Println(app.Name, app.ID, app.Playing, app.Route, app.Err) // ID: the executable's path
}
err = router.SetRoute(`C:\Program Files\Spotify\Spotify.exe`, headphonesID, speakersID)
saved = router.Routes() // persist these yourself
```

`SetRoute` with no devices sends the application back to the Windows
default. `Close` ends the copies but leaves moves in place.

## Routing other applications on any platform

`wasapi.Router` and `android.Router` both implement `sona.AppRouter`, so
a program can route other applications the same way on Windows and
Android:

```go
func show(router sona.AppRouter) error {
	devices, err := router.Devices()
	if err != nil {
		return err
	}
	apps, err := router.Apps()
	if err != nil {
		return err
	}
	for _, a := range apps {
		fmt.Println(a.ID, a.Name, a.Playing, a.PlayingOn, a.Route, a.Volume, a.Muted)
	}
	return router.SetRoute(apps[0].ID, devices[0].ID)
}
```

An app's `ID` is its executable's path on Windows and its package name
on Android. `Volume` is what a volume slider shows, in [0, 1]. What a
platform can't do returns an error wrapping `errors.ErrUnsupported`.
Android can't play an app on two devices at once, for example.

## Android: other apps' output and volume

`platform/android` routes Android apps (Android 13 or later). Android
lets only system apps do this, so Sona works through a helper that is
built into your APK and runs as Android's shell user, which holds the
permissions it needs. The helper is started over `adb`, again after
every reboot. `HelperCommand` returns the command to run in `adb shell`.

The router is plain Go: it finds the helper through a system property
and talks to it over a loopback socket. It runs in three places:

- **A Go app built with Gio's `gogio`.** Importing `platform/android`
  puts the helper in your APK: `gogio` packs the jars it finds in
  imported packages, and the package carries `sona-helper.jar`.
- **A Kotlin or Java app**, through the `android/sona` library below.
- **A computer**, driving an app's helper on a phone connected over
  `adb`, with `Options.ADB`.

In an app, it keeps its settings in a directory you give it, the app's
files directory (`app.DataDir()` in Gio), and finds its own package:

```go
router, err := android.NewRouter(android.Options{Dir: filepath.Join(dataDir, "sona")})
if err != nil {
	return err
}
defer router.Close()

if !router.HelperRunning() {
	fmt.Println("Run in adb shell:", router.HelperCommand())
}
hecate := android.DeviceID(8, "92:76:4E:52:FF:C7") // TYPE_BLUETOOTH_A2DP and its address
err = router.SetRoute("com.spotify.music", hecate)
err = router.SetVolume("com.spotify.music", 0.5) // about -12 dB
err = router.SetMuted("com.google.android.youtube", true)
err = router.SetPlayTogether(true)
```

- **Apps** lists the apps playing now, then those likely to play: media
  players, music, video and game apps, and apps seen playing before. You
  can set them up before they play.
- **Settings are saved** by package, and devices by type and address,
  which stay the same when a Bluetooth device reconnects. They are sent
  to the helper whenever they change and whenever it starts, so you
  don't save them yourself. The helper applies them to every player an
  app creates, including new ones for the next track or an ad.
- **If an output disconnects,** the app plays where Android sends it until
  the output comes back. Android turns Bluetooth audio off when wired
  earphones connect; the helper turns it back on when a route needs it.
- **Apps play together:** Android pauses an app when another starts. With
  `SetPlayTogether(true)`, media apps keep playing, and calls, alarms and
  the assistant still interrupt them.
- `Subscribe` returns a channel that receives a value when outputs or
  playback change, or the helper starts or stops.

Without the helper, `Apps` and `Devices` return `ErrHelperNotRunning`.
Settings changed then are saved, and sent when it starts while you are
subscribed. The helper also keeps the last settings it was sent, and
applies them itself when it starts again. Methods that talk to the
helper block for up to a few seconds.

A Go app built with `gogio` needs Android 13 (`-minsdk 33` is the
honest setting) and nothing else; the `INTERNET` permission `gogio`
adds for the `net` package is the one the router needs:

```sh
gogio -target android -minsdk 33 -appid com.example.app .
```

### From a computer

`Options.ADB` drives the helper of an app installed on a phone connected
over `adb`, through a forwarded port. The app has to include the helper
(either way above); it need not be running. Settings are kept on the
computer, in `Dir`:

```go
phone := &android.ADB{Serial: "R58M…"} // Path "" uses adb on the PATH
if err := phone.StartHelper("com.example.app"); err != nil {
	return err
}
router, err := android.NewRouter(android.Options{Dir: dir, Package: "com.example.app", ADB: phone})
```

From a computer, `Apps` lists the app itself too. The app's router and
the computer's each send their whole state: whichever changes a setting
last replaces the other's.

### In a Kotlin or Java app

The `android/sona` library packages the same Go router through gomobile,
together with the helper. Add it to your Gradle build as modules for now; it isn't
published to a repository yet. Building it needs Go and the Android NDK:

```kotlin
// settings.gradle.kts
include(":sona", ":hidden-stubs")
project(":sona").projectDir = file("path/to/sona/android/sona")
project(":hidden-stubs").projectDir = file("path/to/sona/android/hidden-stubs")

// app/build.gradle.kts
dependencies { implementation(project(":sona")) }
```

```kotlin
val router = Sona.router(context)   // io.github.lupppig.sona.mobile.Router
if (!router.helperRunning()) show("Run in adb shell: ${Sona.helperCommand(context)}")
val apps = router.apps()            // apps.len(), apps.get(i)
router.setRoute("com.spotify.music", "8:92:76:4E:52:FF:C7")
router.setVolume("com.spotify.music", 0.5f)
val subscription = router.listen(object : Listener {
    override fun changed() = runOnUiThread { refresh() }
})
```

Call the router off the main thread. gomobile binds only simple types,
so lists come wrapped (`len`, `get`) and a route is one device ID, `""`
for Android's choice.

The library adds only the `INTERNET` permission (the helper listens on a
loopback port). Its R8 rules keep the helper and the Go binding when
your release build is shrunk. It carries
the Go runtime, about 3 MB per ABI. `android/spike` is a complete
example app, with a Quick Settings tile. See
[ADR 0006](adr/0006-android-through-a-shell-user-helper.md) for how the
helper works and its limits, and
[ADR 0007](adr/0007-one-go-api-for-routing-apps.md) for why the router is
Go, and [ADR 0008](adr/0008-go-apps-and-computers-reach-the-helper.md)
for how it finds the helper.

## Events and diagnostics

```go
events, stop := engine.Subscribe(64)
defer stop()
go func() {
	for ev := range events {
		log.Printf("%v stream=%d device=%q", ev.Kind, ev.Stream, ev.Device)
	}
}()
```

Events report topology changes (streams opened or closed, devices added or
removed, routes changed). The engine never waits for a subscriber. If your
channel is full, the event is dropped and counted in
`Stats().EventsDropped`.

`engine.Stats()` returns per-stream, per-route and per-device counters:
frames written and rendered, overruns, underruns, queued frames and clipped
samples. It is safe to poll from a UI or a metrics exporter.

## Concurrency guarantees

- Every method is safe to call from any goroutine.
- `Write` and `Render` don't allocate and don't wait on control-plane calls
  (`SetOutputs`, `AddOutput`, `Stats`, ...). `Render` is suitable for a
  real-time callback.
- Concurrent `Write` calls on one stream are serialized. Concurrent `Render`
  calls on one output are serialized, but call it from one callback only.
- `Write` copies your samples before returning, so you can reuse the buffer.
  `Render` only writes into the slice you pass.

## Shutdown

`Stream.Close`, `Output.Close` and `Engine.Close` are idempotent. After
`Engine.Close`:

- `Write` and the control methods return `ErrClosed`.
- `Render` fills buffers with silence, so a device callback that is still
  running stays safe.
- Event channels are closed.

Stop your device before or after closing the engine, whichever is
convenient.

## Errors

Errors wrap sentinel values. Test them with `errors.Is`:
`ErrClosed`, `ErrInvalidConfig`, `ErrUnknownDevice`, `ErrDeviceExists`,
`ErrNotRouted`, `ErrFormatMismatch`, `ErrBufferLength`.

## Using Sona from other languages

Kotlin and Java apps on Android can use the app router through the
gomobile binding above. Otherwise not available yet: a C ABI
(`go build -buildmode=c-shared`) is planned, which Swift, Kotlin/JNI,
C++ and others can call. The pull-based `Render` model is designed to
map directly onto a C callback signature.

## API stability

Sona is pre-1.0. The API may change between minor versions while the
platform backends are being built, and changes will be listed in release
notes.
