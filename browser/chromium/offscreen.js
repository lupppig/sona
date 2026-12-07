// Holds every captured tab. Each tab's stream is played through one
// AudioContext per chosen device, each with a gain node for volume, so a
// tab can play on several devices at once.

/** @type {Map<number, {title: string, stream: MediaStream, volume: number, muted: boolean, outputs: Map<string, {ctx: AudioContext, gain: GainNode}>}>} */
const tabs = new Map();

async function addOutput(tab, sinkId) {
  // Chrome needs sinkId '' for the default device.
  const ctx = new AudioContext({ sinkId: sinkId === 'default' ? '' : sinkId, latencyHint: 'interactive' });
  const gain = ctx.createGain();
  gain.gain.value = tab.muted ? 0 : tab.volume;
  ctx.createMediaStreamSource(tab.stream).connect(gain).connect(ctx.destination);
  if (ctx.state !== 'running') await ctx.resume();
  tab.outputs.set(sinkId, { ctx, gain });
}

async function setSinks(tabId, sinkIds) {
  const tab = tabs.get(tabId);
  if (!tab) throw new Error(`tab ${tabId} is not captured`);
  for (const [sinkId, out] of tab.outputs) {
    if (!sinkIds.includes(sinkId)) {
      await out.ctx.close();
      tab.outputs.delete(sinkId);
    }
  }
  for (const sinkId of sinkIds) {
    if (!tab.outputs.has(sinkId)) await addOutput(tab, sinkId);
  }
}

async function start({ tabId, title, streamId, sinkIds }) {
  const stream = await navigator.mediaDevices.getUserMedia({
    audio: { mandatory: { chromeMediaSource: 'tab', chromeMediaSourceId: streamId } },
    video: false,
  });
  const tab = { title, stream, volume: 1, muted: false, outputs: new Map() };
  tabs.set(tabId, tab);
  // The track ends when the tab closes.
  stream.getAudioTracks()[0].addEventListener('ended', () => stop(tabId));
  try {
    await setSinks(tabId, sinkIds);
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
  if (!tab) return;
  if (volume !== undefined) tab.volume = volume;
  if (muted !== undefined) tab.muted = muted;
  for (const out of tab.outputs.values()) {
    out.gain.gain.setTargetAtTime(tab.muted ? 0 : tab.volume, out.ctx.currentTime, 0.015);
  }
}

function state() {
  const out = {};
  for (const [tabId, tab] of tabs) {
    out[tabId] = {
      title: tab.title,
      volume: tab.volume,
      muted: tab.muted,
      outputs: [...tab.outputs].map(([sinkId, o]) => ({
        sinkId,
        // What Web Audio adds before the device: the spike's latency answer.
        baseLatencyMs: Math.round(o.ctx.baseLatency * 1000),
        outputLatencyMs: Math.round((o.ctx.outputLatency ?? 0) * 1000),
        state: o.ctx.state,
      })),
    };
  }
  return { tabs: out };
}

async function handle(msg) {
  switch (msg.type) {
    case 'state': return state();
    case 'start': await start(msg); return state();
    case 'setSinks': await setSinks(msg.tabId, msg.sinkIds); return state();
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
