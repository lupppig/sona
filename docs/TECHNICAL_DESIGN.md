# Sona technical design

Status: Stage 5 (hardening). Sections marked **planned** describe
intended design that has no code yet.

## Goals

1. Route audio from independent sources to independent output devices, each
   with its own volume and mute.
2. Be embeddable: another Go program should be able to add Sona with one
   `go get`, without cgo, global state or owning its audio device.
3. Keep the render path predictable enough for real-time audio callbacks.
4. Report what each platform can actually do rather than promising parity.

## Architecture

```
            control plane (Engine.mu)                    real-time paths
  ┌─────────────────────────────────────────┐
  │ OpenStream / AddOutput / SetOutputs /   │
  │ SetVolume / Close / Subscribe / Stats   │
  └──────────────┬──────────────────────────┘
                 │ publishes immutable route snapshots (atomic.Pointer)
                 ▼
  producer ──Write──▶ Stream ──▶ route queue (SPSC ring) ──▶ Output.Render ──▶ device
                         └─────▶ route queue (SPSC ring) ──▶ Output.Render ──▶ device
```

### Public package `sona`

The engine's control plane and SDK surface. See
[ADR 0001](adr/0001-public-api-in-root-package.md) for why it is the module
root rather than `pkg/sdk`.

- **Stream**: a source of interleaved PCM in a fixed `Format`. It remembers
  the outputs it was asked to play on (its *wants*) even while they are
  disconnected.
- **Output**: a mix destination in a fixed `Format`, pulled with `Render`.
  Applications and platform backends drive outputs the same way.
- **route**: the live connection between a stream and an output. It owns a
  bounded ring and the gain-ramp state. See
  [ADR 0002](adr/0002-pull-rendered-outputs-with-per-route-queues.md).

### `internal/buffer`

`Ring`: lock-free single-producer/single-consumer queue of float32 frames
with a fixed power-of-two capacity. It never allocates after construction.

### `internal/dsp`

Allocation-free sample operations: `MixInto` (accumulate with linear gain
ramp and channel conversion), `Clamp`, `Int16ToFloat32`.

## Concurrency and ownership

| State                               | Written by                       | Read by                   | Mechanism                          |
| ----------------------------------- | -------------------------------- | ------------------------- | ---------------------------------- |
| streams, outputs, wants             | control plane                    | control plane             | `Engine.mu`                        |
| `Stream.live`, `Output.routes`      | control plane (copy-on-write)    | Write / Render            | `atomic.Pointer` to immutable slice |
| ring contents                       | one `Write` at a time (`writeMu`) | one `Render` at a time (`renderMu`) | SPSC atomics                       |
| volume, mute                        | any goroutine                    | Render                    | atomics                            |
| `route.gain` (ramp state)           | Render                           | Render                    | owned by the output's render path  |
| counters                            | Write / Render                   | Stats                     | atomics                            |

Lock order: `Engine.mu` is never acquired while `writeMu` or `renderMu` is
held, and those two are never held together, so there is no ordering cycle.

Buffer ownership: `Write` copies samples into each route's ring before
returning, so callers can reuse their buffer immediately. `Render` writes
only into the caller's slice. Rings that a control-plane change detaches are
not freed explicitly. A `Render` still holding the old snapshot finishes with
them, and the garbage collector reclaims them later. This is why
copy-on-write snapshots are safe here without reference counting.

## Audio behaviour

- **Internal format**: interleaved float32 in [-1, 1]. int16 input is
  converted at the `WriteInt16` boundary.
- **Gain**: effective route gain = stream volume × route volume (0 when
  either is muted), linear, up to `MaxVolume` (4.0, about +12 dB). Changes
  ramp linearly over the next render chunk (at most 256 frames, about 5.3 ms
  at 48 kHz) to avoid zipper noise.
- **Fade-in**: a route starts at gain 0 and fades in on its first audio. The
  same happens after any block that ended in an underrun, so audio resuming
  after a gap does not click in.
- **Clipping**: the mix is hard-clamped to [-1, 1] and NaNs are zeroed.
  Clamped samples are counted per output. A soft limiter is **planned**. Hard
  clipping is audible, and the counter exists so users can see it happening.
- **Channels**: identity, mono→N (duplicate) and N→mono (average) only. Other
  layouts are rejected with `ErrFormatMismatch` because a correct downmix
  needs speaker-position metadata.
- **Sample rate**: a route whose stream and output rates differ gets its own
  resampler on the render side (`dsp.Resampler`: 64-tap Kaiser-windowed
  sinc, 256 linearly interpolated phases, cutoff at 91% of the lower
  Nyquist). Measured by the dsp tests: residual below -98 dB for test tones
  up to 15 kHz, and -84 dB for content above the output Nyquist. It adds
  32 frames of latency and costs roughly 30 µs per 256-frame stereo block on
  the development machine. Same-rate routes bypass it and stay bit-exact.
- **Live streams and drift correction**: a stream opened with
  `TargetLatency` is treated as clocked by its source. Each of its routes:
  1. renders silence until the queue reaches the target (prebuffering,
     not counted as underrun);
  2. on every render chunk, feeds the queue fill into a
     `clock.DriftController` and scales its resampler's ratio by the result;
  3. after an underrun, prebuffers again instead of playing scraps.

  The controller is a critically damped PI loop at 0.25 rad/s (settles in
  about 15–20 s) on a 1 s low-passed fill error. Its output is bounded to
  ±0.2% (3.5 cents), with conditional integration against windup. In
  simulation with jittered 10 ms source blocks it holds the queue within
  one block of the target across -300 to +500 ppm of mismatch with no
  underruns, and its mean correction converges to the true mismatch
  (+200.1 ppm measured for a +200 ppm source). Live routes always use the
  resampler, even at matching rates, so they are not bit-exact.
- **Overrun/underrun**: queues never grow. A write that doesn't fit drops the
  excess frames for that route only. A render with too few queued frames
  plays silence for the rest. Both are counted per route.

## Device lifecycle

`Output.Close` models a device disappearing. The stream keeps the route as a
want, and `Stats` reports it as `Connected: false`. When an output with the
same `DeviceID` is added, wants are re-attached with their volume, mute and
counters preserved. If the returning device has a format the stream can't be
converted to, the route stays disconnected and a warning is logged. This is
the mechanism the Windows backend uses for device removal, keyed by the
stable WASAPI endpoint ID.

The Windows backend adds every device as an output but opens it in
WASAPI only while `Output.Routed` reports a route. An open render stream
keeps the device awake and stops Windows from sleeping. The backend opens
the device as soon as a stream is routed to it, and closes it 3 s after
the last route goes, so brief route changes don't reopen it.

A device that fails is handled like one that left, then retried. Failures
include errors when opening, errors while playing, and 4 s without a
request for audio (some drivers stall rather than report an error). The
first retry is immediate, since a failure is often a format change; after
that the delay doubles from 0.5 s up to 30 s. A device that plays for
10 s counts as recovered. The backend also re-reads the device list every
10 s, so a lost notification delays a change rather than hiding it.

## Performance targets

Targets to validate on reference hardware, not results:

- 128–256 frame blocks at 48 kHz stereo (2.7–5.3 ms per block).
- Zero allocations per block in `Write` and `Render`. **Enforced by tests.**
- Mixing cost well under 10% of the block period for 32 streams.
  `BenchmarkRender` measures this.
- Underruns and overruns are counted, never silent. **Implemented.**
- End-to-end latency measured per route. **Planned**: needs timestamps and
  device latency from backends. `BufferedFrames` currently gives the queue's
  share of it.

Go-specific risk: the garbage collector's stop-the-world pauses are usually
sub-millisecond, but goroutine scheduling and GC assists can delay a callback.
Keeping the hot path allocation-free minimizes GC pressure. Backend threads
will call `runtime.LockOSThread` and register with MMCSS on Windows. If
profiling on real devices shows missed deadlines attributable to Go, the
render loop (ring read + mix) is small enough to move into native code
without changing the API.

## Platform risk assessment

### Windows (first target)

**Capturing one application's audio.** WASAPI supports per-process loopback
via `ActivateAudioInterfaceAsync` with `VIRTUAL_AUDIO_DEVICE_PROCESS_LOOPBACK`
and `AUDIOCLIENT_ACTIVATION_TYPE_PROCESS_LOOPBACK`. It can include or exclude
a process tree, which matters for browsers whose audio runs in a child
process. Microsoft's ApplicationLoopback sample states a requirement of
Windows 10 build 20348 or later. **Implemented** as `wasapi.CaptureProcess`;
see *Process capture* below.

**Rerouting is not capturing.** Process loopback copies an app's audio; the
app keeps playing on its original device. Routing Spotify to headphones by
capture alone therefore plays it twice. The options, each to be validated on
hardware before choosing:

1. *Capture and mute the source session* via its `ISimpleAudioVolume`.
   **Ruled out on hardware**: process loopback taps the stream after
   session volume, so muting the source also silences the capture
   (`TestCaptureProcess` measures 0.0999 before muting and 0.0000 after).
   Windows also persists session mute per application, so a mute Sona
   left behind would outlive Sona.
2. *Per-application default endpoint* through the undocumented
   `IAudioPolicyConfig` interface, the mechanism behind Windows' "App volume
   and device preferences" page. This moves the app's own output, so no
   capture is needed and no latency is added. **Implemented** as
   `wasapi.SetAppOutput`; see *Moving applications* below.
3. *Virtual audio device driver*: the most control, but it requires a signed
   kernel-mode driver. Its development, signing and support cost is out of
   scope for the MVP.

Sona uses option 2 for "send app X to device Y" and capture where it must
process or duplicate audio (one app on two devices, effects, mixing with
SDK streams). `wasapi.Router` exposes both through one routing call; see
*Routing applications* below.

**Clock drift.** A captured stream is clocked by its source device and
rendered on another device's clock. Even nominally identical 48 kHz clocks
drift by tens of ppm, which slowly fills or drains the route queue. Live
streams (see *Live streams and drift correction*) handle this in the engine.
What still needs proving on hardware is that the queue-fill signal is clean
enough with real WASAPI period jitter.

**Device events.** `IMMNotificationClient` reports endpoint
arrival and removal, and render calls fail with `AUDCLNT_E_DEVICE_INVALIDATED`
when a device disappears mid-stream. Both map onto `Output.Close` and
`AddOutput` with the same endpoint ID. **Implemented**: the backend registers
for notifications before its first enumeration, then reconciles its devices
against a fresh enumeration after each burst of notifications (coalesced
over 100 ms) rather than interpreting individual events. A device whose mix
format changed is closed and reopened in the new format.

**Go and COM.** `platform/wasapi` calls COM vtables through the standard
library's `syscall` package, so it adds no dependency and needs no cgo.
Choices that matter:

- **Threading:** every goroutine that touches COM locks its OS thread and
  joins the multithreaded apartment. Each output device is owned by one
  such goroutine for its whole life: open, render loop, close. The render
  thread registers with MMCSS ("Pro Audio").
- **Shared mode:** streams are opened at the device's mix rate and channel
  count as float32, with `AUTOCONVERTPCM` as a fallback, so Windows normally
  converts nothing. The engine's per-route resampler handles streams at
  other rates.
- **Hot-path calls:** per-period calls (`GetCurrentPadding`, `GetBuffer`,
  `ReleaseBuffer`) call `syscall.SyscallN` directly. Their out-parameters
  live in a heap-allocated struct, which keeps them allocation-free (a test
  checks this on hardware). The variadic `comCall` helper is
  `go:uintptrescapes` and allocates, so it is used only for control-plane
  calls.
- **Device loss:** when a device fails with `AUDCLNT_E_DEVICE_INVALIDATED`,
  its render loop ends and its `sona.Output` is closed, which keeps routes
  to it requested. It also triggers a reconcile, which reopens the device
  if it is still present (for example after a format change).
- **COM objects implemented in Go:** the notification client and the
  activation completion handler are Go structs whose first word is a
  vtable of `syscall.NewCallback` functions. The vtable is built once per
  interface because callback slots are never freed. COM's reference count
  is ignored: the Go owner keeps the object registered, and so reachable,
  until Windows can no longer call it. Callbacks find the Go object through
  that registry instead of converting a `uintptr` back to a pointer.
- **Loopback level:** loopback capture of a device with hardware volume
  measured the played level exactly (0.0997 for a 0.1 tone) with the
  endpoint at -3.7 dB. This confirms that loopback taps the mix before
  hardware volume.
- **Real device clocks:** a live stream paced by the system clock settled
  within about 6 s on the USB speaker. It then held its queue with a
  correction within about ±50 ppm and no underruns. A first attempt that
  wrote one block per `time.Ticker` tick lost audio whenever a tick was
  dropped. Producers must pace by elapsed time, not by tick count.

### Process capture

`wasapi.Sessions` lists audio sessions (`IAudioSessionManager2`) on every
active output device, with the owning process ID and executable.
`wasapi.CaptureProcess(engine, pid, opts)` captures that process tree into
a live stream:

- **Activation** is asynchronous (`ActivateAudioInterfaceAsync` on the
  virtual process-loopback device). The client has no mix format, so Sona
  asks for float32 at 48 kHz stereo by default and Windows converts.
- **One thread per capture**, in the MTA and registered with MMCSS. It waits
  on the client's packet event and the process handle together, so it ends
  promptly with `ErrProcessExited` when the application exits. The process
  handle also stops the PID from being reused while the capture holds it.
- **The stream is live** (`DefaultCaptureLatency`, 30 ms), because the
  capture is clocked by the application's device and played on others.
  Windows signals packets only while the application is playing. During
  silence the routes run dry and prebuffer again when audio resumes, which
  shows in the route's underrun count.
- **Lifetime**: the capture owns its stream and closes it when it ends;
  closing the stream from outside ends the capture. Re-capturing an
  application after it restarts (it gets a new PID) is the `Router`'s job,
  keyed by executable.
- **Feedback guard**: capturing Sona's own process is refused, since routing
  that capture back to a device would loop.

### Moving applications

`wasapi.SetAppOutput(pid, device)` sets a process's per-application
default render device for the console and multimedia roles, the way the
settings page does; an empty device clears it.

The interface is undocumented. Sona's knowledge of it comes from
EarTrumpet, an open-source volume mixer: `RoGetActivationFactory` on
`Windows.Media.Internal.AudioPolicyConfig`, with
`SetPersistedDefaultAudioEndpoint` and `GetPersistedDefaultAudioEndpoint` at
vtable slots 25 and 26. Its IID changed in build 21390, so both known IIDs
are tried. Devices are passed as interface paths
(`\\?\SWD#MMDEVAPI#<endpoint ID>#{e6327cad-…}`), not endpoint IDs. Slot 27
clears every application's preference on the system; Sona never calls it.

Behaviour measured on build 22000 (`policy_windows_test.go`):

- **Keyed by executable, persisted.** Setting it through one process sets
  it for every process of that executable, now and after restarts. Sona
  must clear what it set when the user removes a route.
- **Only for processes that have used audio.** Others get `E_INVALIDARG`.
  `Sessions` lists the processes that qualify.
- **Live streams.** Windows does not move a stream that is already open.
  It sends the process `OnDefaultDeviceChanged`, and the application
  decides whether to reopen. Applications that open a specific device
  rather than the default are not affected at all.

### Routing applications

`wasapi.Router` takes routes keyed by executable path: an ordered device
list per application. For a route [A, B, …] it moves the application to A
with `SetAppOutput` and captures it to the rest with `CaptureProcess`. An
empty route clears the per-application default. A route can't be
represented by moving alone, because moving changes where the application
plays, and only one device can be the destination.

The Router reconciles instead of reacting to events. Every poll (1 s) it
lists sessions, groups them by executable (lower-cased, since Windows
paths are case-insensitive) and compares the result with the routes. It
moves applications it hasn't moved yet, starts captures for new processes
and ends captures that are no longer wanted. This is how it follows
restarts, routes set before an application has played, and devices that
come back. Errors are kept per application, reported through `App.Err`,
and retried on the next poll.

The Router ignores Sona's own process. Closing it ends its captures but
leaves moves in place, because they are the user's settings. The desktop
app saves the routes and passes them back to `NewRouter` on the next
start.

### Levels

`wasapi.Meters` reads peak levels through the documented
`IAudioMeterInformation`: per output device (`IMMDevice::Activate`) and per
session (`QueryInterface` on its `IAudioSessionControl`). `Levels.App`
is the highest peak of an executable's sessions, keyed like `App`. It is
built to be polled at display rate:

- **Cached meters.** `Read` only calls `GetPeakValue` on meters it holds
  (well under a millisecond for a few devices and sessions). It
  re-enumerates devices and sessions every second
  (`MeterRescanInterval`), or on the next `Read` after a meter fails, so
  new applications get a level within a second.
- **One COM thread.** A `Meters` owns a goroutine locked to an OS thread in
  the MTA for its whole life. The thread keeps the meters valid and makes
  every call, so callers such as a UI goroutine never touch COM.

### The desktop app

`cmd/sona` is a separate module built with Gio ([ADR 0003](adr/0003-desktop-app-with-gio-in-its-own-module.md)).
It has three layers:

- **UI** (`ui.go`, `theme.go`): platform-neutral. Each frame lays out an
  immutable `snapshot` and reports user input through the `actions`
  interface. It holds only presentation state, such as the page and a
  slider being dragged.
- **Controller** (`controller_windows.go`): owns the engine, the backend
  and the Router. It rebuilds the snapshot every 500 ms and after each
  action. Actions run on one worker goroutine, so the window never waits
  on COM. Volume changes are coalesced while a slider moves.
- **Settings** (`config.go`): JSON in `%APPDATA%\Sona\config.json`, written
  atomically. A damaged file is kept and reported rather than overwritten.
- **Application icons** (`internal/appicon`): extracted from each
  executable with `SHDefExtractIconW` at the size shown, and read with
  `GetIconInfo` and `GetDIBits`. Icon bitmaps carry straight alpha; icons
  without alpha get their transparency from the mask. Extraction reads the
  file, so the UI should cache icons per executable.

### macOS, Android, iOS

Not started. Known constraints that shape the design:

- macOS: per-process capture via Core Audio process taps (macOS 14.2+),
  gated by a user permission prompt.
- Android: `AudioPlaybackCapture` needs MediaProjection consent, and apps can
  opt out of being captured.
- iOS: no capture of other apps' audio. Only SDK streams from apps that
  embed Sona are possible.

See [PLATFORM_SUPPORT.md](PLATFORM_SUPPORT.md) for status.

## Planned components

| Component            | Responsibility                                                     | Stage |
| -------------------- | ------------------------------------------------------------------ | ----- |
| timestamps           | per-buffer capture/presentation times, end-to-end latency          | 3     |
| C ABI (`bindings/c`) | `c-shared` library for non-Go hosts                                | 5     |
