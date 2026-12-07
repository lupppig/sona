# Sona browser extension

Plays each browser tab on the output devices you choose, and lets the Sona
app show and control routed tabs. Browsers mix all tabs in one process
before Windows sees the audio, so only an extension can separate them; see
[docs/BROWSER_TAB_ROUTING.md](../../docs/BROWSER_TAB_ROUTING.md).

Works in Chromium-based browsers (Brave, Chrome, Edge), version 116 or
later.

## Load it

1. From WSL, run `make extension`. It copies this folder to
   `%LOCALAPPDATA%\sona-dev\extension` and prints the path. (Browsers
   don't reliably load extensions from `\\wsl$` paths.)
2. Open `brave://extensions` (or `chrome://extensions`,
   `edge://extensions`), turn on **Developer mode**, click **Load
   unpacked** and choose that folder.
3. Pin Sona to the toolbar.

The manifest's `key` fixes the extension's ID at
`jkolgniindjemcbfcbnmobmodkdjcfam` wherever it is loaded from, which is
the ID the Sona app allows to connect.

After changing the code, run `make extension` again and click the reload
arrow on the extension's card.

## Use it

1. Play something in a tab, then click Sona's toolbar button on that tab.
2. The first time, click **Allow device access** and allow it in the tab
   that opens. This is the browser's microphone permission, which it
   requires before an extension may use non-default outputs. Nothing is
   recorded.
3. Tick one or more devices. The tab now plays only there. **Browser
   default** stops routing it.

The route is remembered for the site. Next time, the popup offers **Play
there again**, and **Alt+Shift+S** applies it directly. The browser
requires one of these per tab; nothing can start routing a tab without
you. Routed tabs show **ON** on the toolbar button.

### With the Sona app

Turn on **Browser integration** in Sona's Settings. The app then shows
routed tabs under the browser's card, where you can change their devices,
volume and mute. It also counts other tabs that are playing; route those
from the browser first.

## Privacy

The extension does not ask for the "tabs" permission, so it sees a tab's
title and address only when you open its popup on that tab. It sends the
Sona app, which runs on the same computer, the title, site and level of
routed tabs and the number of other tabs playing. The microphone permission is
used only to choose output devices; nothing is recorded.

## Development

- `lib/`: logic without browser APIs, tested with `node --test
  lib/*.test.js` (`make extension-test`; Node 22 or later).
- `service-worker.js`: gets capture stream IDs, remembers routes per
  site, relays to the offscreen document, and talks to the app through
  native messaging (`com.sona.browser`).
- `offscreen.js`: captures tabs and plays each through one
  `AudioContext` per chosen device, with a gain node for volume and mute,
  and measures each tab's peak level, which it reports to the app 20
  times a second while the tab plays.
  It uses the `USER_MEDIA` reason, since `AUDIO_PLAYBACK` documents close
  after 30 s of silence.
- `popup.*`, `permission.*`: the toolbar popup and the one-time
  device-access page, which is a tab because permission prompts close
  with the popup.
- `icon.png`: copy of `docs/logo.png` (`make logo` refreshes both).
