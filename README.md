<img src="docs/logo.png" alt="" width="96" align="right">

# Sona

Sona is an open-source audio routing engine written in Go. The goal is to give
users and developers granular control over audio streams, letting each stream
play on its own set of output devices with independent volume and mute. One
example: Spotify on Bluetooth headphones while the browser plays on the
laptop speakers.

The project has three parts:

- **Sona SDK**: an embeddable Go library (this module). Its engine
  routes, mixes and controls audio streams, and `sona.AppRouter` routes
  other applications, with the same API on Windows (`platform/wasapi`)
  and Android (`platform/android`).
- **Sona Application**: a desktop app built on the SDK (`cmd/sona`,
  Windows). Early, but usable.
- **Sona for Android**: the SDK for Android apps, in Go or, packaged as
  `android/sona`, in Kotlin and Java, with a test app (`android/spike`).
  Early.

## Uses

**Everyday listening on Windows.** No setup beyond installing the app.

- Spotify on Bluetooth headphones while a video or a game plays on the
  laptop speakers.
- One app on two devices at once, such as music on the speakers and in
  your headphones while you move around the house.
- Quieting one loud app, or muting a browser tab, without touching the
  rest.
- Keeping calls and voice chat in a headset while everything else plays
  out loud.

**Streaming and recording.** Send a game to the stream's output while
voice chat stays in your headphones only. Sona can also capture an
app's audio as a stream to route or mix.

**Phones, for people comfortable with Developer options.** On Android
13 and later:

- Music on a Bluetooth speaker, with navigation, videos or games staying
  on the phone.
- A volume for each app.
- Apps playing at once instead of pausing each other: a podcast with a
  game, or music with navigation.

Android lets only system apps do this. Sona gets the permission through
a helper that is started over `adb`, so it suits developers and power
users. It isn't yet ready for people who have never turned on Developer
options; see [Status](#status).

**Developers.** The SDK is a dependency-free Go library with uses of
its own:

- **Your own audio app**, with routing, mixing, per-stream volume and
  device handling done for you: a DJ or practice tool, a soundboard, a
  media player that sends different streams to different rooms.
- **Controlling other apps' audio** through one Go API, `sona.AppRouter`,
  on Windows and Android. Examples are a smart-home or kiosk controller,
  an accessibility tool that keeps speech in one earbud and media on a
  speaker, or a launcher that sets up audio per game.
- **Test rigs:** routing and setting the volume of apps on real phones
  over `adb` from Go tests, for QA of audio apps.

**Dedicated devices.** Android tablets, car head units and kiosks set up
once by someone technical, such as navigation on one speaker and music on
another, or a spare phone driving several speakers.

## Status

Early development (Stage 5 of 5: hardening). What works today:

- The engine: streams, routing to multiple outputs, per-stream and
  per-route volume and mute with click-free ramps, sample-rate conversion,
  clock-drift correction for live sources, mixing with clip protection,
  device removal and reconnection, events and diagnostics.
- Embedding the engine in your own program, driving outputs from your own
  audio callback.

- Playing to Windows output devices through WASAPI (`platform/wasapi`),
  verified on Windows 11 hardware, and following devices as they are
  plugged in and removed.
- Listing which applications are playing audio on Windows, moving an
  application's audio to another device, and capturing it (WASAPI process
  loopback) into a stream that can be routed like any other, for example
  to several devices at once. `examples/winroute` does all three from the
  command line.
- A desktop app for Windows, with a per-user installer (`make app`
  builds `bin/sona.exe`). It shows the applications playing audio as a
  routing grid, with their icons, live levels, volume and mute: the first
  device an app is patched into plays the app itself, any further ones
  play copies. Routes are remembered. It also shows the output devices
  with their levels, and has light and dark themes and an option to
  start at sign-in.
- Routing single browser tabs, with a browser extension for Brave, Chrome
  and Edge (`browser/chromium`). Browsers play all tabs as one app, so the
  extension separates them; the app shows and controls routed tabs.
  Verified in Brave.
- On Android 13 and later: moving an app to another output (speaker,
  earpiece, wired, Bluetooth), setting its volume and mute, setting apps
  up before they play, and letting apps play at once instead of pausing
  each other. Android allows this only to system apps, so Sona's helper
  runs as Android's shell user, started over `adb` from a computer after
  each reboot. Verified on one phone (Android 14); per-app volume hasn't
  been confirmed by ear yet.

What does not exist yet: macOS and iOS, copying an Android app to
several devices, starting the Android helper without a computer, a
system tray icon, and screen-reader support in the app. Moving
applications relies on an undocumented Windows interface and on hidden
Android APIs. See [docs/PLATFORM_SUPPORT.md](docs/PLATFORM_SUPPORT.md)
for the exact matrix.

## Quick look

```go
engine, _ := sona.New(sona.Config{})
defer engine.Close()

format := sona.Format{SampleRate: 48000, Channels: 2}
speakers, _ := engine.AddOutput(sona.OutputConfig{ID: "speakers", Format: format})

music, _ := engine.OpenStream(sona.StreamConfig{Name: "music", Format: format})
_ = music.SetOutputs("speakers")
_ = music.SetVolume(0.8)

_ = music.Write(pcm)   // producer side
speakers.Render(out)   // inside your audio device callback
```

Routing other applications looks the same on every platform:

```go
var router sona.AppRouter
router, _ = wasapi.NewRouter(engine, wasapi.RouterOptions{}) // Windows
router, _ = android.NewRouter(android.Options{Dir: filesDir}) // Android

apps, _ := router.Apps()
devices, _ := router.Devices()
_ = router.SetRoute(apps[0].ID, devices[0].ID)
_ = router.SetVolume(apps[0].ID, 0.5)
```

On Android the same router runs in Go apps built with Gio's `gogio`, in
Kotlin and Java apps through `Sona.router(context)`, and on a computer
driving a phone over `adb` (`android.Options{ADB: …}`).
See [docs/SDK_GUIDE.md](docs/SDK_GUIDE.md) for full integration details.

To hear the routing model without any hardware integration, run:

```sh
make example   # writes .demo/speakers.wav and .demo/headphones.wav
```

## Documentation

- [SDK guide](docs/SDK_GUIDE.md): integrating Sona into your program
- [Technical design](docs/TECHNICAL_DESIGN.md): architecture, concurrency,
  audio behaviour, platform risks
- [Platform support](docs/PLATFORM_SUPPORT.md)
- [Development](DEVELOPMENT.md): building, testing, contribution rules
- [Architecture decision records](docs/adr/)
- [Per-tab browser routing](docs/BROWSER_TAB_ROUTING.md) and the
  [browser extension](browser/chromium/README.md)
- [Android](docs/adr/0007-one-go-api-for-routing-apps.md), how apps and
  computers [reach its helper](docs/adr/0008-go-apps-and-computers-reach-the-helper.md),
  and its [test app](android/spike/README.md)

## License

MIT. See [LICENSE](LICENSE).
