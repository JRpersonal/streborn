// phone-key-move: the key editor moves a key to another key of the same
// speaker, or lets the two trade places when that key is taken.
//
//   E2E_PORT=4195 npx playwright test specs/phone-key-move.spec.mjs

import { test, expect } from '../fixtures.mjs';

const PRESETS = [
  { slot: 1, name: 'Rock', type: 'radio', stream_url: 'http://example.com/rock' },
  { slot: 2, name: 'Jazz', type: 'radio', stream_url: 'http://example.com/jazz' },
];
const tile = (page, slot) => page.locator(`#presets .preset[data-slot="${slot}"]`);

test.use({ viewport: { width: 390, height: 844 }, phoneRow2: true, phoneOverrides: { '/api/presets': { body: PRESETS } } });

for (const [to, path, now] of [[2, 'preset-swap', 'Jazz'], [5, 'preset-move', 'empty']]) {
  test(`key 1 to key ${to} asks for ${path}`, async ({ phone }) => {
    const { page } = phone;
    let sent = null;
    let stored = PRESETS;
    await page.route('**/api/presets', (r) => (r.request().method() === 'GET' ? r.fulfill({ json: stored }) : r.fallback()));
    await page.route('**/api/box/preset-*', (r) => {
      sent = [new URL(r.request().url()).pathname, r.request().postDataJSON()];
      stored = PRESETS.map((p) => ({ ...p, slot: p.slot === 1 ? to : p.slot === to ? 1 : p.slot }));
      return r.fulfill({ json: stored.find((p) => p.slot === to) });
    });
    await tile(page, 1).locator('.ren').click();
    await page.locator('#presets .renmove').click();
    const picks = page.locator('#presets .mvgrid button');
    await expect(picks).toHaveCount(11);
    const box = await page.locator('#presets .renaming').boundingBox();
    for (const b of await picks.all()) {
      const r = await b.boundingBox();
      expect(r.x + r.width).toBeLessThanOrEqual(box.x + box.width);
      expect(r.height).toBeGreaterThanOrEqual(44);
    }
    if (process.env.SHOOT_DIR) await page.screenshot({ path: `${process.env.SHOOT_DIR}/phone-key-move-${to}.png`, animations: 'disabled' });
    await page.locator(`#presets .mvgrid button[data-to="${to}"]`).click();
    await expect(tile(page, to).locator('.name')).toHaveText('Rock');
    await expect(tile(page, 1).locator('.name')).toHaveText(now);
    expect(sent).toEqual([`/api/box/${path}`, { from: 1, to }]);
  });
}
