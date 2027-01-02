// phone-wide-window: the phone page in a browser window on a tablet or a
// computer. The Wi-Fi symbol stands in the middle of the speaker card, a media
// server has its button beside its name, and the tabs stay above the content
// column instead of spreading over the whole window.
//
//   E2E_SHOTS=<dir> also saves a picture.

import { test, expect } from '../fixtures.mjs';

const SHOTS = process.env.E2E_SHOTS || '';
const mid = (b) => b.y + b.height / 2;

for (const [width, wide] of [[1800, true], [390, false]]) {
  test(`${width} px`, async ({ phone }) => {
    const { page } = phone;
    phone.handler.options.wifi = { self: { signal: 'EXCELLENT_SIGNAL', link: 'wifi' }, peers: {} };
    phone.handler.options.overrides = {
      '/api/box/mediaservers': { body: { servers: [{ id: 'a', friendlyName: 'Backup server', enabled: true }, { id: 'b', friendlyName: 'A media server with a rather long name', enabled: true }] } },
    };
    await page.setViewportSize({ width, height: 900 });
    await page.addInitScript(() => { try { localStorage.setItem('str.ui2Preview', '1'); } catch (e) { /* none */ } });
    await page.reload();
    await page.locator('#tabSpeakers').click();
    await expect(page.locator('#musicLibList .row')).toHaveCount(2);
    await expect(page.locator('#dev .wifi-sym')).toBeVisible();

    for (const r of await page.locator('#musicLibList .row').all()) {
      const name = await r.locator('.mlib-open').boundingBox(), btn = await r.locator('.btn').boundingBox();
      expect(Math.abs(mid(name) - mid(btn))).toBeLessThan(3);
      expect(btn.x).toBeGreaterThanOrEqual(name.x + name.width);
    }
    const card = await page.locator('#dev').boundingBox(), sym = await page.locator('#dev .wifi-sym').boundingBox();
    if (wide) expect(Math.abs(mid(card) - mid(sym))).toBeLessThan(3);

    const main = await page.locator('main').boundingBox();
    const first = await page.locator('#tabPlay').boundingBox(), last = await page.locator('#tabMore').boundingBox();
    if (wide) {
      expect(first.x).toBeGreaterThanOrEqual(main.x - 20);
      expect(last.x + last.width).toBeLessThanOrEqual(main.x + main.width + 20);
    } else {
      expect(last.x + last.width).toBeGreaterThan(width - 12);
    }
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
    if (SHOTS) await page.screenshot({ path: `${SHOTS}/phone-wide-${width}.png` });
    expect(phone.errors).toEqual([]);
  });
}
