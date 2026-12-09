# Changelog

Notable changes to Sona, the engine module (`github.com/lupppig/sona`) and
the desktop app (`cmd/sona`), which are released together. The format
follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and
versions follow [Semantic Versioning](https://semver.org/). Before 1.0.0
the public API may change between minor versions.

## [Unreleased]

### Engine

- `sona.AppRouter`, one API for routing other applications on every
  platform that allows it, with the shared `sona.App` and
  `sona.OutputDevice` types.

### Android

- `platform/android`: routes Android apps to outputs and sets their
  volume and mute, through a helper running as Android's shell user
  (Android 13+). Settings are saved, can be set before an app plays, and
  apply to every player it creates; apps can play together instead of
  pausing each other.
- `android/sona`: the same router for Kotlin and Java apps, through
  gomobile, with the helper built in. `android/spike` is a test app
  with a Quick Settings tile. Verified on one phone so far.
- Go apps built with Gio's `gogio` use `platform/android` directly:
  importing it puts the helper (`sona-helper.jar`) in the APK.
- `android.ADB` drives an app's helper on a phone from a computer, over
  `adb`; `ADB.StartHelper` starts it.
- The helper publishes its port in the system property
  `debug.sona.<package>` and serves only its app, `adb` and root, so apps
  need no receiver. It reapplies its last settings when it starts and
  replaces an older helper for the same app.

### Changed

- `wasapi.Router` implements `sona.AppRouter`. `Apps` returns
  `[]sona.App` and an error, and an application's executable path is now
  its `ID`; `wasapi.App` and its `ProcessIDs` are gone. New `Devices`
  lists output devices.

## [0.1.0] - 2026-12-07

First release. Windows only.

### Desktop app

- A patch-bay design (docs/DESIGN.md): a routing grid of apps and
  devices, channel strips for outputs, live LED meters, each app's own
  icon, and IBM Plex type, in light and dark.
- Lists the applications playing audio, with volume and mute for each.
- Routes an application to one or more output devices by patching it in
  the grid. The first device plays the application itself; further
  devices play copies. With more devices than fit, the grid scrolls
  sideways.
- Remembers routes and reapplies them when an application or Sona
  restarts.
- Shows output devices, whether they are connected, what plays on them and
  their level; diagnostics show each copy's queue, underruns and clock
  drift, and can be copied for a bug report.
- Light and dark themes, following Windows by default, and an option to
  start at sign-in.
- An icon, and version information that names the app "Sona" in Windows.
- Shows browser tabs routed with Sona's browser extension under their
  browser, with their own devices, level, volume and mute, and whether
  the extension is connected (Settings > Browser tabs).
- A per-user MSI installer, with a Start menu entry; uninstalling removes
  Sona's registrations with Windows.

### Browser extension (`browser/chromium`)

- Routes a browser tab to one or more output devices, with volume and
  mute, in Brave, Chrome and Edge. Routes are remembered per site and
  applied again from the popup or with Alt+Shift+S.

### Engine

- Streams routed to any number of outputs, with per-stream and per-route
  volume and mute, click-free gain ramps, mixing with clip counting, and
  per-route sample-rate and mono/stereo conversion.
- Live streams with prebuffering and clock-drift correction.
- Routes survive an output being removed and come back when it returns.
- Events and statistics for streams, routes and devices.
- No allocations or locks on the render path; no dependencies outside the
  standard library.

### Windows backend (`platform/wasapi`)

- Plays the engine's outputs on WASAPI devices, opening a device only
  while something is routed to it.
- Follows devices being plugged in, removed or changing format. Devices
  that fail or stop responding are retried with backoff.
- Lists application audio sessions, sets their volume and mute, moves an
  application to another device (undocumented interface), and captures an
  application's audio with process loopback.
- `Router` combines moving and capturing into one route per application
  and follows applications across restarts.
- `Meters` reads peak levels of output devices and applications, cheaply
  enough to poll at display rate.

### Known limitations

- Windows 10 build 20348 or later, or Windows 11. Verified on Windows 11
  amd64 only; arm64 builds but is untested, and setting an application's
  volume is not supported there.
- Routing a browser tab needs the extension, loaded unpacked for now, and
  one click on the tab per browser session. It has been verified in
  Brave; Chrome and Edge are untested.
- The app is not readable by screen readers and has no tray icon.
- Copies stop when Sona exits; moves persist in Windows.
- Release executables are not code-signed.

[Unreleased]: https://github.com/lupppig/sona/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/lupppig/sona/releases/tag/v0.1.0
