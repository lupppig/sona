# Android spike

Throwaway code that answers the first question of
[the Android plan](../../docs/ANDROID_PLAN.md): through
[Shizuku](https://shizuku.rikka.app/), as Android's shell user, can an app
move another app to an output device and set its volume? The answer goes
into an ADR; the real app is written after it.

It is one screen: Shizuku's status, the output devices, and each app that
is playing, with buttons to move it to a device (an audio policy matching
its UID), set its volume (its players' `PlayerProxy`) or reset it.
Everything it does is logged under `SonaSpike`.

## Running it

On the phone (Android 13 or later):

1. Install Shizuku from the Play Store, turn on Developer options and
   Wireless debugging, and start Shizuku from its app.
2. Turn on USB debugging and connect the phone to the PC.

From WSL:

```sh
make android-spike
```

builds the APK, installs it with the Windows `adb.exe` (in
`%LOCALAPPDATA%\sona-dev\android-sdk`, so it can reach USB), starts it and
shows its log. It needs a JDK 17 and the Android SDK (platform 36, build
tools 36); see the commit that added this folder for how they were set up.

## What to try

With music playing in one app (Spotify, YouTube Music) and, ideally, a
Bluetooth speaker connected:

1. **Allow** Shizuku. The screen should list the players with their apps'
   names. If it shows nothing while music plays, the shell identity isn't
   in use.
2. **Move** the music app to Bluetooth while another app (a video, a game)
   keeps playing on the speaker. Does only the music move? Refresh: which
   device do its players report?
3. **Vol 20%**: does only that app get quieter?
4. **Reset route**: does it go back?
5. Close the spike: does the route end with it?

Write down the phone, Android version and what happened for each.
