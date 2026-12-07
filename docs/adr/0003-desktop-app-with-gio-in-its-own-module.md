# ADR 0003: Desktop app built with Gio, in its own module

Status: accepted (Stage 4)

## Context

Sona needs a desktop app that lists the applications playing audio and the
output devices, and routes each application with volume and mute. Windows
is the only platform with a backend so far, and development happens under
WSL with Windows as the host. The brief rules out a web frontend chosen
only for convenience if it weakens desktop integration. The engine must
stay easy to embed: stdlib-only, no cgo ([ADR 0001](0001-public-api-in-root-package.md)).

Options considered, as of December 2026:

| Toolkit | Integration with Go | cgo / toolchain | Fit |
| ------- | ------------------- | --------------- | --- |
| **Gio** (`gioui.org`, MIT/Unlicense) | Pure Go, immediate mode; the UI is ordinary Go code calling the public API | None on Windows: cross-compiles from WSL to one `.exe` | Draws its own widgets, which suits a styled audio app. Accessibility is limited (below) |
| Fyne | Pure Go API | Needs cgo and a C toolchain for Windows (mingw from WSL) | Widget set with a fixed look |
| Wails | Go backend, web frontend in WebView2 | Node toolchain for the frontend | The web-frontend route the brief cautions against; two languages to maintain |
| walk | Native Win32 controls | None | Windows-only, and largely unmaintained |

## Decision

The app uses Gio (v0.10). It lives in `cmd/sona` as a **separate module**
that depends on the engine through a `replace` directive. So the engine's
`go.mod` stays dependency-free, and Gio's Go 1.24 requirement applies to
the app only.

The app uses only the public packages `sona` and `platform/wasapi`. The UI
renders an immutable snapshot and calls a small `actions` interface. A
Windows-only controller owns the engine, the device backend and the router,
and runs actions on a worker goroutine, so COM calls never block a frame.

## Consequences

- One self-contained 11 MB executable, built with `make app`, with no
  runtime to install.
- The UI layer is platform-neutral Go. Its tests click controls found
  through Gio's semantic tree, with synthetic input, on any OS and without
  a window. Offscreen rendering (`TestRenderPages`) produces screenshots
  for review.
- **Accessibility gap.** Gio supports keyboard focus and activation (Tab,
  then Enter or Space), and every control has a semantic label. But Gio
  does not yet expose them to Windows UI Automation, so screen readers
  can't read the app. This is a known limitation to revisit; it would
  require either upstream Gio work or a native accessibility bridge.
- Gio has no system tray support. Startup at sign-in starts minimized
  instead.
- Gio's API changes between minor versions, so upgrades need attention.
  The app is small enough that this is manageable.
