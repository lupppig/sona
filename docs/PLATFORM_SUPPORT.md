# Platform support

Statuses: **Supported** (implemented and tested on real hardware),
**Partially supported**, **Unsupported** (the platform does not allow it),
**Not yet implemented**.

Last updated at Stage 1. No platform backend exists yet.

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
| Output device enumeration           | Not yet implemented             | Not yet implemented                    | Not yet implemented                              | Not yet implemented                   |
| Playback through a device           | Not yet implemented             | Not yet implemented                    | Not yet implemented                              | Not yet implemented                   |
| Device connect/disconnect events    | Not yet implemented             | Not yet implemented                    | Not yet implemented                              | Not yet implemented                   |
| Capture another app's audio         | Not yet implemented (WASAPI process loopback, build 20348+) | Not yet implemented (Core Audio process taps, 14.2+, user permission) | Not yet implemented (AudioPlaybackCapture; needs MediaProjection consent, and apps can opt out) | Unsupported                           |
| Move another app's output to a different device | Not yet implemented (approach under evaluation, see design doc) | Not yet implemented | Unsupported                                      | Unsupported                           |
| SDK streams from apps embedding Sona | Supported (engine level)       | Supported (engine level)               | Not yet implemented (needs bindings)             | Not yet implemented (needs bindings)  |

The platform notes in parentheses describe what the OS offers according to
its documentation. They have not been verified by Sona on hardware yet.
