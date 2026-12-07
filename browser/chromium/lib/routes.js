// Pure logic shared by the extension's pages, kept free of browser APIs so
// it can be tested with Node.

/**
 * The site a tab belongs to, for remembering routes: its host name without
 * a leading "www.". Empty for pages that aren't on the web.
 * @param {string | undefined} url
 */
export function siteOf(url) {
  try {
    const u = new URL(url ?? '');
    if (u.protocol !== 'http:' && u.protocol !== 'https:') return '';
    return u.hostname.replace(/^www\./, '');
  } catch {
    return '';
  }
}

/**
 * Output devices a user can choose: real devices, without the browser's
 * "default" and "communications" aliases.
 * @param {{deviceId: string, kind: string, label: string}[]} devices
 */
export function outputDevices(devices) {
  return devices
    .filter((d) => d.kind === 'audiooutput' && d.deviceId !== 'default' && d.deviceId !== 'communications')
    .map((d) => ({ id: d.deviceId, label: d.label }));
}

/**
 * Finds the devices a route names among those available. A device is
 * matched by its browser ID, or else by its name, which is what Sona and a
 * route remembered before the ID changed know it by. Names that match
 * nothing are returned as missing.
 * @param {{id?: string, label: string}[]} wanted
 * @param {{id: string, label: string}[]} available
 */
export function resolveDevices(wanted, available) {
  const ids = [];
  const missing = [];
  for (const w of wanted) {
    const d = available.find((a) => w.id && a.id === w.id) ?? available.find((a) => a.label === w.label);
    if (d && !ids.includes(d.id)) ids.push(d.id);
    else if (!d) missing.push(w.label);
  }
  return { ids, missing };
}

/** Clamps a volume to [0, 1]; anything that isn't a number becomes 1. */
export function clampVolume(v) {
  return typeof v === 'number' && Number.isFinite(v) ? Math.min(1, Math.max(0, v)) : 1;
}
