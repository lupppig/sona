// The service worker relays between the popup and the offscreen document,
// which holds the captured audio. It keeps no state of its own: Chrome
// stops idle service workers, and the offscreen document lives as long as
// its captures.

const OFFSCREEN = 'offscreen.html';

async function ensureOffscreen() {
  if (await chrome.offscreen.hasDocument()) return;
  await chrome.offscreen.createDocument({
    url: OFFSCREEN,
    // USER_MEDIA has no lifetime limit; AUDIO_PLAYBACK would close the
    // document after 30 seconds of silence and end every capture.
    reasons: ['USER_MEDIA'],
    justification: 'Plays captured tab audio on the output devices the user chose.',
  });
}

function toOffscreen(msg) {
  return chrome.runtime.sendMessage({ ...msg, target: 'offscreen' });
}

async function handle(msg) {
  switch (msg.type) {
    case 'state':
      if (!(await chrome.offscreen.hasDocument())) return { tabs: {} };
      return toOffscreen({ type: 'state' });

    case 'route': {
      await ensureOffscreen();
      const state = await toOffscreen({ type: 'state' });
      if (msg.sinkIds.length === 0) {
        return toOffscreen({ type: 'stop', tabId: msg.tabId });
      }
      if (state.tabs[msg.tabId]) {
        // Already captured: only the devices change, no new capture.
        return toOffscreen({ type: 'setSinks', tabId: msg.tabId, sinkIds: msg.sinkIds });
      }
      // Valid because the user opened the popup on this tab (activeTab).
      // The ID is single-use and expires within seconds.
      const streamId = await chrome.tabCapture.getMediaStreamId({ targetTabId: msg.tabId });
      return toOffscreen({ type: 'start', tabId: msg.tabId, title: msg.title, streamId, sinkIds: msg.sinkIds });
    }

    case 'volume':
    case 'stop':
      if (!(await chrome.offscreen.hasDocument())) return { ok: true };
      return toOffscreen(msg);
  }
  throw new Error(`unknown message ${msg.type}`);
}

chrome.runtime.onMessage.addListener((msg, _sender, reply) => {
  if (msg.target !== 'service-worker') return false;
  handle(msg).then(reply, (err) => reply({ error: String(err?.message ?? err) }));
  return true; // reply asynchronously
});
