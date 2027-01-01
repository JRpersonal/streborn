// desktop-spotify-key-nologin (discussion #2737, ST10, v1.26.4): the one
// account that played was removed from the speaker, which kept only the login
// of a free account. Nobody was signed in, the removed account's keys had no
// badge, and the Music services tab read "Has an account".
//
//   E2E_PORT=4193 npx playwright test specs/desktop-spotify-key-nologin.spec.mjs --project=desktop
//   SHOOT_DIR=<dir> ... saves the keys and the Music services view.

import { test, expect } from '../fixtures.mjs';
import { en } from '../helpers/i18n.mjs';
import { PRESETS } from '../../testkit/demo-data.mjs';
import { mergeScenario } from '../../testkit/scenario.mjs';

const FREE = 'free00account00id000001';
const GONE = 'gone00account00id000002';
const LIKED = 'spotify:playlist:37i9dQZF1F5p3rmiWPIYgZ';
const spotify = (slot, name, account, uri = 'spotify:playlist:37i9dQZF1DXcBWIGoYBM5M') => ({ slot, name, type: 'spotify', stream_url: '', uri, account, art: PRESETS[0].art });
const KEYS = [PRESETS[0], spotify(2, 'Free Picks', FREE), spotify(3, 'Liked Songs', GONE, LIKED), spotify(4, 'Punch Mix', GONE), PRESETS[3], PRESETS[4], spotify(6, 'No Account Mix', '')];
const INFO = {
  account: '', canRecall: true, product: '', savedLoginBlocked: 'free',
  blockedAccounts: [{ account: GONE, kind: 'noLogin' }, { account: FREE, kind: 'refused', free: true }],
};
const badge = (page, slot) => page.locator(`#presets .preset[data-slot="${slot}"] .key-blocked`);

for (const ui2 of [true, false]) {
  test.describe(ui2 ? 'UI 2.0' : 'classic', () => {
    test.use({ ui2, viewport: { width: 1240, height: 900 }, scenario: mergeScenario({}, {
      presets: { livingRoom: KEYS },
      bindings: { SpotifyNowPlaying: { value: INFO } },
    }) });

    test('the removed account\'s keys wear "Not logged in" until it signs in again, and the tab says "Needs Premium"', async ({ app, mock }) => {
      const { page } = app;
      const open = (view) => page.locator(ui2 ? `#ui2Tabs .ui2-nav-item[data-view="${view}"]` : `.tab-btn[data-view="${view}"]`).click();
      for (const s of [3, 4]) {
        await expect(badge(page, s)).toHaveAttribute('data-kind', 'noLogin');
        await expect(badge(page, s).locator('.key-blocked-word')).toHaveText(en('ui2.spotify.acct.pillNone'));
      }
      await expect(badge(page, 2)).toHaveAttribute('data-kind', 'free');
      // A key saved without an account plays with whoever is signed in: nobody.
      await expect(badge(page, 6)).toHaveAttribute('data-kind', 'nobody');
      await expect(badge(page, 1)).toHaveCount(0);
      await badge(page, 4).hover();
      await expect(page.locator('#keyBlockedTip strong')).toHaveText(en('play.errSpotifyKeyAccountNoLogin'));
      await expect(page.locator('#keyBlockedTip')).toContainText(en('spotify.blocked.loginFix'));
      if (process.env.SHOOT_DIR) await page.screenshot({ path: `${process.env.SHOOT_DIR}/key-nologin-${ui2 ? 'ui2' : 'classic'}.png`, animations: 'disabled' });
      await page.mouse.move(0, 0);
      await open('spotify');
      await expect(page.locator('#msTab-spotify .ms-tab-state')).toHaveText(en('musicServices.tab.needsPremium'));
      if (process.env.SHOOT_DIR) await page.screenshot({ path: `${process.env.SHOOT_DIR}/ms-${ui2 ? 'ui2' : 'classic'}.png`, animations: 'disabled' });
      await open('box');
      await mock.set('SpotifyNowPlaying', { value: { account: GONE, canRecall: true, product: 'premium' } });
      await expect(badge(page, 4)).toHaveCount(0, { timeout: 25_000 });
      await expect(badge(page, 3)).toHaveCount(0);
      await expect(badge(page, 6)).toHaveCount(0);
    });
  });
}
