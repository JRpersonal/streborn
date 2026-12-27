// Copying every Spotify login (Jens, 2026-12-20: "lassen sich nicht mehr als 1
// Spotify-Account auf die Lautsprecher kopieren, bei mir wird immer nur einer
// angezeigt, nachdem ich einen der beiden auf alle kopiert habe").
//
// With speakers that keep every login, the UI 2.0 Spotify view lists each
// account once with the speakers it is missing on, offers no "Account to copy"
// choice, and its button copies every account to every speaker through
// SyncAllSpotifyLogins, reporting refusals and older speakers in the line
// under it. When every speaker has them all, the button is gone.
//
//   E2E_PORT=4187 npx playwright test specs/desktop-spotify-copy-all-logins.spec.mjs
//   E2E_SHOTS=<dir> also saves the list and the result.

import { test, expect } from '../fixtures.mjs';
import { en } from '../helpers/i18n.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';

const LR = ROSTER.livingRoom;
const BR = ROSTER.bedroom;
const BEN = 'bcdefghijklmnopqrstuvwx2';
const idStart = (id) => `${id.slice(0, 6)}\u2026`;
const SHOTS = process.env.E2E_SHOTS || '';

const QUALITY = { ok: true, bitrate: 320, autoSupported: true, choice: 0, reason: 'premium-default', pending: false };
const scenario = (bedroomHeld) => ({
  boxes: ['livingRoom', 'bedroom'],
  bindings: {
    SpotifyQuality: { value: QUALITY },
    SpotifyNowPlaying: {
      value: { account: 'anna', canRecall: true, product: 'premium' },
      byHost: {
        [LR.host]: { value: { account: 'anna', canRecall: true, product: 'premium', accountNames: { anna: 'Anna' } } },
        [BR.host]: { value: { account: BEN, canRecall: true, product: 'premium' } },
      },
    },
    SpotifyStoredLogins: {
      value: [
        { host: LR.host, account: 'anna', all: true, accounts: [{ account: 'anna', active: true, name: 'Anna' }, { account: BEN, active: false }] },
        { host: BR.host, account: BEN, all: true, accounts: bedroomHeld },
      ],
    },
  },
});

async function openSpotify(page) {
  await page.locator('#ui2Tabs .ui2-nav-item[data-view="spotify"]').click();
  await expect(page.locator('#sp2Accounts .sp2-acct').first()).toBeVisible();
}

test.describe('UI 2.0 Spotify: every login on every speaker', () => {
  test.use({ ui2: true, viewport: { width: 1240, height: 1100 }, scenario: scenario([{ account: BEN, active: true }]) });

  test('1. lists each account once, with the speakers it is missing on', async ({ app }) => {
    const { page } = app;
    await openSpotify(page);
    const rows = page.locator('#sp2Accounts .sp2-acct');
    await expect(rows).toHaveCount(2);
    const anna = rows.filter({ hasText: 'Anna' });
    await expect(anna).toContainText(en('ui2.spotify.acct.missing', { names: BR.friendlyName }));
    const ben = rows.filter({ hasText: idStart(BEN) });
    await expect(ben).toContainText(en('ui2.spotify.acct.onAll'));
    await expect(ben).toHaveAttribute('data-state', 'plays');
    if (process.env.SHOOT_DIR) await page.screenshot({ path: `${process.env.SHOOT_DIR}/accounts.png` });
    await expect(page.locator('#sp2Accounts')).not.toContainText(BEN);
  });

  test('1a. the x takes an account off every speaker that has it, after a question that names them', async ({ app, mock }) => {
    const { page } = app;
    await mock.set('ForgetSpotifyLogin', { value: { ok: true, removed: true } });
    await openSpotify(page);
    const words = { account: en('spotify.accountIdPrefix', { id: idStart(BEN) }), names: `${BR.friendlyName}, ${LR.friendlyName}` };
    const x = page.getByRole('button', { name: en('ui2.spotify.acct.remove', words) });
    const size = await x.boundingBox();
    expect(Math.min(size.width, size.height)).toBeGreaterThanOrEqual(40);
    await x.click();
    await expect(page.getByText(en('ui2.spotify.acct.removeTitle', words))).toBeVisible();
    await expect(page.getByText(en('ui2.spotify.acct.removeBody', words))).toBeVisible();
    await page.locator('#warnModal #warnConfirm').click();
    for (const { host } of [LR, BR]) await mock.expectCalled('ForgetSpotifyLogin', { times: 1, pred: (c) => c.args[0] === host && c.args[2] === BEN });
    await expect(page.locator('#sp2AcctRefresh')).toBeFocused();
  });

  test('2. copies every login without asking which, and says what happened', async ({ app, mock }) => {
    const { page } = app;
    await openSpotify(page);
    const btn = page.locator('#sp2Accounts #spotifySyncBtn');
    await expect(btn).toHaveText(en('ui2.spotify.sync.btn'));
    await expect(btn).toHaveClass(/u-btn--primary/);
    await expect(page.locator('#sp2Accounts .sp2-sync-missing')).toHaveText(en('ui2.spotify.sync.missing', { names: BR.friendlyName }));
    await expect(page.locator('#sp2Accounts #sp2SyncSource')).toHaveCount(0);
    await expect(page.locator('#sp2Accounts .sp-tool p.muted')).toHaveText(en('ui2.spotify.sync.benefit'));
    await mock.set('SyncAllSpotifyLogins', {
      value: {
        accounts: 2,
        copies: 1,
        synced: [BR.friendlyName],
        failed: {},
        targets: [
          { speaker: LR.friendlyName, host: LR.host, results: [] },
          { speaker: BR.friendlyName, host: BR.host, results: [{ account: 'anna', name: 'Anna', result: 'copied' }] },
        ],
      },
    });
    if (SHOTS) await page.locator('#sp2Accounts').screenshot({ path: `${SHOTS}/ui2-spotify-every-login-list.png` });
    await btn.click();
    const status = page.locator('#spotifySyncStatus');
    await expect(status).toHaveText(en('spotify.syncAllDone', { copies: 1, n: 1 }));
    await expect(status).toHaveClass(/is-ok/);
    await mock.expectCalled('SyncAllSpotifyLogins', { times: 1 });
    expect(await mock.count('SyncSpotifyLogin')).toBe(0);
    expect(await mock.count('SyncSpotifyLoginFrom')).toBe(0);

    await mock.set('SyncAllSpotifyLogins', {
      value: {
        accounts: 2,
        copies: 0,
        synced: [],
        failed: {},
        targets: [
          { speaker: LR.friendlyName, host: LR.host, results: [] },
          { speaker: BR.friendlyName, host: BR.host, results: [{ account: 'anna', name: 'Anna', result: 'refused' }] },
        ],
      },
    });
    await btn.click();
    await expect(status).toHaveText(en('spotify.syncAllRefused', { speaker: BR.friendlyName, account: 'Anna' }));
    await expect(status).toHaveClass(/is-warn/);
    if (SHOTS) await page.locator('#sp2Accounts').screenshot({ path: `${SHOTS}/ui2-spotify-every-login-copied.png` });
  });

  test('3. a copy that left nothing to copy takes its button away, not its answer', async ({ app, mock }) => {
    const { page } = app;
    await openSpotify(page);
    const all = [{ account: 'anna', name: 'Anna' }, { account: BEN }];
    await mock.set('SpotifyStoredLogins', { value: [LR, BR].map((b) => ({ host: b.host, account: 'anna', all: true, accounts: all })) });
    await mock.set('SyncAllSpotifyLogins', { value: { accounts: 2, copies: 1, synced: [BR.friendlyName], failed: {}, targets: [] } });
    const btn = page.locator('#sp2Accounts #spotifySyncBtn');
    await btn.focus();
    await page.keyboard.press('Enter');
    await expect(btn).toBeHidden();
    await expect(page.locator('#spotifySyncStatus')).toHaveText(en('spotify.syncAllDone', { copies: 1, n: 1 }));
    await expect(page.locator('#spotifySyncStatus')).toBeFocused();
    await expect(page.locator('#sp2Accounts .sp2-acct', { hasText: 'Anna' })).toContainText(en('ui2.spotify.acct.onAll'));
  });

  test('4. the card uses its whole width: the check button and the x end at its right edge', async ({ app }) => {
    const { page } = app;
    await openSpotify(page);
    for (const width of [1366, 1920]) {
      await page.setViewportSize({ width, height: 900 });
      const gaps = await page.locator('#sp2Accounts').evaluate((card) => {
        const inner = card.getBoundingClientRect().right - parseFloat(getComputedStyle(card).paddingRight);
        return ['#sp2AcctRefresh', '.sp2-acct', '.sp2-acct-x'].map((s) => Math.abs(inner - card.querySelector(s).getBoundingClientRect().right));
      });
      for (const gap of gaps) expect(gap, `${width} px`).toBeLessThanOrEqual(24);
    }
  });
});
