# Platform support

Statuses: **Supported** (implemented and tested on real hardware),
**Partially supported**, **Implemented, not verified** (code and automated
tests exist, but the behaviour has not been exercised on real hardware),
**Unsupported** (the platform does not allow it), **Not yet implemented**.

Last updated after the Android spike. The Android column describes
`platform/android`, Sona's Go router, which works through a helper
running as the shell user
([ADR 0006](adr/0006-android-through-a-shell-user-helper.md),
[ADR 0007](adr/0007-one-go-api-for-routing-apps.md)), as packaged in
`android/sona` and used by the spike app `android/spike`.

Last Windows update during Stage 5. The Windows backend (`platform/wasapi`) plays
to output devices, follows device changes, lists application audio
sessions, sets their volume and mute, moves applications to other devices
and captures individual applications. Its `Router` combines moving and
capturing into one route per application, which the desktop app uses.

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
| Output device enumeration           | Supported¹                      | Not yet implemented                    | Supported⁹                                       | Not yet implemented                   |
| Playback through a device           | Supported¹                      | Not yet implemented                    | Not yet implemented                              | Not yet implemented                   |
| Device connect/disconnect events    | Implemented, not verified²      | Not yet implemented                    | Supported⁹                                       | Not yet implemented                   |
| List apps playing audio             | Supported¹                      | Not yet implemented                    | Supported⁹ (shell-user helper)                   | Unsupported                           |
| Capture another app's audio         | Supported¹ ³ (WASAPI process loopback) | Not yet implemented (Core Audio process taps, 14.2+, user permission) | Not yet implemented (AudioPlaybackCapture; needs MediaProjection consent, and apps can opt out) | Unsupported                           |
| Move another app's output to a different device | Supported¹ ⁴ (undocumented interface) | Not yet implemented | Supported⁹ (shell-user helper)                   | Unsupported                           |
| Another app's volume and mute       | Supported¹ ⁵ (amd64 only for volume) | Not yet implemented              | Implemented, not verified⁹                       | Unsupported                           |
| Peak levels of devices and apps     | Supported¹ (`Meters`)           | Not yet implemented                    | Not yet implemented                              | Unsupported                           |
| Route an app to several devices, following restarts | Supported¹ ⁶ (`Router`) | Not yet implemented                  | Partially supported⁹ (one device; follows restarts)| Unsupported                           |
| Route individual browser tabs       | Implemented, not verified⁸ (Chromium extension) | Not yet implemented | Unsupported                               | Unsupported                           |
| Desktop app                         | Partially supported⁷            | Not yet implemented                    | Not yet implemented (spike app only)             | Not yet implemented                   |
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
- **Levels:** a process that starts playing after `Meters` was created
  gets a level within a second, its session's peak reads its tone's
  amplitude (0.1000 for 0.1), and it reads 0 once the process exits.
  A device with nothing else playing on it reads the level of a tone
  played there alone (0.1002 for 0.1), and 0 once it stops.

Not yet tested: arm64, Bluetooth devices, exclusive mode (not implemented),
and behaviour under heavy system load.

² Devices are opened when they appear and closed when they disappear or
change format, driven by `IMMNotificationClient`. A device that fails to
open, fails while playing, or goes 4 s without asking for audio is closed
and retried with backoff (immediately, then 0.5 s, 1 s, … up to 30 s). The
device list is also re-read every 10 s in case a notification is missed.
Automated hardware tests cover:
- starting and stopping the backend, and calling the notification
  callbacks the way Windows does;
- recovery from injected open failures on a real device, with the
  expected backoff (`TestDeviceRetriesAfterFailure`);
- detection of a device that stops asking for audio
  (`TestStalledDeviceIsDetected`).

Not yet tested: physically unplugging and replugging a device
(`TestHotPlug`, interactive), Bluetooth disconnects, sleep and resume, and
restarting the Windows audio service.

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
`examples/winroute` or the desktop app to try it.

⁵ Sets the volume and mute of every audio session of the process through
`ISimpleAudioVolume`, as the Windows volume mixer does, and Windows
remembers them for the application. Setting the volume passes a float
argument, which Go's Windows system-call path supports on amd64 only.
On arm64, `SetProcessVolume` returns an error, and mute works.

⁶ For a route to devices A, B, …, the `Router` moves the application to A
and captures it to the others. It checks every second for new processes,
so it follows the application across restarts. A route set while the
application isn't running is applied when it next plays. Captures stop
when the program running the `Router` exits; moves persist in Windows.
`TestRouter` verifies moving, copying, following a restart and clearing
with the helper process. The backend opens an output device only while
a stream is routed to it, and closes it 3 s after the last route goes,
so an idle Sona doesn't keep devices open (`TestIdleDevicesAreClosed`).

⁷ `cmd/sona`, Windows only (amd64 and arm64 build; arm64 has not been run).
Automated tests click through the UI with synthetic mouse and keyboard
input, drive its controller against the real `Router`, and render every
page offscreen in both themes. Known gaps:
- Screen readers can't read it: Gio doesn't expose its accessibility tree
  to Windows UI Automation (see ADR 0003). Keyboard navigation works.
- No system tray icon. Starting at sign-in starts the window minimized.
- Using it with real applications such as Spotify, rather than the test
  helper, has not been tested yet.

⁸ Browsers mix all tabs in one process, so tabs are separated by Sona's
extension (`browser/chromium`), which captures a tab the user invokes it
on and plays it on the chosen devices. The app shows and controls routed
tabs through native messaging. The extension's logic, the app's side of
the connection and the real `sona.exe` acting as the native messaging
host are tested. The extension itself has not yet been run in a browser.
See [BROWSER_TAB_ROUTING.md](BROWSER_TAB_ROUTING.md) for its open
questions.

⁹ Android 13 or later, through Sona's helper running as the shell user,
which today has to be started from a computer with `adb` after each
reboot. Verified on one phone, an Infinix X6532C (Android 14 Go, API 34):
- **Outputs:** earpiece, speaker, wired headset and a Bluetooth A2DP
  speaker are listed, and the list updates as they connect and
  disconnect. Android turns Bluetooth audio off when wired earphones
  connect; the helper turns it back on when a route needs it, and both
  are then usable.
- **Apps:** every player is listed with its app and state. Apps that are
  likely to play (media players and apps in the audio, video and game
  categories) are listed before they play, so routes can be set ahead.
- **Moving:** Spotify was moved between the wired headset and the
  speaker, and YouTube to the earpiece, while other apps stayed where
  they were. Routes are kept by device type and address and re-applied
  when the device reconnects.
- **Playing together:** with Sona's focus policy on, apps on different
  devices play at once instead of pausing each other.
- **Volume and mute:** setting them succeeds on every player of the app,
  including players it creates later. Nobody has yet confirmed by ear that
  the level changes.
- **Where the router runs:** in a Kotlin app through the gomobile binding
  (including an R8-shrunk release build), in a Go app built with `gogio`,
  and on a Windows computer over `adb`, each finding and using the
  helper.

Not tested: Pixel and Samsung phones, Android 13 and 15 or later, phones
that are not low-RAM ("Go") builds, USB audio devices, and calls while
apps are routed. Copying an app to several devices (capture) is not
implemented on Android.
