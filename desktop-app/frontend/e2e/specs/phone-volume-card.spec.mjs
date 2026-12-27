// phone-volume-card (discussion #2796): mute, - and + in the Volume card are
// one row of 48px buttons at every width, never under a 44px touch target,
// and the larger text sizes scale the row without cutting its signs.
//
//   E2E_PORT=4643 npx playwright test specs/phone-volume-card.spec.mjs

import { test, expect } from '../fixtures.mjs';

for (const width of [320, 390, 1000]) for (const [scale, zoom] of [['1', 1], ['2', 1.15], ['3', 1.3]]) {
  test(`the volume buttons at ${width}px, text size ${scale}`, async ({ phone }) => {
    const { page } = phone;
    await page.setViewportSize({ width, height: 844 });
    await page.evaluate((s) => { localStorage.setItem('a11yScale', s); window.a11yApply(); }, scale);
    const boxes = [];
    for (const id of ['volMute', 'volDown', 'volUp']) {
      const b = await page.locator(`#${id}`).boundingBox();
      expect(Math.abs(b.height - 48 * zoom), `${id} height ${b.height}`).toBeLessThanOrEqual(1.5);
      expect(b.width, id).toBeGreaterThanOrEqual(44);
      expect(await page.locator(`#${id}`).evaluate((e) => e.scrollHeight - e.clientHeight), `${id} cut`).toBeLessThanOrEqual(0);
      boxes.push(b);
    }
    expect(new Set(boxes.map((b) => Math.round(b.y))).size).toBe(1);
    // The slider keeps its own finger's height and does not run into the row.
    const slider = await page.locator('#vol').boundingBox();
    expect(slider.height).toBeGreaterThanOrEqual(44 * zoom - 1);
    expect(slider.y).toBeGreaterThanOrEqual(boxes[0].y + boxes[0].height);
  });
}
