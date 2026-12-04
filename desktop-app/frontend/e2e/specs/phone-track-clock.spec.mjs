// The phone remote's playing time (#2253). STR's own Spotify shows the
// engine's position in the song, its length, and follows a jump back made in
// the Spotify app; a phone over Bluetooth shows no time at all.
//
//   E2E_PORT=4187 npx playwright test specs/phone-track-clock.spec.mjs

import { test, expect } from '../fixtures.mjs';

const status = (source, location, name) =>
  '<?xml version="1.0" encoding="UTF-8"?>' +
  `<nowPlaying deviceID="A1B2C3D4E5F6" source="${source}">` +
  `<ContentItem source="${source}" location="${location}" isPresetable="false">` +
  `<itemName>${name}</itemName></ContentItem>` +
  `<track>${name}</track>` +
  '<playStatus>PLAY_STATE</playStatus></nowPlaying>';

const STATUS_SPOTIFY = status('UPNP', 'http://192.0.2.1:8888/spotify/stream.ogg', 'Song A');
const STATUS_BLUETOOTH = status('BLUETOOTH', '', 'Phone');

const position = (body) => ({ '/api/position': { body } });
const count = (handler, path) => handler.calls.filter((c) => new URL(c.url).pathname === path).length;

test.use({ headless: true });

// boot reloads the page under a fake clock and waits for its first position read.
async function boot(page, handler) {
  await page.clock.install();
  await page.reload();
  await expect.poll(() => count(handler, '/api/position')).toBeGreaterThan(0);
}

// tick moves the page clock to the next 5 s status tick and waits until that
// tick has read the position.
async function tick(page, handler) {
  const before = count(handler, '/api/position');
  await page.clock.fastForward(5000);
  await expect.poll(() => count(handler, '/api/position')).toBeGreaterThan(before);
}

test.describe('Bluetooth', () => {
  test.use({
    phoneOverrides: {
      '/api/status': { body: STATUS_BLUETOOTH, contentType: 'application/xml' },
      ...position({ ok: false, positionSec: 0, durationSec: 0, seekable: false, clock: 'none' }),
    },
  });

  test('shows no time', async ({ phone }) => {
    const { page, handler } = phone;
    await boot(page, handler);
    await tick(page, handler);
    await tick(page, handler);
    await expect(page.locator('#trackProg')).toBeHidden();
  });
});

test.describe("STR's Spotify", () => {
  const SPOTIFY = { '/api/status': { body: STATUS_SPOTIFY, contentType: 'application/xml' } };
  test.use({ phoneOverrides: { ...SPOTIFY, ...position({ ok: true, positionSec: 85, durationSec: 236, seekable: false, clock: 'spotify' }) } });

  test('shows the position in the song and follows a jump back', async ({ phone }) => {
    const { page, handler } = phone;
    await boot(page, handler);
    await expect(page.locator('#trackProg')).toBeVisible();
    await expect(page.locator('#trackTot')).toHaveText('3:56');
    await expect(page.locator('#trackEl')).toHaveText(/^1:(2[5-9]|3\d)$/);
    // Read-only: a jump is the Spotify app's, not the bar's.
    await expect(page.locator('#trackBar')).not.toHaveAttribute('role', 'slider');

    // A jump back to 0:30 in the Spotify app.
    handler.options.overrides = { ...SPOTIFY, ...position({ ok: true, positionSec: 30, durationSec: 236, seekable: false, clock: 'spotify' }) };
    await tick(page, handler);
    await expect(page.locator('#trackEl')).toHaveText(/^0:3\d$/);
  });
});
