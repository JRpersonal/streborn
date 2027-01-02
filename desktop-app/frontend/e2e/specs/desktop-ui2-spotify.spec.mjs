// The UI 2.0 Spotify view (docs/UI-2.0.md): how a playlist gets onto a key,
// with what the selected speaker plays from Spotify and the way to its keys,
// and the Spotify accounts of the household. The classic layout must not show
// either card.
//
//   E2E_PORT=4182 npx playwright test specs/desktop-ui2-spotify.spec.mjs

import { test, expect } from '../fixtures.mjs';
import { onHost } from '../helpers/mockclient.mjs';
import { settle, runFor } from '../helpers/clock.mjs';
import { scan, KILL_ANIM } from '../helpers/a11y.mjs';
import { en } from '../helpers/i18n.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';

const LR = ROSTER.livingRoom;
const BR = ROSTER.bedroom;
const OFFICE = ROSTER.office;
const HALL = ROSTER.oldAgent;

const OPENED = 'https://open.spotify.com/playlist/37i9dQZF1DXcBWIGoYBM5M';
const PLAYLIST = 'spotify:playlist:37i9dQZF1DXcBWIGoYBM5M';
const ANNA_ID = 'a1b2c3d4e5f6a7b8c9d0e1f2a3';

// playSpotify makes the mock speaker play a playlist on its own Spotify entry,
// the way the speaker reports it: source SPOTIFY, a container location that
// carries the URI.
async function playSpotify(page, host, name = 'Discover Weekly') {
  const location = `/playback/container/${Buffer.from(PLAYLIST).toString('base64')}`;
  await page.evaluate(([h, it]) => {
    window.__strMock.state.playing[h] = 'PLAY_STATE';
    window.__strMock.state.item[h] = it;
  }, [host, { source: 'SPOTIFY', location, name, art: '' }]);
}

async function openSpotify(page) {
  await page.locator('#ui2Tabs .ui2-nav-item[data-view="spotify"]').click();
  await expect(page.locator('#ui2MainInner > #view-spotify')).toBeVisible();
}

// The status poll and the view's own follow-up both run on the page clock.
async function tick(page, ms = 6_000) {
  await runFor(page, ms);
}

const keysCard = (page) => page.locator('#sp2Keys');
const steps = (page) => keysCard(page).locator('.sp2-steps li');
const step = {
  start: (name) => en('ui2.spotify.howStart', { name }),
  hold: () => en('ui2.spotify.howHold', { radio: en('ui2.nav.radio') }),
  twice: () => en('ui2.spotify.howTwice', { twice: en('preset.row2.tabTwice') }),
};

test.describe('UI 2.0 Spotify', () => {
  test.use({ ui2: true, fakeClock: true });

  test('1. says in short steps how a playlist gets onto a key, for the selected speaker', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    await openSpotify(page);
    await expect(keysCard(page).locator('#sp2KeysTitle')).toHaveText(en('ui2.spotify.howTitle'));
    await expect(steps(page)).toHaveText([step.start(LR.friendlyName), step.hold(), step.twice()]);
    // Nothing from Spotify plays: no line about it, no button, and no picker.
    await expect(keysCard(page).locator('.sp2-now')).toHaveCount(0);
    await expect(keysCard(page).locator('button, select')).toHaveCount(0);
    // The other speaker is named when it is picked.
    await page.locator(`#ui2SpkLists .ui2-spk-pick[data-host="${BR.host}"]`).click();
    await tick(page);
    await expect(steps(page).first()).toHaveText(step.start(BR.friendlyName));
  });

  test('2. names what plays from Spotify, links its page, and leads to the keys', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 9_000);
    await playSpotify(page, LR.host);
    await tick(page);
    await openSpotify(page);
    await tick(page, 2_000);
    const now = keysCard(page).locator('.sp2-now');
    await expect(now).toContainText(en('ui2.spotify.playingOn', { name: LR.friendlyName, title: 'Discover Weekly' }));
    await expect(now).toContainText(en('ui2.spotify.kind.playlist'));
    await now.locator('.now-link').click();
    await expect.poll(async () => (await mock.calls('runtime.BrowserOpenURL')).map((c) => c.args[0])).toEqual([OPENED]);
    await expect(page.locator('#ui2MainInner > #view-spotify')).toBeVisible();

    const show = now.locator('#sp2ShowKeys');
    await expect(show).toHaveText(en('ui2.spotify.howShowKeys'));
    expect((await show.boundingBox()).height).toBeGreaterThanOrEqual(40);
    await show.focus();
    await page.keyboard.press('Enter');
    await expect(page.locator('#presets')).toBeInViewport();
    expect(await page.evaluate(() => document.getElementById('presets').contains(document.activeElement))).toBe(true);
    expect(await mock.count('SaveSpotifyPreset')).toBe(0);
  });

  test('3. a repaint keeps the keyboard where it is', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    await playSpotify(page, LR.host);
    await tick(page);
    await openSpotify(page);
    await tick(page, 2_000);
    await keysCard(page).locator('#sp2ShowKeys').focus();
    await playSpotify(page, LR.host, 'Release Radar');
    await tick(page);
    await expect(keysCard(page).locator('.sp2-now')).toContainText('Release Radar');
    await expect(keysCard(page).locator('#sp2ShowKeys')).toBeFocused();
  });

  test.describe('accounts', () => {
    test.use({
      scenario: {
        boxes: ['livingRoom', 'bedroom', 'office', 'kitchen', 'oldAgent'],
        bindings: {
          SpotifyNowPlaying: {
            byHost: {
              [LR.host]: { value: { account: ANNA_ID, canRecall: true, product: 'premium', accountNames: { [ANNA_ID]: 'Anna', bbbbbbbbbbbbbbbbbbbbbb: 'Ben' } } },
              [BR.host]: { value: { account: '', canRecall: false, product: '' } },
            },
            // Anything else answers like an agent older than the login fields.
            value: { bitrate: 0, track: '', artist: '', cover: '', context: '', account: '', premiumRequired: false, audioKeyRefused: false, product: '' },
          },
        },
      },
    });

    test('6. an account once, by name, with the speakers that lack one or were not checked', async ({ app, mock }) => {
      const { page } = app;
      await settle(page, 9_000);
      await openSpotify(page);
      await tick(page, 1_000);
      const acct = page.locator('#sp2Accounts');
      await expect(acct.locator('.sp2-acct')).toHaveCount(1);
      const anna = acct.locator('.sp2-acct', { hasText: 'Anna' });
      await expect(anna).toHaveAttribute('data-state', 'plays');
      await expect(anna).toContainText(en('ui2.spotify.acct.plays'));
      await expect(anna).toContainText(en('musicServices.spotify.planPremium'));
      await expect(anna).toContainText(en('ui2.spotify.acct.missing', { names: BR.friendlyName }));
      await expect(acct.locator('#sp2AcctNone')).toHaveText(en('ui2.spotify.acct.noLogin', { names: BR.friendlyName }));
      // Off, and an answer that says nothing about a login: not checked.
      await expect(acct.locator('#sp2AcctUnchecked')).toContainText(OFFICE.friendlyName);
      await expect(acct.locator('#sp2AcctUnchecked')).toContainText(HALL.friendlyName);
      await expect(acct).not.toContainText(ANNA_ID);
      // The offline speaker was not asked.
      expect(await mock.count('SpotifyNowPlaying', onHost(OFFICE.host))).toBe(0);

      // Check again asks again, and the keyboard stays on the button.
      await mock.resetCalls();
      await acct.locator('#sp2AcctRefresh').focus();
      await page.keyboard.press('Enter');
      await mock.expectCalled('SpotifyNowPlaying', { pred: onHost(LR.host) });
      await expect(acct.locator('#sp2AcctRefresh')).toBeFocused();
    });

    // #1587: another account connected in the Spotify app while the page is open.
    test('6b. an account connected meanwhile shows up without leaving the page', async ({ app, mock }) => {
      const { page } = app;
      await settle(page, 9_000);
      await openSpotify(page);
      await tick(page, 1_000);
      const acct = page.locator('#sp2Accounts');
      await expect(acct.locator('.sp2-acct')).toHaveCount(1);
      const free = { account: 'cccccccccccccccccccccc', canRecall: true, product: 'free', premiumRequired: true, accountNames: { cccccccccccccccccccccc: 'Cleo' } };
      const anna = { account: ANNA_ID, canRecall: true, product: 'premium', accountNames: { [ANNA_ID]: 'Anna' } };
      await mock.set('SpotifyNowPlaying', { byHost: { [LR.host]: { value: anna }, [BR.host]: { value: free } }, value: { account: '', canRecall: false } });
      await tick(page, 17_000);
      const cleo = acct.locator('.sp2-acct', { hasText: 'Cleo' });
      await expect(cleo).toHaveCount(1);

      // The help under it is as large as the lines above it, and an open fold
      // stays open while the page asks again.
      const fold = cleo.locator('details.spotify-refused-more');
      await fold.locator('summary').click();
      const size = (l) => l.first().evaluate((e) => getComputedStyle(e).fontSize);
      expect(await size(fold.locator('p'))).toBe(await size(cleo.locator('.sp2-acct-line')));
      await acct.locator('.sp2-title').click();
      await mock.resetCalls();
      await tick(page, 17_000);
      await expect(fold).toHaveAttribute('open', '');
    });
  });

  test('7. axe finds nothing in the cards while Spotify plays', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    await playSpotify(page, LR.host);
    await tick(page);
    await openSpotify(page);
    await tick(page, 2_000);
    await page.addStyleTag({ content: KILL_ANIM });
    // axe schedules its batches with setTimeout: step the paused clock while
    // it runs, as desktop-a11y does.
    let done = false;
    const run = scan(page, 'dark|ui2|spotify-cards', 'baselines/a11y-desktop.json', { include: '#sp2Root' })
      .finally(() => { done = true; });
    const ticking = (async () => {
      while (!done) await page.clock.runFor(4).catch(() => {});
    })();
    await Promise.all([run, ticking]);
  });

  test.describe('a speaker with one row of keys', () => {
    test.use({ scenario: { boxPatches: { livingRoom: { presetRows: '' } } } });

    test('8. says nothing about keys pressed twice', async ({ app }) => {
      const { page } = app;
      await settle(page, 9_000);
      await openSpotify(page);
      await expect(steps(page)).toHaveText([step.start(LR.friendlyName), step.hold()]);
    });
  });
});

test.describe('classic layout', () => {
  test('9. the Spotify view has no UI 2.0 cards', async ({ app }) => {
    const { page } = app;
    await page.locator('.tab-btn[data-view="spotify"]').click();
    await expect(page.locator('#view-spotify .spotify-page')).toBeVisible();
    await expect(page.locator('#sp2Root')).toHaveCount(0);
    await expect(page.locator('#spotifySyncBtn')).toBeVisible();
    // The keys pressed twice take a playlist too, named by the Press 2× tab (#1587).
    await expect(page.locator('#spotifyPresetsTwice')).toHaveText(en('spotify.presetsTwice', { twice: en('preset.row2.tabTwice'), musicTab: en('nav.music') }));
  });
});
