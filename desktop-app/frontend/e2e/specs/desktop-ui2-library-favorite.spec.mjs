// desktop-ui2-library-favorite: a music-library playlist starred from
// Recently played, played from the UI 2.0 Favorites list (discussion #2332).
//
// The preview's Favorites row played it as a radio station: the first track
// only, filed under Radio, and its details read "NOT reachable at the last
// check". It now plays the library way (the whole folder as a queue) and its
// details say what it is. A favourite that names another speaker's key starts
// the folder that key was saved from.
//
//   E2E_PORT=4193 npx playwright test specs/desktop-ui2-library-favorite.spec.mjs

import { test, expect } from '../fixtures.mjs';

const FIRST_TRACK = 'http://192.0.2.92:9790/minimserver/*/Music/Rush/03*20Manhattan*20Project.m4a';
const RUSH = {
  stationuuid: 'queue:slot:2:9c1e22aa', name: 'Rush favorites', url: FIRST_TRACK, url_resolved: FIRST_TRACK,
  source: 'upnp', mime: 'audio/mp4', starredAt: 1,
};
const SEED = { extraStorage: { 'str.favStations': JSON.stringify([RUSH]) } };
const RUSH_KEY = {
  slot: 2, type: 'queue', name: 'Rush favorites', items: [{ url: FIRST_TRACK, title: 'Manhattan Project' }],
  folder: { server_udn: 'uuid:minim-0001', container_id: '0$=Playlist$12' },
};
const KEY_REFUSAL = 'the key no longer holds this folder';

const openFavorites = async (page) => {
  await page.locator('#favModeBtn').click();
  const row = page.locator('#searchResults .ui2-st').filter({ hasText: 'Rush favorites' });
  await expect(row).toBeVisible();
  return row;
};

test.describe('UI 2.0, a library playlist in Favorites', () => {
  test.use({
    ui2: true,
    scenario: {
      seed: SEED,
      presets: { bedroom: [RUSH_KEY] },
      bindings: { ReplayFolderCard: { sequence: [{ error: KEY_REFUSAL }, { value: null }] } },
    },
  });

  test('its details say what it is, with no directory check', async ({ app }) => {
    const { page } = app;
    const row = await openFavorites(page);
    await expect(row.locator('.ui2-st-genre')).toHaveText('Library');
    await row.locator('[data-act="details"]').click();
    const details = row.locator('.ui2-st-details');
    await expect(details).toBeVisible();
    await expect(details).toContainText('Plays');
    await expect(details).toContainText('All tracks of this playlist or folder');
    await expect(details).toContainText('First track');
    await expect(details).not.toContainText('reachable');
    await expect(details).not.toContainText('Bitrate');
  });

  test('plays as the whole folder, from the folder another speaker\'s key was saved from', async ({ app, mock }) => {
    const { page } = app;
    const row = await openFavorites(page);
    await mock.resetCalls();
    await row.locator('[data-act="play"]').click();
    await mock.expectCalled('ReplayFolderCard', { times: 2 });
    const calls = await mock.calls('ReplayFolderCard');
    expect(calls[0].args[2]).toBe('queue:slot:2:9c1e22aa');
    expect(calls[1].args[2]).toBe('queue:uuid:minim-0001:0$=Playlist$12');
    expect(calls[1].args[3]).toBe('Rush favorites');
    // Never the radio way: no single stream URL sent to the speaker.
    expect(await mock.count('PlayURL')).toBe(0);
    await expect(row.locator('.ui2-st-status')).not.toHaveClass(/is-error/);
  });
});

test.describe('UI 2.0, a library playlist whose key holds something else everywhere', () => {
  test.use({
    ui2: true,
    scenario: { seed: SEED, bindings: { ReplayFolderCard: { error: KEY_REFUSAL } } },
  });

  test('says why it did not play and what to do, and does not fall back to one track', async ({ app, mock }) => {
    const { page } = app;
    const row = await openFavorites(page);
    await mock.resetCalls();
    await row.locator('[data-act="play"]').click();
    const status = row.locator('.ui2-st-status');
    await expect(status).toHaveClass(/is-error/);
    await expect(status).toContainText('holds something else on this speaker now');
    expect(await mock.count('PlayURL')).toBe(0);
  });
});
