// The word beside a key's number that says which streaming service it plays
// (Spotify, Deezer, iHeartRadio, Pandora). A radio key and a key with music
// from the home carry none, no colour goes with it (a dot read like a status),
// and no key gets taller for it.
//
//   E2E_PORT=4231 npx playwright test specs/desktop-key-service-word.spec.mjs
//   E2E_SHOTS=<dir> also saves the keys.

import { test, expect } from '../fixtures.mjs';
import { settle } from '../helpers/clock.mjs';

const SHOTS = process.env.E2E_SHOTS || '';
const native = (slot, name, source, label) => ({
  slot, name, type: 'native', stream_url: '', source: label,
  native: { source, location: `loc-${slot}`, itemName: name },
});
const KEYS = [
  { slot: 1, name: 'Jazz24', type: 'radio', stream_url: 'http://demobox.local:8888/stream/1' },
  { slot: 2, name: 'Eclectic mix', type: 'spotify', stream_url: '', uri: 'spotify:playlist:demo2', account: '' },
  native(3, 'Flow', 'DEEZER', 'Deezer'),
  native(4, 'Rock Classics', 'IHEART', 'iHeartRadio'),
  native(5, 'Blues Radio', 'PANDORA', 'Pandora'),
  { slot: 6, name: 'Manhattan Project', type: 'queue', stream_url: '', source: 'MinimServer[Eileen]' },
];
const WORDS = ['', 'Spotify', 'Deezer', 'iHeartRadio', 'Pandora', ''];

// words is the service word of each key, checked to be painted in full.
const words = (page, sel) => page.locator('#presets .preset').evaluateAll((els, s) => els.slice(0, 6).map((el) => {
  const w = el.querySelector(s);
  if (!w) return '';
  const num = w.closest('.num').getBoundingClientRect();
  return w.getBoundingClientRect().right <= num.right + 1 ? w.textContent : `${w.textContent} (cut)`;
}), sel);

for (const ui2 of [false, true]) {
  test.describe(`desktop, ${ui2 ? 'UI 2.0' : 'classic'}`, () => {
    test.use({ ui2, fakeClock: true, viewport: { width: 1000, height: 640 }, scenario: { presets: { livingRoom: KEYS } } });
    test('streaming keys name their service', async ({ app }) => {
      const { page } = app;
      await settle(page, 9_000);
      expect(await words(page, '.key-service')).toEqual(WORDS);
      if (SHOTS) await page.locator('#presets').screenshot({ path: `${SHOTS}/service-${ui2 ? 'ui2' : 'classic'}.png` });
    });
  });
}
