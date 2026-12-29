// A Spotify account that lapsed to Free (discussion #2737, ST10, v1.22.0).
//
// The speaker was logged in with an account whose Premium had run out; the
// two other accounts its keys were saved under were not signed in on it. The
// accounts list said "Keys saved with a Premium account still play", which
// was false: such a key plays with the account signed in here, the free one,
// and stays silent. And the Music services tab read "Account refused", which
// sounds like Spotify blocked the account for good, while Premium is the cure.
//
// Now the free account's row says it does not play and that Premium is what it
// lacks, under the accounts that play, and the tab says "Needs Premium". A Premium account Spotify refuses
// (docs/streaming/spotify.md, "Known limitation: PlayPlay") keeps "Account
// refused".
//
//   E2E_PORT=4191 npx playwright test specs/desktop-spotify-free-account.spec.mjs
//   E2E_SHOTS=<dir> also saves the accounts list.

import { test, expect } from '../fixtures.mjs';
import { en } from '../helpers/i18n.mjs';
import { PRESETS, ROSTER } from '../../testkit/demo-data.mjs';

const LR = ROSTER.livingRoom;
const SHOTS = process.env.E2E_SHOTS || '';
// Placeholder account ids: FREE is logged in and lapsed to Free, PREM and
// MORE saved keys on the speaker.
const FREE = 'free00account00id000001';
const PREM = 'prem00account00id000002';
const MORE = 'more00account00id000003';
const QUALITY = { ok: true, bitrate: 160, autoSupported: true, choice: 0, reason: 'free-default', pending: false };
const spKey = (slot, account) => ({ slot, name: `Mix ${slot}`, type: 'spotify', stream_url: '', uri: 'spotify:playlist:37i9dQZF1DXcBWIGoYBM5M', account });
const KEYS = [PRESETS[0], spKey(2, FREE), spKey(3, MORE), spKey(4, PREM), spKey(6, FREE)];

// scenario: the Living Room logged in as FREE; held are the logins it keeps.
const scenario = ({ held, blocked, product = 'free', account = FREE, refused = false }) => ({
  boxes: ['livingRoom'],
  presets: { livingRoom: KEYS },
  bindings: {
    SpotifyQuality: { value: QUALITY },
    SpotifyNowPlaying: {
      value: { account, canRecall: true, product, premiumRequired: product === 'free', accountRefused: refused, blockedAccounts: blocked },
    },
    SpotifyStoredLogins: { value: [{ host: LR.host, account, all: true, accounts: held }] },
  },
});
const FREE_BLOCKED = { account: FREE, kind: 'refused', free: true };

async function openView(page, ui2) {
  if (ui2) await page.locator('#ui2Tabs .ui2-nav-item[data-view="spotify"]').click();
  else await page.locator('.tab-btn[data-view="spotify"]').click();
  await expect(page.locator('#msTabs')).toBeVisible();
}
const tabState = (page) => page.locator('#msTab-spotify .ms-tab-state');
const row = (page, id) => page.locator('#sp2Accounts .sp2-acct', { hasText: `${id.slice(0, 6)}\u2026` });

for (const ui2 of [false, true]) {
  const layout = ui2 ? 'UI 2.0' : 'classic';

  test.describe(`Spotify, ${layout}: the logged-in account is Free, no other key account signed in`, () => {
    test.use({
      ui2,
      viewport: { width: 1240, height: 1000 },
      scenario: scenario({
        held: [{ account: FREE, active: true }],
        blocked: [{ account: MORE, kind: 'noLogin' }, { account: PREM, kind: 'noLogin' }, FREE_BLOCKED],
      }),
    });

    test('1. the tab says "Needs Premium", not "Account refused"', async ({ app }) => {
      const { page } = app;
      await openView(page, ui2);
      await expect(tabState(page)).toHaveText(en('musicServices.tab.needsPremium'));
      await expect(page.locator('#msTab-spotify')).not.toContainText(en('musicServices.tab.refused'));
    });

    if (ui2) {
      test('2. the accounts list says it plays only with Premium', async ({ app }) => {
        const { page } = app;
        await openView(page, ui2);
        await expect(row(page, FREE)).toHaveAttribute('data-state', 'no');
        await expect(row(page, FREE)).toContainText(en('ui2.spotify.acct.freeWhy'));
        // Keys here were saved with two accounts nobody is logged in with.
        await expect(row(page, PREM)).toContainText(en('ui2.spotify.acct.signedOut'));
        await expect(row(page, PREM).locator('.u-pill')).toHaveText(en('ui2.spotify.acct.pillNone'));
        await expect(row(page, FREE).locator('.u-pill')).toHaveText(en('ui2.spotify.acct.playsNot'));
        if (SHOTS) await page.locator('#sp2Accounts').screenshot({ path: `${SHOTS}/spotify-free-silent.png`, animations: 'disabled' });
      });
    }
  });

  if (ui2) {
    test.describe(`Spotify, ${layout}: Free, and another key account signed in on the speaker`, () => {
      test.use({
        ui2,
        viewport: { width: 1240, height: 1000 },
        scenario: scenario({
          held: [{ account: FREE, active: true }, { account: PREM, active: false, plan: 'premium' }],
          blocked: [{ account: MORE, kind: 'noLogin' }, FREE_BLOCKED],
        }),
      });

      test('3. the accounts list puts that account first', async ({ app }) => {
        const { page } = app;
        await openView(page, ui2);
        await expect(row(page, PREM)).toHaveAttribute('data-state', 'plays');
        await expect(row(page, FREE)).toHaveAttribute('data-state', 'no');
        await expect(page.locator('#sp2Accounts .sp2-acct').first()).toContainText(PREM.slice(0, 6));
        await expect(tabState(page)).toHaveText(en('musicServices.tab.needsPremium'));
        if (SHOTS) await page.locator('#sp2Accounts').screenshot({ path: `${SHOTS}/spotify-free-others-play.png`, animations: 'disabled' });
      });
    });
  }

  test.describe(`Spotify, ${layout}: a Premium account Spotify refuses`, () => {
    test.use({
      ui2,
      scenario: scenario({
        account: PREM,
        product: 'premium',
        refused: true,
        held: [{ account: PREM, active: true }],
        blocked: [{ account: PREM, kind: 'refused', premium: true }],
      }),
    });

    test('4. keeps "Account refused" on the tab', async ({ app }) => {
      const { page } = app;
      await openView(page, ui2);
      await expect(tabState(page)).toHaveText(en('musicServices.tab.refused'));
    });
  });
}
