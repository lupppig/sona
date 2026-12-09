# Android spike

Throwaway code that answers the first question of
[the Android plan](../../docs/ANDROID_PLAN.md): as Android's shell user,
can an app move another app to an output device and set its volume? The
answer goes into an ADR; the real app is written after it.

The privileged part is built in, not borrowed from Shizuku: a helper in
the app's own APK, started as the shell user with

```sh
CLASSPATH=<apk> app_process /system/bin com.sona.spike.HelperMain
```

It holds the shell user's MODIFY_AUDIO_ROUTING, lists players by app,
moves an app to a device (an audio policy matching its UID) and sets its
players' volume (`PlayerProxy`). The app talks to it on a loopback port
with a random token, which the helper hands to the app through a receiver
that only the shell user and the system may send to. Audio policies last
as long as the helper runs.

For now the helper is started over USB. Later, Sona starts it itself over
Wireless debugging after pairing once, so users install nothing else.

## Running it

Connect a phone with Android 13 or later by USB, with USB debugging on,
and from WSL run

```sh
make android-spike
```

It builds the APK, installs it with the Windows `adb.exe` (in
`%LOCALAPPDATA%\sona-dev\android-sdk`, so it can reach USB), starts the
app and the helper, and shows both logs (`SonaSpike`, `SonaHelper`). It
needs a JDK 17 and the Android SDK (platform 36, build tools 36).

## What to try

With music playing in one app (Spotify, YouTube Music) and, ideally, a
Bluetooth speaker connected:

1. The screen should say the helper runs as the shell user and list the
   players with their apps' names.
2. **Move** the music app to Bluetooth while another app (a video, a game)
   keeps playing on the speaker. Does only the music move? Refresh: which
   device do its players report?
3. **Vol 20%**: does only that app get quieter?
4. **Reset route**: does it go back?
5. Stop the helper (run `make android-spike` again, which replaces it):
   does the route end with it?

Write down the phone, Android version and what happened for each.
