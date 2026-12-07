# Development

## Requirements

- Go 1.22 or newer. The module declares `go 1.22` so projects embedding Sona
  aren't forced onto a newer toolchain; don't use newer language or library
  features without raising it deliberately.
- The desktop app (`cmd/sona`) is a separate module that needs Go 1.24
  or newer, because Gio does. Its `replace` directive points at the
  engine in this repository, so engine changes are picked up directly.
  See ADR 0003.
- No C toolchain. The engine is pure Go. Platform backends that need cgo will
  be isolated behind build tags so the core stays `CGO_ENABLED=0`-buildable.

## Common tasks

| Command               | What it does                                                                    |
| --------------------- | ------------------------------------------------------------------------------- |
| `make check`          | gofmt check, `go vet`, tests with `-race`, cross-compile all targets, app tests |
| `make test`           | tests without the race detector                                                 |
| `make bench`          | benchmarks with allocation counts                                               |
| `make example`        | renders the offline-mix demo into `.demo/`                                      |
| `make app`            | builds the desktop app into `bin/sona.exe`                                      |
| `make app-test`       | vets the app for Windows and runs its UI tests                                  |
| `make wintest`        | engine hardware tests on the Windows host (from WSL)                            |
| `make winapptest`     | app tests on the Windows host (from WSL)                                        |
| `make dist`           | release executables for amd64 and arm64, with checksums, into `dist/`           |
| `make logo`           | redraws `docs/logo.png` from the logo's definition                              |
| `make extension-test` | syntax-checks the extension and runs its tests (Node 22+)                       |
| `make extension`      | copies the browser extension to a Windows folder to load unpacked (from WSL)    |
| `make dev-install`    | builds the app, replaces and restarts the dev copy, copies the extension (WSL)  |

The app's visual design, its palette, type and components, is described
in [docs/DESIGN.md](docs/DESIGN.md).

Run `make check` before pushing. Releases are described in
[docs/RELEASING.md](docs/RELEASING.md).

## Layout

```
.                    public SDK: package sona (Engine, Stream, Output)
internal/buffer      SPSC ring buffer used for every route queue
internal/dsp         allocation-free mixing, gain ramps, clamping, resampling
internal/clock       drift controller for queues between clock domains
platform/wasapi      Windows backend via WASAPI (pure Go COM): output devices,
                     device events, session discovery, process capture,
                     app volume and mute, peak meters, the application Router
cmd/sona             the desktop app (own module, Gio): UI, controller, settings
cmd/sona/internal    the logo, drawn in code, and the Windows icon and version
                     resource generator that make app runs (genres, winres);
                     applications' icons read from their executables (appicon);
                     the embedded IBM Plex fonts (fonts)
packaging/windows    the MSI installer's definition (built with wixl)
browser/chromium     browser extension for routing tabs (JavaScript; see its README)
scripts/             development helpers (wintest.sh, release-notes.sh)
examples/offline-mix hardware-free walkthrough rendering to WAV files
examples/winroute    Windows CLI: list apps and devices, move or capture an app
docs/                design notes, platform status, SDK guide, ADRs
```

Packages are added when there is code for them, not ahead of time.
`docs/TECHNICAL_DESIGN.md` describes where planned components (rerouting,
other platform backends, timestamps) will live.

## Rules for the render path

Anything reachable from `Output.Render`, plus `Stream.Write`, must:

- not allocate (enforced by `TestRealtimePathsDoNotAllocate` and the
  per-package `...DoesNotAllocate` tests),
- not take `Engine.mu` or block on anything a control-plane call holds,
- not log, do I/O or call into code with unknown latency.

If you add to these paths, extend the allocation tests to cover the new code.

## Tests and hardware

Unit and integration tests use synthetic signals and pull outputs directly,
so they are deterministic and need no audio devices. They do not prove that a
platform backend works. A backend is only described as supported in
`docs/PLATFORM_SUPPORT.md` after it has been exercised on real hardware, and
that document records what was tested.

### Windows hardware tests from WSL

`platform/wasapi` has tests that use real audio devices. They are skipped
unless `SONA_HW_TEST` is set. Under WSL on a Windows machine, run them with:

```sh
make wintest   # or: scripts/wintest.sh ./platform/wasapi -test.v
```

The script cross-compiles the test binary into
`%LOCALAPPDATA%\sona-dev` (override with `SONA_WIN_DIR`) and runs it on the
Windows host. The playback test briefly plays a quiet 1 kHz tone on the
default output device. The live-stream test plays about 20 seconds of
silence. The session and capture tests start the test binary a second
time as a separate process (`SONA_TONE_HELPER`) that plays a quiet tone
for the test to discover and capture. One capture test mutes that
process's session in the Windows volume mixer and unmutes it afterwards;
Windows remembers the setting for `wasapi.test.exe`. The device meter test plays
a quiet tone on the first output with nothing playing on it.

Tests that check a tone has left a device listen to everything that
device plays. They use an off-note frequency so music elsewhere doesn't
interfere, and skip, saying why, if other audio on the default device is
still loud there. For a full run, pause other playback first.

`TestHotPlug` is interactive and needs `SONA_HW_HOTPLUG=1`: unplug an
output device while it runs and plug it back in.

`TestRouter` routes the helper process through `Router`: moves it, copies
it to a second device, follows it across a restart and clears the route.
It needs at least two output devices.

### The desktop app's tests

The UI tests in `cmd/sona` run on any OS without a window. They lay out
a snapshot, find controls through Gio's semantic tree and click them with
synthetic pointer and keyboard input. On Windows, run them with

```sh
make winapptest   # or: scripts/wintest.sh ./cmd/sona -test.v
```

This adds `TestControllerPersistsRoutes`, which saves a route for an
executable that isn't running and leaves Windows' settings unchanged. It
also adds `TestRenderPages`, which renders every page in both themes
offscreen. Set `SONA_UI_SNAPSHOTS` to a Windows directory to keep the
PNGs for review.

On native Windows, run `go test` in `platform/wasapi` with
`SONA_HW_TEST=1` set.

## Benchmarks

Benchmark numbers depend heavily on the machine. Don't quote them as targets
without the CPU, OS and Go version alongside. `BenchmarkRender` pauses the
timer around writes, which adds overhead to its per-op times.
