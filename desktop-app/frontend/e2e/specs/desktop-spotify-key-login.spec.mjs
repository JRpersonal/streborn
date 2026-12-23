// desktop-spotify-key-login (discussion #2722): a speaker without any Spotify
// login refuses every Spotify key. The keys said so only after a press, and
// went on saying it after somebody had picked the speaker in Spotify. Now
// every Spotify key wears "Not logged in" before the first press, and the
// mark and a press's error line go by themselves once a login is there. A
// pressed key also keeps saying "stream starting" while the speaker reports
// no play state, and turns to "now playing" within two reads of it playing.
//
//   E2E_PORT=4193 npx playwright test specs/desktop-spotify-key-login.spec.mjs --project=desktop

import { test, expect } from '../fixtures.mjs';
import { en } from '../helpers/i18n.mjs';
import { mergeScenario } from '../../testkit/scenario.mjs';
import { PRESETS } from '../../testkit/demo-data.mjs';

const SHOTS = process.env.E2E_SHOTS || '';
const ANNA = 'anna00account00id000001';
const spotify = (slot, name) => ({ slot, name, type: 'spotify', stream_url: '', uri: 'spotify:playlist:37i9dQZF1DXcBWIGoYBM5M', account: ANNA, art: PRESETS[0].art });
const KEYS = [PRESETS[0], spotify(2, 'Road Trip'), spotify(3, 'Punch Mix')];
const NOBODY = { account: '', canRecall: false, product: '' };
const status = (source, ps, loc = '') => `<nowPlaying source="${source}"><ContentItem source="${source}" location="${loc}"><itemName>Road Trip</itemName></ContentItem>${ps ? `<playStatus>${ps}</playStatus>` : ''}</nowPlaying>`;

const tile = (page, slot) => page.locator(`#presets .preset[data-slot="${slot}"]`);
const badge = (page, slot) => tile(page, slot).locator('.key-blocked');

for (const ui2 of [true, false]) {
  test.describe(ui2 ? 'UI 2.0' : 'classic', () => {
    test.use({ ui2, viewport: { width: 1240, height: 900 }, scenario: mergeScenario({}, {
      presets: { livingRoom: KEYS },
      bindings: { SpotifyNowPlaying: { value: NOBODY }, PlaySlot: { error: 'spotify-not-logged-in: A Spotify preset needs two things.' } },
    }) });

    test('every Spotify key is marked before a press, and the marks go once somebody logged in', async ({ app, mock }) => {
      const { page } = app;
      for (const s of [2, 3]) {
        await expect(badge(page, s)).toHaveAttribute('data-kind', 'nobody');
        await expect(badge(page, s).locator('.key-blocked-word')).toHaveText(en('ui2.spotify.acct.pillNone'));
        await expect(badge(page, s)).toHaveAttribute('data-key-tip', en('play.errSpotifyLoginHelp'));
      }
      await expect(badge(page, 1)).toHaveCount(0);
      // The tooltip leads with what is needed, in bold on its own line (#2737).
      await badge(page, 2).hover();
      const [lead, rest] = en('play.errSpotifyLoginHelp').split('\n');
      await expect(page.locator('#keyBlockedTip strong')).toHaveText(lead);
      await expect(page.locator('#keyBlockedTip')).toContainText(rest);
      if (process.env.SHOOT_DIR) await page.screenshot({ path: `${process.env.SHOOT_DIR}/tip-${ui2 ? 'ui2' : 'classic'}.png`, clip: { x: 0, y: 0, width: 1240, height: 480 } });
      await page.mouse.move(0, 0);
      if (SHOTS) await page.locator('#presets').screenshot({ path: `${SHOTS}/key-nobody-${ui2 ? 'ui2' : 'classic'}.png`, animations: 'disabled' });
      // The pressed key says it once, in its error line.
      await tile(page, 2).locator('.preset-body .name').click();
      await expect(tile(page, 2).locator('.key-err-tip')).toContainText(en('play.errSpotifyLogin'));
      await expect(badge(page, 2)).toHaveCount(0);
      await mock.set('SpotifyNowPlaying', { value: { account: ANNA, canRecall: true, product: 'premium' } });
      await expect(badge(page, 3)).toHaveCount(0, { timeout: 45_000 });
      await expect(tile(page, 2).locator('.key-err-tip')).toHaveCount(0);
    });
  });
}

test.describe('a key pressed on a sleeping speaker', () => {
  test.use({ ui2: true, viewport: { width: 1240, height: 900 }, scenario: mergeScenario({}, {
    presets: { livingRoom: KEYS },
    bindings: {
      SpotifyNowPlaying: { value: { account: ANNA, canRecall: true, product: 'premium' } },
      Status: { value: status('STANDBY', 'STANDBY_STATE') },
      PlaySlot: { value: null, delayMs: 300 },
    },
  }) });

  test('says "stream starting" while the speaker reports no state, then "now playing" soon', async ({ app, mock }) => {
    const { page } = app;
    const line = tile(page, 2).locator('.preset-state');
    await expect(tile(page, 2)).toBeVisible();
    await mock.set('Status', { value: status('INVALID_SOURCE', '') });
    await tile(page, 2).locator('.preset-body .name').click();
    await expect(line).toHaveText(en('preset.stateBuf'));
    const reads = await mock.count('Status');
    await expect.poll(() => mock.count('Status')).toBeGreaterThan(reads);
    await expect(line).toHaveText(en('preset.stateBuf'));
    await mock.set('Status', { value: status('UPNP', 'PLAY_STATE', 'http://127.0.0.1:8888/spotify/stream-2.ogg') });
    await expect(line).toHaveText(en('preset.statePlay'), { timeout: 4000 });
  });
});
