// The word beside a key's number that says which streaming service it plays
// (Spotify, Deezer, iHeartRadio, Pandora). A radio key and a key with music
// from the home carry none, no colour goes with it (a dot read like a status),
// and no key gets taller for it.
//
//   E2E_PORT=4231 npx playwright test specs/phone-key-service-word.spec.mjs
//   E2E_SHOTS=<dir> also saves the keys.

import { test, expect } from '../fixtures.mjs';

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
// The second row of keys has the longest number, "#10 (4 ×2)", and a name of
// three lines lifts the number to the height of the dots.
const ROW2 = KEYS.map((k) => ({ ...k, slot: k.slot + 6, name: 'Rock Classics from the Seventies' }));
const WORDS = ['', 'Spotify', 'Deezer', 'iHeartRadio', 'Pandora', ''];

// words is the service word of each key, checked to be painted in full.
const words = (page, sel) => page.locator('#presets .preset').evaluateAll((els, s) => els.slice(0, 6).map((el) => {
  const w = el.querySelector(s);
  if (!w) return '';
  const num = w.closest('.num').getBoundingClientRect();
  return w.getBoundingClientRect().right <= num.right + 1 ? w.textContent : `${w.textContent} (cut)`;
}), sel);

for (const [row, keys] of [[1, KEYS], [2, [...KEYS, ...ROW2]]]) test.describe(`phone, row ${row}`, () => {
  test.use({ phoneOverrides: { '/api/presets': { body: keys } } });
  for (const width of [320, 390]) {
    test(`streaming keys name their service at ${width}px`, async ({ phone }) => {
      const { page } = phone;
      await page.setViewportSize({ width, height: 844 });
      if (row === 2) await page.getByRole('button', { name: /2×/ }).first().click();
      await expect(page.locator(`#presets .preset[data-slot="${row === 2 ? 12 : 6}"]`)).toBeVisible();
      await expect(page.locator('#presets .preset .svc')).toHaveCount(4);
      expect(await words(page, '.svc')).toEqual(WORDS);
      // Clear of the three dots painted in the middle of the corner button.
      const overlaps = await page.locator('#presets .preset').evaluateAll((els) => els.filter((el) => {
        const w = el.querySelector('.svc'), b = el.querySelector('.ren');
        if (!w || !b) return false;
        const a = w.getBoundingClientRect(), c = b.getBoundingClientRect();
        const x = (c.left + c.right) / 2, y = (c.top + c.bottom) / 2;
        return a.right > x - 8 && a.left < x + 8 && a.bottom > y - 3 && a.top < y + 3;
      }).map((el) => el.dataset.slot));
      expect(overlaps).toEqual([]);
      if (SHOTS) await page.locator('#presets').screenshot({ path: `${SHOTS}/service-phone-${row}-${width}.png` });
    });
  }
});
