// Every preset key draws its picture at the same size (#2229): six Spotify
// keys whose covers differ in shape and size (square, a wide banner, a 12 px
// icon, covers with a white, cream or black margin of their own) all render as
// the same square box with the same thin frame, in both desktop layouts: 32 x
// 32 in the classic one, 48 x 48 in the UI 2.0 preview's default window, where
// the tiles size the picture for their width (ui2radio.css). The frame is what
// keeps a cover with a light margin from reading as smaller than a full-bleed
// one next to it.
//
//   E2E_PORT=4184 npx playwright test specs/desktop-preset-art-size.spec.mjs

import { test, expect } from '../fixtures.mjs';
import { settle } from '../helpers/clock.mjs';

const svg = (w, h, body) => 'data:image/svg+xml;charset=utf-8,' + encodeURIComponent(
  `<svg xmlns="http://www.w3.org/2000/svg" width="${w}" height="${h}" viewBox="0 0 ${w} ${h}">${body}</svg>`);

// The cover URL a key stores -> the image the logo check hands back for it.
const COVERS = {
  'https://i.example/full.jpg': svg(640, 640, '<rect width="640" height="640" fill="#c84"/>'),
  'https://i.example/black-frame.jpg': svg(640, 640, '<rect width="640" height="640" fill="#000"/><rect x="60" y="160" width="520" height="420" fill="#a53"/>'),
  'https://i.example/white-bg.jpg': svg(640, 640, '<rect width="640" height="640" fill="#fafafa"/><circle cx="320" cy="300" r="150" fill="none" stroke="#535" stroke-width="30"/>'),
  'https://i.example/cream-border.jpg': svg(640, 640, '<rect width="640" height="640" fill="#f3ead8"/><rect x="110" y="140" width="420" height="420" fill="#3a7a3a"/>'),
  'https://i.example/wide.jpg': svg(900, 300, '<rect width="900" height="300" fill="#468"/>'),
  'https://i.example/tiny.jpg': svg(12, 12, '<rect width="12" height="12" fill="#a3c"/>'),
};
const PRESETS = Object.keys(COVERS).map((art, i) => ({
  slot: i + 1, type: 'spotify', name: `Album ${i + 1}`, uri: `spotify:album:demo${i + 1}`, art,
}));
const byHost = Object.fromEntries(Object.entries(COVERS).map(([k, v]) => [k, { value: v }]));

async function expectSameBoxes(page, size) {
  const logos = page.locator('#presets .preset-logo');
  await expect(logos).toHaveCount(6);
  // Wait until every key shows its own cover, not the Spotify glyph it starts with.
  for (let i = 0; i < 6; i++) {
    await expect(logos.nth(i)).toHaveAttribute('src', COVERS[PRESETS[i].art]);
    await expect.poll(() => logos.nth(i).evaluate((img) => img.complete && img.naturalWidth > 0)).toBe(true);
  }
  const boxes = await logos.evaluateAll((imgs) => imgs.map((img) => {
    const r = img.getBoundingClientRect();
    const cs = getComputedStyle(img);
    return {
      w: Math.round(r.width * 10) / 10,
      h: Math.round(r.height * 10) / 10,
      natural: `${img.naturalWidth}x${img.naturalHeight}`,
      fit: cs.objectFit,
      outline: `${cs.outlineStyle} ${cs.outlineWidth}`,
    };
  }));
  // The images really differ...
  expect(new Set(boxes.map((b) => b.natural)).size).toBeGreaterThan(1);
  // ...and every key still draws the same framed square.
  for (const b of boxes) {
    expect(b).toMatchObject({ w: size, h: size, fit: 'cover', outline: 'solid 1px' });
  }
}

for (const ui2 of [false, true]) {
  test.describe(ui2 ? 'UI 2.0' : 'classic layout', () => {
    test.use({ ui2, theme: 'light', scenario: { presets: { livingRoom: PRESETS }, bindings: { ResolveStationLogo: { byHost } } } });

    test('every key shows its cover at the same size', async ({ app }) => {
      await settle(app.page, 4_000);
      await expectSameBoxes(app.page, ui2 ? 48 : 32);
    });
  });
}
