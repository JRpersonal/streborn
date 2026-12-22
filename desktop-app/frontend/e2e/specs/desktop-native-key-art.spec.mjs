// A Deezer key (a native-service key, type "native") that is playing shows
// one steady picture. It used to flicker without end (user mail 2026-12-22,
// a Deezer playlist on key 1 of an ST10): the key had no art of its own, so
// the grid took the playing track's cover for it and tried to save that on
// the key; the save refuses a native key (SetPreset is radio-only and would
// flatten it), re-read the presets, got the key back without art and redrew
// the grid, which adopted the cover again, and so on. Every round rebuilt the
// tile's <img>, which starts on the letter tile and only then turns into the
// cover, so the key blinked between the two as fast as the reads came back.
//
// Also pinned: a redraw that changes nothing about a tile's picture keeps the
// same <img> element, so even a legitimate redraw cannot blink the logo.
//
//   E2E_PORT=4187 npx playwright test specs/desktop-native-key-art.spec.mjs

import { test, expect } from '../fixtures.mjs';
import { DEMO } from '../../testkit/demo-data.mjs';
import { onHost } from '../helpers/mockclient.mjs';
import { settle, runFor } from '../helpers/clock.mjs';

const CUR = 'demobox.local';

const svg = (fill) => 'data:image/svg+xml;charset=utf-8,' + encodeURIComponent(
  `<svg xmlns="http://www.w3.org/2000/svg" width="120" height="120"><rect width="120" height="120" fill="${fill}"/></svg>`);

const TRACK_A = 'https://cdn.example/track-a.jpg';
const TRACK_B = 'https://cdn.example/track-b.jpg';
const PLAYLIST_COVER = 'https://cdn.example/playlist-cover.jpg';
const RADIO_LOGO = 'https://logo.example/radio.png';
const PICTURES = {
  [TRACK_A]: svg('#c33'),
  [TRACK_B]: svg('#3c3'),
  [PLAYLIST_COVER]: svg('#33c'),
  [RADIO_LOGO]: svg('#cc3'),
};
const byHost = Object.fromEntries(Object.entries(PICTURES).map(([k, v]) => [k, { value: v }]));

const LOCATION = 'playlist:1234567';
const deezerKey = (art) => ({
  slot: 1, type: 'native', name: 'Christmas Top 100', stream_url: '', source: 'Deezer',
  ...(art ? { art } : {}),
  native: { source: 'DEEZER', location: LOCATION, type: 'playlist', sourceAccount: 'user@example.com' },
});
const RADIO = { slot: 2, type: 'radio', name: 'Radio Two', stream_url: 'http://radio.example/two', art: RADIO_LOGO };

// What the speaker reports while its own Deezer client plays the playlist:
// the ContentItem the key stores, and the RUNNING track's cover as <art>.
const deezerStatus = (art, playState = 'PLAY_STATE') => ({ value: '<?xml version="1.0" encoding="UTF-8"?>'
  + `<nowPlaying deviceID="${DEMO.box.deviceID}" source="DEEZER">`
  + `<ContentItem source="DEEZER" type="playlist" location="${LOCATION}" sourceAccount="user@example.com" isPresetable="true">`
  + '<itemName>Christmas Top 100</itemName></ContentItem>'
  + '<track>A Song</track><artist>An Artist</artist><album>An Album</album>'
  + `<art artImageStatus="IMAGE_PRESENT">${art}</art><playStatus>${playState}</playStatus></nowPlaying>` });

// Track A through start-up and the first polls the test watches, then a pause
// (a play-state change redraws the grid), then track B for the rest of the
// run. Before the fix the redraw after the pause started the endless
// adopt-and-reread round, which never handed control back to the page.
const STATUS = { byHost: { [CUR]: { sequence: [
  ...Array(6).fill(deezerStatus(TRACK_A)), deezerStatus(TRACK_A, 'PAUSE_STATE'), deezerStatus(TRACK_B),
] } } };

// markLogos tags every key picture element, so a rebuilt <img> shows up as one
// without the tag.
const markLogos = (page) => page.locator('#presets .preset-logo').evaluateAll((imgs) => {
  for (const img of imgs) img.__kept = true;
});
const keyLogo = (page, slot) => page.locator(`#presets .preset[data-slot="${slot}"] .preset-logo`);
const kept = (page, slot) => keyLogo(page, slot).evaluate((img) => img.__kept === true);

for (const ui2 of [false, true]) {
  test.describe(ui2 ? 'UI 2.0' : 'classic layout', () => {
    test.describe('a Deezer key without a picture of its own', () => {
      test.use({
        ui2, fakeClock: true,
        scenario: { presets: { livingRoom: [deezerKey(''), RADIO] }, bindings: { Status: STATUS, ResolveStationLogo: { byHost } } },
      });

      test('stays on one picture while its playlist plays, and is never rewritten', async ({ app, mock }) => {
        const { page } = app;
        await settle(page, 6_000);
        await expect(page.locator('#presets .preset[data-slot="1"]')).toHaveClass(/playing/);
        await expect(keyLogo(page, 2)).toHaveAttribute('src', PICTURES[RADIO_LOGO]);
        const src = await keyLogo(page, 1).getAttribute('src');
        // The running track's cover is not the key's picture: the key holds the
        // playlist, and a track cover changes with every song.
        expect(src).not.toBe(PICTURES[TRACK_A]);
        await markLogos(page);
        await mock.resetCalls();
        // Several status polls (5 s while playing), across a pause and a track change.
        await runFor(page, 30_000);
        await expect(page.locator('#presets .preset[data-slot="1"]')).toHaveClass(/playing/);
        expect(await keyLogo(page, 1).getAttribute('src')).toBe(src);
        expect(await kept(page, 1)).toBe(true);
        expect(await kept(page, 2)).toBe(true);
        // No save attempt on the native key, and no read-redraw loop behind it.
        expect(await mock.count('SetPreset')).toBe(0);
        expect(await mock.count('GetPresets', onHost(CUR))).toBeLessThanOrEqual(3);
      });
    });

    test.describe('a Deezer key with its playlist cover saved', () => {
      test.use({
        ui2, fakeClock: true,
        scenario: { presets: { livingRoom: [deezerKey(PLAYLIST_COVER), RADIO] }, bindings: { Status: STATUS, ResolveStationLogo: { byHost } } },
      });

      test('shows the saved cover, not the running track, the whole time', async ({ app, mock }) => {
        const { page } = app;
        await settle(page, 6_000);
        await expect(keyLogo(page, 1)).toHaveAttribute('src', PICTURES[PLAYLIST_COVER]);
        await markLogos(page);
        await mock.resetCalls();
        await runFor(page, 30_000);
        expect(await keyLogo(page, 1).getAttribute('src')).toBe(PICTURES[PLAYLIST_COVER]);
        expect(await kept(page, 1)).toBe(true);
        expect(await mock.count('SetPreset')).toBe(0);
      });
    });
  });
}
