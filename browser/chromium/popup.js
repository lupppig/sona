// Popup for the tab it was opened on. Opening it invokes the extension on
// that tab (activeTab), which is what allows capturing it, so routing a tab
// starts here or with the keyboard shortcut.

import { outputDevices } from './lib/routes.js';

const $ = (id) => document.getElementById(id);

async function send(msg) {
  const reply = await chrome.runtime.sendMessage({ ...msg, target: 'service-worker' });
  if (reply?.error) throw new Error(reply.error);
  return reply;
}

function showError(err) {
  $('error').textContent = err ? String(err.message ?? err) : '';
}

function el(tag, props, ...children) {
  const e = Object.assign(document.createElement(tag), props);
  e.append(...children);
  return e;
}

async function main() {
  const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
  $('tab-title').textContent = tab.title || tab.url || '';

  const perm = await navigator.permissions.query({ name: 'microphone' });
  if (perm.state !== 'granted') {
    $('needs-permission').hidden = false;
    // Permission prompts close with the popup, so ask from a tab.
    $('grant').onclick = () => chrome.tabs.create({ url: 'permission.html' });
    return;
  }
  const devices = outputDevices(await navigator.mediaDevices.enumerateDevices());
  let { tabs, remembered, sonaConnected } = await send({ type: 'popup-state', url: tab.url });
  $('sona').textContent = sonaConnected ? 'Connected to the Sona app.' : 'Sona app not connected.';

  const routeTo = async (chosen) => {
    showError(null);
    ({ tabs } = await send({ type: 'route', tab: { id: tab.id, title: tab.title, url: tab.url }, devices: chosen }));
    remembered = chosen;
    render();
  };

  const render = () => {
    const mine = tabs[tab.id];
    const chosen = mine ? mine.outputs.map((o) => o.sinkId) : [];
    const name = (id) => devices.find((d) => d.id === id)?.label ?? 'Unknown device';

    // Offer the site's remembered route when the tab isn't routed yet.
    const offer = !mine && remembered.length > 0;
    $('remembered').hidden = !offer;
    if (offer) {
      $('remembered-text').textContent = `Last time on this site: ${remembered.map((d) => d.label).join(', ')}`;
      $('apply').onclick = () => routeTo(remembered).catch(showError);
    }

    const row = (label, checked, onChange) => {
      const box = el('input', { type: 'checkbox', checked });
      box.onchange = () => onChange(box.checked).catch(showError);
      return el('label', { className: 'device' }, box, el('span', { textContent: label }));
    };
    $('devices').replaceChildren(
      row('Browser default (not routed)', chosen.length === 0, async (on) => {
        if (on) await routeTo([]);
        else render();
      }),
      // A captured tab is silent in the browser, so every chosen device
      // plays the same captured audio.
      ...devices.map((d) => row(d.label || 'Unnamed device', chosen.includes(d.id), (on) => {
        const next = on ? [...chosen, d.id] : chosen.filter((id) => id !== d.id);
        return routeTo(next.map((id) => ({ id, label: name(id) })));
      })),
    );

    $('controls').hidden = !mine;
    if (mine) {
      $('volume').value = Math.round(mine.volume * 100);
      $('volume').oninput = () => send({ type: 'volume', tabId: tab.id, volume: $('volume').value / 100 }).catch(showError);
      $('mute').checked = mine.muted;
      $('mute').onchange = () => send({ type: 'volume', tabId: tab.id, muted: $('mute').checked }).catch(showError);
      $('diag').textContent = mine.outputs.map((o) => `${name(o.sinkId)}: +${o.latencyMs} ms`).join('\n');
      if (mine.error) showError(mine.error);
    }

    const others = Object.entries(tabs).filter(([id]) => Number(id) !== tab.id);
    $('others').hidden = others.length === 0;
    $('other-list').replaceChildren(...others.map(([id, t]) => {
      const stop = el('button', { className: 'quiet', textContent: 'Stop' });
      stop.onclick = async () => {
        try {
          ({ tabs } = await send({ type: 'route', tab: { id: Number(id), url: '' }, devices: [] }));
        } catch (err) {
          showError(err);
        }
        render();
      };
      return el('div', { className: 'row' }, el('span', { className: 'title grow', textContent: t.title || t.site }), stop);
    }));
  };
  render();
}

main().catch(showError);
