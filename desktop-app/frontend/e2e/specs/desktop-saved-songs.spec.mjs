// The saved songs (#2686): a second tab inside Recently played, the 👍 next to
// each radio and library song there and in the player, the how-to with the
// drawing of the remote, removing with Undo, and the Spotify playlist export.
//
//   E2E_PORT=4188 npx playwright test specs/desktop-saved-songs.spec.mjs
//   E2E_SHOTS=<dir> adds pictures of the empty tab, the list and the 👍 rows.

import { test, expect } from '../fixtures.mjs';
import { en } from '../helpers/i18n.mjs';

const SHOTS = process.env.E2E_SHOTS;

const radio = (ts, key, name, track) => ({ ts, source: 'radio', cardKey: key, cardName: name, cardArt: '', cardURL: `http://example.com/${key}`, track });
const RING = [
  radio('2026-12-20T16:00:00Z', 'jazz', 'Jazz Example', 'Miles Davis - So What'),
  radio('2026-12-20T16:04:00Z', 'jazz', 'Jazz Example', 'John Coltrane - Naima'),
  radio('2026-12-20T17:40:00Z', 'rock', 'Rock Example', 'Dire Straits - Sultans of Swing'),
  { ts: '2026-12-20T18:10:00Z', source: 'spotify', cardKey: 'spotify:playlist:example', cardName: 'Oldies Mix', cardArt: '', cardURL: 'spotify:playlist:example', track: 'ABBA - Dancing Queen' },
];
const now = Date.now();
const SONGS = [
  { id: 's1', artist: 'Dire Straits', title: 'Sultans of Swing', station: 'Rock Example', source: 'radio', ts: now - 60_000, speaker: 'Living Room' },
  { id: 's2', artist: 'ABBA', title: 'Waterloo', station: 'Oldies Example', source: 'radio', ts: now - 3_600_000, speaker: 'Kitchen' },
  { id: 's3', artist: 'Nina Simone', title: 'Feeling Good', album: 'I Put a Spell on You', station: 'Jazz folder', source: 'library', url: 'http://192.0.2.5:9000/music/feeling-good.flac', mime: 'audio/flac', durationSec: 177, ts: now - 7_200_000, speaker: 'Living Room' },
];

const nav = (page, view) => page.locator(`#ui2Tabs .ui2-nav-item[data-view="${view}"]`);

async function openSaved(page) {
  await nav(page, 'recent').click();
  await expect(page.locator('#ui2MainInner > #view-recent')).toBeVisible();
  await page.locator('#recentTabSaved').click();
  await expect(page.locator('#savedSongsPane')).toBeVisible();
}

for (const theme of ['dark', 'light']) {
  test.describe(`UI 2.0, empty list, ${theme}`, () => {
    test.use({ ui2: true, theme, scenario: { bindings: { RecentPlayed: { value: RING } } } });

    test('explains how the remote fills it, with the drawing', async ({ app }) => {
      const { page } = app;
      await openSaved(page);
      const pane = page.locator('#savedSongsPane');
      await expect(pane.locator('.ss-empty-title')).toHaveText(en('savedSongs.emptyTitle'));
      await expect(pane.locator('.ss-howto--empty')).toContainText(en('savedSongs.howto'));
      await expect(pane.locator('.ss-howto--empty')).toContainText(en('savedSongs.howtoOld'));
      const art = pane.locator('svg.ss-remote-art');
      await expect(art).toHaveAttribute('role', 'img');
      await expect(art).toHaveAttribute('aria-label', en('savedSongs.remoteAlt'));
      const box = await art.boundingBox();
      expect(box.height).toBeGreaterThanOrEqual(64);
      expect(box.height).toBeLessThanOrEqual(96);
      if (SHOTS) await page.locator('#view-recent').screenshot({ path: `${SHOTS}/ui2-saved-songs-empty-${theme}.png` });
    });
  });
}

test.describe('UI 2.0, a list with songs', () => {
  test.use({ ui2: true, scenario: { savedSongs: SONGS, bindings: { RecentPlayed: { value: RING } } } });

  test('lists the songs with their actions and keeps the how-to one click away', async ({ app }) => {
    const { page } = app;
    await openSaved(page);
    const rows = page.locator('#ssList .ss-row');
    await expect(rows).toHaveCount(3);
    await expect(rows.first()).toContainText('Dire Straits');
    await expect(rows.first()).toContainText('Sultans of Swing');
    // Only the library song can play again.
    await expect(rows.nth(2).locator('button[data-act="play"]')).toBeVisible();
    await expect(rows.first().locator('button[data-act="play"]')).toHaveCount(0);
    const howto = page.locator('#savedSongsPane details.ss-howto');
    await expect(howto.locator('summary')).toHaveText(en('savedSongs.howtoTitle'));
    await howto.locator('summary').click();
    await expect(howto.locator('svg.ss-remote-art')).toBeVisible();
    if (SHOTS) await page.locator('#view-recent').screenshot({ path: `${SHOTS}/ui2-saved-songs-list.png` });
  });

  test('removes a song at once and Undo brings it back', async ({ app, mock }) => {
    const { page } = app;
    await openSaved(page);
    const row = page.locator('#ssList .ss-row').filter({ hasText: 'Waterloo' });
    await row.locator('button[data-act="remove"]').click();
    await expect(page.locator('#ssList .ss-row').filter({ hasText: 'Waterloo' })).toHaveCount(0);
    await expect(page.locator('#ssStatus')).toContainText('Removed: ABBA - Waterloo');
    await expect.poll(async () => (await mock.calls('DeleteSavedSong')).map((c) => c.args[2])).toContain('s2');
    await page.locator('#ssUndo').click();
    await expect.poll(async () => (await mock.calls('SaveSong')).length).toBe(1);
    await expect(page.locator('#ssList .ss-row').filter({ hasText: 'Waterloo' })).toHaveCount(1);
  });

  test('makes a Spotify playlist: copies the lines and opens the paste site', async ({ app, mock }) => {
    const { page } = app;
    await openSaved(page);
    await page.locator('#ssPlaylist').click();
    await expect.poll(async () => (await mock.calls('runtime.ClipboardSetText')).map((c) => c.args[0]))
      .toContain('Nina Simone - Feeling Good\nABBA - Waterloo\nDire Straits - Sultans of Swing');
    await expect.poll(async () => (await mock.calls('runtime.BrowserOpenURL')).map((c) => c.args[0]))
      .toContain('https://www.tunemymusic.com/transfer/freetext-to-spotify');
    await expect(page.locator('#ssStatus')).toContainText('3 songs copied.');
    if (SHOTS) await page.locator('#view-recent').screenshot({ path: `${SHOTS}/ui2-saved-songs-playlist-hint.png` });
    // Ticked songs only.
    await page.locator('#ssList .ss-row').filter({ hasText: 'Waterloo' }).locator('input.ss-pick').check();
    await expect(page.locator('#ssPlaylist')).toHaveText('Spotify playlist from 1 selected via TuneMyMusic');
    await expect(page.locator('#ssPlaylistAlt')).toHaveText('Spotify playlist from 1 selected via Spotlistr');
  });

  test('Delete all asks first', async ({ app, mock }) => {
    const { page } = app;
    await openSaved(page);
    await page.locator('#ssClear').click();
    await expect(page.getByText(en('savedSongs.deleteAllTitle'))).toBeVisible();
    await page.keyboard.press('Escape');
    expect((await mock.calls('ClearSavedSongs')).length).toBe(0);
  });

  test('the 👍 in Recently played shows what is saved and toggles it', async ({ app, mock }) => {
    const { page } = app;
    await nav(page, 'recent').click();
    await expect(page.locator('#recentTabRecent')).toHaveAttribute('aria-selected', 'true');
    const thumbs = page.locator('#recentList button.rc-thumb');
    await expect(thumbs.first()).toBeVisible();
    await expect(thumbs.first()).toHaveAttribute('aria-label', en('savedSongs.save'));
    const sultans = page.locator('#recentList .rc-track').filter({ hasText: 'Sultans of Swing' }).locator('button.rc-thumb');
    await expect(sultans).toHaveAttribute('aria-pressed', 'true');
    const naima = page.locator('#recentList .rc-track').filter({ hasText: 'Naima' }).locator('button.rc-thumb');
    await expect(naima).toHaveAttribute('aria-pressed', 'false');
    await naima.click();
    await expect(naima).toHaveAttribute('aria-pressed', 'true');
    const [save] = await mock.calls('SaveSong');
    expect(JSON.parse(save.args[2])).toMatchObject({ artist: 'John Coltrane', title: 'Naima', station: 'Jazz Example', source: 'radio' });
    if (SHOTS) await page.locator('#view-recent').screenshot({ path: `${SHOTS}/ui2-saved-songs-thumbs.png` });
    // A Spotify song has its 👍 and its search on Spotify too (Jens, 2026-12-21).
    const queen = page.locator('#recentList .rc-track').filter({ hasText: 'Dancing Queen' });
    await queen.locator('button.rc-spsearch').click();
    await expect.poll(async () => (await mock.calls('runtime.BrowserOpenURL')).map((c) => c.args[0]))
      .toContain('https://open.spotify.com/search/ABBA%20Dancing%20Queen');
    await queen.locator('button.rc-thumb').click();
    await expect(queen.locator('button.rc-thumb')).toHaveAttribute('aria-pressed', 'true');
    await expect.poll(async () => (await mock.calls('SaveSong')).map((c) => JSON.parse(c.args[2]).source)).toContain('spotify');
    await sultans.click();
    await expect(sultans).toHaveAttribute('aria-pressed', 'false');
    await expect.poll(async () => (await mock.calls('DeleteSavedSong')).map((c) => c.args[2])).toContain('s1');
  });
});

test.describe('classic layout', () => {
  test.use({ ui2: false, scenario: { savedSongs: SONGS, bindings: { RecentPlayed: { value: RING } } } });

  test('has the same two tabs and the list', async ({ app }) => {
    const { page } = app;
    await page.locator('[data-view="recent"]').first().click();
    await page.locator('#recentTabSaved').click();
    await expect(page.locator('#ssList .ss-row')).toHaveCount(3);
    await expect(page.locator('#savedSongsPane details.ss-howto summary')).toHaveText(en('savedSongs.howtoTitle'));
  });
});
