// desktop-now-cover: the picture beside what plays, in the now-playing bar.
//
//   E2E_PORT=4399 npx playwright test specs/desktop-now-cover.spec.mjs

import { test, expect } from '../fixtures.mjs';
import { NEXT_STATUS } from '../helpers/statuspoll.mjs';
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
      await expect(cover).toBeHidden(NEXT_STATUS);
      await expect(zoom).toBeHidden();
    });
  });
}

// Pandora names its covers with http://, which macOS does not let the app load
// (#2796, issue 12).
const STATION = 'https://content.example.com/images/station/_500W_500H.jpg';
const pandora = (n) => `<?xml version="1.0" encoding="UTF-8" ?><nowPlaying deviceID="A1B2C3D4E5F6" source="PANDORA" sourceAccount="user@example.com"><ContentItem source="PANDORA" location="111" sourceAccount="user@example.com" isPresetable="true"><itemName>Demo Radio</itemName><containerArt>${STATION}</containerArt></ContentItem><track>Song ${n}</track><artist>The Demo Band</artist><album>Demo Album</album><stationName>Demo Radio</stationName><art artImageStatus="IMAGE_PRESENT">http://covers.example.com/song-${n}/1080W_1080H.jpg</art><time total="195">20</time><playStatus>PLAY_STATE</playStatus></nowPlaying>`;
for (const ui2 of [true, false]) {
  test.describe(`Pandora's cover, ${ui2 ? 'UI 2.0' : 'classic'}`, () => {
    test.use({ ui2, scenario: { bindings: { Status: { value: pandora(1) } } } });
    test('is shown over https, changes with the song, and the station picture stands in', async ({ app, mock }) => {
      // Two status rounds, 15 s and 5 s, are 20 of the usual 30 s; a busy machine
      // needed 27 s in all.
      test.setTimeout(60_000);
      const { page } = app;
      await page.route(/(covers|content)\.example\.com/, (r) => (/^https:.*(song-[12]|station)\//.test(r.request().url()) ? r.fulfill({ contentType: 'image/svg+xml', body: SVG }) : r.abort()));
      await page.reload();
      const cover = page.locator('#nowCover');
      await expect(cover).toBeVisible();
      await expect(cover).toHaveAttribute('src', 'https://covers.example.com/song-1/1080W_1080H.jpg');
      if (process.env.SHOOT_DIR) await page.screenshot({ path: `${process.env.SHOOT_DIR}/pandora-${ui2 ? 'ui2' : 'classic'}.png` });
      await mock.set('Status', { value: pandora(2) });
      await expect(cover).toHaveAttribute('src', 'https://covers.example.com/song-2/1080W_1080H.jpg', NEXT_STATUS);
      await mock.set('Status', { value: pandora(3) });
      await expect(cover).toHaveAttribute('src', STATION, NEXT_STATUS);
    });
  });
}
