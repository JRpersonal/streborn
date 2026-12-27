// The Spotify section of Music services (views/spotify.js), the parts Jens
// asked about on 2026-12-06:
//
//   - Spotify refusing the selected speaker's account on (STR) is said right
//     under the section's lead, unfolded, whatever the speaker plays: why,
//     what still plays, and the request to write to Spotify support with its
//     contact page and a message to copy. Before, the classic layout said it
//     nowhere on this page, and the now-playing notice only while STR's
//     Spotify was the source, which a failed key press usually is not.
//   - The "Account to copy" selector names a login whose account name is not
//     known yet by the first six characters of its id ("Account abcdef…",
//     2026-12-16), instead of "Login on <speaker>".
//
//   E2E_PORT=4186 npx playwright test specs/desktop-music-services-spotify.spec.mjs
//   E2E_SHOTS=<dir> also saves the whole section in each layout, every fold
//   open (E2E_PHASE names the shot, "after" by default).

import { test, expect } from '../fixtures.mjs';
import { en } from '../helpers/i18n.mjs';
import { PRESETS, ROSTER } from '../../testkit/demo-data.mjs';

const LR = ROSTER.livingRoom;
const BR = ROSTER.bedroom;
// A modern Spotify account id: opaque, never drawn in full, and no speaker
// has learned its name. Only its first six characters go on screen.
const OPAQUE = 'abcdefghijklmnopqrstuvw1';
const idStart = (id) => `${id.slice(0, 6)}\u2026`;
// Two older accounts of the household Spotify refuses, names never learned.
const OLD = 'bcdefghijklmnopqrstuvwx2';
const GONE = 'cdefghijklmnopqrstuvwxy3';

const SHOTS = process.env.E2E_SHOTS || '';
const PHASE = process.env.E2E_PHASE || 'after';

const QUALITY = { ok: true, bitrate: 320, autoSupported: true, choice: 0, reason: 'premium-default', pending: false };
// The Living Room is the selected speaker; it plays nothing from Spotify.
const net = (lr) => ({
  boxes: ['livingRoom', 'bedroom'],
  bindings: {
    SpotifyQuality: { value: QUALITY },
    SpotifyNowPlaying: {
      value: { account: 'anna', canRecall: true, product: 'premium' },
      byHost: {
        [LR.host]: { value: { account: 'anna', canRecall: true, product: 'premium', ...lr } },
        [BR.host]: { value: { account: OPAQUE, canRecall: true, product: 'premium' } },
      },
    },
    SpotifyStoredLogins: { value: [{ host: LR.host, account: 'anna' }, { host: BR.host, account: OPAQUE }] },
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

  test.describe(`Music services Spotify, ${layout}: a refused account`, () => {
    test.use({ ui2, viewport: { width: 1240, height: 900 }, scenario: net({ accountRefused: true, audioKeyRefused: true }) });

    test('1. says why, what still plays and how to ask Spotify, unfolded, under the lead', async ({ app, mock }) => {
      const { page } = app;
      await openView(page, ui2);
      await expect(panel(page)).toBeVisible();
      // Right under the lead, before everything else of the section.
      const order = await page.locator('#msSpotify > *').evaluateAll((els) => els.map((e) => e.id || e.className));
      expect(order.indexOf('spotifyRefusedPanel')).toBe(order.indexOf('spotify-lead') + 1);
      await expect(panel(page).locator('.spotify-refused-lead')).toHaveText(en('spotify.accountRefused'));
      await expect(panel(page).locator('.spotify-refused-why')).toHaveText(en('spotify.refusedWhy'));
      await expect(panel(page).locator('.spotify-refused-try')).toHaveText(en('spotify.refusedTry'));
      await expect(panel(page).locator('.spotify-refused-support')).toHaveText(en('spotify.refusedSupport'));
      await expect(panel(page).locator('details')).toHaveCount(0);
      if (SHOTS) {
        await page.setViewportSize({ width: 1240, height: 2600 });
        await page.locator('#msSpotify details').evaluateAll((els) => els.forEach((d) => { d.open = true; }));
        await page.screenshot({ path: `${SHOTS}/ms-spotify-${ui2 ? 'ui2' : 'classic'}-${PHASE}.png`, animations: 'disabled' });
      }

      await panel(page).locator('[data-str-refusal="open"]').click();
      await expect.poll(async () => (await mock.calls('runtime.BrowserOpenURL')).map((c) => c.args[0]))
        .toEqual(['https://support.spotify.com/contact-spotify-support/']);
      const copy = panel(page).locator('[data-str-refusal="copy"]');
      await expect(copy).toHaveText(en('spotify.refusedSupportCopy'));
      await copy.click();
      await expect.poll(async () => (await mock.calls('runtime.ClipboardSetText')).length).toBe(1);
      const text = (await mock.calls('runtime.ClipboardSetText'))[0].args[0];
      // One line that fits Spotify's support chat whole (#2464).
      expect(text.startsWith("My account can't play on my Bose speaker's Spotify Connect")).toBe(true);
      expect(text.length).toBeLessThanOrEqual(150);
      await expect(copy).toHaveText(en('spotify.refusedSupportCopied'));

      // Keyboard: the two buttons are reached with Tab.
      await panel(page).locator('[data-str-refusal="open"]').focus();
      await page.keyboard.press('Tab');
      await expect(copy).toBeFocused();

      if (ui2) {
        // The refused account's row keeps the reason only.
        const row = page.locator('#sp2Accounts .sp2-acct[data-state="no"]', { hasText: 'anna' });
        await expect(row).toContainText(en('spotify.blocked.refused'));
        await expect(row.locator('summary')).toHaveCount(0);
      }

    });
  });

  test.describe(`Music services Spotify, ${layout}: a free account`, () => {
    test.use({ ui2, scenario: net({ accountRefused: true, product: 'free', premiumRequired: true }) });

    test('2. gets the Premium words and no support step', async ({ app }) => {
      const { page } = app;
      await openView(page, ui2);
      await expect(panel(page)).toBeVisible();
      await expect(panel(page).locator('.spotify-refused-lead')).toHaveText(en('spotify.accountRefusedFree'));
      await expect(panel(page).locator('.spotify-refused-why')).toHaveText(en('spotify.refusedFreeWhy'));
      await expect(panel(page).locator('[data-str-refusal]')).toHaveCount(0);
    });
  });

  test.describe(`Music services Spotify, ${layout}: nothing refused`, () => {
    test.use({ ui2, scenario: net({}) });

    test('3. draws no notice', async ({ app }) => {
      const { page } = app;
      await openView(page, ui2);
      await expect(page.locator('#msSpotifyState')).toContainText('anna');
      await expect(panel(page)).toBeHidden();
    });
  });

  // #2318: the logged-in account plays; two other accounts of the household,
  // whose names the speaker never learned, are refused. One holds keys 2, 4
  // and 5, the other no key on this speaker.
  test.describe(`Music services Spotify, ${layout}: another account refused`, () => {
    const spKey = (slot, account) => ({ slot, name: `Mix ${slot}`, type: 'spotify', stream_url: '', uri: 'spotify:playlist:37i9dQZF1DXcBWIGoYBM5M', account });
    const KEYS = [PRESETS[0], spKey(2, OLD), spKey(3, 'anna'), spKey(4, OLD), spKey(5, OLD), spKey(6, 'anna')];
    test.use({
      ui2,
      viewport: { width: 1240, height: 900 },
      scenario: { ...net({ blockedAccounts: [{ account: OLD, kind: 'refused' }, { account: GONE, kind: 'refused' }] }), presets: { livingRoom: KEYS } },
    });

    test('6. the tab names the playing login, the panel names the refused ones by their id start and keys', async ({ app }) => {
      const { page } = app;
      await openView(page, ui2);
      await expect(panel(page)).toBeVisible();
      await expect(panel(page).locator('.spotify-blocked-name')).toHaveText([
        en('spotify.blocked.idKeys', { id: idStart(OLD), keys: '2, 4, 5' }),
        en('spotify.blocked.idNoKey', { id: idStart(GONE) }),
      ]);
      await expect(page.locator('#msTab-spotify .ms-tab-state')).toHaveText(en('ui2.spotify.acct.pillIn'));
      await expect(page.locator('#msTab-spotify')).not.toContainText(en('musicServices.tab.refused'));
      const text = await page.locator('#msSpotify').innerText();
      expect(text).not.toContain(OLD);
      expect(text).not.toContain(GONE);
      if (SHOTS) {
        await page.locator('#msSpotify details').evaluateAll((els) => els.forEach((d) => { d.open = true; }));
        await page.screenshot({ path: `${SHOTS}/ms-spotify-other-refused-${ui2 ? 'ui2' : 'classic'}-${PHASE}.png`, animations: 'disabled', fullPage: true });
      }
    });
  });

  // Discussion #1077 (ST10, v1.20.3): keys 2 and 5 are saved under an
  // account whose login Spotify ended on this speaker, key 4 under one the
  // speaker never had a login of, key 6 under an account Spotify refuses
  // whose keys play anyway. The account whose login was gone used to appear
  // nowhere, and its keys fell silent without a word.
  test.describe(`Music services Spotify, ${layout}: a key's account without its login`, () => {
    const spKey = (slot, account) => ({ slot, name: `Mix ${slot}`, type: 'spotify', stream_url: '', uri: 'spotify:playlist:37i9dQZF1DXcBWIGoYBM5M', account });
    const KEYS = [PRESETS[0], spKey(2, OLD), spKey(3, 'anna'), spKey(4, GONE), spKey(5, OLD), spKey(6, OPAQUE)];
    test.use({
      ui2,
      viewport: { width: 1240, height: 900 },
      scenario: { ...net({ blockedAccounts: [
        { account: OLD, kind: 'loginRejected', keysPlay: true },
        { account: GONE, kind: 'noLogin', keysPlay: true },
        { account: OPAQUE, kind: 'refused', premium: true, keysPlay: true },
      ] }), presets: { livingRoom: KEYS } },
    });

    test('7. names the keys, says the login ended or is missing, and gives the tap on the line', async ({ app }) => {
      const { page } = app;
      await openView(page, ui2);
      const list = panel(page).locator('.spotify-blocked-list');
      await expect(list).toBeVisible();
      await expect(list.locator('.spotify-blocked-name')).toHaveText([
        en('spotify.blocked.idKeys', { id: idStart(OLD), keys: '2, 5' }),
        en('spotify.blocked.idKey', { id: idStart(GONE), key: 4 }),
        en('spotify.blocked.idKey', { id: idStart(OPAQUE), key: 6 }),
      ]);
      await expect(list.locator('.spotify-blocked-badge')).toHaveText([
        en('spotify.blocked.loginEnded'),
        en('spotify.blocked.noLogin'),
        en('spotify.blocked.refused'),
      ]);
      await expect(list.locator('.spotify-blocked-fix')).toHaveText([en('spotify.blocked.loginFix'), en('spotify.blocked.loginFix')]);
      if (ui2) {
        for (const id of [OLD, GONE]) {
          await expect(page.locator('#sp2Accounts .sp2-acct[data-state="no"]', { hasText: idStart(id) })).toContainText(en('ui2.spotify.acct.signedOut'));
        }
      }
      const text = await page.locator('#msSpotify').innerText();
      for (const id of [OLD, GONE, OPAQUE]) expect(text).not.toContain(id);
      if (SHOTS) {
        await page.locator('#msSpotify details').evaluateAll((els) => els.forEach((d) => { d.open = true; }));
        await page.screenshot({ path: `${SHOTS}/ms-spotify-key-login-missing-${ui2 ? 'ui2' : 'classic'}-${PHASE}.png`, animations: 'disabled', fullPage: true });
      }
    });
  });
}

test.describe('Music services Spotify, UI 2.0: the account to copy', () => {
  test.use({ ui2: true, scenario: net({}) });

  test('4. names a login whose account name is not known yet by the start of its id', async ({ app }) => {
    const { page } = app;
    await openView(page, true);
    const pick = page.locator('#sp2Accounts #sp2SyncSource');
    // The list runs in name order: Bedroom, then Living Room.
    await expect(pick.locator('option')).toHaveText([
      en('ui2.spotify.sync.option', { account: en('spotify.accountIdPrefix', { id: idStart(OPAQUE) }), speaker: BR.friendlyName }),
      en('ui2.spotify.sync.option', { account: 'anna', speaker: LR.friendlyName }),
    ]);
    await expect(pick).not.toContainText('Login on');
    await expect(pick).not.toContainText(OPAQUE);
  });
});

test.describe('Music services Spotify, UI 2.0: two speakers, one account', () => {
  test.use({
    ui2: true,
    scenario: {
      ...net({}),
      bindings: { ...net({}).bindings, SpotifyStoredLogins: { value: [{ host: LR.host, account: 'anna' }, { host: BR.host, account: 'anna' }] } },
    },
  });

  test('5. lists the account once, by the login it copies', async ({ app }) => {
    const { page } = app;
    await openView(page, true);
    // Bedroom plays under another account right now, but the login it keeps
    // is Anna's, and that is what the entry names.
    await expect(page.locator('#sp2Accounts #sp2SyncSource option')).toHaveText([
      en('ui2.spotify.sync.option', { account: 'anna', speaker: BR.friendlyName }),
    ]);
  });
});
