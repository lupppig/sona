// Holds every captured tab. Each tab's stream plays through one AudioContext
// per chosen device, each with a gain node for volume and mute, so a tab can
// play on several devices at once. Chrome silences a captured tab itself,
// so nothing plays twice.

import { outputDevices, resolveDevices, clampVolume } from './lib/routes.js';

/**
 * @typedef {{ctx: AudioContext, gain: GainNode}} Output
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
  ctx.createMediaStreamSource(tab.stream).connect(gain).connect(ctx.destination);
  if (ctx.state !== 'running') await ctx.resume();
  tab.outputs.set(sinkId, { ctx, gain });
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
