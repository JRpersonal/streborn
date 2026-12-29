// Which of a speaker's Spotify accounts Spotify blocks (Jens, 2026-12-07).
// The Spotify section of Music services names every blocked account of the
// selected speaker, not only the one logged in now, each with a badge, and
// asks its owner to tell Spotify support (the same contact page and message
// to copy as the refused notice). The UI 2.0 accounts list says of each
// whether it plays. The account id is never drawn.
//
//   E2E_PORT=4187 npx playwright test specs/desktop-spotify-blocked.spec.mjs
//   E2E_SHOTS=<dir> also saves the section in each layout.

import { test, expect } from '../fixtures.mjs';
import { bundle, en } from '../helpers/i18n.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';
import { mergeScenario } from '../../testkit/scenario.mjs';

const LR = ROSTER.livingRoom;
const BR = ROSTER.bedroom;
// Modern Spotify account ids: opaque, never drawn.
const BEN = 'b9c8d7e6f5a4b3c2d1e0f9a8b7';
const NONAME = 'c0ffee0c0ffee0c0ffee0c0ffe';
const SHOTS = process.env.E2E_SHOTS || '';

const QUALITY = { ok: true, bitrate: 320, autoSupported: true, choice: 0, reason: 'premium-default', pending: false };
// The Living Room, the selected speaker, plays as anna, which works. Spotify
// blocks Ben's account there, rejected the login of another account whose
// name nobody learned, and the Bedroom is logged in as Ben.
const scenario = (lrBlocked) => ({
  boxes: ['livingRoom', 'bedroom'],
  bindings: {
    SpotifyQuality: { value: QUALITY },
    SpotifyNowPlaying: {
      value: { account: 'anna', canRecall: true, product: 'premium' },
      byHost: {
        [LR.host]: { value: { account: 'anna', canRecall: true, product: 'premium', accountNames: { [BEN]: 'Ben' }, blockedAccounts: lrBlocked } },
        [BR.host]: {
          value: {
            account: BEN, canRecall: true, product: 'premium', accountNames: { [BEN]: 'Ben' },
            accountRefused: true, accountRefusedName: 'Ben', blockedAccounts: [{ account: BEN, kind: 'refused' }],
          },
        },
      },
    },
    SpotifyStoredLogins: { value: [{ host: LR.host, account: 'anna' }, { host: BR.host, account: BEN }] },
  },
});

async function openView(page, ui2) {
  if (ui2) await page.locator('#ui2Tabs .ui2-nav-item[data-view="spotify"]').click();
  else await page.locator('.tab-btn[data-view="spotify"]').click();
  await expect(page.locator('#msSpotify')).toBeVisible();
}

const panel = (page) => page.locator('#msSpotify #spotifyRefusedPanel');

for (const ui2 of [false, true]) {
  const layout = ui2 ? 'UI 2.0' : 'classic';

  test.describe(`Spotify blocked accounts, ${layout}`, () => {
    test.use({
      ui2, viewport: { width: 1240, height: 900 },
      scenario: scenario([{ account: NONAME, kind: 'loginRejected' }, { account: BEN, kind: 'refused' }]),
    });

    test('1. names every blocked account of the selected speaker and asks for Spotify support', async ({ app, mock }) => {
      const { page } = app;
      await openView(page, ui2);
      await expect(panel(page)).toBeVisible();
      await expect(panel(page).locator('.spotify-blocked-title')).toHaveText(en('spotify.blocked.title'));
      const items = panel(page).locator('.spotify-blocked-item');
      await expect(items).toHaveCount(2);
      // The nameless account holds none of the Living Room's keys and only its
      // saved login was set aside, so it is just that account, named by the
      // start of its id (2026-12-16), with an older sign-in, not a blocked one
      // (#2318, Wohnzimmer 2026-12-09).
      await expect(items.nth(0).locator('.spotify-blocked-name')).toHaveText(en('spotify.accountIdPrefix', { id: `${NONAME.slice(0, 6)}\u2026` }));
      await expect(items.nth(0).locator('.spotify-blocked-badge')).toHaveText(en('spotify.blocked.loginOld'));
      await expect(items.nth(1).locator('.spotify-blocked-name')).toHaveText('Ben');
      await expect(items.nth(1).locator('.spotify-blocked-badge')).toHaveText(en('spotify.blocked.refused'));
      await expect(panel(page).locator('.spotify-blocked-step')).toHaveText(en('spotify.blocked.loginStep'));
      await expect(panel(page).locator('.spotify-refused-why')).toHaveText(en('spotify.refusedWhy'));
      await expect(panel(page).locator('.spotify-refused-support')).toHaveText(en('spotify.refusedSupport'));
      // No id anywhere on the page.
      const text = await page.locator('#msSpotify').innerText();
      expect(text).not.toContain(BEN);
      expect(text).not.toContain(NONAME);

      if (ui2) {
        // Ben is refused on both speakers: one row, last. The old rejected
        // login no key uses is not an account of the house.
        const rows = page.locator('#sp2Accounts .sp2-acct');
        await expect(rows).toHaveCount(2);
        await expect(rows.nth(0)).toHaveAttribute('data-state', 'plays');
        await expect(rows.nth(1)).toContainText('Ben');
        await expect(rows.nth(1)).toHaveAttribute('data-state', 'no');
        await expect(rows.nth(1)).toContainText(en('spotify.blocked.refused'));
        // The help stands unfolded at the top already.
        await expect(rows.nth(1).locator('details')).toHaveCount(0);
      }
      if (SHOTS) {
        await page.setViewportSize({ width: 1240, height: 1800 });
        await page.screenshot({ path: `${SHOTS}/spotify-blocked-${ui2 ? 'ui2' : 'classic'}.png`, animations: 'disabled' });
      }

      const copy = panel(page).locator('[data-str-refusal="copy"]');
      await copy.click();
      await expect.poll(async () => (await mock.calls('runtime.ClipboardSetText')).length).toBe(1);
      await expect(copy).toHaveText(en('spotify.refusedSupportCopied'));
    });
  });

  if (ui2) {
    // The "Account to copy" selector of the copy-login tool: Ben, whom
    // Spotify blocks, stays selectable but says why at the end of his entry,
    // and while he is chosen the line over the button says copying him will
    // not make him play elsewhere (a polite live region the selector names).
    // The Living Room's rejected login of a nameless account is not one of
    // the logins on offer, so it marks nothing here.
    for (const [locale, theme] of [['en', 'dark'], ['de', 'light'], ['ar', 'dark']]) {
      test.describe(`Spotify blocked accounts, UI 2.0 copy selector, ${locale}`, () => {
        test.use({
          ui2, appLocale: locale, theme, viewport: { width: 1240, height: 900 },
          scenario: scenario([{ account: NONAME, kind: 'loginRejected' }, { account: BEN, kind: 'refused' }]),
        });

        test('3. marks a blocked account in the selector and warns while it is chosen', async ({ app }) => {
          const { page } = app;
          const b = bundle(locale);
          const tr = (key, vars = {}) => b[key].replace(/\{\{\s*(\w+)\s*\}\}/g, (_, k) => String(vars[k]));
          await openView(page, ui2);
          const pick = page.locator('#sp2Accounts #sp2SyncSource');
          await expect(pick.locator('option')).toHaveCount(2);
          await expect(pick.locator(`option[value="${LR.host}"]`)).toHaveText(tr('ui2.spotify.sync.option', { account: 'anna', speaker: LR.friendlyName }));
          await expect(pick.locator(`option[value="${BR.host}"]`))
            .toHaveText(`${tr('ui2.spotify.sync.option', { account: 'Ben', speaker: BR.friendlyName })} ${tr('ui2.spotify.sync.markRefused')}`);
          const warn = page.locator('#sp2Accounts #sp2SyncWarn');
          await expect(pick).toHaveAttribute('aria-describedby', 'sp2SyncWarn');
          await expect(warn).toHaveAttribute('aria-live', 'polite');

          // anna plays: nothing to warn about.
          await pick.selectOption(LR.host);
          await expect(warn).toHaveText('');

          await pick.selectOption(BR.host);
          const why = tr('ui2.spotify.sync.warn', { why: tr('spotify.blocked.refused') });
          await expect(warn).toHaveText(why);
          await expect(warn).toBeVisible();
          if (locale === 'ar') await expect(page.locator('html')).toHaveAttribute('dir', 'rtl');
          // The id never shows, in the selector or the warning.
          const text = await page.locator('#sp2Accounts').innerText();
          expect(text).not.toContain(BEN);
          expect(text).not.toContain(NONAME);

          if (SHOTS && locale !== 'ar') {
            // A native selector's open list is drawn by the system, not the
            // page, so the shot shows its entries as an unfolded list.
            await pick.evaluate((el) => { el.size = el.options.length; });
            await page.locator('#sp2Accounts .sp2-acct-sync').scrollIntoViewIfNeeded();
            await page.locator('#sp2Accounts').screenshot({ path: `${SHOTS}/spotify-copy-blocked-${locale}.png`, animations: 'disabled' });
          }
        });
      });
    }
  }

  // #2516 / #1077: an account in the speaker's refused list whose keys the
  // speaker plays with the account logged in (keysPlay). Its key carries no
  // badge, and Music services still names the account as blocked, with a line
  // saying its keys play anyway, also after "Check again": a press of its key
  // that plays with another account no longer takes the notice away.
  test.describe(`Spotify blocked accounts, ${layout}: keys that play anyway (#2516, #1077)`, () => {
    const GRACE = 'a6873ed0a6873ed0a6873ed0a6';
    test.use({
      ui2, viewport: { width: 1240, height: 900 },
      scenario: mergeScenario(scenario([{ account: GRACE, kind: 'refused', premium: true, keysPlay: true }]), {
        presets: { livingRoom: [{ slot: 1, name: 'Eclectic mix2', type: 'spotify', stream_url: '', uri: 'spotify:playlist:7kHQB3AmJfrtQhXIICdJzX', account: GRACE },
          { slot: 4, name: 'Liked Songs', type: 'spotify', stream_url: '', uri: 'spotify:playlist:37i9dQZF1F5p3rmiWPIYgZ', account: GRACE }] },
      }),
    });

    test('4. keeps naming the account, and says which of its keys play', async ({ app }) => {
      const { page } = app;
      await openView(page, ui2);
      await expect(page.locator('#msSpotifyState')).toContainText('anna');
      await expect(panel(page)).toBeVisible();
      const item = panel(page).locator('.spotify-blocked-item');
      await expect(item).toHaveCount(1);
      await expect(item.locator('.spotify-blocked-badge')).toHaveText(en('spotify.blocked.refused'));
      await expect(item.locator('.spotify-blocked-plays')).toHaveText(en('spotify.blocked.keysPlayKey', { key: 1 }));
      await expect(item.locator('.spotify-blocked-silent')).toHaveText(en('spotify.blocked.keysSilentKey', { key: 4 }));
      if (SHOTS) await page.screenshot({ path: `${SHOTS}/spotify-keys-split-${ui2 ? 'ui2' : 'classic'}.png`, animations: 'disabled', fullPage: true });
      await expect(panel(page).locator('.spotify-refused-support')).toHaveText(en('spotify.refusedSupport'));
      if (ui2) {
        const row = page.locator('#sp2Accounts .sp2-acct', { hasText: `${GRACE.slice(0, 6)}\u2026` });
        await expect(row).toContainText(en('spotify.blocked.refused'));
        await page.locator('#sp2AcctRefresh').click();
        await expect(page.locator('#sp2AcctRefresh')).toHaveText(en('ui2.spotify.acct.refresh'));
        await expect(row).toContainText(en('spotify.blocked.refused'));
        await expect(panel(page)).toBeVisible();
      }
    });
  });

  test.describe(`Spotify blocked accounts, ${layout}: an older agent`, () => {
    test.use({ ui2, scenario: scenario(undefined) });

    test('2. draws nothing without the list', async ({ app }) => {
      const { page } = app;
      await openView(page, ui2);
      await expect(page.locator('#msSpotifyState')).toContainText('anna');
      await expect(panel(page)).toBeHidden();
    });
  });
}
