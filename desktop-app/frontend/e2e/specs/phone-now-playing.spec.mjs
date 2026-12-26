// Now playing on the phone remote (discussion #2796): the cover of the running
// song for Spotify and the music library.
//
//   E2E_PORT=4197 npx playwright test specs/phone-now-playing.spec.mjs
//   E2E_SHOTS=<dir> adds pictures of the card in light and dark.

import { test, expect } from '../fixtures.mjs';
import { PHONE } from '../../testkit/demo-data.mjs';

const SHOTS = process.env.E2E_SHOTS;
const art = (k) => `${PHONE.ART_HOST}/${k}.svg`;
const cover = (page) => page.locator('#nowArt img');
const status = (source, location, inner = '', state = 'PLAY_STATE', name = 'Evening list') =>
  '<?xml version="1.0" encoding="UTF-8"?>' +
  `<nowPlaying deviceID="A1B2C3D4E5F6" source="${source}">` +
  `<ContentItem source="${source}" location="${location}" isPresetable="true"><itemName>${name}</itemName></ContentItem>` +
  `${inner}<playStatus>${state}</playStatus></nowPlaying>`;
async function play(phone, overrides) {
  phone.handler.options.overrides = overrides;
  await phone.page.evaluate(() => window.refreshStatus());
}
async function shoot(page, name) {
  if (!SHOTS) return;
  for (const theme of ['dark', 'light']) {
    await page.evaluate((t) => window.a11ySetTheme(t), theme);
    await page.screenshot({ path: `${SHOTS}/${name}-${theme}.png`, animations: 'disabled' });
  }
}

const ENGINE = 'http://127.0.0.1:8888/spotify/stream-2.ogg';
const FILE = 'http://192.0.2.60:8200/MediaItems/1.flac';

test('Spotify on ST Reborn: the cover follows the song and stays while paused', async ({ phone }) => {
  const { page } = phone;
  const info = (k, track) => ({ body: { track, artist: 'The Demo Band', cover: art(k) } });
  await play(phone, { '/api/status': { body: status('UPNP', ENGINE) }, '/spotify/info': info('rock', 'Morning Light') });
  await expect(page.locator('#status')).toContainText('The Demo Band · Morning Light');
  await expect(cover(page)).toHaveAttribute('src', art('rock'));
  await shoot(page, 'now-spotify');
  await play(phone, { '/api/status': { body: status('UPNP', ENGINE) }, '/spotify/info': info('jazz', 'Paper Boats') });
  await expect(cover(page)).toHaveAttribute('src', art('jazz'));
  await play(phone, { '/api/status': { body: status('UPNP', ENGINE, '', 'PAUSE_STATE') }, '/spotify/info': info('jazz', 'Paper Boats') });
  await expect(page.locator('#status')).toContainText('Paused');
  await expect(cover(page)).toHaveAttribute('src', art('jazz'));
  await play(phone, { '/api/status': { body: status('STANDBY', '', '', '') } });
  await expect(page.locator('#nowArt')).toBeHidden();
});

test("the speaker's own Spotify: the cover it reports", async ({ phone }) => {
  await play(phone, { '/api/status': { body: status('SPOTIFY', '/playback/container/x',
    `<track>Morning Light</track><artist>The Demo Band</artist><art artImageStatus="IMAGE_PRESENT">${art('classic')}</art>`) } });
  await expect(cover(phone.page)).toHaveAttribute('src', art('classic'));
});

test('a music library folder: the cover of the track it is on', async ({ phone }) => {
  const { page } = phone;
  const queue = (pos) => ({ body: { active: true, pos, items: [
    { title: 'Opening', artist: 'Lorem Ipsum Ensemble', art: art('rock') },
    { title: 'Second', artist: 'Lorem Ipsum Ensemble', art: art('npr') },
    { title: 'No cover', artist: 'Lorem Ipsum Ensemble' },
  ] } });
  const st = { body: status('UPNP', FILE) };
  await play(phone, { '/api/status': st, '/api/queue': queue(0) });
  await expect(cover(page)).toHaveAttribute('src', art('rock'));
  await shoot(page, 'now-library');
  await play(phone, { '/api/status': st, '/api/queue': queue(1) });
  await expect(cover(page)).toHaveAttribute('src', art('npr'));
  await play(phone, { '/api/status': st, '/api/queue': queue(2) });
  await expect(page.locator('#nowArt')).toBeHidden();
});

test('a single library file: its cover, but only while it is what plays', async ({ phone }) => {
  const { page } = phone;
  const q = { body: { active: false, file: { url: FILE, title: 'Opening', art: art('jazz') } } };
  await play(phone, { '/api/status': { body: status('UPNP', FILE) }, '/api/queue': q });
  await expect(cover(page)).toHaveAttribute('src', art('jazz'));
  await play(phone, { '/api/status': { body: status('UPNP', 'http://192.0.2.60:8200/MediaItems/2.flac') }, '/api/queue': q });
  await expect(page.locator('#nowArt')).toBeHidden();
});

test('a radio station shows no cover, also not the logo the speaker reports', async ({ phone }) => {
  const { page } = phone;
  await play(phone, { '/api/status': { body: status('LOCAL_INTERNET_RADIO', 'http://127.0.0.1:8888/stream/2', `<art>${art('rock')}</art>`, 'PLAY_STATE', 'Rock Demo') } });
  await expect(page.locator('#status')).toContainText('Rock Demo');
  await expect(page.locator('#nowArt')).toBeHidden();
});

// The star of the running station (#2728).
test.describe('the star', () => {
  const star = (page) => page.locator('#nowFav');
  const radio = (name, loc) => ({ '/api/status': { body: status('LOCAL_INTERNET_RADIO', loc, '', 'PLAY_STATE', name) } });

  test('stars the running station and takes the star off after asking', async ({ phone }) => {
    const { page, handler } = phone;
    await expect(page.locator('#recentList')).toContainText('Best Of Rock.FM');
    await expect(star(page)).toHaveText('☆');
    await expect(star(page)).toHaveAttribute('aria-label', 'Add to favourites: Best Of Rock.FM');
    const box = await star(page).boundingBox();
    expect(Math.min(box.width, box.height)).toBeGreaterThanOrEqual(44);
    await star(page).click();
    await expect(star(page)).toHaveText('★');
    // Under the card's key, as the desktop app stars a Recently played station.
    expect(handler.options.favorites.at(-1)).toMatchObject({ stationuuid: 'r:rock', name: 'Best Of Rock.FM', url: 'http://example.com/rock', url_resolved: 'http://example.com/rock' });
    await shoot(page, 'now-radio');
    await star(page).click();
    const ask = page.locator('#nowFavAsk');
    await expect(ask).toContainText('Remove this favourite from every speaker?');
    await page.evaluate(() => window.refreshStatus());
    await expect(ask).toContainText('Remove this favourite from every speaker?');
    await shoot(page, 'now-radio-unstar');
    await ask.getByRole('button', { name: 'Keep' }).click();
    await expect(ask).toBeHidden();
    await expect(star(page)).toHaveText('★');
    await star(page).click();
    await ask.getByRole('button', { name: 'Remove' }).click();
    await expect(star(page)).toHaveText('☆');
    await expect(ask).toBeHidden();
    expect(handler.options.favorites.some((f) => f.name === 'Best Of Rock.FM')).toBe(false);
  });

  test('knows a favourite by its address, whatever way the station was started', async ({ phone }) => {
    const { page } = phone;
    const b64 = (s) => Buffer.from(s).toString('base64url');
    const raw = `http://127.0.0.1:8888/stream/raw?u=${b64('http://example.com/kexp')}`;
    await play(phone, radio('KEXP', raw));
    await expect(star(page)).toHaveText('★');
    await play(phone, radio('Somewhere', `http://127.0.0.1:8888/stream/raw?u=${b64('http://example.com/other?a=1&b=2')}`));
    await expect(star(page)).toHaveText('☆');
    await play(phone, radio('KEXP', `/station?data=${b64(JSON.stringify({ name: 'KEXP', streamUrl: raw }))}`));
    await expect(star(page)).toHaveText('★');
  });

  test('a key gives the station it holds', async ({ phone }) => {
    const { page, handler } = phone;
    const key = PHONE.PRESETS.find((p) => p.slot === 2);
    await play(phone, radio(key.name, 'http://127.0.0.1:8888/stream/2'));
    await star(page).click();
    await expect(star(page)).toHaveText('★');
    expect(handler.options.favorites.at(-1)).toMatchObject({ name: key.name, url_resolved: key.stream_url });
  });

  test('is not there for what cannot be a favourite station', async ({ phone }) => {
    const { page } = phone;
    await expect(star(page)).toBeVisible();
    for (const [src, loc] of [['UPNP', ENGINE], ['UPNP', FILE], ['SPOTIFY', '/playback/container/x'], ['AUX', ''], ['BLUETOOTH', ''], ['TUNEIN', '/v1/playback/station/s1'], ['STANDBY', '']]) {
      await play(phone, { '/api/status': { body: status(src, loc) } });
      await expect(star(page), src).toBeHidden();
      await play(phone, {});
      await expect(star(page)).toBeVisible();
    }
  });

  test('a refused star says so and stays empty', async ({ phone }) => {
    const { page } = phone;
    await expect(star(page)).toBeVisible();
    await play(phone, { '/api/favorites': { status: 409, body: 'full' } });
    await star(page).click();
    await expect(page.locator('#ssNowNote')).not.toBeEmpty();
    await expect(star(page)).toHaveText('☆');
    await expect(star(page)).toBeEnabled();
  });
});

test.describe('on a 320 px wide phone', () => {
  test.use({ viewport: { width: 320, height: 640 }, phoneLang: 'de' });
  test('the card fits, with a long name, both buttons and the largest text', async ({ phone }) => {
    const { page } = phone;
    const long = 'Antenne Demoland Classic Rock Live aus dem Studio';
    await play(phone, { '/api/status': { body: status('LOCAL_INTERNET_RADIO', 'http://127.0.0.1:8888/stream/2', '', 'PLAY_STATE', long) } });
    for (const scale of [1, 3]) {
      await page.evaluate((n) => window.a11ySetScale(n), scale);
      await expect(page.locator('#nowFav')).toBeVisible();
      await expect(page.locator('#ssNowBtn')).toBeVisible();
      expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBeLessThanOrEqual(0);
      const c = await page.locator('#statusCard').boundingBox();
      const b = await page.locator('#ssNowBtn').boundingBox();
      expect(b.x + b.width).toBeLessThanOrEqual(c.x + c.width);
      expect((await page.locator('#status').boundingBox()).width).toBeGreaterThan(110);
      await shoot(page, `now-320-scale${scale}`);
    }
    await page.evaluate(() => window.a11ySetScale(1));
    await page.locator('#ssNowShow').evaluate((e) => e.scrollIntoView({ block: 'center' }));
    await shoot(page, 'saved-songs-switch-320');
  });
});
