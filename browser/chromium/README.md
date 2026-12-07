# Sona tab routing (spike)

A minimal Chromium extension that plays a browser tab on the output devices
you choose. It is the phase 0 spike from
[docs/BROWSER_TAB_ROUTING.md](../../docs/BROWSER_TAB_ROUTING.md): its job
is to find out whether per-tab routing works well enough to build properly.
It is not connected to the Sona app yet.

## Load it

1. From WSL, run `make extension`. It copies this folder to
   `%LOCALAPPDATA%\sona-dev\extension` and prints the path. (Browsers
   don't reliably load extensions from `\\wsl$` paths.)
2. In Brave, open `brave://extensions`, turn on **Developer mode**, click
   **Load unpacked** and choose that folder. In Chrome or Edge it's
   `chrome://extensions` or `edge://extensions`.
3. Pin "Sona tab routing" to the toolbar.

After changing the code, run `make extension` again and click the reload
arrow on the extension's card.

## Use it

1. Play something in a tab, then click Sona's toolbar button on that tab.
2. The first time, click **Allow device access** and allow it in the tab
   that opens. This is the browser's microphone permission, which it
   requires before an extension may use non-default outputs. Nothing is
   recorded. Then open the popup again.
3. Tick one or more devices. The tab now plays only there; ticking two
   plays it on both. **Browser default** stops routing the tab.

Errors appear in red in the popup. The service worker's and the offscreen
document's consoles are under "Inspect views" on the extension's card.

## What the spike must find out

Please note the results of each, then they go into an ADR:

| # | Check | How |
| - | ----- | --- |
| 1 | **It works in Brave** | Route a tab to a non-default device. Does audio move, and is the tab silent on the default device? |
| 2 | **Several tabs** | Route three tabs to different devices at once; copy one of them to two devices. |
| 3 | **Latency** | The popup shows what Web Audio adds per device. Play a video routed elsewhere: is the sound noticeably behind the picture? |
| 4 | **Long playback** | Route music to a device for an hour. Any clicks, dropouts or pitch drift? |
| 5 | **Protected media** | Route a streaming service that uses DRM (e.g. Spotify or Netflix in the browser). Audio, or silence? |
| 6 | **Cost** | With checks 2 running, the browser's task manager (Shift+Esc): CPU of the extension. |
| 7 | **Lifecycle** | Navigate within a routed tab, reload it, close it, and restart the browser. What keeps routing, and what needs a click again? |
| 8 | **Indicator** | Chrome marks captured tabs. Is it acceptable? |

## Files

- `manifest.json`: Manifest V3; permissions `activeTab`, `tabCapture`,
  `offscreen`.
- `service-worker.js`: relays between the popup and the offscreen
  document, and gets the capture stream ID for the tab the popup was
  opened on.
- `offscreen.js`: captures tabs and plays each through one
  `AudioContext` per chosen device, with a gain node for volume and mute.
- `popup.*`: device choice for the current tab, volume, mute, latency, and
  other routed tabs.
- `permission.*`: the one-time device-access request.
- `icon.png`: copy of `docs/logo.png` (`make logo` refreshes both).
