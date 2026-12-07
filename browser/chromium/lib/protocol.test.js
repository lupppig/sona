import { test } from 'node:test';
import assert from 'node:assert/strict';
import { parseCommand, stateMessage, levelsMessage, tabPeak, PROTOCOL_VERSION } from './protocol.js';

test('parseCommand accepts valid commands', () => {
  assert.deepEqual(parseCommand({ type: 'route', tabId: 4, devices: ['A', 'B', 'A'] }), { type: 'route', tabId: 4, devices: ['A', 'B'] });
  assert.deepEqual(parseCommand({ type: 'route', tabId: 4, devices: [] }), { type: 'route', tabId: 4, devices: [] });
  assert.deepEqual(parseCommand({ type: 'volume', tabId: 1, volume: 0.25 }), { type: 'volume', tabId: 1, volume: 0.25 });
  assert.deepEqual(parseCommand({ type: 'mute', tabId: 1, muted: true }), { type: 'mute', tabId: 1, muted: true });
  assert.deepEqual(parseCommand({ type: 'stop', tabId: 0, extra: 'ignored' }), { type: 'stop', tabId: 0 });
});

test('parseCommand rejects malformed commands', () => {
  for (const bad of [
    null, 'route', [],
    { type: 'route', devices: ['A'] },
    { type: 'route', tabId: 1.5, devices: ['A'] },
    { type: 'route', tabId: -1, devices: ['A'] },
    { type: 'route', tabId: 1, devices: 'A' },
    { type: 'route', tabId: 1, devices: [''] },
    { type: 'volume', tabId: 1, volume: 2 },
    { type: 'volume', tabId: 1, volume: NaN },
    { type: 'mute', tabId: 1, muted: 'yes' },
    { type: 'capture', tabId: 1 },
  ]) {
    assert.throws(() => parseCommand(bad), undefined, JSON.stringify(bad));
  }
});

test('stateMessage names devices', () => {
  const msg = stateMessage('Brave', {
    7: { title: 'Song', site: 'youtube.com', volume: 0.5, muted: false, outputs: [{ sinkId: 'a' }, { sinkId: 'gone' }] },
  }, [{ id: 'a', label: 'Speakers' }], 2);
  assert.deepEqual(msg, {
    type: 'state', version: PROTOCOL_VERSION, browser: 'Brave',
    tabs: [{ tabId: 7, title: 'Song', site: 'youtube.com', volume: 0.5, muted: false, devices: ['Speakers'], error: '' }],
    devices: ['Speakers'], otherAudible: 2,
  });
});

test('tabPeak finds the largest magnitude', () => {
  assert.equal(tabPeak(new Float32Array([0.1, -0.5, 0.25])), 0.5);
  assert.equal(tabPeak(new Float32Array([])), 0);
  assert.equal(tabPeak(new Float32Array([1.5])), 1);
});

test('levelsMessage clamps and rounds levels', () => {
  assert.deepEqual(levelsMessage({ 3: 0.123456, 4: 2, 5: -1, 6: NaN }), {
    type: 'levels', version: PROTOCOL_VERSION, levels: { 3: 0.1235, 4: 1, 5: 0 },
  });
});
