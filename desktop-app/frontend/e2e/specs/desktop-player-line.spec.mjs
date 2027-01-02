// The line under the title in the UI 2.0 player at the smallest window
// (1000 x 600), #1587: with STR's Spotify playing, "playing", the key, the
// bitrate, the playing time with its bar and the link to the music services
// all want that line. The link used to sit on top of the time and the bar
// shrank to nothing. Now the bitrate gives way when the line runs short, the
// bar keeps a visible track, and nothing on the line overlaps.
//
//   E2E_PORT=4187 npx playwright test specs/desktop-player-line.spec.mjs --project=desktop

import { test, expect } from '../fixtures.mjs';
import { settle, runFor } from '../helpers/clock.mjs';
import { KILL_ANIM } from '../helpers/a11y.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';

const LR = ROSTER.livingRoom;
const SPOTIFY = { source: 'UPNP', location: `http://${LR.host}:8888/spotify/stream.ogg`, name: 'Complete Nocturnes - Frederic Chopin', art: '' };

test.use({ ui2: true, fakeClock: true });

const overlaps = (a, b) => a.x < b.x + b.width - 0.5 && b.x < a.x + a.width - 0.5;

for (const width of [1000, 1240]) {
  for (const theme of ['light', 'dark']) {
    test.describe(`player line at ${width}px, ${theme}`, () => {
      test.use({ theme });

      test('the time, its bar and the link sit side by side, none on top of another', async ({ app, mock }) => {
        const { page } = app;
        await page.setViewportSize({ width, height: width === 1000 ? 600 : 740 });
        await mock.set('TrackPosition', { value: { positionSec: 148, durationSec: 374, seekable: false, clock: 'spotify' } });
        await settle(page, 9_000);
        await page.addStyleTag({ content: KILL_ANIM });
        await page.evaluate(([h, it]) => {
          window.__strMock.state.playing[h] = 'PLAY_STATE';
          window.__strMock.state.item[h] = it;
        }, [LR.host, SPOTIFY]);
        await runFor(page, 8_000);
        await expect(page.locator('#ui2Player #trackProgress')).toBeVisible();
        await expect(page.locator('#ui2Player #ui2GoSource')).toBeVisible();
        // The widest line the field sees: a bitrate beside the key.
        await page.evaluate(() => {
          const main = document.querySelector('#ui2Player .status-main');
          if (main && !main.querySelector('.now-bitrate')) {
            main.insertAdjacentHTML('beforeend', ' <small class="now-key"><span class="kcaps" dir="ltr"><span>4</span></span></small> <small class="now-bitrate">326 kbit/s</small>');
          }
        });
        const box = (sel) => page.locator(sel).boundingBox();
        const zone = await box('#ui2Player .ui2-player-now');
        const elapsed = await box('#ui2Player #trackElapsed');
        const bar = await box('#ui2Player #trackBar');
        const total = await box('#ui2Player #trackTotal');
        const go = await box('#ui2Player #ui2GoSource');
        const msg = JSON.stringify({ zone, elapsed, bar, total, go });
        expect(bar.width, `the bar has no track: ${msg}`).toBeGreaterThanOrEqual(24);
        for (const [n, b] of Object.entries({ elapsed, bar, total })) {
          expect(overlaps(b, go), `${n} lies under the link: ${msg}`).toBe(false);
        }
        expect(go.x + go.width, `the link leaves its zone: ${msg}`).toBeLessThanOrEqual(zone.x + zone.width + 0.5);
        // The words before the time never run into it.
        const words = await page.locator('#ui2Player .status-main > small:visible').evaluateAll((els) => els.map((e) => {
          const r = e.getBoundingClientRect();
          return { x: r.x, width: r.width };
        }));
        for (const w of words) expect(overlaps(w, elapsed), `a word runs into the time: ${JSON.stringify({ w, elapsed })}`).toBe(false);
        // The key keeps its words whole.
        expect(await page.locator('#ui2Player .status-main > small.now-key').evaluate((el) => el.scrollWidth <= el.clientWidth + 0.5), 'the key is cut').toBe(true);
        if (process.env.E2E_SHOTS) {
          await page.locator('#ui2Player').screenshot({ path: `${process.env.E2E_SHOTS}/ui2-player-line-${width}-${theme}.png` });
        }
      });
    });
  }
}
