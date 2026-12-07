# Development

## Requirements

- Go 1.22 or newer. The module declares `go 1.22` so projects embedding Sona
  aren't forced onto a newer toolchain; don't use newer language or library
  features without raising it deliberately.
- No C toolchain. The engine is pure Go. Platform backends that need cgo will
  be isolated behind build tags so the core stays `CGO_ENABLED=0`-buildable.

## Common tasks

| Command        | What it does                                                         |
| -------------- | -------------------------------------------------------------------- |
| `make check`   | gofmt check, `go vet`, tests with `-race`, cross-compile all targets |
| `make test`    | tests without the race detector                                      |
| `make bench`   | benchmarks with allocation counts                                    |
| `make example` | renders the offline-mix demo into `.demo/`                           |

Run `make check` before pushing.

## Layout

```
.                    public SDK: package sona (Engine, Stream, Output)
internal/buffer      SPSC ring buffer used for every route queue
internal/dsp         allocation-free mixing, gain ramps, clamping, resampling
internal/clock       drift controller for queues between clock domains
platform/wasapi      Windows backend via WASAPI (pure Go COM): output devices,
                     device events, session discovery, process capture
scripts/             development helpers (wintest.sh)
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
Windows remembers the setting for `wasapi.test.exe`.

`TestHotPlug` is interactive and needs `SONA_HW_HOTPLUG=1`: unplug an
output device while it runs and plug it back in. On native Windows, run `go test` in `platform/wasapi` with
`SONA_HW_TEST=1` set.

## Benchmarks

Benchmark numbers depend heavily on the machine. Don't quote them as targets
without the CPU, OS and Go version alongside. `BenchmarkRender` pauses the
timer around writes, which adds overhead to its per-op times.
