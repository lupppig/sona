<img src="docs/logo.png" alt="" width="96" align="right">

# Sona

Sona is an open-source audio routing engine written in Go. The goal is to give
users and developers granular control over audio streams, letting each stream
play on its own set of output devices with independent volume and mute. One
example: Spotify on Bluetooth headphones while the browser plays on the
laptop speakers.

The project has two parts:

- **Sona Engine**: an embeddable Go library (this module) for routing,
  mixing and controlling audio streams.
- **Sona Application**: a desktop app built on the engine (`cmd/sona`,
  Windows). Early, but usable.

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

What does not exist yet: other operating systems, a system tray icon,
and screen-reader support in the app. Moving applications relies on an
undocumented Windows interface. See [docs/PLATFORM_SUPPORT.md](docs/PLATFORM_SUPPORT.md) for
the exact matrix. Windows is the first platform target.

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

## License

MIT. See [LICENSE](LICENSE).
