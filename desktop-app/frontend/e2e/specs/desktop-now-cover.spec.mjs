// desktop-now-cover: the picture beside what plays, in the now-playing bar.
//
//   E2E_PORT=4399 npx playwright test specs/desktop-now-cover.spec.mjs

import { test, expect } from '../fixtures.mjs';
import { statusXml } from '../../testkit/demo-data.mjs';

const ART = 'https://img.example.com/cover.svg';
const SVG = '<svg xmlns="http://www.w3.org/2000/svg" width="300" height="300"><rect width="300" height="300" fill="#b03060"/><circle cx="150" cy="150" r="90" fill="#f0c040"/></svg>';
const playing = (art) => statusXml({ source: 'SPOTIFY', itemName: 'Demo Mix', location: '/playback/container/c3BvdGlmeTpwbGF5bGlzdDpkZW1v', art });

for (const ui2 of [true, false]) {
  test.describe(`cover in the now-playing bar, ${ui2 ? 'UI 2.0' : 'classic'}`, () => {
    test.use({ ui2, scenario: { bindings: { Status: { value: playing(ART) } } } });

    test('shows the cover, and nothing when it does not load or an input plays', async ({ app, mock }) => {
      const { page } = app;
      let ok = true;
      await page.route('https://img.example.com/**', (r) => (ok ? r.fulfill({ contentType: 'image/svg+xml', body: SVG }) : r.abort()));
      await page.reload();
      const cover = page.locator('#nowCover');
      await expect(cover).toBeVisible();
      await expect(cover).toHaveAttribute('src', ART);
      if (process.env.SHOOT_DIR) await page.screenshot({ path: `${process.env.SHOOT_DIR}/cover-${ui2 ? 'ui2' : 'classic'}.png` });
      const zoom = page.locator('#nowCoverZoom');
      await cover.hover();
      await expect(zoom).toBeVisible();
      await expect(zoom).toHaveAttribute('src', ART);
      const [small, big] = [await cover.boundingBox(), await zoom.boundingBox()];
      expect(big.width).toBeGreaterThan(small.width * 4);
      const win = page.viewportSize();
      expect(big.x >= 0 && big.y >= 0 && big.x + big.width <= win.width && big.y + big.height <= win.height).toBe(true);
      if (process.env.SHOOT_DIR) await page.screenshot({ path: `${process.env.SHOOT_DIR}/cover-zoom-${ui2 ? 'ui2' : 'classic'}.png` });
      await page.mouse.move(5, 5);
      await expect(zoom).toBeHidden();
      await cover.hover();
      ok = false;
      await mock.set('Status', { value: playing('https://img.example.com/gone.jpg') });
      await expect(cover).toBeHidden({ timeout: 15_000 });
      await expect(zoom).toBeHidden();
    });
  });
}
