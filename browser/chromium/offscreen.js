// Holds every captured tab. Each tab's stream plays through one AudioContext
// per chosen device, each with a gain node for volume and mute, so a tab can
// play on several devices at once. Chrome silences a captured tab itself,
// so nothing plays twice.

import { outputDevices, resolveDevices, clampVolume } from './lib/routes.js';
import { tabPeak, SILENCE } from './lib/protocol.js';

/**
 * @typedef {{ctx: AudioContext, gain: GainNode, analyser: AnalyserNode}} Output
 * @typedef {{title: string, site: string, stream: MediaStream, volume: number, muted: boolean, error: string, outputs: Map<string, Output>}} Tab
 */

/** @type {Map<number, Tab>} */
const tabs = new Map();

async function devices() {
  return outputDevices(await navigator.mediaDevices.enumerateDevices());
}

async function addOutput(tab, sinkId) {
  const ctx = new AudioContext({ sinkId, latencyHint: 'interactive' });
  const gain = ctx.createGain();
  gain.gain.value = tab.muted ? 0 : tab.volume;
  const source = ctx.createMediaStreamSource(tab.stream);
  source.connect(gain).connect(ctx.destination);
  // Taps the tab before its volume, for the level Sona shows.
  const analyser = ctx.createAnalyser();
  analyser.fftSize = 2048;
  source.connect(analyser);
  if (ctx.state !== 'running') await ctx.resume();
  tab.outputs.set(sinkId, { ctx, gain, analyser });
}

/** Plays tab on the wanted devices ({id?, label}), and no others. */
async function setSinks(tabId, wanted) {
  const tab = tabs.get(tabId);
  if (!tab) throw new Error(`tab ${tabId} is not routed`);
  const { ids, missing } = resolveDevices(wanted, await devices());
  tab.error = missing.length ? `Not connected: ${missing.join(', ')}` : '';
  for (const [sinkId, out] of tab.outputs) {
    if (!ids.includes(sinkId)) {
      tab.outputs.delete(sinkId);
      await out.ctx.close();
    }
  }
  for (const id of ids) {
    if (!tab.outputs.has(id)) await addOutput(tab, id);
  }
}

async function start({ tabId, title, site, streamId, devices: wanted }) {
  const stream = await navigator.mediaDevices.getUserMedia({
    audio: { mandatory: { chromeMediaSource: 'tab', chromeMediaSourceId: streamId } },
    video: false,
  });
  tabs.set(tabId, { title, site, stream, volume: 1, muted: false, error: '', outputs: new Map() });
  // The track ends when the tab closes.
  stream.getAudioTracks()[0].addEventListener('ended', () => {
    stop(tabId).then(() => chrome.runtime.sendMessage({ target: 'service-worker', type: 'ended', tabId }));
  });
  try {
    await setSinks(tabId, wanted);
  } catch (err) {
    await stop(tabId);
    throw err;
  }
}

async function stop(tabId) {
  const tab = tabs.get(tabId);
  if (!tab) return;
  tabs.delete(tabId);
  for (const out of tab.outputs.values()) await out.ctx.close();
  // Ending the capture gives the tab its own playback back.
  tab.stream.getTracks().forEach((t) => t.stop());
}

function setVolume({ tabId, volume, muted }) {
  const tab = tabs.get(tabId);
  if (!tab) throw new Error(`tab ${tabId} is not routed`);
  if (volume !== undefined) tab.volume = clampVolume(volume);
  if (muted !== undefined) tab.muted = Boolean(muted);
  for (const out of tab.outputs.values()) {
    // A short ramp, so changes don't click.
    out.gain.gain.setTargetAtTime(tab.muted ? 0 : tab.volume, out.ctx.currentTime, 0.015);
  }
}

function state() {
  const out = {};
  for (const [tabId, tab] of tabs) {
    out[tabId] = {
      title: tab.title,
      site: tab.site,
      volume: tab.volume,
      muted: tab.muted,
      error: tab.error,
      outputs: [...tab.outputs].map(([sinkId, o]) => ({
        sinkId,
        // Delay Web Audio adds before the device, shown in the popup.
        latencyMs: Math.round((o.ctx.baseLatency + (o.ctx.outputLatency ?? 0)) * 1000),
        state: o.ctx.state,
      })),
    };
  }
  return { tabs: out };
}

// --- Levels -------------------------------------------------------------------

const LEVEL_INTERVAL_MS = 50;
const samples = new Float32Array(2048);
/** Tabs whose last reported level wasn't silence. */
const loud = new Set();

/** The tab's peak since the last read, after its volume and mute. */
function level(tab) {
  const out = tab.outputs.values().next().value;
  if (!out || tab.muted) return 0;
  out.analyser.getFloatTimeDomainData(samples);
  return tabPeak(samples) * tab.volume;
}

// Reports levels 20 times a second while a routed tab plays. Silence is
// reported once, so a quiet browser sends nothing.
setInterval(() => {
  const levels = {};
  let send = false;
  for (const [tabId, tab] of tabs) {
    const l = level(tab);
    if (l < SILENCE && !loud.has(tabId)) continue;
    levels[tabId] = l;
    send = true;
    if (l < SILENCE) loud.delete(tabId);
    else loud.add(tabId);
  }
  for (const tabId of loud) {
    if (!tabs.has(tabId)) loud.delete(tabId);
  }
  if (send) chrome.runtime.sendMessage({ target: 'service-worker', type: 'levels', levels }).catch(() => {});
}, LEVEL_INTERVAL_MS);

async function handle(msg) {
  switch (msg.type) {
    case 'state': return state();
    case 'devices': return { devices: await devices() };
    case 'start': await start(msg); return state();
    case 'setSinks': await setSinks(msg.tabId, msg.devices); return state();
    case 'stop': await stop(msg.tabId); return state();
    case 'volume': setVolume(msg); return state();
  }
  throw new Error(`unknown message ${msg.type}`);
}

chrome.runtime.onMessage.addListener((msg, _sender, reply) => {
  if (msg.target !== 'offscreen') return false;
  handle(msg).then(reply, (err) => reply({ error: String(err?.message ?? err) }));
  return true;
});

navigator.mediaDevices.addEventListener('devicechange', () => {
  chrome.runtime.sendMessage({ target: 'service-worker', type: 'devices-changed' });
});
