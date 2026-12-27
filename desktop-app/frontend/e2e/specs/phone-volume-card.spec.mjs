// phone-volume-card (discussion #2796): on a phone mute, minus, the slider,
// plus and the number stand in one row while the slider keeps 110px; else (a
// 320px phone, larger text) and in a wide window the buttons fill a row of
// their own. Every button is 48px high, never under a 44px touch target.
//
//   E2E_PORT=4643 npx playwright test specs/phone-volume-card.spec.mjs
//   E2E_SHOTS=<dir> also saves the card.

import { test, expect } from '../fixtures.mjs';

const SHOTS = process.env.E2E_SHOTS;
const ZOOM = { 1: 1, 2: 1.15, 3: 1.3 };
const ONE_ROW = new Set(['360-1', '375-1', '390-1', '430-1', '430-2', '500-1', '500-2', '500-3']);

for (const width of [320, 360, 375, 390, 430, 500, 1000]) for (const scale of ['1', '2', '3']) {
  test(`the volume row at ${width}px, text size ${scale}`, async ({ phone }) => {
    const { page } = phone;
    const zoom = ZOOM[scale];
    await page.setViewportSize({ width, height: 844 });
    await page.evaluate((s) => { localStorage.setItem('a11yScale', s); window.a11yApply(); document.getElementById('volval').textContent = '100'; }, scale);
    const box = async (id) => page.locator(`#${id}`).boundingBox();
    const [mute, down, slider, up, val] = await Promise.all(['volMute', 'volDown', 'vol', 'volUp', 'volval'].map(box));
    for (const b of [mute, down, up]) {
      expect(Math.abs(b.height - 48 * zoom)).toBeLessThanOrEqual(1.5);
      expect(b.width).toBeGreaterThanOrEqual(44);
    }
    expect(slider.height).toBeGreaterThanOrEqual(44 * zoom - 1);
    expect(slider.width).toBeGreaterThanOrEqual(110);
    const right = (b) => b.x + b.width - 0.5;
    if (ONE_ROW.has(`${width}-${scale}`)) {
      expect(down.x).toBeGreaterThanOrEqual(right(mute));
      expect(slider.x).toBeGreaterThanOrEqual(right(down));
      expect(up.x).toBeGreaterThanOrEqual(right(slider));
      expect(val.x).toBeGreaterThanOrEqual(right(up));
    } else {
      expect(Math.round(up.y)).toBe(Math.round(mute.y));
      expect(up.x).toBeGreaterThanOrEqual(right(down));
      expect(slider.y).toBeGreaterThanOrEqual(mute.y + mute.height - 0.5);
      expect(val.x).toBeGreaterThanOrEqual(right(slider));
    }
    // The number stays inside the card.
    expect(await page.locator('#volval').evaluate((e) => e.scrollWidth - e.clientWidth)).toBeLessThanOrEqual(0);
    const card = await page.locator('.card:has(#vol)').boundingBox();
    expect(val.x + val.width).toBeLessThanOrEqual(card.x + card.width - 10 * zoom);
    test.info().annotations.push({ type: 'slider', description: `${width}px, text size ${scale}: ${Math.round(slider.width)}px` });
    if (SHOTS) await page.locator('.card:has(#vol)').screenshot({ path: `${SHOTS}/volume-${width}-${scale}.png` });
  });
}
