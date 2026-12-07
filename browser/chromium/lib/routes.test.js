import { test } from 'node:test';
import assert from 'node:assert/strict';
import { siteOf, outputDevices, resolveDevices, clampVolume } from './routes.js';

test('siteOf', () => {
  assert.equal(siteOf('https://www.youtube.com/watch?v=x'), 'youtube.com');
  assert.equal(siteOf('http://open.spotify.com/'), 'open.spotify.com');
  assert.equal(siteOf('chrome://extensions'), '');
  assert.equal(siteOf(undefined), '');
  assert.equal(siteOf('not a url'), '');
});

test('outputDevices drops inputs and aliases', () => {
  const got = outputDevices([
    { deviceId: 'default', kind: 'audiooutput', label: 'Default - Speakers' },
    { deviceId: 'communications', kind: 'audiooutput', label: 'Communications - Headset' },
    { deviceId: 'a', kind: 'audiooutput', label: 'Speakers' },
    { deviceId: 'm', kind: 'audioinput', label: 'Microphone' },
  ]);
  assert.deepEqual(got, [{ id: 'a', label: 'Speakers' }]);
});

test('resolveDevices matches by ID, then by name', () => {
  const available = [{ id: 'a', label: 'Speakers' }, { id: 'b', label: 'Headset' }];
  assert.deepEqual(resolveDevices([{ id: 'b', label: 'Old name' }], available), { ids: ['b'], missing: [] });
  assert.deepEqual(resolveDevices([{ id: 'gone', label: 'Speakers' }], available), { ids: ['a'], missing: [] });
  assert.deepEqual(resolveDevices([{ label: 'Headset' }, { label: 'Headset' }], available), { ids: ['b'], missing: [] });
  assert.deepEqual(resolveDevices([{ label: 'TV' }], available), { ids: [], missing: ['TV'] });
});

test('clampVolume', () => {
  assert.equal(clampVolume(0.5), 0.5);
  assert.equal(clampVolume(2), 1);
  assert.equal(clampVolume(-1), 0);
  assert.equal(clampVolume(NaN), 1);
  assert.equal(clampVolume('0.5'), 1);
});
