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
