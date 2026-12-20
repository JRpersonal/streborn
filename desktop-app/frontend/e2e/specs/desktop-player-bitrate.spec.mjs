// The bitrate on the line under the title in the UI 2.0 player (#2513): with
// STR's Spotify playing from a key, the line reads "playing", "Key 6",
// "156 kbit/s", the time with its bar and the link to the music services.
// Between the smallest window and about 1160px the bitrate showed as
// "156 kbit/…": the words' columns shrank to fit and the longest word lost
// its tail first. A cut number says nothing, so the bitrate is either whole
// or not shown at all, at every window width.
//
//   E2E_PORT=4188 npx playwright test specs/desktop-player-bitrate.spec.mjs --project=desktop

import { test, expect } from '../fixtures.mjs';
import { settle, runFor } from '../helpers/clock.mjs';
import { KILL_ANIM } from '../helpers/a11y.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';

const LR = ROSTER.livingRoom;
const SPOTIFY = { source: 'UPNP', location: `http://${LR.host}:8888/spotify/stream.ogg`, name: 'Playlist: "Gypsy Soul, New Flamenco" · Chuscales - Gloria Bendita', art: '' };

test.use({ ui2: true, fakeClock: true });

const WIDTHS = [1000, 1060, 1120, 1180, 1240, 1320, 1440];

test('the bitrate is whole or hidden at every window width, never cut', async ({ app, mock }) => {
  const { page } = app;
  await page.setViewportSize({ width: 1240, height: 740 });
  await mock.set('TrackPosition', { value: { positionSec: 216, durationSec: 266, seekable: false, clock: 'spotify' } });
  await settle(page, 9_000);
  await page.addStyleTag({ content: KILL_ANIM });
  await page.evaluate(([h, it]) => {
    window.__strMock.state.playing[h] = 'PLAY_STATE';
    window.__strMock.state.item[h] = it;
  }, [LR.host, SPOTIFY]);
  await runFor(page, 8_000);
  await expect(page.locator('#ui2Player #trackProgress')).toBeVisible();
  // The line as the field sees it: the state word, the key and the bitrate.
  await page.evaluate(() => {
    const main = document.querySelector('#ui2Player .status-main');
    main.querySelectorAll('small').forEach((s) => s.remove());
    main.insertAdjacentHTML('beforeend', ' <small>playing</small> <small class="now-key">Key 6</small> <small class="now-bitrate">156 kbit/s</small>');
  });
  const seen = [];
  for (const width of WIDTHS) {
    await page.setViewportSize({ width, height: 740 });
    await runFor(page, 300);
    // The fit runs in the animation frame after the browser reports the
    // zone's new size, and that report follows a real frame, not the fake
    // clock: it can land after the first runFor. Advance the clock a few
    // more times so the pending fit runs; a bitrate that stays cut after
    // that is a real cut.
    const measure = () => page.locator('#ui2Player .status-main > small.now-bitrate').evaluate((el) => {
      const shown = el.getClientRects().length > 0 && getComputedStyle(el).display !== 'none';
      return { shown, cut: shown && el.scrollWidth > el.clientWidth + 0.5 };
    });
    let br = await measure();
    for (let i = 0; i < 10 && br.cut; i++) {
      await runFor(page, 50);
      br = await measure();
    }
    seen.push({ width, ...br });
    expect(br.cut, `the bitrate is cut at ${width}px: ${JSON.stringify(seen)}`).toBe(false);
    // The key keeps its words whole beside it.
    expect(await page.locator('#ui2Player .status-main > small.now-key').evaluate((el) => el.scrollWidth <= el.clientWidth + 0.5), `the key is cut at ${width}px`).toBe(true);
    if (process.env.E2E_SHOTS) {
      await page.locator('#ui2Player').screenshot({ path: `${process.env.E2E_SHOTS}/ui2-player-bitrate-${width}.png` });
    }
  }
  // At the app's default window it is there to read.
  expect(seen.find((s) => s.width === 1240).shown, JSON.stringify(seen)).toBe(true);
});
