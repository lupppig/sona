# Platform support

Statuses: **Supported** (implemented and tested on real hardware),
**Partially supported**, **Implemented, not verified** (code and automated
tests exist, but the behaviour has not been exercised on real hardware),
**Unsupported** (the platform does not allow it), **Not yet implemented**.

Last updated during Stage 3. The Windows backend (`platform/wasapi`) plays
to output devices, follows device changes, lists application audio
sessions, moves applications to other devices and captures individual
applications.

## Engine (all platforms)

The engine is pure Go and cross-compiles for Windows, macOS and Linux
(`make cross`). It is exercised by tests using synthetic audio, not devices.

| Capability                                  | Status              |
| ------------------------------------------- | ------------------- |
| SDK streams (float32, int16 input)          | Supported           |
| Routing a stream to multiple outputs        | Supported           |
| Per-stream and per-route volume and mute    | Supported           |
| Host-driven outputs (`Output.Render`)       | Supported           |
| Route restoration after output reconnect    | Supported           |
| Mono and identity channel conversion        | Supported           |
| Other channel layouts (e.g. 5.1 to stereo)  | Not yet implemented |
| Sample-rate conversion                      | Supported           |
| Clock drift correction (live streams)       | Supported (validated with simulated clocks; not yet on hardware) |
| End-to-end latency measurement              | Not yet implemented |
| C ABI for non-Go hosts                      | Not yet implemented |

"Supported" here means the behaviour is covered by tests. It does not mean
any operating-system audio integration exists.

## Operating systems

| Capability                          | Windows                         | macOS                                  | Android                                          | iOS                                   |
| ----------------------------------- | ------------------------------- | -------------------------------------- | ------------------------------------------------ | ------------------------------------- |
| Output device enumeration           | Supported¹                      | Not yet implemented                    | Not yet implemented                              | Not yet implemented                   |
| Playback through a device           | Supported¹                      | Not yet implemented                    | Not yet implemented                              | Not yet implemented                   |
| Device connect/disconnect events    | Implemented, not verified²      | Not yet implemented                    | Not yet implemented                              | Not yet implemented                   |
| List apps playing audio             | Supported¹                      | Not yet implemented                    | Not yet implemented                              | Unsupported                           |
| Capture another app's audio         | Supported¹ ³ (WASAPI process loopback) | Not yet implemented (Core Audio process taps, 14.2+, user permission) | Not yet implemented (AudioPlaybackCapture; needs MediaProjection consent, and apps can opt out) | Unsupported                           |
| Move another app's output to a different device | Supported¹ ⁴ (undocumented interface) | Not yet implemented | Unsupported                                      | Unsupported                           |
| SDK streams from apps embedding Sona | Supported (engine level)       | Supported (engine level)               | Not yet implemented (needs bindings)             | Not yet implemented (needs bindings)  |

The platform notes in parentheses describe what the OS offers according to
its documentation. They have not been verified by Sona on hardware yet.

¹ Verified on Windows 11 build 22000 (amd64) with three devices: Realtek
onboard audio, a USB speaker at 44.1 kHz and a USB headset at 48 kHz. The
hardware tests in `platform/wasapi` check the following:
- **Enumeration:** devices are listed with their formats and the default
  device.
- **Playback level:** a tone played through the engine reaches the default
  device at the expected level, measured by loopback capture of that device.
- **Live stream stability:** a live stream on the device settles and runs
  without underruns or overruns.
- **No allocations:** the per-period WASAPI calls and the capture loop
  don't allocate.
- **Sessions:** a second process playing a tone is listed with its process
  ID, executable and device.
- **Capture:** capturing that process delivers its tone at the level it
  played (0.0999 for 0.1). The capture ends with `ErrProcessExited` when
  the process is killed.

Not yet tested: arm64, Bluetooth devices, exclusive mode (not implemented),
and behaviour under heavy system load.

² Devices are opened when they appear and closed when they disappear or
change format, driven by `IMMNotificationClient`. Automated hardware tests
cover starting and stopping the backend and calling the notification
callbacks the way Windows does. Unplugging and replugging a device
(`TestHotPlug`, interactive) has not been run yet.

³ Captures a process and its child processes, converted by Windows to
48 kHz stereo by default. Capture is a copy: the application still plays
on its own device. Muting it there (in the volume mixer or through its
session) also silences the capture, as a hardware test shows. Microsoft
documents process loopback for build 20348 and later; it was verified on
build 22000. Capturing real applications such as Spotify or a browser,
rather than the test's helper process, has not been tested.

⁴ Uses Windows' per-application default device (`IAudioPolicyConfig`), the
setting behind "App volume and device preferences". It is undocumented, so
a Windows update could change or remove it; Sona then reports
`ErrAppRoutingUnavailable`. Verified on build 22000 with a helper process
that plays on the default device:
- a preference set before the process opens its stream sends all of its
  audio to the chosen device (0.1000 there, 0.0015 on the default);
- for a stream already playing, Windows tells the process its default
  device changed. A helper that reopens its stream then, as Chromium-based
  applications do, moves within a second. Applications that don't react
  move only when they next open a stream;
- the preference belongs to the executable and persists until cleared;
- processes that have not used audio yet are refused.

Moving real applications such as Spotify has not been tested; use
`examples/winroute` to try it.
