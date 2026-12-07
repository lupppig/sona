// Messages between the extension and the Sona app, which arrive through
// native messaging. Commands from Sona are validated here before anything
// acts on them.

export const HOST_NAME = 'com.sona.browser';
export const PROTOCOL_VERSION = 1;

/**
 * Validates a command from Sona and returns it in canonical form, or
 * throws. Commands only act on tabs the user has already routed; Sona
 * cannot start capturing a tab.
 * @param {unknown} msg
 */
export function parseCommand(msg) {
  if (typeof msg !== 'object' || msg === null) throw new Error('command is not an object');
  const m = /** @type {Record<string, unknown>} */ (msg);
  const tabId = m.tabId;
  if (!Number.isInteger(tabId) || /** @type {number} */ (tabId) < 0) throw new Error('command has no valid tabId');
  switch (m.type) {
    case 'route': {
      if (!Array.isArray(m.devices) || m.devices.some((d) => typeof d !== 'string' || d === '')) {
        throw new Error('route needs a list of device names');
      }
      return { type: 'route', tabId, devices: [...new Set(m.devices)] };
    }
    case 'volume':
      if (typeof m.volume !== 'number' || !(m.volume >= 0 && m.volume <= 1)) throw new Error('volume out of range');
      return { type: 'volume', tabId, volume: m.volume };
    case 'mute':
      if (typeof m.muted !== 'boolean') throw new Error('mute needs muted');
      return { type: 'mute', tabId, muted: m.muted };
    case 'stop':
      return { type: 'stop', tabId };
  }
  throw new Error(`unknown command ${String(m.type)}`);
}

/**
 * The state message sent to Sona: the routed tabs with their devices by
 * name, and how many other tabs are playing.
 * @param {string} browser
 * @param {Record<string, {title: string, site: string, volume: number, muted: boolean, outputs: {sinkId: string}[], error?: string}>} tabs
 * @param {{id: string, label: string}[]} devices
 * @param {number} otherAudible
 */
export function stateMessage(browser, tabs, devices, otherAudible) {
  const name = (id) => devices.find((d) => d.id === id)?.label ?? '';
  return {
    type: 'state',
    version: PROTOCOL_VERSION,
    browser,
    tabs: Object.entries(tabs).map(([id, t]) => ({
      tabId: Number(id),
      title: t.title,
      site: t.site,
      volume: t.volume,
      muted: t.muted,
      devices: t.outputs.map((o) => name(o.sinkId)).filter(Boolean),
      error: t.error ?? '',
    })),
    devices: devices.map((d) => d.label),
    otherAudible,
  };
}

/** Levels below this are reported as silence. About -80 dBFS. */
export const SILENCE = 1e-4;

/**
 * The peak of samples, linear in [0, 1].
 * @param {Float32Array} samples
 */
export function tabPeak(samples) {
  let peak = 0;
  for (const s of samples) {
    const a = Math.abs(s);
    if (a > peak) peak = a;
  }
  return Math.min(1, peak);
}

/**
 * The levels message sent to Sona: routed tabs' peaks, linear in [0, 1],
 * by tab ID. Tabs left out haven't changed from silence.
 * @param {Record<string, number>} levels
 */
export function levelsMessage(levels) {
  const out = {};
  for (const [id, l] of Object.entries(levels)) {
    if (Number.isFinite(l)) out[id] = Math.round(Math.max(0, Math.min(1, l)) * 1e4) / 1e4;
  }
  return { type: 'levels', version: PROTOCOL_VERSION, levels: out };
}
