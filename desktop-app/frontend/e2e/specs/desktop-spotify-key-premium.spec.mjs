// A Spotify key that needs Premium (discussion #1587, ST10, v1.22.0).
//
// The speaker was logged in with a free account; key 4 was saved under an
// account with no login on the speaker, so it plays with the free one and
// stays silent. Now the key wears a "Needs Premium" badge from what the
// speaker reports (/spotify/info), the same mark the phone remote draws, and
// its tooltip says what to do. A press that fails with "Needs Spotify
// Premium" carries the same tooltip on its error line, on hover and on
// keyboard focus, and a press on that line never retries the key. The "pick
// the speaker once" line names the entry ending in (STR).
//
//   E2E_PORT=4193 npx playwright test specs/desktop-spotify-key-premium.spec.mjs --project=desktop
//   E2E_SHOTS=<dir> also saves the keys with the tooltip open.

import { test, expect } from '../fixtures.mjs';
import { en } from '../helpers/i18n.mjs';
import { PRESETS } from '../../testkit/demo-data.mjs';
import { mergeScenario } from '../../testkit/scenario.mjs';

const SHOTS = process.env.E2E_SHOTS || '';
// Placeholder ids.
const FREE = 'free00account00id000001';
const GONE = 'gone00account00id000002';
const OTHER = 'othr00account00id000003';
const art = PRESETS[0].art;
const spotify = (slot, name, account) => ({ slot, name, type: 'spotify', stream_url: '', uri: 'spotify:playlist:37i9dQZF1DXcBWIGoYBM5M', account, art });
const KEYS = [PRESETS[0], spotify(2, 'Free Picks', FREE), spotify(3, 'Road Trip', OTHER), spotify(4, 'Punch Mix', GONE), PRESETS[3], PRESETS[4]];
const INFO = {
  account: FREE, canRecall: true, product: 'free', premiumRequired: true,
  blockedAccounts: [{ account: GONE, kind: 'noLogin' }, { account: FREE, kind: 'refused', free: true }],
};
const scenario = (playError) => mergeScenario({}, {
  presets: { livingRoom: KEYS },
  bindings: {
    SpotifyNowPlaying: { value: INFO },
    ...(playError ? { PlaySlot: { error: playError } } : {}),
  },
});

const tile = (page, slot) => page.locator(`#presets .preset[data-slot="${slot}"]`);
const badge = (page, slot) => tile(page, slot).locator('.key-blocked');
const tip = (page) => page.locator('#keyBlockedTip');
const TIP = () => en('preset.spotifyNeedsPremium.tip');

for (const ui2 of [true, false]) {
  const layout = ui2 ? 'UI 2.0' : 'classic';

  test.describe(`Spotify key needs Premium, ${layout}`, () => {
    test.use({ ui2, viewport: { width: 1240, height: 900 }, scenario: scenario('') });

    test('1. the key whose account has no login here wears "Needs Premium" with what to do', async ({ app }) => {
      const { page } = app;
      await expect(badge(page, 4)).toHaveAttribute('data-kind', 'needsPremium');
      await expect(badge(page, 4).locator('.key-blocked-word')).toHaveText(en('musicServices.tab.needsPremium'));
      const full = `${TIP()} ${en('preset.spotifyBlocked.reassign')}`;
      await expect(badge(page, 4)).toHaveAccessibleName(`${en('musicServices.tab.needsPremium')}: ${full}`);
      await badge(page, 4).focus();
      await expect(tip(page)).toHaveText(full);
      // The free account's own key keeps its "Blocked"; a key of an account
      // the speaker does not list has none.
      await expect(badge(page, 2)).toHaveAttribute('data-kind', 'free');
      await expect(badge(page, 3)).toHaveCount(0);
      if (SHOTS) await page.locator('#presets').screenshot({ path: `${SHOTS}/key-needs-premium-${ui2 ? 'ui2' : 'classic'}.png`, animations: 'disabled' });
    });
  });

  test.describe(`Spotify key needs Premium, ${layout}: a press refused for Premium`, () => {
    test.use({ ui2, viewport: { width: 1240, height: 900 }, scenario: scenario('spotify-premium-required: The Spotify account on this speaker is a free account. Spotify presets only play with Spotify Premium.') });

    test('2. the error line carries the tooltip, from the keyboard too, and a press on it never retries', async ({ app, mock }) => {
      const { page } = app;
      await expect(tile(page, 3)).toBeVisible();
      await mock.resetCalls();
      await tile(page, 3).locator('.preset-body').click();
      const line = tile(page, 3).locator('.preset-state.state-err .key-err-tip');
      await expect(line).toContainText(en('play.errSpotifyPremium'));
      await expect(line).toHaveAttribute('data-key-tip', TIP());
      await expect(line).toHaveAccessibleName(`${en('play.errSpotifyPremium')}: ${TIP()}`);
      const presses = await mock.count('PlaySlot');
      await line.focus();
      await expect(tip(page)).toHaveText(TIP());
      await page.keyboard.press('Escape');
      await expect(tip(page)).toBeHidden();
      await line.hover();
      await expect(tip(page)).toHaveText(TIP());
      await line.click();
      await expect(tip(page)).toBeVisible();
      expect(await mock.count('PlaySlot')).toBe(presses);
      if (SHOTS) await page.screenshot({ path: `${SHOTS}/key-premium-error-tip-${ui2 ? 'ui2' : 'classic'}.png`, animations: 'disabled' });
    });
  });

  test.describe(`Spotify key needs Premium, ${layout}: a press refused for no login`, () => {
    test.use({ ui2, viewport: { width: 1240, height: 900 }, scenario: scenario('spotify-not-logged-in: A Spotify preset needs two things.') });

    test('3. the line names the entry ending in (STR), with the how-to as its tooltip', async ({ app }) => {
      const { page } = app;
      await tile(page, 3).locator('.preset-body').click();
      const line = tile(page, 3).locator('.preset-state.state-err .key-err-tip');
      await expect(line).toContainText(en('play.errSpotifyLogin'));
      expect(en('play.errSpotifyLogin')).toContain('(STR)');
      await expect(line).toHaveAttribute('data-key-tip', en('play.errSpotifyLoginHelp'));
    });
  });
}
