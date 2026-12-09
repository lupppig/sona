// Package android routes other Android apps to output devices and sets
// their volume and mute, through Sona's helper. Its Router implements
// sona.AppRouter, as wasapi.Router does on Windows.
//
// Android lets only system apps do this. Since Android 13 the shell user
// (what adb shell runs as) holds the permissions, so Sona's helper runs
// as the shell user, started over adb from the app's own APK with the
// command HelperCommand returns, once per boot. The helper is Kotlin,
// in android/sona, because Android's audio routing exists only in its
// Java framework; everything else is here, in Go. See
// docs/adr/0006-android-through-a-shell-user-helper.md.
//
// The package is plain Go: it talks to the helper over a loopback
// socket, so it builds for any platform. On a phone it runs inside the
// app, through the gomobile binding in android/mobile; elsewhere it is
// tested against a fake helper.
//
// # Settings
//
// Each app's output, volume and mute are kept by the Router in
// Options.Dir, by package name, so apps can be set up before they play.
// The helper keeps nothing: the Router sends it the whole state when it
// changes, and when the helper starts (HelperStarted). The helper applies
// it to every player an app creates.
//
// # Protocol
//
// The helper listens on a TCP port of 127.0.0.1. When it starts it gives the
// app the port and a random token with a broadcast that only the shell
// user and the system may send; the app's receiver passes them to
// HelperStarted, which saves them in Options.Dir. Each connection sends
// the token, then a request, each a line of text, and reads one reply
// line, except watch, whose replies continue. Requests are JSON objects
// with "cmd" and "protocol" (ProtocolVersion), which a helper from
// another version of the app refuses. Replies are JSON objects; a failed
// request's has "error".
//
//	hello    → {"uid": 2000, "sdk": 34}
//	outputs  → {"outputs": [{"type": 8, "address": "…", "name": "…", "id": 119}]}
//	apps     → {"apps": [{"package": "…", "label": "…", "uid": 10220, "likely": true}]}
//	players  → {"players": [{"uid": 10220, "state": 2, "deviceId": 119}]}
//	apply    {"apps": [{"uid": 10220, "output": {"type": 8, "address": "…"}, "gain": 0.25}],
//	          "playTogether": true} → {}
//	watch    → {"event": "changed"} per change of outputs or playback, until closed
//
// outputs lists devices apps can be routed to, apps the apps a user can
// open, and players the apps' players with Android's player states.
// "likely" marks apps likely to play audio: media players and apps in
// the audio, video and game categories.
package android
