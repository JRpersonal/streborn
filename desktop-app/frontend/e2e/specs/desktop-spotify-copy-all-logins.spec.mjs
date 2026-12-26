// Copying every Spotify login (Jens, 2026-12-20: "lassen sich nicht mehr als 1
// Spotify-Account auf die Lautsprecher kopieren, bei mir wird immer nur einer
// angezeigt, nachdem ich einen der beiden auf alle kopiert habe").
//
// With speakers that keep every login, the UI 2.0 Spotify view lists each
// speaker's stored logins beside the one it plays with, offers no "Account to
// copy" choice, and its button copies every login to every speaker through
// SyncAllSpotifyLogins, reporting refusals and older speakers in the line
// under it.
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

  test('1. lists the stored logins beside the one each speaker plays with', async ({ app }) => {
    const { page } = app;
    await openSpotify(page);
    const lr = page.locator(`#sp2Accounts .sp2-acct[data-host="${LR.host}"]`);
    const ben = en('spotify.accountIdPrefix', { id: idStart(BEN) });
    await expect(lr.locator('.sp2-login')).toHaveCount(2);
    await expect(lr.locator('.sp2-login').nth(0)).toContainText('Anna');
    await expect(lr.locator('.sp2-login').nth(0)).toContainText(en('ui2.spotify.acct.pillIn'));
    await expect(lr.locator('.sp2-login').nth(1)).toContainText(ben);
    await expect(lr.locator('.sp2-login').nth(1)).toContainText(en('ui2.spotify.acct.pillSaved'));
    // The speaker that keeps one login lists no others.
    const br = page.locator(`#sp2Accounts .sp2-acct[data-host="${BR.host}"]`);
    await expect(br.locator('.sp2-login')).toHaveCount(1);
    if (process.env.SHOOT_DIR) await page.screenshot({ path: `${process.env.SHOOT_DIR}/accounts.png` });
    await expect(page.locator('#sp2Accounts')).not.toContainText(BEN);
  });

  test('1a. the x takes one account off one speaker, after a question', async ({ app, mock }) => {
    const { page } = app;
    await mock.set('ForgetSpotifyLogin', { value: { ok: true, removed: true } });
    await openSpotify(page);
    const lr = page.locator(`#sp2Accounts .sp2-acct[data-host="${LR.host}"]`);
    const words = { account: en('spotify.accountIdPrefix', { id: idStart(BEN) }), name: LR.friendlyName };
    await lr.getByRole('button', { name: en('ui2.spotify.acct.forgetOne', words) }).click();
    await expect(page.getByText(en('ui2.spotify.acct.forgetOneTitle', words))).toBeVisible();
    await page.getByRole('button', { name: en('ui2.spotify.acct.forgetConfirm') }).click();
    await mock.expectCalled('ForgetSpotifyLogin', { times: 1, pred: (c) => c.args[0] === LR.host && c.args[2] === BEN });
  });

  test('2. copies every login without asking which, and says what happened', async ({ app, mock }) => {
    const { page } = app;
    await openSpotify(page);
    const btn = page.locator('#sp2Accounts #spotifySyncBtn');
    await expect(btn).toHaveText(en('spotify.syncBtnAll'));
    await expect(page.locator('#sp2Accounts #sp2SyncSource')).toHaveCount(0);
    await expect(page.locator('#sp2Accounts .sp-tool p.muted')).toHaveText(en('ui2.spotify.sync.descAll'));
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
});
