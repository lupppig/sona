# Android spike

The app that answered the first question of
[the Android plan](../../docs/ANDROID_PLAN.md): as Android's shell user,
can an app move another app to an output device and set its volume? It
can; [ADR 0006](../../docs/adr/0006-android-through-a-shell-user-helper.md)
records what was found. The spike is now the first app built on the Sona
library, [`../sona`](../sona), and the place to try it on a phone. The
router it uses is Sona's Go router, `platform/android`, through its
gomobile binding ([ADR 0007](../../docs/adr/0007-one-go-api-for-routing-apps.md)).

It shows the helper's state, the outputs and the apps, each with buttons
for its output, a mute key and a volume fader. A Quick Settings tile and
a notification open the same choices as a dialog over the app on screen,
so YouTube can be moved without leaving it.

The helper is built into the APK and started as the shell user over
`adb`:

```sh
CLASSPATH=$(pm path com.sona.spike | head -n 1 | cut -d: -f2) \
  app_process /system/bin io.github.lupppig.sona.helper.HelperMain com.sona.spike
```

It publishes its port in the property `debug.sona.com.sona.spike`
(`adb shell getprop debug.sona.com.sona.spike`), and a new helper asks
the old one to exit.

Later, Sona starts it itself over Wireless debugging after pairing once.

## Running it

Connect a phone with Android 13 or later by USB, with USB debugging on,
and from WSL run

```sh
make android-spike
```

It builds the APK, installs it with the Windows `adb.exe` (in
`%LOCALAPPDATA%\sona-dev\android-sdk`, so it can reach USB), starts the
app and the helper, and shows the logs (`SonaSpike`, `Sona`,
`SonaHelper`). It needs a JDK 17, Go, and the Android SDK (platform 37,
build tools 37, NDK 28.2, which Gradle installs if missing). Gradle
builds gomobile itself, at the version `../mobile/go.mod` pins. The
tests run without a phone:

```sh
go test ./platform/android                    # the Go router, against a fake helper
cd android && ./gradlew :sona:testDebugUnitTest  # the helper's side
```

After changing the helper, update the jar Go apps built with `gogio`
carry, which CI checks:

```sh
cd android && ./gradlew :sona:updateHelperJar
```

## What to try

With music playing in one app and, ideally, a Bluetooth speaker
connected:

1. The screen says the helper runs as the shell user and lists the
   playing app under "Playing now", and other apps under "Other apps
   with sound".
2. **Move** the music app to Bluetooth while another app keeps playing
   on the speaker. Only the music should move.
3. **Fader**: drag it down. Only that app should get quieter, and stay
   quieter on the next track.
4. **Set ahead**: choose an output for an app that isn't playing, then
   start it. It should play there from the start.
5. **Let apps play together**, then start a video: the music should keep
   playing.
6. Run `make android-spike` again, which restarts the helper: the
   settings should come back without touching anything.

Write down the phone, Android version and what happened for each.
