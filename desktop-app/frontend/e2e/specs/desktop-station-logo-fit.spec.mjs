// A station whose own logo is a wide wordmark (WDR's per-station logos are
// 170 x 75 or 256 x 144) is drawn whole on a light tile instead of being
// cropped to the square key, which left "DR" of "WDR 2" (2026-12-14). A square
// station logo keeps filling its key. This runs the real load listener in a
// browser: the first version of the fix hung it on window, where an image's
// load event never arrives, and every unit test still passed.
//
//   E2E_PORT=4186 npx playwright test specs/desktop-station-logo-fit.spec.mjs

import { test, expect } from '../fixtures.mjs';
import { settle } from '../helpers/clock.mjs';

const svg = (w, h, fill) => 'data:image/svg+xml;charset=utf-8,' + encodeURIComponent(
  `<svg xmlns="http://www.w3.org/2000/svg" width="${w}" height="${h}" viewBox="0 0 ${w} ${h}"><rect width="${w}" height="${h}" fill="${fill}"/></svg>`);

const LOGOS = {
  'https://logo.example/wide.svg': svg(170, 75, '#1d5ca8'),
  'https://logo.example/square.png': svg(180, 180, '#c84'),
};
const PRESETS = [
  { slot: 1, type: 'radio', name: 'Wide Station', stream_url: 'http://radio.example/wide', art: 'https://logo.example/wide.svg' },
  { slot: 2, type: 'radio', name: 'Square Station', stream_url: 'http://radio.example/square', art: 'https://logo.example/square.png' },
];
const byHost = Object.fromEntries(Object.entries(LOGOS).map(([k, v]) => [k, { value: v }]));

for (const ui2 of [false, true]) {
  test.describe(ui2 ? 'UI 2.0' : 'classic layout', () => {
    test.use({ ui2, theme: 'light', scenario: { presets: { livingRoom: PRESETS }, bindings: { ResolveStationLogo: { byHost } } } });

    test('a wide station logo is drawn whole, a square one fills its key', async ({ app }) => {
      await settle(app.page, 4_000);
      const logos = app.page.locator('#presets .preset-logo');
      await expect(logos.nth(0)).toHaveAttribute('src', LOGOS['https://logo.example/wide.svg']);
      await expect(logos.nth(1)).toHaveAttribute('src', LOGOS['https://logo.example/square.png']);
      const fit = (i) => logos.nth(i).evaluate((img) => getComputedStyle(img).objectFit);
      await expect.poll(() => fit(0)).toBe('contain');
      expect(await fit(1)).toBe('cover');
    });
  });
}
