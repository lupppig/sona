// Package android routes other Android apps to output devices and sets
// their volume and mute, through Sona's helper. Its Router implements
// sona.AppRouter, as wasapi.Router does on Windows.
//
// Android lets only system apps do this. Since Android 13 the shell user
// (what adb shell runs as) holds the permissions, so Sona's helper runs
// as the shell user, started over adb from the app's own APK with the
// command HelperCommand returns, once per boot. The helper is Java, in
// android/sona, because Android's audio routing exists only in its Java
// framework; everything else is here, in Go. See
// docs/adr/0006-android-through-a-shell-user-helper.md and
// docs/adr/0008-go-apps-and-computers-reach-the-helper.md.
//
// The package is plain Go: it talks to the helper over a loopback
// socket, so it builds for any platform. It runs:
//
//   - in an app built with Gradle that uses the android/sona library,
//     through its gomobile binding, android/mobile;
//   - in a Go app built with gogio: importing this package puts the
//     helper, sona-helper.jar, in the app's APK;
//   - on a computer, with Options.ADB, driving the helper of an app on a
//     phone connected over adb.
//
// Elsewhere it is tested against a fake helper.
//
// # Settings
//
// Each app's output, volume and mute are kept by the Router in
// Options.Dir, by package name, so apps can be set up before they play.
// The Router sends the helper the whole state when it changes, and, while
// subscribed, each time it connects to a new helper. The helper applies
// it to every player an app creates, and keeps the last state it was
// sent, readable only by the shell user, to apply when it next starts.
//
// # Protocol
//
// The helper listens on a TCP port of 127.0.0.1 and publishes it in the
// system property debug.sona.<package>, which only the shell user and
// the system may set and every app may read. It serves the app it was
// started for, the shell user and root, telling them apart by the UID
// owning the other end of each connection; it closes others. A helper
// starting asks one already running for the same app to exit.
//
// Each connection sends a request line and reads one reply line, except
// watch, whose replies continue. Requests are JSON objects with "cmd" and
// "protocol" (ProtocolVersion), which a helper from another version of
// the app refuses, except exit. Replies are JSON objects; a failed
// request's has "error".
//
//	hello    → {"uid": 2000, "sdk": 34}
//	outputs  → {"outputs": [{"type": 8, "address": "…", "name": "…", "id": 119}]}
//	apps     → {"apps": [{"package": "…", "label": "…", "uid": 10220, "likely": true}]}
//	players  → {"players": [{"uid": 10220, "state": 2, "deviceId": 119}]}
//	apply    {"apps": [{"uid": 10220, "output": {"type": 8, "address": "…"}, "gain": 0.25}],
//	          "playTogether": true} → {}
//	watch    → {"event": "changed"} per change of outputs or playback, until closed
//	exit     → {}, then the helper exits; only from the shell user or root
//
// outputs lists devices apps can be routed to, apps the apps a user can
// open, and players the apps' players with Android's player states.
// "likely" marks apps likely to play audio: media players and apps in
// the audio, video and game categories.
package android
