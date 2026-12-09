# ADR 0006: Android routes apps through a helper running as the shell user

Status: accepted. The Android SDK is now Go, not Kotlin: see
[ADR 0007](0007-one-go-api-for-routing-apps.md). The helper is now found
through a system property, without a token or receiver: see
[ADR 0008](0008-go-apps-and-computers-reach-the-helper.md).

## Context

A normal Android app cannot move another app's audio to a device or change
another app's volume: both need `MODIFY_AUDIO_ROUTING`, which only system
apps get ([ANDROID_PLAN.md](../ANDROID_PLAN.md)). Since Android 13 the
shell user (uid 2000, what `adb shell` runs as) holds it, along with
`MEDIA_CONTENT_CONTROL`, `CAPTURE_AUDIO_OUTPUT`, `MANAGE_AUDIO_POLICY` and
`BLUETOOTH_PRIVILEGED`. The plan proposed reaching it through Shizuku, a
separate app, and falling back to capture.

The spike (`android/spike`) tested this on an Infinix X6532C (Android 14
Go, API 34) and found:

- An **audio policy** whose mix matches an app's UID and renders to a
  device moves only that app: Spotify played on the wired headset and
  then the speaker while other apps stayed put, and YouTube played on the
  earpiece. The mix needs an explicit format (PCM 16-bit, 48 kHz,
  stereo); without one, the audio service fails with "Invalid zero
  channel mask".
- **Every player is visible by app**: the shell user gets full playback
  configurations, with UIDs and player proxies. Setting a player's volume
  through its proxy succeeds, and per-app volume and mute are applied to
  every new player as the app creates it.
- **Shizuku is not needed.** Sona's own APK can be started as the shell
  user with `app_process`, from `adb`, and serves the app over a loopback
  socket with a per-start token.
- Android **pauses one app when another takes audio focus**, so apps on
  different devices couldn't play together. An external focus policy,
  which the shell user may register, lets media apps share focus while
  calls, alarms and the assistant still interrupt.
- Android **turns Bluetooth audio off when wired earphones connect**, so
  both are never outputs at once. The shell user can make the Bluetooth
  device active again (`BluetoothAdapter.setActiveDevice`), after which
  both are listed and usable.

Not tested: Pixel and Samsung phones, Android 13 and 15+, capture and
copying to several devices, and starting the helper without a computer.

## Decision

- Android Sona **moves apps and sets their volume and mute** through a
  privileged helper, as it does on Windows. Capture-based copying is not
  built until moving works widely.
- The helper is **built into Sona's APK** and runs as the shell user via
  `app_process`. Users don't install Shizuku. The app talks to it over a
  loopback TCP socket with a random token; the helper announces its port
  and token with a broadcast only holders of `INTERACT_ACROSS_USERS_FULL`
  (the shell and system) may send.
- **Settings belong to the app, not the helper.** Each app's output (by
  device type and address, which survive reconnects), volume and mute are
  saved by package and sent to the helper whenever they change or it
  starts. The helper keeps no state across restarts.
- The Android SDK is a **Kotlin library**, not Go: everything it does is
  done by Android's audio service, reached through Java APIs, so the Go
  engine has no audio to process. The engine returns on Android only if
  copying is built.
- Hidden APIs are reached by reflection, and the few classes the helper
  extends are compiled against stubs (`hidden-stubs`), not bundled.

## Consequences

- Android 13 or later is required.
- The helper has to be started after every reboot. Today that needs a
  computer with `adb`. Starting it from the phone with Wireless debugging,
  as Shizuku does, is the next step and needs Wi-Fi.
- Routes, volumes and shared focus last only while the helper runs; an
  audio policy ends with the process that registered it.
- Hidden APIs and phone makers' audio policies can change. Each Android
  release and each major phone maker needs testing, and the library must
  report what fails rather than assume it worked.
- Because the helper listens on a loopback port, the token is what keeps
  other apps on the phone out. It is never logged, and it is stored only
  in the app's private preferences.
