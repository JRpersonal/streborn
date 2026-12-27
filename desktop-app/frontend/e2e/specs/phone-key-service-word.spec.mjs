// The word beside a key's number that says where its music comes from (#2796):
// Radio, Library or the streaming service (Spotify, Deezer, iHeartRadio,
// Pandora). No colour goes with it (a dot read like a status), it is painted
// in full on every key, and one switch in the keys' menu hides it.
//
//   E2E_PORT=4231 npx playwright test specs/phone-key-service-word.spec.mjs
//   E2E_SHOTS=<dir> also saves the keys.

import { readFileSync } from 'node:fs';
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
const WORDS = ['Radio', 'Spotify', 'Deezer', 'iHeartRadio', 'Pandora', 'Library'];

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
    test(`every key names its source at ${width}px`, async ({ phone }) => {
      const { page } = phone;
      await page.setViewportSize({ width, height: 844 });
      if (row === 2) await page.getByRole('button', { name: /2×/ }).first().click();
      await expect(page.locator(`#presets .preset[data-slot="${row === 2 ? 12 : 6}"]`)).toBeVisible();
      await expect(page.locator('#presets .preset .svc')).toHaveCount(6);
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

test.describe('the switch', () => {
  // A single track from the library is a radio-shaped key with a source.
  const TRACK = { slot: 1, name: 'Paper Boats', type: 'radio', stream_url: 'http://192.0.2.60:8200/MediaItems/1.flac', source: 'MinimServer' };
  test.use({ phoneOverrides: { '/api/presets': { body: [TRACK, ...KEYS.slice(1)] } } });

  test('hides the source on all keys, with the keyboard too, and is remembered', async ({ phone }) => {
    const { page } = phone;
    const word = page.locator('#presets .svc');
    await expect(word.first()).toHaveText('Library');
    await page.locator('#btnKeyActs').click();
    const sw = page.getByRole('menuitemcheckbox', { name: 'Show source on keys' });
    await expect(sw).toHaveAttribute('aria-checked', 'true');
    if (SHOTS) await page.screenshot({ path: `${SHOTS}/source-switch.png` });
    await sw.click();
    await expect(page.locator('#keyActsMenu')).toBeHidden();
    for (const w of await word.all()) await expect(w).toBeHidden();
    await expect(page.locator('#presets .preset .num').first()).toHaveText(/^#1/);
    await page.reload();
    await expect(page.locator('#presets .preset')).toHaveCount(6);
    await expect(word.first()).toBeHidden();
    await page.locator('#btnKeyActs').focus();
    await page.keyboard.press('ArrowUp');
    await expect(sw).toBeFocused();
    await expect(sw).toHaveAttribute('aria-checked', 'false');
    await page.keyboard.press('Enter');
    await expect(page.locator('#btnKeyActs')).toBeFocused();
    await expect(word.first()).toBeVisible();
  });
});

test.describe('in every language', () => {
  test.use({ phoneOverrides: { '/api/presets': { body: KEYS } } });
  test('the words are the desktop app\'s and fit a 320px phone', async ({ phone }) => {
    test.slow();
    const { page } = phone;
    await page.setViewportSize({ width: 320, height: 844 });
    const langs = await page.evaluate(() => Object.keys(window.I18N));
    expect(langs.length).toBeGreaterThan(15);
    const labels = new Set();
    // The fixture stores English at every load; this runs after it.
    await page.addInitScript(() => { const l = sessionStorage.getItem('lang'); if (l) localStorage.setItem('str.remote.lang', l); });
    for (const lang of langs) {
      const file = { zh: 'zh-Hans', pt: 'pt-BR' }[lang] || lang;
      const app = JSON.parse(readFileSync(new URL(`../../src/i18n/bundles/${file}.json`, import.meta.url), 'utf8'));
      await page.evaluate((l) => sessionStorage.setItem('lang', l), lang);
      await page.reload();
      await expect(page.locator('#presets .svc')).toHaveCount(6);
      const w = await words(page, '.svc');
      expect([w[0], w[5]], lang).toEqual([app['recent.srcRadio'], app['recent.srcLibrary']]);
      labels.add(await page.locator('#btnKeySrcLbl').textContent());
      await page.locator('#btnKeyActs').click();
      const box = await page.locator('#btnKeySrc').boundingBox();
      expect(box.x, lang).toBeGreaterThanOrEqual(0);
      expect(box.x + box.width, lang).toBeLessThanOrEqual(320);
    }
    expect(labels.size).toBe(langs.length);
  });
});

test.describe('extra large text', () => {
  test.use({ phoneOverrides: { '/api/presets': { body: KEYS } } });
  test('the source stays inside its key and the heading on one line at 320px', async ({ phone }) => {
    const { page } = phone;
    await page.setViewportSize({ width: 320, height: 844 });
    await page.evaluate(() => { localStorage.setItem('a11yScale', '3'); window.a11yApply(); });
    await expect(page.locator('#presets .svc')).toHaveCount(6);
    expect(await words(page, '.svc')).toEqual(WORDS);
    expect((await page.locator('#lblPresets').boundingBox()).height).toBeLessThan(32);
  });
});
