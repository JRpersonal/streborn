// The UI 2.0 preview's Spotify view (#1286, docs/UI-2.0.md phase 2): the
// playing playlist onto a key of the selected speaker, and the Spotify login
// of every speaker. The classic layout must not show either card.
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
const key = (page, n) => page.locator(`#sp2Keys .sp2-key[data-slot="${n}"]`);

test.describe('UI 2.0 Spotify', () => {
  test.use({ ui2: true, fakeClock: true });

  test('1. nothing from Spotify playing: says so, names the speaker and explains how', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    await openSpotify(page);
    const card = keysCard(page);
    await expect(card.locator('#sp2KeysTitle')).toHaveText(en('ui2.spotify.keysTitle', { name: LR.friendlyName }));
    await expect(card).toContainText(en('ui2.spotify.notPlaying', { name: LR.friendlyName }));
    await expect(card).toContainText(en('ui2.spotify.notPlayingHow', { name: LR.friendlyName }));
    await expect(card.locator('.sp2-key')).toHaveCount(0);
    await expect(card.locator('#sp2Save')).toHaveCount(0);
    // Every function of the view keeps its place below the cards.
    await expect(page.locator('#spotifySyncBtn')).toBeVisible();
    await expect(page.locator('#spotifyQualityList')).toBeAttached();
  });

  test('2. a playlist goes on the chosen key, done only once the speaker stored it', async ({ app, mock }) => {
    const { page } = app;
    // The model stores the key, two seconds (page clock) after the call.
    await mock.set('SaveSpotifyPreset', { delayMs: 2_000 });
    await settle(page, 9_000);
    await playSpotify(page, LR.host);
    await tick(page);
    await openSpotify(page);
    await tick(page, 2_000);

    const card = keysCard(page);
    await expect(card.locator('.sp2-now')).toContainText(en('ui2.spotify.playingOn', { name: LR.friendlyName, title: 'Discover Weekly' }));
    await expect(card.locator('.sp2-now')).toContainText(en('ui2.spotify.kind.playlist'));
    await expect(card.locator('.sp2-key')).toHaveCount(6);
    const save = card.locator('#sp2Save');
    await expect(save).toBeDisabled();
    await expect(save).toHaveText(en('ui2.spotify.saveBtnNoKey'));

    await key(page, 4).click();
    await expect(key(page, 4)).toHaveAttribute('aria-pressed', 'true');
    await expect(save).toBeEnabled();
    await expect(save).toHaveText(en('ui2.spotify.saveBtn', { n: 4, name: LR.friendlyName }));
    await expect(card.locator('#sp2Hint')).toHaveText(en('ui2.spotify.replaces', { current: 'Jazz24' }));

    await mock.resetCalls();
    await save.click();
    // Sent is not arrived: while the speaker has not answered, the card says
    // it is saving and nothing claims done.
    await expect(card.locator('#sp2Save')).toHaveText(en('ui2.spotify.saving', { name: LR.friendlyName }));
    await expect(card.locator('#sp2Result')).not.toContainText(en('ui2.spotify.saved', { n: 4, name: LR.friendlyName, title: 'Discover Weekly' }));
    await mock.expectCalled('SaveSpotifyPreset', { pred: (c) => c.args[0] === LR.host && c.args[2] === 4 && c.args[4] === PLAYLIST, times: 1 });

    await tick(page, 3_000);
    await expect(card.locator('#sp2Result')).toContainText(en('ui2.spotify.saved', { n: 4, name: LR.friendlyName, title: 'Discover Weekly' }));
    await expect(key(page, 4)).toContainText('Discover Weekly');
    await expect(key(page, 4)).toContainText(en('ui2.spotify.keyHere'));
    await expect(card.locator('#sp2Save')).toBeDisabled();
    // The window-wide toast is not how this view answers.
    await expect(page.locator('.toast', { hasText: en('preset.savedToKey', { n: 4, name: 'Discover Weekly' }) })).toHaveCount(0);
    // The Save button is disabled now, so the keyboard waits on the result.
    await expect(card.locator('#sp2Result')).toBeFocused();
    // The green confirmation leaves on its own after a few seconds (#1587),
    // and the keyboard lands on the key the playlist went on, not the page.
    await tick(page, 4_500);
    await expect(card.locator('#sp2Result')).toHaveText('');
    await expect(key(page, 4)).toBeFocused();
    await expect(key(page, 4)).toContainText(en('ui2.spotify.keyHere'));
  });

  test('3. a refused save is reported in the card, naming the speaker', async ({ app, mock }) => {
    const { page } = app;
    await mock.set('SaveSpotifyPreset', { error: 'status 500 speaker busy' });
    await settle(page, 9_000);
    await playSpotify(page, LR.host);
    await tick(page);
    await openSpotify(page);
    await tick(page, 2_000);
    await key(page, 2).click();
    await keysCard(page).locator('#sp2Save').click();
    const result = keysCard(page).locator('#sp2Result');
    await expect(result).toHaveAttribute('role', 'alert');
    await expect(result).toContainText(en('ui2.spotify.saveFailed', { name: LR.friendlyName, err: '' }).replace(/:\s*$/, ''));
    await expect(result).toContainText('speaker busy');
    await expect(key(page, 2)).toContainText('Best Of Rock.FM');
  });

  test('4. a key that already holds the playlist cannot take it twice', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 9_000);
    await page.evaluate(([h, uri]) => {
      const m = window.__strMock;
      m.state.presets[h] = [{ slot: 3, name: 'Discover Weekly', type: 'spotify', uri, stream_url: '' }];
    }, [LR.host, PLAYLIST]);
    await playSpotify(page, LR.host);
    await tick(page);
    await openSpotify(page);
    await tick(page, 2_000);
    await expect(key(page, 3)).toContainText(en('ui2.spotify.keyHere'));
    await key(page, 3).click();
    await expect(keysCard(page).locator('#sp2Hint')).toHaveText(en('ui2.spotify.alreadyOnKey', { n: 3, name: LR.friendlyName }));
    await expect(keysCard(page).locator('#sp2Save')).toBeDisabled();
    await expect.poll(() => mock.count('SaveSpotifyPreset')).toBe(0);
  });

  test('5. the keys follow the speaker picked in the sidebar', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    await playSpotify(page, LR.host);
    await tick(page);
    await openSpotify(page);
    await tick(page, 2_000);
    await expect(keysCard(page).locator('.sp2-key')).toHaveCount(6);
    await page.locator(`#ui2SpkLists .ui2-spk-pick[data-host="${BR.host}"]`).click();
    await tick(page);
    await expect(keysCard(page).locator('#sp2KeysTitle')).toHaveText(en('ui2.spotify.keysTitle', { name: BR.friendlyName }));
    await expect(keysCard(page)).toContainText(en('ui2.spotify.notPlaying', { name: BR.friendlyName }));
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

    test('6. every speaker with its login, by name, never by id', async ({ app, mock }) => {
      const { page } = app;
      await settle(page, 9_000);
      await openSpotify(page);
      await tick(page, 1_000);
      const acct = page.locator('#sp2Accounts');
      const row = (host) => acct.locator(`.sp2-acct[data-host="${host}"]`);
      await expect(row(LR.host)).toHaveAttribute('data-state', 'in');
      await expect(row(LR.host)).toContainText(en('ui2.spotify.acct.inAs', { account: 'Anna' }));
      await expect(row(LR.host)).toContainText(en('ui2.spotify.acct.premium'));
      await expect(row(LR.host)).toContainText(en('ui2.spotify.acct.others', { accounts: 'Ben' }));
      await expect(row(BR.host)).toHaveAttribute('data-state', 'none');
      await expect(row(BR.host)).toContainText(en('ui2.spotify.acct.none', { name: BR.friendlyName }));
      await expect(row(OFFICE.host)).toHaveAttribute('data-state', 'offline');
      await expect(row(HALL.host)).toHaveAttribute('data-state', 'unknown');
      // A Bose original has no STR login to list.
      await expect(acct.locator('.sp2-acct')).toHaveCount(4);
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
  });

  test('7. axe finds nothing in the cards while a key is chosen', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    await playSpotify(page, LR.host);
    await tick(page);
    await openSpotify(page);
    await tick(page, 2_000);
    await key(page, 5).click();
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

  test('10. a box-list refresh during the save is not a change of speaker', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 9_000);
    await playSpotify(page, LR.host);
    await tick(page);
    await openSpotify(page);
    await tick(page, 2_000);
    await key(page, 4).click();
    // The speaker's status read before the save and its Spotify read during
    // it both outlast the minute-long box-list refresh, which swaps in a fresh
    // record of the same speaker.
    await mock.set('Status', { delayMs: 65_000 });
    await mock.set('SpotifyNowPlaying', { value: { context: PLAYLIST, account: '', canRecall: true, product: 'premium' }, delayMs: 65_000 });
    await mock.resetCalls();
    await keysCard(page).locator('#sp2Save').click();
    await tick(page, 70_000);
    await expect.poll(() => mock.count('RefreshKnownBoxes')).toBeGreaterThan(0);
    // The Spotify read answers 65 s after the status read, so about 130 s in.
    await tick(page, 55_000);
    // A second at a time: the green result leaves a few seconds after it
    // came (#1587), so it is read while it is there.
    const saved = en('ui2.spotify.saved', { n: 4, name: LR.friendlyName, title: 'Discover Weekly' });
    await expect.poll(async () => {
      await tick(page, 1_000);
      return (await keysCard(page).locator('#sp2Result').textContent()) || '';
    }, { timeout: 30_000 }).toContain(saved);
    await expect(keysCard(page).locator('#sp2Result')).not.toContainText(en('ui2.spotify.speakerChanged', { name: LR.friendlyName }));
    await mock.expectCalled('SaveSpotifyPreset', { pred: (c) => c.args[0] === LR.host && c.args[2] === 4, times: 1 });
  });

  test('11. another speaker chosen during the save: nothing is saved on either', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 9_000);
    await playSpotify(page, LR.host);
    await tick(page);
    await openSpotify(page);
    await tick(page, 2_000);
    await key(page, 4).click();
    await mock.set('SpotifyNowPlaying', { value: { context: PLAYLIST, account: '', canRecall: true, product: 'premium' }, delayMs: 5_000 });
    await mock.resetCalls();
    await keysCard(page).locator('#sp2Save').click();
    await page.locator(`#ui2SpkLists .ui2-spk-pick[data-host="${BR.host}"]`).click();
    await tick(page, 12_000);
    expect(await mock.count('SaveSpotifyPreset')).toBe(0);
    // Back on the first speaker, its card says why nothing was saved.
    await mock.set('SpotifyNowPlaying', { value: { context: PLAYLIST, account: '', canRecall: true, product: 'premium' } });
    await page.locator(`#ui2SpkLists .ui2-spk-pick[data-host="${LR.host}"]`).click();
    await tick(page, 2_000);
    await expect(keysCard(page).locator('#sp2Result')).toContainText(en('ui2.spotify.speakerChanged', { name: LR.friendlyName }));
    expect(await mock.count('SaveSpotifyPreset')).toBe(0);
  });

  test('12. after a refusal the move onto the chosen key replaces the note in the card', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 9_000);
    await playSpotify(page, LR.host);
    await tick(page);
    await openSpotify(page);
    await tick(page, 2_000);
    await mock.set('SaveSpotifyPreset', { error: 'status 409: {"error":"already-on-slot","slot":2,"name":"Discover Weekly"}' });
    await key(page, 5).click();
    await keysCard(page).locator('#sp2Save').click();
    const result = keysCard(page).locator('#sp2Result');
    await expect(result).toContainText(en('preset.alreadyOnKeyNamed', { name: 'Discover Weekly', n: 2 }));
    await page.locator('#warnModal #warnConfirm').click();
    await mock.expectCalled('MovePreset', { pred: (c) => c.args[0] === LR.host && c.args[2] === 2 && c.args[3] === 5, times: 1 });
    await expect(result).toContainText(en('ui2.spotify.moved', { from: 2, n: 5, name: LR.friendlyName, title: 'Discover Weekly' }));
    await expect(result).not.toContainText(en('preset.alreadyOnKeyNamed', { name: 'Discover Weekly', n: 2 }));
  });

  test('13. a key pressed twice takes the playlist too, behind the 1× | 2× switch', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 9_000);
    await playSpotify(page, LR.host);
    await tick(page);
    await openSpotify(page);
    await tick(page, 2_000);
    const card = keysCard(page);
    // Living Room keeps the second row (#1110): the switch is there, on Once.
    const once = card.locator('#sp2RowTab1');
    const twice = card.locator('#sp2RowTab2');
    await expect(once).toHaveAttribute('aria-selected', 'true');
    await expect(twice).toHaveText(new RegExp(en('preset.row2.tabTwice')));
    await twice.click();
    await expect(twice).toHaveAttribute('aria-selected', 'true');
    await expect(twice).toBeFocused();
    await expect(card.locator('.sp2-key')).toHaveCount(6);
    await expect(card.locator('#sp2KeysGrid')).toHaveAttribute('aria-labelledby', 'sp2RowTab2');
    // Key 2 pressed twice is slot 8: it shows "8" with the quiet "(2 ×2)" beside it (#1077).
    const k8 = key(page, 8);
    await expect(k8.locator('.row2-hint')).toHaveText(en('preset.row2.hint', { n: 2 }));
    await expect(k8.locator('.sp2-key-n')).toHaveText('8' + en('preset.row2.hint', { n: 2 }));
    await k8.click();
    const n = en('preset.row2.num', { num: 8, n: 2 });
    await expect(card.locator('#sp2Save')).toHaveText(en('ui2.spotify.saveBtn', { n, name: LR.friendlyName }));
    await mock.resetCalls();
    await card.locator('#sp2Save').click();
    await mock.expectCalled('SaveSpotifyPreset', { pred: (c) => c.args[0] === LR.host && c.args[2] === 8 && c.args[4] === PLAYLIST, times: 1 });
    await tick(page, 2_000);
    await expect(card.locator('#sp2Result')).toContainText(en('ui2.spotify.saved', { n, name: LR.friendlyName, title: 'Discover Weekly' }));
    await expect(k8).toContainText(en('ui2.spotify.keyHere'));
    // The arrow keys move between the two rows like every other Once | Twice switch.
    await twice.focus();
    await page.keyboard.press('ArrowLeft');
    await expect(once).toHaveAttribute('aria-selected', 'true');
    await expect(key(page, 2)).toBeVisible();
  });

  test('14. the playlist already on a key pressed twice opens the Twice row', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    await page.evaluate(([h, uri]) => {
      window.__strMock.state.presets[h] = [{ slot: 11, name: 'Discover Weekly', type: 'spotify', uri, stream_url: '' }];
    }, [LR.host, PLAYLIST]);
    await playSpotify(page, LR.host);
    await tick(page);
    await openSpotify(page);
    await tick(page, 2_000);
    await expect(keysCard(page).locator('#sp2RowTab2')).toHaveAttribute('aria-selected', 'true');
    await key(page, 11).click();
    await expect(keysCard(page).locator('#sp2Hint')).toHaveText(en('ui2.spotify.alreadyOnKey', { n: en('preset.row2.num', { num: 11, n: 5 }), name: LR.friendlyName }));
  });

  test.describe('a speaker with one row of keys', () => {
    test.use({ scenario: { boxPatches: { livingRoom: { presetRows: '' } } } });

    test('15. shows its six keys without the switch', async ({ app }) => {
      const { page } = app;
      await settle(page, 9_000);
      await playSpotify(page, LR.host);
      await tick(page);
      await openSpotify(page);
      await tick(page, 2_000);
      await expect(keysCard(page).locator('.sp2-key')).toHaveCount(6);
      await expect(keysCard(page).locator('#sp2Rows')).toHaveCount(0);
      await expect(keysCard(page).locator('#sp2KeysGrid')).toHaveAttribute('aria-labelledby', 'sp2KeysLabel');
    });
  });

  test('8. the keys work from the keyboard', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    await playSpotify(page, LR.host);
    await tick(page);
    await openSpotify(page);
    await tick(page, 2_000);
    await key(page, 1).focus();
    await page.keyboard.press('Tab');
    await expect(key(page, 2)).toBeFocused();
    await page.keyboard.press('Space');
    await expect(key(page, 2)).toHaveAttribute('aria-pressed', 'true');
    // The repaint keeps the keyboard on the key that was pressed.
    await expect(key(page, 2)).toBeFocused();
    const box = await key(page, 2).boundingBox();
    expect(box.height).toBeGreaterThanOrEqual(40);
  });
});

test.describe('classic layout', () => {
  test('9. the Spotify view has no UI 2.0 cards', async ({ app }) => {
    const { page } = app;
    await page.locator('.tab-btn[data-view="spotify"]').click();
    await expect(page.locator('#view-spotify .spotify-page')).toBeVisible();
    await expect(page.locator('#sp2Root')).toHaveCount(0);
    await expect(page.locator('#spotifySyncBtn')).toBeVisible();
    // The keys pressed twice take a playlist too, named by the Twice tab (#1587).
    await expect(page.locator('#spotifyPresetsTwice')).toHaveText(en('spotify.presetsTwice', { twice: en('preset.row2.tabTwice') }));
  });
});
