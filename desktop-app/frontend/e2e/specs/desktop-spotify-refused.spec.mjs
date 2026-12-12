// Spotify refuses the speaker's account on (STR) (#1671): a short notice in the
// now-playing area, in both layouts, for as long as the speaker says so. It
// used to be a one-shot toast that only someone with the app open at the
// moment of the refusal ever saw. Under it, folded: why, what still plays,
// and (for every refusal that is not a free account's) the request to write
// to Spotify support, with its contact page and a message to copy (Jens,
// 2026-12-06). The same words stand unfolded in the Spotify section of Music
// services for the selected speaker, whatever it plays
// (desktop-music-services-tidy.spec.mjs).
//
//   E2E_PORT=4183 npx playwright test specs/desktop-spotify-refused.spec.mjs
//   SHOOT_DIR=<dir> ... saves a picture of the notice in each layout.

import { test, expect } from '../fixtures.mjs';
import { settle, runFor } from '../helpers/clock.mjs';
import { en } from '../helpers/i18n.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';

const LR = ROSTER.livingRoom;

const REFUSED = {
  bitrate: 0, track: '', artist: '', cover: '', context: 'spotify:playlist:37i9dQZF1DXcBWIGoYBM5M',
  account: 'a1b2c3d4e5f6a7b8c9d0e1f2a3', accountNames: { a1b2c3d4e5f6a7b8c9d0e1f2a3: 'Anna' },
  premiumRequired: false, audioKeyRefused: false, accountRefused: true, accountRefusedName: 'Anna',
  canRecall: true, product: 'premium',
};

// playStrSpotify makes the mock speaker play from STR's own Spotify engine:
// a UPnP stream from the agent's /spotify/stream.
async function playStrSpotify(page, host, playState = 'PLAY_STATE') {
  await page.evaluate(([h, ps, it]) => {
    window.__strMock.state.playing[h] = ps;
    window.__strMock.state.item[h] = it;
  }, [host, playState, { source: 'UPNP', location: `http://${host}:8888/spotify/stream.ogg`, name: 'Discover Weekly', art: '' }]);
}

async function playRadio(page, host) {
  await page.evaluate(([h]) => {
    window.__strMock.state.playing[h] = 'PLAY_STATE';
    window.__strMock.state.item[h] = { source: 'INTERNET_RADIO', location: 'http://demobox.local:8888/stream/2', name: 'Best Of Rock.FM' };
  }, [host]);
}

const notice = (page) => page.locator('#spotifyRefusedRow');
const lead = (page) => page.locator('#spotifyRefusedRow .spotify-refused-lead');
const NAMED = () => en('spotify.accountRefusedNamed', { account: 'Anna' });

for (const ui2 of [false, true]) {
  const layout = ui2 ? 'UI 2.0' : 'classic';
  test.describe(`Spotify refused notice, ${layout} layout`, () => {
    test.use({ ui2, fakeClock: true });

    test('shows while STR Spotify plays the refused account, and goes with it', async ({ app, mock }) => {
      const { page } = app;
      await mock.set('SpotifyNowPlaying', { value: REFUSED });
      await settle(page, 9_000);
      await expect(notice(page)).toBeHidden();

      await playStrSpotify(page, LR.host);
      await runFor(page, 8_000);
      await expect(notice(page)).toBeVisible();
      await expect(lead(page)).toHaveText(NAMED());
      // The why and what still plays sit folded under it, one click away.
      await expect(notice(page).locator('.spotify-refused-why')).toBeHidden();
      await notice(page).locator('summary').click();
      await expect(notice(page).locator('.spotify-refused-why')).toHaveText(en('spotify.refusedWhy'));
      await expect(notice(page).locator('.spotify-refused-try')).toHaveText(en('spotify.refusedTry'));
      // The next poll leaves it open.
      await runFor(page, 6_000);
      await expect(notice(page).locator('.spotify-refused-try')).toBeVisible();
      if (ui2) await expect(page.locator('#ui2Player #spotifyRefusedRow')).toBeVisible();
      // A notice, not a toast: nothing window-wide says it a second time.
      await expect(page.locator('.toast', { hasText: 'Spotify' })).toHaveCount(0);
      if (process.env.SHOOT_DIR) {
        const name = ui2 ? 'spotify-refused-ui2.png' : 'spotify-refused-classic.png';
        const target = ui2 ? page.locator('#ui2Player') : page.locator('#boxControls');
        await target.screenshot({ path: `${process.env.SHOOT_DIR}/${name}`, animations: 'disabled' });
        await page.screenshot({ path: `${process.env.SHOOT_DIR}/${name.replace('.png', '-window.png')}`, animations: 'disabled' });
      }

      // Still there while the speaker sits stopped on the stream.
      await playStrSpotify(page, LR.host, 'STOP_STATE');
      await runFor(page, 8_000);
      await expect(notice(page)).toBeVisible();

      // Radio is not Spotify: no notice there. A stopped speaker is polled on
      // the slow cadence, so the change takes a long poll to arrive.
      await playRadio(page, LR.host);
      await runFor(page, 30_000);
      await expect(notice(page)).toBeHidden();

      // The account played (the speaker cleared its flag): the notice goes.
      await mock.set('SpotifyNowPlaying', { value: { ...REFUSED, accountRefused: false, accountRefusedName: '' } });
      await playStrSpotify(page, LR.host);
      await runFor(page, 8_000);
      await expect(notice(page)).toBeHidden();
    });

    test('a free account gets the Premium words, not the newer-account ones', async ({ app, mock }) => {
      const { page } = app;
      await mock.set('SpotifyNowPlaying', { value: { ...REFUSED, product: 'free', premiumRequired: true, canRecall: false } });
      await settle(page, 9_000);
      await playStrSpotify(page, LR.host);
      await runFor(page, 8_000);
      await expect(lead(page)).toHaveText(en('spotify.accountRefusedFreeNamed', { account: 'Anna' }));
      await notice(page).locator('summary').click();
      await expect(notice(page).locator('.spotify-refused-why')).toHaveText(en('spotify.refusedFreeWhy'));
      await expect(notice(page).locator('.spotify-refused-try')).toHaveText(en('spotify.refusedFreeTry'));
      // Premium is the cure for a free account: no support part.
      await expect(notice(page).locator('[data-str-refusal]')).toHaveCount(0);
      await expect(notice(page).locator('.spotify-refused-support')).toHaveCount(0);
    });

    test('an older agent: its short-lived flag feeds the same notice, without a name', async ({ app, mock }) => {
      const { page } = app;
      const old = { ...REFUSED, audioKeyRefused: true };
      delete old.accountRefused;
      delete old.accountRefusedName;
      await mock.set('SpotifyNowPlaying', { value: old });
      await settle(page, 9_000);
      await playStrSpotify(page, LR.host);
      await runFor(page, 8_000);
      await expect(lead(page)).toHaveText(en('spotify.accountRefused'));
      // The ten-minute flag alone gets the support part too: a reporter's
      // ST20 carried only this flag and got no word about it (2026-12-06).
      await notice(page).locator('summary').click();
      await expect(notice(page).locator('[data-str-refusal]')).toHaveCount(2);
    });

    test('a refused account offers Spotify support and a message for it', async ({ app, mock }) => {
      const { page } = app;
      await mock.set('SpotifyNowPlaying', { value: REFUSED });
      await settle(page, 9_000);
      await playStrSpotify(page, LR.host);
      await runFor(page, 8_000);
      await notice(page).locator('summary').click();
      await expect(notice(page).locator('.spotify-refused-support')).toHaveText(en('spotify.refusedSupport'));
      const openBtn = notice(page).locator('[data-str-refusal="open"]');
      const copyBtn = notice(page).locator('[data-str-refusal="copy"]');
      await expect(openBtn).toHaveText(en('spotify.refusedSupportOpen'));
      await expect(copyBtn).toHaveText(en('spotify.refusedSupportCopy'));

      await openBtn.click();
      await expect.poll(async () => (await mock.calls('runtime.BrowserOpenURL')).map((c) => c.args[0]))
        .toEqual(['https://support.spotify.com/contact-spotify-support/']);

      await copyBtn.click();
      await expect.poll(async () => (await mock.calls('runtime.ClipboardSetText')).length).toBe(1);
      const copied = (await mock.calls('runtime.ClipboardSetText'))[0].args[0];
      // One line that fits Spotify's support chat whole, with the code (#2464).
      expect(copied).toContain('(error code 1). Please enable it.');
      expect(copied.length).toBeLessThanOrEqual(150);
      await expect(copyBtn).toHaveText(en('spotify.refusedSupportCopied'));
      await runFor(page, 2_500);
      await expect(copyBtn).toHaveText(en('spotify.refusedSupportCopy'));
      // The next polls leave the opened help, and its buttons, in place.
      await runFor(page, 6_000);
      await expect(copyBtn).toBeVisible();
      if (process.env.SHOOT_DIR) {
        const name = ui2 ? 'spotify-refused-support-ui2.png' : 'spotify-refused-support-classic.png';
        const target = ui2 ? page.locator('#ui2Player') : page.locator('#boxControls');
        await target.screenshot({ path: `${process.env.SHOOT_DIR}/${name}`, animations: 'disabled' });
      }
    });
  });
}

test.describe('Spotify refused, UI 2.0 accounts card', () => {
  test.use({ ui2: true, fakeClock: true, scenario: { bindings: { SpotifyNowPlaying: { value: REFUSED } } } });

  test('the speaker\'s login row says it too', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    await page.locator('#ui2Tabs .ui2-nav-item[data-view="spotify"]').click();
    await runFor(page, 2_000);
    const row = page.locator(`#sp2Accounts .sp2-acct[data-host="${LR.host}"]`);
    await expect(row.locator('.sp2-acct-refused .spotify-refused-lead')).toHaveText(en('spotify.accountRefused'));
    // The selected speaker's full notice stands unfolded at the top of the
    // section, so its row keeps the first line only.
    await expect(row.locator('.sp2-acct-refused summary')).toHaveCount(0);
    const panel = page.locator('#msSpotify #spotifyRefusedPanel');
    await expect(panel).toBeVisible();
    await expect(panel.locator('.spotify-refused-support')).toHaveText(en('spotify.refusedSupport'));
    await expect(panel.locator('[data-str-refusal]')).toHaveCount(2);
    if (process.env.SHOOT_DIR) {
      await page.locator('#sp2Accounts').screenshot({ path: `${process.env.SHOOT_DIR}/spotify-refused-ui2-accounts.png`, animations: 'disabled' });
    }
  });
});
