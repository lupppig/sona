// The service worker coordinates the extension. It gets capture stream IDs
// for tabs the user invoked the extension on, relays to the offscreen
// document that plays captured tabs, remembers routes per site, and keeps
// the connection to the Sona app.
//
// It keeps no state that matters across restarts: Chrome stops idle
// service workers. Captures live in the offscreen document and remembered
// routes in storage.

import { HOST_NAME, parseCommand, stateMessage, levelsMessage } from './lib/protocol.js';
import { siteOf } from './lib/routes.js';

const OFFSCREEN = 'offscreen.html';
const BADGE_COLOR = '#4f46e5';

// --- Offscreen document ---------------------------------------------------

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

async function offscreen(msg) {
  await ensureOffscreen();
  const reply = await chrome.runtime.sendMessage({ ...msg, target: 'offscreen' });
  if (reply?.error) throw new Error(reply.error);
  return reply;
}

// --- Remembered routes ------------------------------------------------------

/** @returns {Promise<Record<string, {id: string, label: string}[]>>} */
async function rememberedRoutes() {
  return (await chrome.storage.local.get('routes')).routes ?? {};
}

async function remember(site, devices) {
  if (!site) return;
  const routes = await rememberedRoutes();
  if (devices.length) routes[site] = devices;
  else delete routes[site];
  await chrome.storage.local.set({ routes });
}

// --- Routing ----------------------------------------------------------------

/**
 * Routes a tab to devices ({id?, label}), starting a capture if the tab
 * isn't captured yet. Starting needs the user to have invoked the extension
 * on the tab (popup or keyboard shortcut); changing a running capture
 * doesn't.
 */
async function route(tab, devices) {
  const { tabs } = await offscreen({ type: 'state' });
  if (devices.length === 0) {
    await offscreen({ type: 'stop', tabId: tab.id });
  } else if (tabs[tab.id]) {
    await offscreen({ type: 'setSinks', tabId: tab.id, devices });
  } else {
    // Single-use and valid for a few seconds.
    const streamId = await chrome.tabCapture.getMediaStreamId({ targetTabId: tab.id });
    await offscreen({ type: 'start', tabId: tab.id, title: tab.title ?? '', site: siteOf(tab.url), streamId, devices });
  }
  await changed();
}

async function changed() {
  const { tabs } = (await chrome.offscreen.hasDocument()) ? await offscreen({ type: 'state' }) : { tabs: {} };
  for (const [id, t] of Object.entries(tabs)) {
    chrome.action.setBadgeText({ tabId: Number(id), text: t.error ? '!' : 'ON' }).catch(() => {});
  }
  await pushState(tabs);
}

// --- Connection to the Sona app ---------------------------------------------

/** @type {chrome.runtime.Port | null} */
let sona = null;
let lastConnectAttempt = 0;

/** Connects to the Sona app's native messaging host, at most every 30 s. */
function connectSona() {
  if (sona || Date.now() - lastConnectAttempt < 30_000) return;
  lastConnectAttempt = Date.now();
  let port;
  try {
    port = chrome.runtime.connectNative(HOST_NAME);
  } catch (err) {
    console.info('Sona app not reachable:', err);
    return;
  }
  sona = port;
  port.onMessage.addListener((msg) => {
    handleCommand(msg).catch((err) => console.warn('command from Sona failed:', err));
  });
  port.onDisconnect.addListener(() => {
    // Usually the Sona app isn't installed, or browser integration is off.
    console.info('Sona app disconnected:', chrome.runtime.lastError?.message ?? '');
    if (sona === port) sona = null;
  });
  changed().catch(() => {});
}

function browserName() {
  const brands = navigator.userAgentData?.brands ?? [];
  const named = brands.find((b) => b.brand !== 'Chromium' && !/not.a.brand/i.test(b.brand));
  return named?.brand.replace(/^Google /, '') ?? 'Chromium';
}

async function pushState(tabs) {
  if (!sona) return;
  const devices = (await chrome.offscreen.hasDocument()) ? (await offscreen({ type: 'devices' })).devices : [];
  // Without the "tabs" permission, other tabs' titles and addresses aren't
  // visible to the extension, so Sona only learns how many are playing.
  const audible = await chrome.tabs.query({ audible: true });
  const others = audible.filter((t) => !(t.id in tabs)).length;
  sona?.postMessage(stateMessage(browserName(), tabs, devices, others));
}

async function handleCommand(msg) {
  if (msg?.type === 'hello') return changed(); // the app (re)started
  const cmd = parseCommand(msg);
  const { tabs } = await offscreen({ type: 'state' });
  if (!tabs[cmd.tabId]) throw new Error(`tab ${cmd.tabId} is not routed; it must be routed from the browser first`);
  switch (cmd.type) {
    case 'route': {
      const devices = cmd.devices.map((label) => ({ label }));
      if (devices.length) await offscreen({ type: 'setSinks', tabId: cmd.tabId, devices });
      else await offscreen({ type: 'stop', tabId: cmd.tabId });
      await remember(tabs[cmd.tabId].site, devices);
      break;
    }
    case 'volume':
      await offscreen({ type: 'volume', tabId: cmd.tabId, volume: cmd.volume });
      break;
    case 'mute':
      await offscreen({ type: 'volume', tabId: cmd.tabId, muted: cmd.muted });
      break;
    case 'stop':
      await offscreen({ type: 'stop', tabId: cmd.tabId });
      break;
  }
  await changed();
}

// --- Events -------------------------------------------------------------------

async function handlePopup(msg) {
  switch (msg.type) {
    case 'popup-state': {
      const { tabs } = (await chrome.offscreen.hasDocument()) ? await offscreen({ type: 'state' }) : { tabs: {} };
      const remembered = (await rememberedRoutes())[siteOf(msg.url)] ?? [];
      return { tabs, remembered, sonaConnected: sona !== null };
    }
    case 'route':
      await route(msg.tab, msg.devices);
      await remember(siteOf(msg.tab.url), msg.devices);
      return offscreen({ type: 'state' });
    case 'volume':
      await offscreen(msg);
      await changed();
      return offscreen({ type: 'state' });
  }
  throw new Error(`unknown message ${msg.type}`);
}

chrome.runtime.onMessage.addListener((msg, _sender, reply) => {
  if (msg.target !== 'service-worker') return false;
  if (msg.type === 'levels') {
    sona?.postMessage(levelsMessage(msg.levels));
    return false;
  }
  if (msg.type === 'ended' || msg.type === 'devices-changed') {
    if (msg.tabId !== undefined) chrome.action.setBadgeText({ tabId: msg.tabId, text: '' }).catch(() => {});
    changed().catch(() => {});
    return false;
  }
  connectSona();
  handlePopup(msg).then(reply, (err) => reply({ error: String(err?.message ?? err) }));
  return true; // reply asynchronously
});

// The keyboard shortcut counts as invoking the extension on the tab, so it
// can start a capture with the site's remembered route.
chrome.commands.onCommand.addListener(async (command, tab) => {
  if (command !== 'route-tab' || !tab?.id) return;
  const devices = (await rememberedRoutes())[siteOf(tab.url)];
  if (!devices?.length) {
    chrome.action.setBadgeText({ tabId: tab.id, text: '?' }).catch(() => {});
    return;
  }
  await route(tab, devices).catch((err) => {
    console.warn('routing with the shortcut failed:', err);
    chrome.action.setBadgeText({ tabId: tab.id, text: '!' }).catch(() => {});
  });
});

let audibleTimer;
chrome.tabs.onUpdated.addListener((_id, info) => {
  if (!('audible' in info) || !sona) return;
  clearTimeout(audibleTimer);
  audibleTimer = setTimeout(() => changed().catch(() => {}), 300);
});

chrome.action.setBadgeBackgroundColor({ color: BADGE_COLOR });
chrome.runtime.onStartup.addListener(connectSona);
chrome.runtime.onInstalled.addListener(connectSona);
connectSona();
