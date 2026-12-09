// Package wireless lets an Android app start its own shell-user process
// through the phone's Wireless debugging (Android 11 and later), without
// a computer: it pairs with the phone's adb once with the code Android
// shows, then connects to it over loopback and runs shell commands, as
// adb pair and adb shell do. Sona uses it to start its helper from the
// phone.
//
// It speaks adb's protocol: pairing with SPAKE2 over TLS 1.3, using the
// pairing code, and the adb transport, switched to TLS with the paired
// key. It is a module of its own so that Sona's engine keeps no
// dependencies; it needs filippo.io/edwards25519 for SPAKE2.
package wireless
