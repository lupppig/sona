# ADR 0007: One Go API routes apps on every platform; Android gets it through gomobile

Status: accepted. Amends [ADR 0006](0006-android-through-a-shell-user-helper.md),
whose Android SDK was a Kotlin library. Amended by
[ADR 0008](0008-go-apps-and-computers-reach-the-helper.md): the helper is
now Java and needs no receiver, so Go apps and computers use the router
too.

## Context

Sona routed other applications with two unrelated APIs: `wasapi.Router`
in Go on Windows, and `SonaRouter` in Kotlin on Android. Both list the
apps that play audio and set an app's output, volume and mute, but a
program supporting both had to learn and wrap two. Sona's priority is
that developers can embed it easily, and the SDK is Go.

On Android, only the helper needs Android's Java framework: audio
policies, player volumes and the focus policy exist nowhere else. The
rest (saved settings, which apps to list, the protocol with the helper)
is ordinary code.

## Decision

- The root package defines **`sona.AppRouter`**, with the shared
  `sona.App` and `sona.OutputDevice`. `wasapi.Router` implements it, and
  so does a new **`platform/android`** router written in Go.
- An app is identified by `App.ID`: the executable's path on Windows, the
  package name on Android. A device's ID on Android is its type and
  address, which survive reconnects.
- What one platform can't do returns an error wrapping
  `errors.ErrUnsupported`, such as copying an Android app to several
  devices. Platform-only features stay on the platform's router, such as
  Android's `SetPlayTogether`.
- **`platform/android` is plain Go**: it talks to the helper over a
  loopback socket, and the helper now lists outputs and apps itself. It
  builds anywhere and is tested against a fake helper.
- **Kotlin and Java apps get the same Go code** through a gomobile
  binding, `android/mobile`, built into the `android/sona` library. The
  binding is its own Go module, so `golang.org/x/mobile` never becomes a
  dependency of the engine, which stays standard-library only and free of
  cgo. The library keeps only the helper and the receiver in Kotlin.
- A fixture (`platform/android/testdata/apply.json`) is checked by both
  Go's and the helper's tests, so the two sides of the protocol can't
  drift apart.

## Consequences

- `wasapi.Router.Apps` now returns `[]sona.App` and an error, and
  `wasapi.App` is gone: a breaking change, allowed before 1.0.
- Building the Android library needs Go, gomobile (built from the version
  `android/mobile` pins) and the NDK. CI builds it.
- The library carries the Go runtime: about 3 MB per ABI, for 32- and
  64-bit ARM and x86-64.
- gomobile binds only simple types, so the Kotlin API wraps lists and
  uses one device ID per route. `Sona.router(context)` hides where
  settings are kept.
- Settings now live in the app's files (`files/sona`), not in
  SharedPreferences.
