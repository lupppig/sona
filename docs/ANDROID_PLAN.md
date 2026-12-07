# Android: plan

Status: **proposal**. Nothing is built. The findings below come from
Android's documentation and AOSP source (listed at the end); the ones
marked *unconfirmed* need checking on hardware before we commit to a
design. A go/no-go decision is recorded as an ADR after the spike.

## Summary

Android does not let a normal app do what Sona does on Windows. A Play
Store app **cannot choose the output device of another app**, and cannot
change another app's volume. Both need permissions only system apps get.

What a normal app *can* do is **capture** another app's audio, with the
user's consent each session, and play that capture on devices it chooses.
The original keeps playing where Android sends it, so this is Sona's
*copy* feature, not its *move* feature. The proposed product is built
around that: play an app on extra devices, for example music on the phone
speaker and a Bluetooth speaker at once.

## What Android allows

| Sona feature | Normal app (Play Store) | Needs system privileges |
| ------------ | ----------------------- | ----------------------- |
| Move an app to another device | No. The app can only open the system **Output Switcher**, where the user moves *all* media | `MODIFY_AUDIO_ROUTING`, `MEDIA_CONTENT_CONTROL`; Samsung's "Separate app sound" is built in |
| Copy an app to more devices | **Yes**, through `AudioPlaybackCapture` (Android 10+), with limits below | — |
| Silence the original while copying | No public way | Root or system app |
| Per-app volume and mute | No (volume is per stream: media, call, alarm) | `MODIFY_AUDIO_ROUTING` |
| List what is playing, by app | Only apps with a media session, through a notification listener the user enables | Full list needs `MODIFY_AUDIO_ROUTING`; to other apps it is anonymised |
| Play one stream on two devices | Several AAudio streams, each with a device ID; works only where the phone's audio policy allows it (*unconfirmed per device*) | — |

### Capture limits

- The user approves a screen-capture prompt (`MediaProjection`) **each
  session** for apps targeting Android 14. The session ends when the
  screen locks, another capture starts, or the user stops it from the
  status bar.
- Capture runs in a foreground service of type `mediaProjection`, with a
  notification, declared in the Play Console.
- Only audio with usage MEDIA, GAME or UNKNOWN is capturable, and only
  from apps that allow it. Apps targeting Android 10+ allow it by
  default; any app can opt out (*which popular apps do is unconfirmed*;
  DRM and call apps are likely to).
- Sona can capture one app (`addMatchingUid`) and exclude its own
  playback (`excludeUid`).
- The copy is taken before the app's volume and effects, and the
  original still plays: AOSP sets `ROUTE_FLAG_LOOP_BACK | ROUTE_FLAG_RENDER`
  on capture mixes.

## Proposed product: copy an app to more devices

1. The user picks a playing app. The list comes from media sessions, via
   a notification listener the user enables once.
2. The user picks one or more extra output devices (from
   `AudioManager.getDevices`).
3. Sona asks for capture consent, starts its foreground service, captures
   that app and plays it on each chosen device through the Go engine,
   which already resamples and corrects clock drift per output.
4. A button opens the system Output Switcher for moving all media, which
   is the only move Android allows.

The Windows-only features (moving apps, per-app volume, browser tabs) are
not offered on Android, and the app says so rather than hiding it.

## Technical approach

```
Kotlin shell (Gradle)                     Go (gogio -buildmode archive, .aar)
  notification listener ─ session list ─▶  Gio UI ─▶ sona engine
  MediaProjection consent                       │  Stream per captured app
  foreground service ─ AudioRecord ─PCM─▶       │  Output per device
                                                ▼
                                  platform/aaudio: one AAudio stream per device (cgo, NDK)
```

- **The engine is reused unchanged.** A new backend, `platform/aaudio`,
  implements outputs with AAudio (Android 8+) through cgo, choosing each
  device by ID. Device listing comes from `AudioManager` through JNI, as
  AAudio cannot enumerate devices.
- **UI: Gio, in a thin Kotlin shell.** Gio builds for Android and gives Go
  the Java VM and context. However, `gogio` cannot declare a
  `mediaProjection` foreground service or a notification listener, so it
  builds an `.aar` that a small Gradle project packages. The alternative
  is a Kotlin UI over `gomobile bind`; the spike decides, and the choice
  gets an ADR, as it adds Kotlin to the repository.
- **Capture** uses `AudioRecord` with an `AudioPlaybackCaptureConfiguration`
  in Kotlin, passing PCM to the engine's live stream input.
- **Minimum Android version: 10** (API 29) for capture; in practice target
  12+ (API 31), which also lifted limits on two devices of the same type.

## Risks the spike must answer

1. **Two outputs at once**: do phone speaker + Bluetooth, and Bluetooth +
   USB, play simultaneously from one app on typical phones (Pixel,
   Samsung)? If not, the product reduces to one extra device.
2. **Echo**: the original and the copy play together on different devices.
   Bluetooth adds a noticeable delay. Is the difference between them acceptable, or
   must the user be told to point the original elsewhere?
3. **Which apps allow capture**: Spotify, YouTube, YouTube Music, Netflix,
   games.
4. **Consent friction**: a prompt every session, and capture ending when
   the screen locks, which a music use case hits constantly. This may make
   the product unusable; the spike must judge it on a phone.
5. **Play policy**: review of the `mediaProjection` service type and the
   notification listener.
6. **Battery and latency** of capture plus re-encode for Bluetooth.

Risk 4 is the likeliest to stop the project. Checking it first is cheap.

## Phases

0. **Spike** (about 3 days, needs an Android 12+ phone). A minimal Kotlin
   app that captures one app and plays it on two devices. Answers risks
   1–4 and ends with an ADR deciding go or no-go.
1. **AAudio backend** (about 1 week). `platform/aaudio` with device
   listing, hot-plug and the engine's integration tests on a device.
2. **App** (about 2 weeks). The Gio UI in its shell, session list,
   capture service, settings, recovery when capture ends.
3. **Release**. Play Store listing, privacy policy (capture and
   notification access), CI building the APK.

The project must not start until someone can test on real phones: the
emulator does not model Bluetooth or multiple outputs.

## Sources

- Android: [Capture video and audio playback](https://developer.android.com/media/platform/av-capture),
  [Media projection](https://developer.android.com/media/grow/media-projection),
  [Android 14 behaviour changes](https://developer.android.com/about/versions/14/behavior-changes-14),
  [Foreground service types](https://developer.android.com/develop/background-work/services/fgs/service-types),
  [AudioRouting](https://developer.android.com/reference/android/media/AudioRouting),
  [AudioPlaybackConfiguration](https://developer.android.com/reference/android/media/AudioPlaybackConfiguration),
  [MediaRouter2](https://developer.android.com/reference/android/media/MediaRouter2),
  [MediaSessionManager](https://developer.android.com/reference/android/media/session/MediaSessionManager),
  [Manifest.permission](https://developer.android.com/reference/android/Manifest.permission),
  [AAudio](https://developer.android.com/ndk/guides/audio/aaudio/aaudio),
  [Combined audio device routing](https://source.android.com/docs/core/audio/combined-audio-routing).
- AOSP: `frameworks/base` `core/res/AndroidManifest.xml` (permission
  levels), `AudioService.java` (`isPolicyRegisterAllowed`,
  `getActivePlaybackConfigurations`), `AudioPlaybackConfiguration.java`
  (`anonymizedCopy`), `AudioPlaybackCaptureConfiguration.java`,
  `AudioMix.java`.
- Gio: [Android install notes](https://gioui.org/doc/install/android),
  [`gioui.org/app`](https://pkg.go.dev/gioui.org/app), `gogio` source.
