// Popup for the tab it was opened on. Opening it is what lets the
// extension capture that tab (activeTab), so routing starts from here.

const $ = (id) => document.getElementById(id);

function send(msg) {
  return chrome.runtime.sendMessage({ ...msg, target: 'service-worker' }).then((r) => {
    if (r?.error) throw new Error(r.error);
    return r;
  });
}

function showError(err) {
  $('error').textContent = err ? String(err.message ?? err) : '';
}

async function outputDevices() {
  const all = await navigator.mediaDevices.enumerateDevices();
  // "default" and "communications" are aliases of real devices.
  return all.filter((d) => d.kind === 'audiooutput' && d.deviceId !== 'communications' && d.deviceId !== 'default');
}

async function main() {
  const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
  $('tab-title').textContent = tab.title || tab.url;

  const perm = await navigator.permissions.query({ name: 'microphone' });
  if (perm.state !== 'granted') {
    $('needs-permission').hidden = false;
    // Permission prompts close with the popup, so ask from a tab.
    $('grant').onclick = () => chrome.tabs.create({ url: 'permission.html' });
    return;
  }
  const devices = await outputDevices();
  let state = await send({ type: 'state' });

  const render = () => {
    const mine = state.tabs[tab.id];
    const chosen = mine ? mine.outputs.map((o) => o.sinkId) : [];

    const list = $('devices');
    list.replaceChildren();
    const addRow = (label, checked, onChange) => {
      const row = document.createElement('label');
      row.className = 'device';
      const box = document.createElement('input');
      box.type = 'checkbox';
      box.checked = checked;
      box.onchange = () => onChange(box.checked).catch(showError);
      const text = document.createElement('span');
      text.textContent = label;
      row.append(box, text);
      list.append(row);
    };
    addRow('Browser default (not routed)', chosen.length === 0, async (on) => {
      if (on) state = await send({ type: 'route', tabId: tab.id, sinkIds: [] });
      render();
    });
    // A captured tab is silent in the browser, so every chosen device
    // plays the same captured audio; none is the "original".
    for (const d of devices) {
      addRow(d.label || 'Unnamed device', chosen.includes(d.deviceId), async (on) => {
        const next = on ? [...chosen, d.deviceId] : chosen.filter((id) => id !== d.deviceId);
        showError(null);
        state = await send({ type: 'route', tabId: tab.id, sinkIds: next, title: tab.title });
        render();
      });
    }

    $('controls').hidden = !mine;
    if (mine) {
      $('volume').value = Math.round(mine.volume * 100);
      $('volume').oninput = () => send({ type: 'volume', tabId: tab.id, volume: $('volume').value / 100 }).catch(showError);
      $('mute').checked = mine.muted;
      $('mute').onchange = () => send({ type: 'volume', tabId: tab.id, muted: $('mute').checked }).catch(showError);
      const name = (id) => devices.find((d) => d.deviceId === id)?.label ?? id;
      $('diag').textContent = mine.outputs
        .map((o) => `${name(o.sinkId)}: ${o.state}, web audio +${o.baseLatencyMs} ms, output +${o.outputLatencyMs} ms`)
        .join('\n');
    }

    const others = Object.entries(state.tabs).filter(([id]) => Number(id) !== tab.id);
    $('others').hidden = others.length === 0;
    $('other-list').replaceChildren(...others.map(([id, t]) => {
      const row = document.createElement('div');
      row.className = 'row';
      const text = document.createElement('span');
      text.className = 'title';
      text.style.flex = '1';
      text.textContent = t.title;
      const stop = document.createElement('button');
      stop.className = 'quiet';
      stop.textContent = 'Stop';
      stop.onclick = async () => {
        state = await send({ type: 'stop', tabId: Number(id) }).catch(showError) ?? state;
        render();
      };
      row.append(text, stop);
      return row;
    }));
  };
  render();
}

main().catch(showError);
