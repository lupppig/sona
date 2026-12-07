# Per-tab browser routing: plan

Status: phases 1 and 2 **implemented, and verified in Brave** on
Windows (2026-12-07): tabs played on different outputs, routed from the
extension. Brave supports `tabCapture` and
offscreen documents, and reads native messaging hosts from
`HKCU\Software\BraveSoftware\Brave-Browser\NativeMessagingHosts`.
The extension is in `browser/chromium`, and the app side in `cmd/sona`. The
decisions are recorded in
[ADR 0004](adr/0004-browser-tabs-through-an-extension.md). Risk 1
below is answered; the others (latency, drift, protected media, cost)
are still to be measured.

## Problem

Sona routes applications, but browsers play every tab through one
process. On the development machine, `examples/winroute list` shows all of
Brave's audio coming from a single process (`brave.exe`, one PID), whatever
tabs are playing. Chromium mixes tabs in its audio service before Windows
sees them. So neither tool Sona has on Windows can separate two tabs:
per-application default devices move the whole browser, and process
loopback captures the already mixed audio.

The tabs have to be separated inside the browser, by an extension.

## Options considered

| Option | Verdict |
| ------ | ------- |
| **Extension using `chrome.tabCapture`**: capture a tab's audio, play it to chosen devices with Web Audio | **Chosen.** Gets each tab separately, including Web Audio and iframes. While a tab is captured, Chrome stops playing it locally, so nothing doubles. |
| Content script calling `setSinkId` on the page's media elements | Misses Web Audio (games, many players) and cross-origin iframes. Device IDs differ per site, and each site needs its own permission. Possible fallback only. |
| Separate browser profiles or browsers per tab | Profiles share the executable, which is what Windows routes by. Using a second browser works today as a workaround. |
| Virtual audio device | Receives the same mixed audio; doesn't help. |

## What the platform allows

These come from Chrome's documentation (`tabCapture`, `offscreen`, native
messaging) and MDN (`AudioContext.setSinkId`). The spike re-checks them in
Brave.

- **Capturing a tab needs the user to invoke the extension on that tab**,
  for example by clicking its toolbar button. The API "can only be called
  after the user invokes an extension". Sona can't start a capture on its
  own, and captures don't survive a browser restart without another click.
- **A captured tab goes silent**: "audio in that tab will no longer be
  played to the user". The extension plays it, which is what lets it
  choose the device.
- Since Chrome 116 the service worker can get a stream ID and hand it to an
  **offscreen document**, which does the playback. An extension has one
  offscreen document at a time, so it holds every tab's audio. It must use
  the `USER_MEDIA` reason; `AUDIO_PLAYBACK` closes the document after 30 s
  of silence.
- **Choosing a non-default output (`setSinkId`) needs permission to access
  audio devices**, which the extension gets by asking for the microphone
  once. Device names, needed to match Sona's devices, come with that
  permission. The extension never records the microphone. It requests
  access, then stops the track immediately.
- Capture survives navigation within the tab and ends when the tab closes.
- **Native messaging** connects the extension to a local program,
  registered under `HKCU\Software\Google\Chrome\NativeMessagingHosts`.
  Messages to the extension are limited to 1 MB, which is ample because
  only control messages cross; the audio stays in the browser.

## Design

```
toolbar click ──▶ service worker ──stream ID──▶ offscreen document
   (popup)            │                           tab stream ─▶ gain ─▶ AudioContext(sinkId A)
                      │                                       └▶ gain ─▶ AudioContext(sinkId B)
                      │ native messaging (phase 2)
                      ▼
               sona.exe -browser-host ──named pipe──▶ Sona app (Apps page)
```

- **Routing a tab.** The user clicks Sona's toolbar button on a playing
  tab and picks one or more devices, as in the app. The offscreen document
  plays the tab's stream through one `AudioContext` per device, each with
  its own gain node for volume and mute. Choosing "Browser default" stops
  the capture, and Chrome plays the tab normally again.
- **Changing a routed tab** (other devices, volume, mute) needs no new
  click, because the capture continues. That is also what lets the Sona app
  control tabs once they are routed.
- **Remembering.** Routes are remembered per site (`youtube.com`). Because
  capture needs a click, a remembered route is preselected in the popup and
  applied with one click. A keyboard shortcut (an extension command) also
  counts as invoking the extension.
- **Sona integration (phase 2).** The extension starts
  `sona.exe -browser-host` through native messaging. That process forwards
  messages over a per-user named pipe to the running app, which lists
  routed tabs under the browser's card and can change their route,
  volume and mute. Audible tabs that aren't routed are shown with "click
  Sona in the browser toolbar to route this tab". A setting in Sona's
  Settings page registers the host for each browser.
- **Code.** Plain JavaScript Manifest V3 extension in `browser/chromium/`,
  with no build step. Its logic is tested with Node's built-in test runner
  in CI. Adding a second language to the repository gets an ADR.

## Risks the spike must answer

1. **Brave**: does it support `tabCapture` and offscreen documents, and
   which registry key does it read for native messaging hosts? Edge uses
   its own key.
2. **Latency**: Web Audio adds output buffering, so routed audio may lag
   video. If the delay is noticeable, lip-sync suffers. Measure it.
3. **Clock drift**: a tab played to a device other than the one Chrome
   renders on, for an hour, must not glitch.
4. **Protected media**: is DRM-protected audio (streaming services)
   captured, or silent?
5. **Cost**: CPU with three routed tabs, one copied to two devices.
6. **Indicator**: Chrome shows a capture indicator on captured tabs. Check
   it is acceptable to users.

## Phases

0. **Spike** (about 2 days). A minimal extension, loaded unpacked in Brave,
   that routes the current tab to a chosen device. It answers the risks
   above, and its findings go into an ADR with a go/no-go decision.
1. **Extension** (about 1 week). Popup with device chips, volume, mute and
   stop. A list of routed tabs, per-site memory, permission explanation,
   tests and CI.
2. **Sona integration** (about 1 week). A named-pipe interface in the app:
   the brief's well-defined local interface, also usable by other tools.
   The native-host mode, registration in Settings, and tabs on the Apps
   page. Tests use a fake extension end.
3. **Release**. Chrome Web Store and Edge Add-ons listings, a privacy
   policy covering the microphone permission and tab audio, docs, and a row
   in the platform matrix.

## Decisions

- Brave first, with Chrome, Edge and Chromium registered too, since they
  share the extension.
- The extension is loaded unpacked until it has store listings, which
  need developer accounts and a privacy policy.
- The one-time microphone permission is accepted as the cost of choosing
  devices, and explained where it is asked for.
