# ADR 0008: Go apps and computers reach the Android helper; it is found by a system property

Status: accepted. Amends [ADR 0006](0006-android-through-a-shell-user-helper.md)
and [ADR 0007](0007-one-go-api-for-routing-apps.md), whose helper
announced itself to a receiver in the app.

## Context

After ADR 0007 the Android router was Go, but it could only run in an
app built with Gradle that included the `android/sona` library:

- the helper, in Kotlin, had to be in the app's APK, which only Gradle
  builds put it in;
- the helper announced its port and a token with a broadcast to a
  receiver in the app, which an app built with Gio's `gogio` can't
  declare, and which a program on a computer can't receive at all.

Sona's SDK is Go, and its desktop app is built with Gio, so Go-only
Android apps should work. Programs on a computer driving a phone over
`adb`, such as test rigs, are useful too.

## Decision

- The helper publishes its port in the system property
  `debug.sona.<package>`. Only the shell user and the system may set
  `debug.` properties; every app may read them, as `adb shell getprop`
  can.
- The token is gone. The helper reads the UID owning the other end of
  each connection from `/proc/net/tcp`, which the shell user may read
  and apps may not, and serves only the app it was started for, the
  shell user (so `adb forward` works) and root.
- `exit` stops a helper; only the shell user may send it. A helper
  starting asks one already running for the same app to exit, so there
  is one per app.
- The helper keeps the last settings it was sent in
  `/data/local/tmp/sona`, readable only by the shell user, and applies
  them when it starts. The router still sends its settings each time it
  connects to a new helper while subscribed.
- The helper is plain Java, with no Kotlin runtime, so it can be shipped
  as a jar. `platform/android/sona-helper.jar` holds it; `gogio` puts the
  jars of imported packages in the APK, so a Go app importing
  `platform/android` carries its helper. CI checks the jar matches the
  source.
- `android.ADB` reaches the helper from a computer: it reads the
  property with `adb shell getprop` and forwards a local port to the
  helper's with `adb forward`. `ADB.StartHelper` starts the helper.

## Consequences

- The router runs in Gradle apps, through the gomobile binding; in Go
  apps built with `gogio`; and on a computer. Verified on an Infinix
  X6532C (Android 14 Go) in all three.
- The app no longer needs a receiver or package visibility queries.
- Another app may read the port, but the helper closes its connections.
  An app can't publish a fake port, since it can't set the property.
- Settings from a computer are the computer's: whichever router changes
  a setting last sends the whole state, replacing the other's.
- Two apps on one phone using Sona each have a helper; only one can be
  the focus policy that lets apps play together.
