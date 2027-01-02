// The speaker's own Pandora on the now-playing line (discussion #3067): the
// song first, then artist and album, then the station and "via Pandora" muted.
//
//   E2E_PORT=4195 npx playwright test -c playwright.config.mjs specs/desktop-pandora-song.spec.mjs
//   E2E_SHOTS=<dir> adds pictures of the whole window at three widths.

import { test, expect } from '../fixtures.mjs';
import { statusXml, ROSTER } from '../../testkit/demo-data.mjs';
import { settle, runFor } from '../helpers/clock.mjs';
import { PANDORA_READY } from '../helpers/nowplaying.mjs';

const SHOTS = process.env.E2E_SHOTS || '';
const STATION = 'Rachmaninoff: Rhapsody On A Theme Of Paganini Radio';
const TRACK = 'Suite Bergamasque, For Piano, L. 75';
const pandora = (song, station = STATION) => statusXml({ deviceID: ROSTER.livingRoom.deviceID, source: 'PANDORA', playState: 'PLAY_STATE', itemName: station, location: '100' })
  .replace('<playStatus>', `${song}<stationName>${station}</stationName><playStatus>`);
const SONG = `<track>${TRACK}</track><artist>Claude Debussy</artist><album>Moura Lympany, Piano Favorites</album>`;

for (const ui2 of [false, true]) {
  test.describe(ui2 ? 'UI 2.0' : 'classic', () => {
    test.use({ ui2, fakeClock: true, appLocale: 'en', scenario: { bindings: PANDORA_READY } });

    test('the Pandora song leads, the station and the service stand muted behind it', async ({ app }) => {
      const { page } = app;
      await settle(page, 9_000);
      const play = async (xml) => {
        await page.evaluate((v) => {
          window.__strMock.set('Status', { value: v });
          window.__strMock.set('TrackPosition', { value: { positionSec: 34, durationSec: 301, seekable: false, clock: 'upnp' } });
        }, xml);
        await runFor(page, 33_000);
      };
      await play(pandora(SONG));
      if (SHOTS) {
        for (const width of [1000, 1240, 1800]) {
          await page.setViewportSize({ width, height: 800 });
          await runFor(page, 200);
          await page.screenshot({ path: `${SHOTS}/desktop-${ui2 ? 'ui2' : 'ui1'}-${width}.png`, fullPage: true });
        }
      }
      const now = page.locator('#statusMain .now');
      const from = now.locator('.now-from');
      await expect(now).toHaveAttribute('title', `${TRACK} · Claude Debussy · Moura Lympany, Piano Favorites · ${STATION} · via Pandora`);
      await expect(from).toHaveText(`${STATION} · via Pandora`);
      const color = (l) => l.evaluate((e) => getComputedStyle(e).color);
      expect(await color(from)).not.toBe(await color(now));

      // Shuffle is a play mode, not a station (discussion #2374).
      await play(pandora(SONG, 'Shuffle'));
      await expect(from).toHaveText('via Pandora');

      // Markup in a name stays text.
      await play(pandora('<track>&lt;img src=x&gt; &amp; Co</track><artist></artist><album></album>', '&lt;b&gt;Bold&lt;/b&gt; Radio'));
      await expect(now).toHaveAttribute('title', '<img src=x> & Co · <b>Bold</b> Radio · via Pandora');
      await expect(now.locator('img, b')).toHaveCount(0);

      // No song yet: the station stays the title.
      await play(pandora(''));
      await expect(now).toHaveAttribute('title', STATION);
      await expect(from).toHaveCount(0);
    });
  });
}

// A station started from the favourites while Pandora plays: the old song must
// not stand in front of it until the next status answer.
test.describe('radio started over Pandora', () => {
  const FAVS = [{ stationuuid: 'u-1', name: 'First Radio', url: 'http://example.com/first', url_resolved: 'http://example.com/first', bitrate: 128, starredAt: 1 }];
  const KEYS = [{ slot: 1, name: STATION, type: 'native', stream_url: '', source: 'Pandora', native: { source: 'PANDORA', location: '100', type: 'stationurl' } }];
  test.use({
    ui2: false, fakeClock: true, appLocale: 'en',
    scenario: {
      presets: { livingRoom: KEYS },
      seed: { extraStorage: { 'str.favStations': JSON.stringify(FAVS) } },
      bindings: { ...PANDORA_READY, Status: { value: pandora(SONG) } },
    },
  });

  test('the line drops the Pandora song at once', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    await runFor(page, 33_000);
    const now = page.locator('#statusMain .now');
    await expect(now).toContainText(TRACK);
    await page.locator('#favModeBtn').click();
    await runFor(page, 300);
    await page.locator('#searchResults .play-now').first().click();
    await runFor(page, 1);
    await expect(now).toContainText('First Radio');
    await expect(now).not.toContainText(TRACK);
    await expect(now).not.toContainText('via Pandora');
  });
});
