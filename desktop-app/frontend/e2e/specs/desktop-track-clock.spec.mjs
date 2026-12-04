// The playing time beside the track (#2253). STR's own Spotify shows the
// engine's position in the song and its length; a source the speaker has no
// position for (a phone over Bluetooth) shows no time at all, where the app
// used to count one up from the moment it saw the source. Classic layout and
// UI 2.0.
//
//   E2E_PORT=4186 npx playwright test specs/desktop-track-clock.spec.mjs

import { test, expect } from '../fixtures.mjs';
import { settle, runFor } from '../helpers/clock.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';

const LR = ROSTER.livingRoom;

test.use({ headless: true });

// play makes the mock speaker play item.
async function play(page, host, item) {
  await page.evaluate(([h, it]) => {
    window.__strMock.state.playing[h] = 'PLAY_STATE';
    window.__strMock.state.item[h] = it;
  }, [host, item]);
}

const SPOTIFY = (host) => ({ source: 'UPNP', location: `http://${host}:8888/spotify/stream.ogg`, name: 'Discover Weekly', art: '' });
const BLUETOOTH = { source: 'BLUETOOTH', location: 'bluetooth', name: 'Phone', art: '' };

for (const ui2 of [false, true]) {
  const layout = ui2 ? 'UI 2.0' : 'classic';
  test.describe(`playing time, ${layout} layout`, () => {
    test.use({ ui2, fakeClock: true });

    test('a phone over Bluetooth shows no time', async ({ app, mock }) => {
      const { page } = app;
      await mock.set('TrackPosition', { value: { positionSec: -1, durationSec: -1, seekable: false, clock: 'none' } });
      await settle(page, 9_000);
      await play(page, LR.host, BLUETOOTH);
      await runFor(page, 20_000);
      expect(await mock.count('TrackPosition')).toBeGreaterThan(0);
      await expect(page.locator('#trackProgress')).toBeHidden();
    });

    test("STR's Spotify shows the position in the song and its length", async ({ app, mock }) => {
      const { page } = app;
      await mock.set('TrackPosition', { value: { positionSec: 85, durationSec: 236, seekable: false, clock: 'spotify' } });
      await settle(page, 9_000);
      await play(page, LR.host, SPOTIFY(LR.host));
      await runFor(page, 8_000);
      await expect(page.locator('#trackProgress')).toBeVisible();
      await expect(page.locator('#trackTotal')).toHaveText('3:56');
      await expect(page.locator('#trackElapsed')).toHaveText(/^1:(2[5-9]|3\d)$/);
      await expect(page.locator('#trackBar')).toBeVisible();
      // Read-only: a jump is the Spotify app's, not the bar's.
      await expect(page.locator('#trackBar')).not.toHaveClass(/\bseekable\b/);
      await expect(page.locator('#trackBar')).not.toHaveAttribute('role', 'slider');
    });
  });
}
