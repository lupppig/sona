# ADR 0004: Browser tabs are routed by an extension that talks to the app

Status: accepted

## Context

Users want to route individual browser tabs, not whole browsers. Chromium
browsers play every tab through one audio process, so Windows, and
therefore Sona's per-application routing and process capture, only ever
see the mixed result. [BROWSER_TAB_ROUTING.md](../BROWSER_TAB_ROUTING.md)
compares the options; only code inside the browser can separate tabs.

## Decision

- A **Manifest V3 extension** (`browser/chromium`) captures a tab with
  `chrome.tabCapture` and plays it through one `AudioContext` per chosen
  device. The audio never leaves the browser. Capturing requires the user
  to invoke the extension on the tab, so routing a tab always starts in
  the browser.
- It is written in **plain JavaScript with no build step**, the only
  language browsers run. Logic that doesn't need browser APIs is kept in
  `lib/` and tested with Node's built-in test runner, so the repository
  gains no package manager or dependencies.
- The app is connected through **native messaging**, the only way an
  extension can reach a local program. The browser starts `sona.exe`
  itself, recognised by the extension's origin as its first argument,
  which then relays to the running app over a **Unix socket** in the
  user's `%LOCALAPPDATA%\Sona`. One executable serves both roles, so there
  is nothing extra to install. Go's standard library supports Unix sockets
  on Windows 10 1803 and later, and the folder's permissions limit who can
  connect.
- The extension does **not** request the `tabs` permission, which users
  see as reading their browsing history. The app shows titles only of
  routed tabs, and a count of other tabs playing.

## Consequences

- Per-tab routing works only in Chromium-based browsers with the
  extension installed, and needs one click per tab per browser session.
- Tabs and applications are routed by different mechanisms. A browser's
  own route (move or copy) and its tabs' routes are independent, and
  copying a whole browser also copies its routed tabs' audio.
- The messages between extension and app are versioned
  (`ProtocolVersion`); the app ignores state from a different version and
  logs why.
- The extension needs a store listing before ordinary users can install
  it; until then it is loaded unpacked.
