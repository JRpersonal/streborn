// Now playing on the phone remote (discussion #2796): the cover of the running
// song for Spotify and the music library, the station's logo for radio.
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
  // The song is the title, as in a library folder (discussion #2796).
  await expect(page.locator('#status .now')).toHaveText('Morning Light');
  await expect(page.locator('#status .st').first()).toHaveText('The Demo Band');
  await expect(page.locator('#status .list')).toHaveText('Evening list');
  await expect(page.locator('#status .src')).toHaveText('via Spotify');
  await expect(cover(page)).toHaveAttribute('src', art('rock'));
  await play(phone, { '/api/status': { body: status('UPNP', ENGINE) }, '/spotify/info': info('jazz', 'Paper Boats') });
  await expect(cover(page)).toHaveAttribute('src', art('jazz'));
  await play(phone, { '/api/status': { body: status('UPNP', ENGINE, '', 'PAUSE_STATE') }, '/spotify/info': info('jazz', 'Paper Boats') });
  await expect(page.locator('#status .now')).toHaveText('Paper Boats');
  await expect(page.locator('#status')).toContainText('Paused');
  await expect(cover(page)).toHaveAttribute('src', art('jazz'));
  await play(phone, { '/api/status': { body: status('STANDBY', '', '', '') } });
  await expect(page.locator('#nowArt')).toBeHidden();
});

test("the speaker's own Spotify: the cover it reports", async ({ phone }) => {
  await play(phone, { '/api/status': { body: status('SPOTIFY', '/playback/container/x',
    `<track>Morning Light</track><artist>The Demo Band</artist><art artImageStatus="IMAGE_PRESENT">${art('classic')}</art>`) } });
  await expect(cover(phone.page)).toHaveAttribute('src', art('classic'));
  await expect(phone.page.locator('#status .now')).toHaveText('Morning Light');
  await expect(phone.page.locator('#status .list')).toHaveText('Evening list');
  await expect(phone.page.locator('#status .src')).toHaveText('via Spotify');
  // Not STR's engine, so the press only reaches the saved songs.
  await expect(phone.page.locator('#ssNowBtn')).toHaveAccessibleName('Save song');
    await expect(phone.page.locator('#ssNowBtn').locator('svg')).toBeVisible();
});

test('the small Spotify lines: the playlist only when its name is known', async ({ phone }) => {
  const { page } = phone;
  const src = page.locator('#status .src');
  const list = page.locator('#status .list');
  const run = (name, info) => play(phone, { '/api/status': { body: status('UPNP', ENGINE, '', 'PLAY_STATE', name) }, '/spotify/info': { body: info } });
  const song = { track: 'Morning Light', artist: 'The Demo Band' };
  await run('Spotify', song);
  await expect(src).toHaveText('via Spotify');
  await expect(list).toHaveCount(0);
  await run('Morning Light', song);
  await expect(src).toHaveText('via Spotify');
  await expect(list).toHaveCount(0);
  const key = { slot: 5, name: 'Dinner list', type: 'spotify', uri: 'spotify:playlist:demo0000000000000000001' };
  await page.evaluate((k) => { window.lastPresetList = [k]; }, key);
  await run('Spotify', { ...song, context: key.uri });
  await expect(list).toHaveText(key.name);
  await expect(src).toHaveText('via Spotify');
  // While the engine names no song yet, the playlist is the title.
  await run('Evening list', {});
  await expect(page.locator('#status .now')).toHaveText('Evening list');
  await expect(src).toHaveCount(0);
});

// The heart: what the 👍 is while STR's own Spotify plays.
test.describe('the heart', () => {
  const heart = (page) => page.locator('#ssNowBtn.heart');
  const start = (phone, info = {}) => play(phone, { '/api/status': { body: status('UPNP', ENGINE) }, '/spotify/info': { body: { track: 'Morning Light', artist: 'The Demo Band', cover: art('rock'), ...info } } });
  const reads = (h) => h.calls.filter((c) => c.method === 'GET' && c.url.includes('/api/spotify/liked')).length;

  test('puts the song into Liked Songs and takes it out, the saved songs stay as they are', async ({ phone }) => {
    const { page, handler } = phone;
    const writes = () => handler.calls.filter((c) => c.method !== 'GET' && c.url.includes('/api/saved-songs')).length;
    handler.options.liked = false;
    await start(phone);
    await expect(heart(page)).toHaveAttribute('aria-pressed', 'false');
    await expect(heart(page)).toHaveAttribute('aria-label', 'Add to Liked Songs');
    const box = await heart(page).boundingBox();
    expect(Math.min(box.width, box.height)).toBeGreaterThanOrEqual(44);
    await heart(page).click();
    await expect(heart(page)).toHaveAttribute('aria-pressed', 'true');
    await expect(heart(page)).toHaveAttribute('title', /^In your Liked Songs/);
    await expect(page.locator('#ssNowNote')).toHaveText('Added to Liked Songs: The Demo Band - Morning Light');
    expect(handler.options.liked).toBe(true);
    expect(writes()).toBe(0);
    // A poll that was under way does not take it back, and Spotify is asked
    // once per song.
    await start(phone, { liked: false });
    await expect(heart(page)).toHaveAttribute('aria-pressed', 'true');
    expect(reads(handler)).toBe(1);
    await heart(page).click();
    await expect(heart(page)).toHaveAttribute('aria-pressed', 'false');
    expect(handler.options.liked).toBe(false);
    expect(writes()).toBe(0);
  });

  // Discussion #2796: one switch for both.
  test('goes with the 👍 when the switch is off, and knows its song when it is back', async ({ phone }) => {
    const { page, handler } = phone;
    handler.options.liked = true;
    const sw = page.getByLabel('Show Save song/Add to Liked Songs and Search on Spotify under Now playing and Recently played');
    await start(phone);
    await expect(heart(page)).toBeVisible();
    await sw.uncheck();
    await expect(page.locator('#ssNowBtn')).toBeHidden();
    await play(phone, { '/api/status': { body: status('LOCAL_INTERNET_RADIO', 'http://127.0.0.1:8888/stream/2', '', 'PLAY_STATE', 'Rock Demo') } });
    await expect(page.locator('#ssNowBtn')).toBeHidden();
    await page.reload();
    await start(phone);
    await expect(page.locator('#ssNowBtn')).toBeHidden();
    await sw.check();
    await expect(heart(page)).toHaveAttribute('aria-pressed', 'true');
  });

  test('is filled after a reload when Spotify has the song, and follows the remote', async ({ phone }) => {
    const { page, handler } = phone;
    handler.options.liked = true;
    await start(phone);
    await page.reload();
    await expect(heart(page)).toHaveAttribute('aria-pressed', 'true');
    // The remote's thumbs down: the speaker reports it with the song.
    await start(phone, { liked: false });
    await expect(heart(page)).toHaveAttribute('aria-pressed', 'false');
  });

  test('claims nothing it does not know, and says when Spotify refuses', async ({ phone }) => {
    const { page, handler } = phone;
    await start(phone);
    await expect(heart(page)).toBeVisible();
    await expect.poll(() => reads(handler)).toBe(1);
    await expect(heart(page)).not.toHaveAttribute('aria-pressed');
    await heart(page).click();
    await expect(page.locator('#ssNowNote')).toHaveText('Spotify did not change your Liked Songs');
    await expect(heart(page)).not.toHaveAttribute('aria-pressed');
    // Radio gets its 👍 back.
    await play(phone, { '/api/status': { body: status('LOCAL_INTERNET_RADIO', 'http://127.0.0.1:8888/stream/2', '', 'PLAY_STATE', 'Rock Demo') } });
    await expect(page.locator('#ssNowBtn')).toHaveAccessibleName('Save song');
    await expect(page.locator('#ssNowBtn').locator('svg')).toBeVisible();
    await expect(page.locator('#ssNowBtn')).toHaveAttribute('aria-pressed', /true|false/);
  });
});

for (const width of [320, 375, 430]) {
  test.describe(`the card at ${width} px`, () => {
    test.use({ viewport: { width, height: 700 } });
    test('stays calm with a cover, the heart and three lines', async ({ phone }) => {
      const { page, handler } = phone;
      handler.options.liked = true;
      await play(phone, { '/api/status': { body: status('UPNP', ENGINE) }, '/spotify/info': { body: { track: 'Morning Light', artist: 'The Demo Band', cover: art('rock') } } });
      await expect(page.locator('#ssNowBtn.heart')).toHaveAttribute('aria-pressed', 'true');
      const c = await cover(page).boundingBox(), b = await page.locator('#ssNowBtn').boundingBox(), t = await page.locator('#status .now').boundingBox(), a = await page.locator('#status .st').first().boundingBox();
      expect(c.width).toBeGreaterThanOrEqual(64);
      expect(c.width).toBeLessThanOrEqual(88);
      // The title beside the cover, under both the artist and the button.
      expect(t.x).toBeGreaterThanOrEqual(c.x + c.width);
      expect(a.y).toBeGreaterThanOrEqual(c.y + c.height);
      expect(b.y).toBeGreaterThanOrEqual(c.y + c.height);
      expect(b.x).toBeGreaterThanOrEqual(a.x + a.width);
      expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBeLessThanOrEqual(0);
      await shoot(page, `now-spotify-${width}`);
      await play(phone, { '/api/status': { body: status('UPNP', ENGINE, '', 'PLAY_STATE', 'Songs for a very long evening at home') }, '/spotify/info': { body: { track: 'A considerably longer song title (Remastered 2011)', artist: 'The Demo Band, Lorem Ipsum Ensemble', cover: art('jazz') } } });
      await expect(page.locator('#status .now')).toContainText('considerably');
      await shoot(page, `now-spotify-long-${width}`);
      await play(phone, { '/api/status': { body: status('UPNP', FILE, '', 'PLAY_STATE', 'Opening') }, '/api/queue': { body: { active: true, pos: 0, items: [{ title: 'Opening', artist: 'Lorem Ipsum Ensemble', album: 'First Light', art: art('npr') }] } } });
      await expect(page.locator('#status')).toContainText('First Light');
      await shoot(page, `now-library-${width}`);
    });
  });
}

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

// The speaker's own services name each song's cover, Pandora with an http://
// address the phone app may not load (#2796, issues 11 to 13).
test.describe("a service's song", () => {
  const SVG = (c) => `<svg xmlns="http://www.w3.org/2000/svg" width="300" height="300"><rect width="300" height="300" fill="${c}"/><circle cx="150" cy="150" r="90" fill="#f0c040"/></svg>`;
  const STATION = 'https://content.example.com/images/station/_500W_500H.jpg';
  const song = (n, scheme = 'https') => `${scheme}://covers.example.com/images/song-${n}/1080W_1080H.jpg`;
  const proxied = (u) => `/art?u=${Buffer.from(u).toString('base64url')}&to=browser`;
  const answer = (n, { source = 'PANDORA', status: st = 'IMAGE_PRESENT', art: a = song(n, 'http') } = {}) => ({ '/api/status': { body:
    `<?xml version="1.0" encoding="UTF-8" ?><nowPlaying deviceID="A1B2C3D4E5F6" source="${source}" sourceAccount="user@example.com"><ContentItem source="${source}" location="111" sourceAccount="user@example.com" isPresetable="true"><itemName>Demo Radio</itemName><containerArt>${STATION}</containerArt></ContentItem><track>Song ${n}</track><artist>The Demo Band</artist><album>Demo Album</album><stationName>Demo Radio</stationName><art artImageStatus="${st}">${a}</art><time total="195">20</time><rating>NONE</rating><skipEnabled /><rateEnabled /><playStatus>PLAY_STATE</playStatus></nowPlaying>` } });
  // serve answers the pictures that ok() lets through and notes every ask.
  async function serve(page, ok) {
    const asked = [];
    await page.route(/(covers|content)\.example\.com|\/art\?u=/, (r) => {
      const u = r.request().url();
      asked.push(u);
      return ok(u) ? r.fulfill({ contentType: 'image/svg+xml', body: SVG(u.includes('song-2') ? '#205080' : '#b03060') }) : r.abort();
    });
    return asked;
  }

  test('shows its cover over https and changes it with every song', async ({ phone }) => {
    const { page } = phone;
    const asked = await serve(page, (u) => u.startsWith('https:'));
    await play(phone, answer(1));
    await expect(cover(page)).toHaveAttribute('src', song(1));
    await shoot(page, 'pandora-cover');
    await play(phone, answer(2));
    await expect(cover(page)).toHaveAttribute('src', song(2));
    // Only these two addresses, in this order; the same one twice in a row is
    // one. The page loads a cover off-screen first and then shows it
    // (presetArtWalk). Playwright turns the browser's cache off as soon as a
    // test routes requests, and with it off Chromium 161 asks again for the
    // second step. Measured against a real server, without a route, it asks
    // once per cover, whatever Cache-Control says.
    expect(asked.filter((u, i) => u !== asked[i - 1])).toEqual([song(1), song(2)]);
    await play(phone, answer(1, { source: 'IHEART' }));
    await expect(cover(page)).toHaveAttribute('src', song(1));
  });

  test('comes through the speaker, then as named, then as the station picture', async ({ phone }) => {
    const { page } = phone;
    let ok = (u) => u.includes('/art?u=');
    await serve(page, (u) => ok(u));
    await play(phone, answer(1));
    await expect(cover(page)).toHaveAttribute('src', proxied(song(1, 'http')));
    ok = (u) => u.startsWith('http://covers');
    await play(phone, answer(2));
    await expect(cover(page)).toHaveAttribute('src', song(2, 'http'));
    ok = (u) => u === STATION;
    await play(phone, answer(3));
    await expect(cover(page)).toHaveAttribute('src', STATION);
  });

  test('without a cover shows the station picture', async ({ phone }) => {
    const { page } = phone;
    const asked = await serve(page, () => true);
    await play(phone, answer(1, { status: 'SHOW_DEFAULT_IMAGE', art: '' }));
    await expect(cover(page)).toHaveAttribute('src', STATION);
    await play(phone, answer(2, { status: 'DOWNLOADING' }));
    await expect(cover(page)).toHaveAttribute('src', STATION);
    expect(asked.filter((u) => u.includes('covers.'))).toEqual([]);
  });
});

// Radio shows the station's logo, as the desktop app does (#2796, issue 10).
test.describe("a radio station's logo", () => {
  const radio = (loc, artURL, name = 'Rock Demo') => ({ '/api/status': { body: status('LOCAL_INTERNET_RADIO', loc, artURL ? `<art>${artURL}</art>` : '', 'PLAY_STATE', name) } });

  test("is the one on its key, not the speaker's own picture", async ({ phone }) => {
    const { page } = phone;
    await play(phone, radio('http://127.0.0.1:8888/stream/2', art('jazz')));
    await expect(page.locator('#status')).toContainText('Rock Demo');
    await expect(cover(page)).toBeVisible();
    await expect(cover(page)).toHaveAttribute('src', art('rock'));
  });

  test("of a station on no key is the speaker's picture", async ({ phone }) => {
    const { page } = phone;
    await play(phone, radio('http://example.com/other', art('jazz')));
    await expect(cover(page)).toBeVisible();
    await expect(cover(page)).toHaveAttribute('src', art('jazz'));
    await play(phone, { '/api/status': { body: status('STANDBY', '', '', '') } });
    await expect(page.locator('#nowArt')).toBeHidden();
  });

  test('that is missing or does not load leaves the place empty', async ({ phone }) => {
    const { page } = phone;
    await play(phone, radio('http://example.com/other', ''));
    await expect(page.locator('#status')).toContainText('Rock Demo');
    await expect(page.locator('#nowArt')).toBeHidden();
    const gone = page.waitForEvent('requestfailed', (r) => r.url() === 'https://gone.example/logo.png');
    await play(phone, radio('http://example.com/other', 'https://gone.example/logo.png'));
    await gone;
    await expect(cover(page)).toHaveCount(1);
    await expect(page.locator('#nowArt')).toBeHidden();
  });

  for (const width of [320, 360, 390, 1000]) for (const scale of ['1', '3']) {
    test(`leaves the title readable at ${width}px, text size ${scale}`, async ({ phone }) => {
      const { page } = phone;
      await page.setViewportSize({ width, height: 844 });
      await page.evaluate((s) => { localStorage.setItem('a11yScale', s); window.a11yApply(); }, scale);
      await play(phone, { ...radio('http://127.0.0.1:8888/stream/2', '', '- TOP 100 - DJ Charts - / - REMIX DEEJAY RADIO'), '/api/stream/title': { body: { title: 'The Demo Band - Morning Light' } } });
      await expect(cover(page)).toBeVisible();
      await expect(page.locator('#nowFav')).toBeVisible();
      await expect(page.locator('#ssNowBtn')).toBeVisible();
      const m = await page.evaluate(() => {
        const r = (s) => document.querySelector(s).getBoundingClientRect();
        const now = document.querySelector('#status .now');
        return { zoom: r('#nowFav').width / document.getElementById('nowFav').offsetWidth, letters: now.getBoundingClientRect().width / (parseFloat(getComputedStyle(now).fontSize) * 0.5),
          title: r('#status .now').toJSON(), text: r('#status .st').toJSON(), star: r('#nowFav').toJSON(), thumb: r('#ssNowBtn').toJSON(), art: r('#nowArt').toJSON(), wide: document.documentElement.scrollWidth - innerWidth };
      });
      expect(m.letters).toBeGreaterThanOrEqual(12);
      expect(m.text.width / m.zoom).toBeGreaterThanOrEqual(120);
      expect(Math.min(m.star.height, m.star.width, m.thumb.height, m.thumb.width)).toBeGreaterThanOrEqual(44);
      expect(m.wide).toBeLessThanOrEqual(0);
      if (width === 1000) {
        // A wide window keeps everything in one row.
        expect(m.title.left).toBeGreaterThanOrEqual(m.art.right);
        expect(m.star.left).toBeGreaterThanOrEqual(m.title.right);
      } else {
        // Logo and title, under them the song and the buttons in one line; the
        // buttons get their own only at extra large text on a 320px phone.
        expect(m.title.left).toBeGreaterThanOrEqual(m.art.right);
        expect(m.text.top).toBeGreaterThanOrEqual(m.art.bottom);
        expect(m.text.left).toBeLessThanOrEqual(m.art.left + 1);
        if (width <= 360 && scale === '3') expect(m.star.top).toBeGreaterThanOrEqual(m.text.bottom);
        else expect(m.star.left).toBeGreaterThanOrEqual(m.text.right);
      }
      // With a name on one line the six keys still end above the tab bar on a
      // 390x844 phone (#1371).
      if (width === 390 && scale === '1') {
        await play(phone, { ...phone.handler.options.overrides, ...radio('http://127.0.0.1:8888/stream/2', '') });
        await expect(page.locator('#status .now')).toHaveText('Rock Demo');
        const [keys, bar] = await page.evaluate(() => [document.getElementById('presets').getBoundingClientRect().bottom, document.querySelector('.tabbar').getBoundingClientRect().top]);
        expect(keys).toBeLessThanOrEqual(bar);
      }
      await shoot(page, `now-radio-${width}-${scale}`);
    });
  }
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
      expect((await page.locator('#status .now').boundingBox()).width).toBeGreaterThan(110);
      await shoot(page, `now-320-scale${scale}`);
    }
    await page.evaluate(() => window.a11ySetScale(1));
    await page.locator('#ssNowShow').evaluate((e) => e.scrollIntoView({ block: 'center' }));
    await shoot(page, 'saved-songs-switch-320');
  });
});

// The speaker's own Pandora reads like a Spotify song (discussion #3067): the
// song is the title, the station and the service stand small under it.
test.describe('Pandora', () => {
  const STATION = 'Rachmaninoff: Rhapsody On A Theme Of Paganini Radio';
  const TRACK = 'Suite Bergamasque, For Piano, L. 75';
  const SONG = `<track>${TRACK}</track><artist>Claude Debussy</artist><album>Moura Lympany, Piano Favorites</album>`;
  const answer = (song, { station = STATION, state = 'PLAY_STATE' } = {}) => ({ '/api/status': { body:
    status('PANDORA', '100', `${song}<stationName>${station}</stationName>`, state, station) } });

  test('the song is the title, its station and the service stand under it', async ({ phone }) => {
    const { page } = phone;
    await play(phone, answer(SONG));
    if (SHOTS) {
      for (const width of [320, 390, 800]) {
        await page.setViewportSize({ width, height: 844 });
        await page.screenshot({ path: `${SHOTS}/phone-${width}.png`, fullPage: true, animations: 'disabled' });
      }
    }
    await expect(page.locator('#status .now')).toHaveText(TRACK);
    await expect(page.locator('#status .st')).toHaveText(['Claude Debussy · Moura Lympany, Piano Favorites', STATION, 'via Pandora']);
    await expect(page.locator('#status .st.src')).toHaveText('via Pandora');
    await expect(page.locator('#ssNowBtn')).toBeVisible();

    // Paused says so in the artist's line, as on Spotify.
    await play(phone, answer(SONG, { state: 'PAUSE_STATE' }));
    await expect(page.locator('#status .now')).toHaveText(TRACK);
    await expect(page.locator('#status .st')).toHaveText(['Paused', STATION, 'via Pandora']);

    // Stopped: the station is what the next press plays.
    await play(phone, answer(SONG, { state: 'STOP_STATE' }));
    await expect(page.locator('#status .now')).toHaveText(STATION);
    await expect(page.locator('#status .st')).toHaveText(['Stopped']);
  });

  test('Shuffle names no station, and no song leaves the station as the title', async ({ phone }) => {
    const { page } = phone;
    await play(phone, answer(SONG, { station: 'Shuffle' }));
    await expect(page.locator('#status .st')).toHaveText(['Claude Debussy · Moura Lympany, Piano Favorites', 'via Pandora']);
    for (const none of ['', '<track></track>', `<track>${STATION}</track>`]) {
      await play(phone, answer(none));
      await expect(page.locator('#status .now')).toHaveText(STATION);
      await expect(page.locator('#status .st')).toHaveText(['Playing']);
    }
  });

  test('markup in a name stays text', async ({ phone }) => {
    const { page } = phone;
    await play(phone, answer('<track>&lt;img src=x&gt; &amp; Co</track><artist></artist><album></album>', { station: '&lt;b&gt;Bold&lt;/b&gt; Radio' }));
    await expect(page.locator('#status .now')).toHaveText('<img src=x> & Co');
    await expect(page.locator('#status .st')).toHaveText(['<b>Bold</b> Radio', 'via Pandora']);
    await expect(page.locator('#status img, #status b')).toHaveCount(0);
  });
});
