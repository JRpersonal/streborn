// desktop-spotify-links: from the now-playing bar to Spotify. A click on the
// album cover opens the album's page, one on the playlist in the line the
// playlist's (Jens, 2026-12-27), and the bar is no taller for it.
//
//   E2E_PORT=4621 npx playwright test specs/desktop-spotify-links.spec.mjs
//   E2E_SHOTS=<dir> also saves the window.

import { test, expect } from '../fixtures.mjs';
import { settle, runFor } from '../helpers/clock.mjs';
import { en } from '../helpers/i18n.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';

const LR = ROSTER.livingRoom;
const SHOTS = process.env.E2E_SHOTS || '';
const LIST = 'spotify:playlist:37i9dQZF1DXcBWIGoYBM5M';
const ALBUM = 'spotify:album:1a2b3c4d5e6f7g8h9i0jKL';
const TRACK = 'spotify:track:0a1b2c3d4e5f6g7h8i9jKL';
const web = (uri) => `https://open.spotify.com/${uri.split(':').slice(1).join('/')}`;
const SVG = '<svg xmlns="http://www.w3.org/2000/svg" width="300" height="300"><rect width="300" height="300" fill="#b03060"/><circle cx="150" cy="150" r="90" fill="#f0c040"/></svg>';
const now = (more = {}) => ({
  bitrate: 320, track: 'Purpose', artist: 'Example Band', cover: 'https://img.example.com/cover.svg', context: LIST, account: 'anna', canRecall: true,
  premiumRequired: false, audioKeyRefused: false, product: 'premium', ...more,
});

// playEngine: the speaker plays the engine's stream, as it does for (STR), and
// the app has read it. On the page clock: a quick machine reads the speaker
// before this sets what plays, and the next read is a poll away.
async function playEngine(page, name = 'Evening Mix') {
  await settle(page, 9_000);
  await page.route('https://img.example.com/**', (r) => r.fulfill({ contentType: 'image/svg+xml', body: SVG }));
  await page.evaluate(([h, n]) => {
    window.__strMock.state.playing[h] = 'PLAY_STATE';
    window.__strMock.state.item[h] = { source: 'UPNP', location: 'http://127.0.0.1:8888/spotify/stream', name: n, art: '' };
  }, [LR.host, name]);
  await runFor(page, 16_000);
}
async function answer(page, mock, more) {
  await mock.set('SpotifyNowPlaying', { value: now(more) });
  await runFor(page, 16_000);
}
const opened = async (mock) => (await mock.calls('runtime.BrowserOpenURL')).map((c) => c.args[0]);

for (const ui2 of [true, false]) {
  test.describe(`Spotify links in the now-playing bar, ${ui2 ? 'UI 2.0' : 'classic'}`, () => {
    test.use({ ui2, fakeClock: true, scenario: { bindings: { SpotifyNowPlaying: { value: now({ trackUri: TRACK, albumUri: ALBUM }) } } } });

    test('1. the cover opens the album, the name in the line the playlist, with mouse and keyboard', async ({ app, mock }) => {
      const { page } = app;
      const barHeight = () => page.locator('.status-bar').first().evaluate((el) => el.getBoundingClientRect().height);
      await playEngine(page);
      const cover = page.locator('#nowCover');
      const link = page.locator('#statusMain .now-link');
      await expect(link).toHaveText('"Evening Mix"');
      await expect(cover).toBeVisible();
      await expect(page.getByRole('link', { name: en('status.openAlbum') })).toHaveCount(1);
      await expect(cover).toHaveCSS('cursor', 'pointer');
      await link.click();
      await expect.poll(() => opened(mock)).toEqual([web(LIST)]);
      await cover.click();
      await expect.poll(() => opened(mock)).toEqual([web(LIST), web(ALBUM)]);
      await cover.focus();
      await page.keyboard.press('Enter');
      await link.focus();
      await page.keyboard.press('Enter');
      await expect.poll(() => opened(mock)).toEqual([web(LIST), web(ALBUM), web(ALBUM), web(LIST)]);
      // As tall to the pointer as every target, in a bar that did not grow.
      expect((await link.boundingBox()).height).toBeGreaterThanOrEqual(40);
      const linked = await barHeight();
      // Nothing above the bar is under it.
      const [l, bar] = [await link.boundingBox(), await page.locator(ui2 ? '#ui2Player' : '.status-bar').first().boundingBox()];
      expect(l.y).toBeGreaterThanOrEqual(bar.y - (ui2 ? 0 : 4));
      if (SHOTS && ui2) await page.screenshot({ path: `${SHOTS}/bar-link-en.png`, animations: 'disabled' });
      await page.addStyleTag({ content: '.now:has(.now-link) { padding-block: 0 !important; margin-block: 0 !important; } .now-link { padding-block: 0 !important; }' });
      expect(Math.abs(linked - await barHeight())).toBeLessThanOrEqual(1);
    });

    test('2. an older agent without the album: the cover goes to the album played, else nowhere', async ({ app, mock }) => {
      const { page } = app;
      await mock.set('SpotifyNowPlaying', { value: now() });
      await playEngine(page);
      const cover = page.locator('#nowCover');
      await expect(page.locator('#statusMain .now-link')).toBeVisible();
      await expect(cover).not.toHaveClass(/is-link/);
      await expect(cover).not.toHaveAttribute('tabindex', '0');
      await answer(page, mock, { context: ALBUM });
      await expect(cover).toHaveClass(/is-link/);
      // The liked songs of an account have no page to open.
      await answer(page, mock, { context: 'spotify:user:someone:collection' });
      await expect(cover).not.toHaveClass(/is-link/);
      await expect(page.locator('#statusMain .now-link')).toHaveCount(0);
    });

    // "Spotify" is what the speaker says while no name is known (#1077).
    test('2b. "Spotify" is never shown as the name of a playlist', async ({ app }) => {
      const { page } = app;
      await playEngine(page, 'Spotify');
      await expect(page.locator('#statusMain')).toContainText('Example Band - Purpose');
      await expect(page.locator('#statusMain')).not.toContainText('"Spotify"');
      await expect(page.locator('#statusMain .now-link')).toHaveCount(0);
    });
  });
}

test.describe('Spotify links in the player of a small window', () => {
  test.use({ ui2: true, fakeClock: true, viewport: { width: 1000, height: 640 }, scenario: { bindings: { SpotifyNowPlaying: { value: now({ trackUri: TRACK, albumUri: ALBUM }) } } } });

  test('3. the link leaves the button under it alone', async ({ app }) => {
    const { page } = app;
    await playEngine(page);
    const link = page.locator('#statusMain .now-link');
    await expect(link).toBeVisible();
    // Every button of the player answers at its own middle.
    const covered = await page.evaluate(() => [...document.querySelectorAll('#ui2Player button, #ui2Player [role="link"]')].filter((el) => {
      if (!el.checkVisibility()) return false;
      const r = el.getBoundingClientRect();
      if (!r.width) return false;
      const hit = document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2);
      return !!hit && !el.contains(hit) && !hit.contains(el);
    }).map((el) => { const r = el.getBoundingClientRect(); return [el.id || el.className, r.x, r.y, r.width, r.height, document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2).outerHTML.slice(0, 160)].join(' '); }));
    expect(covered).toEqual([]);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
  });
});
