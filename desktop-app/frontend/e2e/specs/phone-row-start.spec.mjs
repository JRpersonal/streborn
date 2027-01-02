// phone-row-start: what a tapped station, track or folder of the phone remote
// does between the tap and the speaker's answer. One start per entry,
// also when the list is drawn again meanwhile; a failure is said in the row the
// user tapped, never in an older one, and never by moving a page the user has
// scrolled or left; and the second half of a double tap does not press what the
// Listen tab puts under the finger.
//
//   E2E_PORT=4199 npx playwright test specs/phone-row-start.spec.mjs

import { test, expect } from '../fixtures.mjs';
import { PHONE } from '../../testkit/demo-data.mjs';

const stations = Array.from({ length: 20 }, (_, i) => ({ name: `Station ${i + 1}`, location: String(200 + i), type: 'stationurl', art: '' }));
const PLAYLIST = 'spotify:playlist:demo-on-a-key';
const LIBRARY = { ts: '2026-10-23T19:00:00Z', source: 'upnp', cardKey: 'u:song', cardName: 'Opening', cardURL: 'http://192.0.2.60:8200/MediaItems/1.flac', mime: 'audio/flac', track: '' };
const RECENT = [
  ...PHONE.RECENT, LIBRARY,
  { ts: '2026-10-23T19:10:00Z', source: 'pandora', cardKey: 'pandora:101', cardName: 'Jazz Radio', cardURL: '101', itemType: 'stationurl', track: '' },
  { ts: '2026-10-23T19:20:00Z', source: 'spotify', cardKey: PLAYLIST, cardName: 'Demo Playlist', cardURL: '', track: '' },
];
const ERR = '.rec-err';

test.use({ phoneOverrides: {
  '/api/recent': { body: RECENT },
  '/api/presets': { body: PHONE.PRESETS.map((p) => (p.slot === 6 ? { slot: 6, name: 'Demo Playlist', type: 'spotify', uri: PLAYLIST } : p)) },
  '/api/pandora/stations': { body: { stations } },
} });

// answers makes the speaker answer a start with each of the given answers in
// turn (the last one again and again) and returns the bodies it was sent.
// { status, body } or { abort: true }; with hold it comes when the test calls
// release(); release(1) lets the second of those still out go first.
async function answers(page, path, ...list) {
  const got = [];
  const held = [];
  got.release = async (n = 0) => {
    await expect.poll(() => held.length).toBeGreaterThan(n);
    held.splice(n, 1)[0]();
  };
  await page.route((u) => u.pathname === path, async (route) => {
    const a = list[Math.min(got.length, list.length - 1)];
    got.push(route.request().postDataJSON() || { url: route.request().url() });
    if (a.hold) await new Promise((r) => { held.push(r); });
    await (a.abort ? route.abort('connectionrefused')
      : route.fulfill({ status: a.status || 200, contentType: 'application/json', body: JSON.stringify(a.body || { ok: true }) }));
  });
  return got;
}
const REFUSED = { status: 502, body: { error: 'refused' } };

// freeze stops the page's clock; it moves only with runFor. The minute is for a
// slow machine: a clock that has passed the time it is to stop at cannot stop.
async function freeze(page) {
  const now = await page.evaluate(() => Date.now());
  await page.clock.install({ time: now });
  await page.clock.pauseAt(now + 60_000);
}

const free = (page) => expect.poll(() => page.evaluate(() => Object.keys(window.rowStarts).length)).toBe(0);

const recentRow = (page, name) => page.locator('#recentList > .station').filter({ hasText: name });
const pandoraRow = (page, n) => page.locator('#pandoraResults > .station').nth(n - 1);

async function listen(page) {
  await expect(page.locator('#recentList > .station')).toHaveCount(6);
  await page.waitForLoadState('networkidle');
}
async function find(page) {
  await page.locator('#tabBrowse').click();
  await expect(page.locator('#pandoraResults > .station')).toHaveCount(stations.length);
  await page.waitForLoadState('networkidle');
}

const onScreen = (loc) => loc.evaluate((n) => {
  const r = n.getBoundingClientRect();
  const top = document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2);
  return !!top && n.contains(top);
});
// atTabBar scrolls the row's lower edge to the tab bar, so that a line added to
// it starts out under the bar.
const atTabBar = (row) => row.evaluate((n) => {
  window.scrollBy(0, n.getBoundingClientRect().bottom - document.querySelector('.tabbar').getBoundingClientRect().top);
});
// The page has moved when what the user looks at has: the browser scrolls along
// by itself when a line appears above it.
const place = (row) => row.evaluate((n) => Math.round(n.getBoundingClientRect().top));

test.describe('a Recently played station that does not start says so in its row', () => {
  for (const [what, name, path, answer] of [
    ['radio, refused', 'Jazz24', '/api/play', REFUSED],
    ['radio, no connection', 'Jazz24', '/api/play', { abort: true }],
    ['a song from the library, refused', 'Opening', '/api/play', REFUSED],
  ]) {
    test(what, async ({ phone }) => {
      const { page } = phone;
      await answers(page, path, answer);
      await listen(page);
      const row = recentRow(page, name);
      await atTabBar(row);
      await row.locator('.rec-play').click();
      const note = row.getByRole('status');
      await expect(note).toHaveText('Could not start');
      expect(await onScreen(note)).toBe(true);
    });
  }

  test('a song whose music server is off keeps its own card', async ({ phone }) => {
    const { page } = phone;
    await answers(page, '/api/play', { status: 409, body: { error: 'x', code: 'library-server-offline', server: 'Demo NAS' } });
    await listen(page);
    await recentRow(page, 'Opening').locator('.rec-play').click();
    await expect(page.locator('#moveCard')).toContainText('Demo NAS');
    await expect(page.locator(ERR)).toHaveCount(0);
  });
});

test.describe('one start while the speaker has not answered', () => {
  for (const [what, name, path] of [
    ['radio', 'Jazz24', '/api/play'],
    ['Pandora', 'Jazz Radio', '/api/pandora/play'],
    ['a Spotify playlist on a key', 'Demo Playlist', '/api/play/6'],
  ]) {
    test(`Recently played, ${what}`, async ({ phone }) => {
      const { page } = phone;
      const got = await answers(page, path, { hold: true }, {});
      await listen(page);
      await page.clock.install();
      const name1 = recentRow(page, name).locator('.rec-play');
      await name1.click();
      await page.clock.runFor(1000);
      await name1.click();
      await got.release();
      await free(page);
      expect(got).toHaveLength(1);
      await name1.click();
      await expect.poll(() => got.length).toBe(2);
    });
  }

  test('also when the list is drawn again meanwhile, and the new row gets the line', async ({ phone }) => {
    const { page } = phone;
    const got = await answers(page, '/api/pandora/play', { hold: true, ...REFUSED });
    await find(page);
    await page.clock.install();
    const row = pandoraRow(page, 2);
    await row.locator('.rec-play').click();
    await row.evaluate((n) => { n.dataset.old = '1'; });
    await page.evaluate(() => window.renderPandora());
    await expect(row).not.toHaveAttribute('data-old');
    await page.clock.runFor(1000);
    await row.locator('.rec-play').click();
    await got.release();
    await expect(row.getByRole('status')).toHaveText('Could not start');
    expect(got).toHaveLength(1);
  });

  test('also in Recently played, where a new song redraws the row', async ({ phone }) => {
    const { page, handler } = phone;
    const got = await answers(page, '/api/play', { hold: true, ...REFUSED });
    await listen(page);
    await page.clock.install();
    const row = recentRow(page, 'Jazz24');
    await row.locator('.rec-play').click();
    handler.options.overrides = { ...handler.options.overrides, '/api/recent': { body: RECENT.map((e) => (e.cardName === 'Jazz24' ? { ...e, track: 'Another Song' } : e)) } };
    await page.evaluate(() => window.loadRecent());
    await expect(row).toContainText('Another Song');
    await page.clock.runFor(1000);
    await row.locator('.rec-play').click();
    await got.release();
    await expect(row.getByRole('status')).toHaveText('Could not start');
    expect(got).toHaveLength(1);
  });
});

// Everything else that starts: a double tap while the answer is out is one
// start, and a tap after it starts again.
test.describe('one start for a double tap, from', () => {
  const FAVS = [
    { stationuuid: 's7', name: 'KEXP', url: 'http://example.com/kexp' },
    { stationuuid: 's8', name: 'KCRW', url: 'http://example.com/kcrw' },
    { stationuuid: 'pandora:101', name: 'Jazz Radio', source: 'pandora', location: '101', itemType: 'stationurl' },
  ];
  const SONG = (n) => ({ title: `Song ${n}`, artist: 'The Demo Band', album: 'Demo', url: `http://192.0.2.60:8200/${n}.flac`, mime: 'audio/flac', trackNumber: n });
  const FOLDERS = {
    0: { folders: [{ id: 'art', title: 'Artist', childCount: 1 }], tracks: [] },
    art: { folders: [{ id: 'alb', title: 'Album', childCount: 2 }, { id: 'one', title: 'Lone', childCount: 1 }], tracks: [] },
    alb: { folders: [], tracks: [SONG(1), SONG(2)] },
    one: { folders: [], tracks: [SONG(3)] },
  };
  const browseTo = async (page, ...path) => {
    await page.locator('#browseSrv button').first().click();
    for (const name of path) await page.locator('#browseList .station').filter({ hasText: name }).locator('button').click();
  };
  const searchFor = async (page, scope) => {
    await page.locator('#libField').selectOption(scope);
    await page.locator('#q').fill('song');
    await page.locator('#btnSearch').click();
  };
  // What starts it, how to get to its list, and which one of the list is taken.
  const KINDS = {
    'a favourite': ['/api/play', async (page) => page.locator('#favResults .fav-play'), 0],
    'a Pandora favourite': ['/api/pandora/play', async (page) => page.locator('#favResults .fav-play'), 2],
    'a search result': ['/api/play', async (page) => { await searchFor(page, 'stations'); return page.locator('#results .station .play-ic'); }, 0],
    'a song found in the library': ['/api/play', async (page) => { await searchFor(page, 'lib'); return page.locator('#libResults .station .play-ic'); }, 0],
    'a song of a folder': ['/api/queue', async (page) => { await browseTo(page, 'Artist', 'Album'); return page.locator('#browseList .station .play-ic'); }, 1],
    'a lone song': ['/api/play', async (page) => { await browseTo(page, 'Artist', 'Lone'); return page.locator('#browseList .station .play-ic'); }, 0],
    'a whole folder': ['/api/queue', async (page) => { await browseTo(page, 'Artist', 'Album'); return page.locator('#browseList > button.btn').filter({ hasText: await page.evaluate(() => window.T.brPlayAll) }); }, 0],
    'a folder of folders': ['/api/library/play-folder', async (page) => { await browseTo(page, 'Artist'); return page.locator('#btnBrowseTree'); }, 0],
    'a SiriusXM station': ['/api/streamsource/playback', async (page) => {
      await page.locator('#streamSourceSummary').click();
      return page.locator('#streamSourceList .station .play-ic');
    }, 0],
    'a saved song': ['/api/play', async (page) => { await page.locator('#tabPlay').click(); return page.locator('#ssList [data-act="play"]'); }, 0],
  };
  const ok = { body: { ok: true, streamURL: 'http://192.0.2.70:8765/octane' } };
  // openList fills every list, holds the first start and opens the list.
  async function openList({ page, handler }, what) {
    const [path, open] = KINDS[what];
    Object.assign(handler.options, { favorites: FAVS, savedSongs: [{ id: 'a', source: 'library', ts: 1, ...SONG(5) }] });
    handler.options.overrides = { ...handler.options.overrides,
      '/api/library/search': { body: { registered: 1, results: [SONG(4), SONG(6)] } },
      '/api/streamsource/stations': { body: { stations: ['Octane', 'Lithium'].map((name) => ({ id: name.toLowerCase(), name, stream_type: 'audio' })) } } };
    await page.route('**/api/library/browse*', (route) => {
      const f = FOLDERS[new URL(route.request().url()).searchParams.get('id') || '0'];
      const n = f.folders.length + f.tracks.length;
      return route.fulfill({ json: { server: 'Demo', ...f, total: n, start: 0, count: n } });
    });
    const got = await answers(page, path, { hold: true, ...ok }, ok);
    await page.evaluate(() => localStorage.setItem('str.streamSourceBaseURL', 'http://192.0.2.70:8765'));
    await page.reload();
    await find(page);
    const list = await open(page);
    await expect(list.first()).toBeVisible();
    await page.waitForLoadState('networkidle');
    await freeze(page);
    return { got, list };
  }
  for (const [what, [, , nth]] of Object.entries(KINDS)) {
    test(what, async ({ phone }) => {
      const { page } = phone;
      const { got, list } = await openList(phone, what);
      const play = list.nth(nth);
      await play.click();
      await page.clock.runFor(1000);
      await play.click();
      await got.release();
      await expect(page.locator('#panelPlay')).toBeVisible();
      // The switch to the Listen tab holds a second tap off there.
      if (what !== 'a saved song') await expect(page.locator('#panelPlay')).toHaveClass(/settling/);
      await page.clock.runFor(700);
      await free(page);
      expect(got).toHaveLength(1);
      if (what !== 'a saved song') await page.locator('#tabBrowse').click();
      await play.click();
      await expect.poll(() => got.length).toBe(2);
    });
  }

  // The lock is the entry's own, not the list's.
  for (const what of ['a favourite', 'a search result', 'a song found in the library', 'a song of a folder', 'a SiriusXM station']) {
    test(`${what}, and another one of the list starts at once`, async ({ phone }) => {
      const { got, list } = await openList(phone, what);
      await list.nth(0).click();
      await expect.poll(() => got.length).toBe(1);
      await list.nth(1).click();
      await expect.poll(() => got.length).toBe(2);
      expect(got[1]).not.toEqual(got[0]);
    });
  }
});

// Three taps close together: the speaker gets all of them, and the page shows
// the last one, in whatever order the answers come.
test.describe('the last tap counts', () => {
  // answered counts the starts the page has dealt with.
  async function answered(page) {
    await page.evaluate(() => {
      window.startsDone = 0;
      for (const name of ['postPlay', 'playSlot']) {
        const real = window[name];
        window[name] = (...a) => real(...a).finally(() => { window.startsDone += 1; });
      }
    });
    return (n) => expect.poll(() => page.evaluate(() => window.startsDone)).toBe(n);
  }
  const status = (page) => page.locator('#status');

  for (const [what, first] of [['fails', REFUSED], ['succeeds', {}]]) {
    test(`first, second, first again; the very first ${what} last of all`, async ({ phone }) => {
      const { page } = phone;
      const got = await answers(page, '/api/pandora/play', { hold: true, ...first }, { hold: true }, { hold: true });
      await find(page);
      const done = await answered(page);
      await freeze(page);
      for (const n of [2, 3, 2]) await pandoraRow(page, n).locator('.rec-play').click();
      await expect.poll(() => got.map((b) => b.location)).toEqual(['201', '202', '201']);
      await got.release(1);
      await done(1);
      await expect(page.locator('#panelBrowse')).toBeVisible();
      await expect(status(page)).not.toContainText('Station 3');
      // The newest is still out, however the older ones ended.
      await page.clock.runFor(1000);
      await pandoraRow(page, 2).locator('.rec-play').click();
      await got.release(1);
      await expect(page.locator('#panelPlay')).toBeVisible();
      await expect(status(page)).toContainText('Station 2');
      await page.locator('#tabBrowse').click();
      await got.release();
      await done(3);
      await expect(page.locator('#panelBrowse')).toBeVisible();
      await expect(page.locator(ERR)).toHaveCount(0);
      await expect(status(page)).toContainText('Station 2');
      expect(got).toHaveLength(3);
    });
  }

  test('the very first answers first: a double tap on the newest is still one start', async ({ phone }) => {
    const { page } = phone;
    const got = await answers(page, '/api/pandora/play', { hold: true }, { hold: true }, { hold: true });
    await find(page);
    const done = await answered(page);
    await freeze(page);
    const tap = (n) => pandoraRow(page, n).locator('.rec-play').click();
    for (const n of [2, 3]) await tap(n);
    await page.clock.runFor(1000);
    await tap(2);
    await expect.poll(() => got.length).toBe(3);
    await got.release();
    await done(1);
    await tap(2);
    await got.release();
    await got.release();
    await expect(page.locator('#panelPlay')).toBeVisible();
    expect(got).toHaveLength(3);
  });

  test('a favourite replaced by another writes nothing at the top of the list', async ({ phone }) => {
    const { page, handler } = phone;
    handler.options.favorites = [
      { stationuuid: 's7', name: 'KEXP', url: 'http://example.com/kexp' },
      { stationuuid: 'pandora:101', name: 'Jazz Radio', source: 'pandora', location: '101', itemType: 'stationurl' },
      { stationuuid: 's8', name: 'KCRW', url: 'http://example.com/kcrw' },
    ];
    const radio = await answers(page, '/api/play', { hold: true, ...REFUSED }, { hold: true });
    const pandora = await answers(page, '/api/pandora/play', { hold: true, ...REFUSED });
    await find(page);
    const done = await answered(page);
    const favs = page.locator('#favResults .fav-play');
    for (const n of [0, 1, 2]) await favs.nth(n).click();
    await radio.release();
    await pandora.release();
    await done(2);
    await expect(page.locator('#searchMsg')).toHaveText('');
    await radio.release();
    await expect(status(page)).toContainText('KCRW');
  });

  test('a key between two taps on a station', async ({ phone }) => {
    const { page } = phone;
    const got = await answers(page, '/api/play', { hold: true, ...REFUSED }, { hold: true });
    const key = await answers(page, '/api/play/1', { hold: true, status: 502, body: { error: 'refused' } });
    await listen(page);
    const done = await answered(page);
    await freeze(page);
    const row = recentRow(page, 'Jazz24');
    await row.locator('.rec-play').click();
    await page.locator('#presets .preset').first().click();
    await expect.poll(() => key.length).toBe(1);
    await row.locator('.rec-play').click();
    await expect.poll(() => got.length).toBe(2);
    await got.release(1);
    await expect(status(page)).toContainText('Jazz24');
    await got.release();
    await key.release();
    await done(3);
    await expect(page.locator(ERR)).toHaveCount(0);
    await expect(page.locator('#moveCard')).toBeHidden();
    await expect(status(page)).toContainText('Jazz24');
    expect(await page.evaluate(() => window.pendingStart.slot)).toBe(0);
  });

  const statusReads = (handler) => handler.calls.filter((c) => new URL(c.url).pathname === '/api/status').length;

  test('a key that started goes dark once a row has been started after it', async ({ phone }) => {
    const { page, handler } = phone;
    await answers(page, '/api/play/3', {});
    await answers(page, '/api/play', {});
    await listen(page);
    await freeze(page);
    const key = page.locator('#presets .preset').nth(2);
    await expect(key).not.toHaveClass(/active/);
    await key.click();
    await expect(key).toHaveClass(/active/);
    await recentRow(page, 'Jazz24').locator('.rec-play').click();
    await expect(status(page)).toContainText('Jazz24');
    const before = statusReads(handler);
    await page.clock.runFor(2000);
    await expect.poll(() => statusReads(handler)).toBeGreaterThan(before);
    await expect(key).not.toHaveClass(/active/);
  });

  test('a late success has the status read again and leaves the newer station noted', async ({ phone }) => {
    const { page, handler } = phone;
    handler.options.favorites = ['KEXP', 'KCRW'].map((name) => ({ stationuuid: name, name, url: `http://example.com/${name}` }));
    const got = await answers(page, '/api/play', { hold: true }, {});
    await find(page);
    const done = await answered(page);
    await freeze(page);
    const favs = page.locator('#favResults .fav-play');
    await favs.nth(0).click();
    await page.clock.runFor(10);
    await favs.nth(1).click();
    await expect(status(page)).toContainText('KCRW');
    // The newer start's own reads are over, and a hidden page has no regular ones.
    await page.clock.runFor(4000);
    await page.evaluate(() => { Object.defineProperty(document, 'visibilityState', { get: () => 'hidden' }); window.reads = 0; window.refreshStatus = () => { window.reads += 1; }; });
    await got.release();
    await done(2);
    expect(await page.evaluate(() => window.lastPlayedStation.name)).toBe('KCRW');
    await page.clock.runFor(1500);
    expect(await page.evaluate(() => window.reads)).toBe(1);
  });

  test('a SiriusXM station whose address comes too late is not started', async ({ phone }) => {
    const { page, handler } = phone;
    handler.options.overrides = { ...handler.options.overrides,
      '/api/streamsource/stations': { body: { stations: ['Octane', 'Lithium'].map((name) => ({ id: name, name, stream_type: 'audio' })) } } };
    const address = await answers(page, '/api/streamsource/playback',
      { hold: true, body: { streamURL: 'http://192.0.2.70:8765/octane' } }, { body: { streamURL: 'http://192.0.2.70:8765/lithium' } });
    const got = await answers(page, '/api/play', {});
    await page.evaluate(() => localStorage.setItem('str.streamSourceBaseURL', 'http://192.0.2.70:8765'));
    await page.reload();
    await find(page);
    await page.locator('#streamSourceSummary').click();
    const list = page.locator('#streamSourceList .station .play-ic');
    await list.nth(0).click();
    await list.nth(1).click();
    await expect(status(page)).toContainText('Lithium');
    const late = page.waitForResponse((r) => r.url().includes('/api/streamsource/playback'));
    await address.release();
    await (await late).finished();
    await page.evaluate(() => fetch('/api/queue').then((r) => r.text()));
    expect(got.map((b) => b.url)).toEqual(['http://192.0.2.70:8765/lithium']);
  });
});

// A tap that takes an entry away puts the next one under the finger.
test.describe('a double tap that removes takes one away', () => {
  // tapTwice taps loc, waits until gone() is true and taps the same place again:
  // at once, and once more when the 400 ms are over.
  async function tapTwice(page, loc, gone, left) {
    await loc.evaluate((n) => n.scrollIntoView({ block: 'center' }));
    await freeze(page);
    const b = await loc.boundingBox();
    const at = [b.x + b.width / 2, b.y + b.height / 2];
    await page.touchscreen.tap(...at);
    await expect.poll(gone).toBe(1);
    await expect(left).toHaveCount(2);
    await page.touchscreen.tap(...at);
    await page.clock.runFor(300);
    await page.touchscreen.tap(...at);
    await page.clock.runFor(150);
    await page.touchscreen.tap(...at);
    await expect(left).toHaveCount(1);
    expect(gone()).toBe(2);
  }

  // tapLast does the same with the only entry left: what moves up then is
  // another part of the tab, and the second tap must not reach it either.
  async function tapLast(page, loc, left) {
    await expect(left).toHaveCount(1);
    await loc.evaluate((n) => n.scrollIntoView({ block: 'center' }));
    await freeze(page);
    await page.evaluate(() => {
      window.taps = 0;
      // A tap on a label's words clicks its checkbox as well: still one tap.
      document.getElementById('panelPlay').addEventListener('click', (e) => { if (!e.target.matches('label input')) window.taps += 1; }, true);
    });
    const taps = () => page.evaluate(() => window.taps);
    const b = await loc.boundingBox();
    const at = [b.x + b.width / 2, b.y + b.height / 2];
    await page.touchscreen.tap(...at);
    await expect(left.filter({ visible: true })).toHaveCount(0);
    await expect(page.locator('.settling')).toHaveCount(1);
    await page.touchscreen.tap(...at);
    await page.clock.runFor(300);
    await page.touchscreen.tap(...at);
    expect(await taps()).toBe(1);
    await page.clock.runFor(150);
    await page.touchscreen.tap(...at);
    expect(await taps()).toBe(2);
  }

  for (const many of [true, false]) test(many ? 'in Recently played' : 'the last one in Recently played', async ({ phone }) => {
    const { page } = phone;
    let cards = (many ? ['c', 'b', 'a'] : ['a']).map((k, i) => ({ ts: `2026-10-23T1${i}:00:00Z`, source: 'radio', cardKey: `r:${k}`, cardName: `Radio ${k}`, cardURL: `http://example.com/${k}`, track: '' }));
    let deletes = 0;
    await page.route('**/api/recent*', (route) => {
      if (route.request().method() === 'DELETE') {
        deletes += 1;
        const key = new URL(route.request().url()).searchParams.get('cardKey');
        cards = cards.filter((c) => c.cardKey !== key);
      }
      return route.fulfill({ json: route.request().method() === 'DELETE' ? { ok: true } : cards });
    });
    await page.evaluate(() => window.loadRecent());
    const rows = page.locator('#recentList > .station');
    await expect(rows).toHaveCount(many ? 3 : 1);
    await page.waitForLoadState('networkidle');
    if (!many) { await tapLast(page, rows.locator('.rec-del'), rows); return; }
    await tapTwice(page, rows.first().locator('.rec-del'), () => deletes, rows);
    // The keyboard does not wait.
    await rows.first().locator('.rec-del').evaluate((n) => { document.getElementById('panelPlay').classList.add('settling'); n.focus(); });
    await page.keyboard.press('Enter');
    await expect.poll(() => deletes).toBe(3);
  });

  for (const many of [true, false]) test(many ? 'in the days without an alarm' : 'the last of the days without an alarm', async ({ phone }) => {
    const { page, handler } = phone;
    await page.setViewportSize({ width: 320, height: 844 });
    const days = many ? ['2099-11-01', '2099-11-03', '2099-11-05'] : ['2099-11-01'];
    const saves = [];
    handler.options.overrides = { ...handler.options.overrides, '/api/alarms': { body: { ...PHONE.ALARMS, skipDates: days } } };
    await page.route('**/api/alarms', (route) => {
      if (route.request().method() !== 'PUT') return route.fallback();
      const doc = route.request().postDataJSON();
      saves.push(doc);
      handler.options.overrides['/api/alarms'] = { body: { ...PHONE.ALARMS, ...doc } };
      return route.fulfill({ json: { ...PHONE.ALARMS, ...doc } });
    });
    await page.reload();
    const chips = page.locator('#alarmSkipList > span');
    await expect(chips).toHaveCount(many ? 3 : 1);
    await page.waitForLoadState('networkidle');
    if (!many) { await tapLast(page, chips.locator('[data-skip-del]'), chips); return; }
    await tapTwice(page, chips.first().locator('[data-skip-del]'), () => saves.length, chips);
    expect(saves[1].skipDates).toEqual(['2099-11-05']);
  });

  for (const many of [true, false]) test(many ? 'in the saved songs' : 'the last one in the saved songs', async ({ phone }) => {
    const { page, handler } = phone;
    handler.options.savedSongs = (many ? ['a', 'b', 'c'] : ['a']).map((id) => ({ id, artist: 'The Demo Band', title: `Song ${id}`, source: 'radio', ts: 1 }));
    await page.reload();
    const rows = page.locator('#ssList .ss-row');
    await expect(rows).toHaveCount(many ? 3 : 1);
    await page.waitForLoadState('networkidle');
    // The answers stay out: with the first one a line with Undo moves the rows.
    let deletes = 0;
    await page.route('**/api/saved-songs?id=*', () => { deletes += 1; });
    if (!many) { await tapLast(page, rows.locator('[data-act="remove"]'), rows); return; }
    await tapTwice(page, rows.first().locator('[data-act="remove"]'), () => deletes, rows);
  });
});

test.describe('a wrong tap is corrected on another row', () => {
  test('at once, and the first row says nothing afterwards', async ({ phone }) => {
    const { page } = phone;
    const got = await answers(page, '/api/pandora/play', { hold: true, ...REFUSED }, {});
    await find(page);
    await pandoraRow(page, 2).locator('.rec-play').click();
    await pandoraRow(page, 3).locator('.rec-play').click();
    await expect(page.locator('#panelPlay')).toBeVisible();
    expect(got.map((b) => b.location)).toEqual(['201', '202']);
    await got.release();
    await free(page);
    await expect(page.locator(ERR)).toHaveCount(0);
  });

  test('the line in the first row goes when the second is tapped', async ({ phone }) => {
    const { page } = phone;
    const got = await answers(page, '/api/pandora/play', REFUSED, { hold: true });
    await find(page);
    await pandoraRow(page, 2).locator('.rec-play').click();
    await expect(pandoraRow(page, 2).locator(ERR)).toHaveText('Could not start');
    await pandoraRow(page, 3).locator('.rec-play').click();
    await expect(page.locator(ERR)).toHaveCount(0);
    await expect(page.locator('#panelBrowse')).toBeVisible();
    await got.release();
    await expect(page.locator('#panelPlay')).toBeVisible();
  });

  test('the line goes when a key or a favourite is started instead', async ({ phone }) => {
    const { page } = phone;
    await answers(page, '/api/play', REFUSED, {});
    await listen(page);
    const row = recentRow(page, 'Jazz24');
    await row.locator('.rec-play').click();
    await expect(row.locator(ERR)).toBeVisible();
    await page.locator('#presets .preset').first().click();
    await expect(page.locator(ERR)).toHaveCount(0);

    await answers(page, '/api/pandora/play', REFUSED);
    await find(page);
    await pandoraRow(page, 1).locator('.rec-play').click();
    await expect(pandoraRow(page, 1).locator(ERR)).toBeVisible();
    await page.locator('#favResults .fav-play').first().click();
    await expect(page.locator('#panelPlay')).toBeVisible();
    await expect(page.locator(ERR)).toHaveCount(0);
  });
});

test.describe('a late failure does not move the page', () => {
  test('of a user who has scrolled on', async ({ phone }) => {
    const { page } = phone;
    const got = await answers(page, '/api/pandora/play', { hold: true, ...REFUSED });
    await find(page);
    const row = pandoraRow(page, 3);
    await row.locator('.rec-play').click();
    const seen = pandoraRow(page, 18);
    await atTabBar(seen);
    const y = await place(seen);
    await got.release();
    await expect(row.locator(ERR)).toHaveText('Could not start');
    expect(await place(seen)).toBe(y);
  });

  test('of a user who is on the Listen tab by now', async ({ phone }) => {
    const { page } = phone;
    const got = await answers(page, '/api/pandora/play', { hold: true, ...REFUSED });
    await find(page);
    await pandoraRow(page, 3).locator('.rec-play').click();
    await page.locator('#tabPlay').click();
    await page.evaluate(() => window.scrollTo(0, 150));
    await got.release();
    await expect(page.locator(ERR)).toHaveText('Could not start');
    expect(await page.evaluate(() => window.scrollY)).toBe(150);
  });

  test('nor does one of a Pandora favourite', async ({ phone }) => {
    const { page, handler } = phone;
    handler.options.favorites = stations.map((s) => ({ stationuuid: `pandora:${s.location}`, name: s.name, source: 'pandora', location: s.location, itemType: s.type }));
    const got = await answers(page, '/api/pandora/play', { hold: true, ...REFUSED });
    await find(page);
    await expect(page.locator('#favResults .fav-play')).toHaveCount(stations.length);
    await page.locator('#favResults .fav-play').first().click();
    const seen = pandoraRow(page, 5);
    await atTabBar(seen);
    const y = await place(seen);
    await got.release();
    await expect(page.locator('#searchMsg')).toHaveText('Could not start');
    expect(await place(seen)).toBe(y);
  });

  // A line gone from a row above the screen: the browser scrolls so that the
  // rows in view stay. Safari does not, there the rows move instead.
  test('but the page\'s own change above the row does not count as scrolling', async ({ phone }) => {
    const { page } = phone;
    const got = await answers(page, '/api/pandora/play', REFUSED, REFUSED, { hold: true, ...REFUSED });
    await find(page);
    await pandoraRow(page, 1).locator('.rec-play').click();
    await expect(pandoraRow(page, 1).locator(ERR)).toBeVisible();
    let row = pandoraRow(page, 17);
    await atTabBar(row);
    await row.locator('.rec-play').click();
    await expect(row.locator(ERR)).toBeVisible();
    expect(await onScreen(row.locator(ERR))).toBe(true);

    await page.addStyleTag({ content: '* { overflow-anchor: none !important; }' });
    row = pandoraRow(page, 12);
    await atTabBar(row);
    await row.locator('.rec-play').click();
    await page.evaluate(() => { document.getElementById('favResults').style.paddingTop = '40px'; });
    await got.release();
    await expect(row.locator(ERR)).toBeVisible();
    expect(await onScreen(row.locator(ERR))).toBe(true);
  });
});

test.describe('the second half of a double tap', () => {
  // Every start and every key press on the way, whatever its answer.
  const starts = (handler) => handler.calls.filter((c) => c.method === 'POST').map((c) => new URL(c.url).pathname);

  // Taps a station at 20 heights of the screen, and again at the same place as
  // soon as the Listen tab is up. targetOf(i) is the station for the i-th. The
  // page's clock stands still between the two, however slow the machine is.
  async function doubleTaps(page, handler, targetOf) {
    await freeze(page);
    for (let i = 0; i < 20; i += 1) {
      const target = targetOf(i);
      await page.evaluate(() => window.showTab('Browse'));
      await target.evaluate((n, y) => {
        document.body.style.paddingBottom = '900px';
        window.scrollBy(0, n.getBoundingClientRect().top - y);
      }, 110 + i * 32);
      const b = await target.boundingBox();
      const [x, y] = [b.x + b.width / 2, b.y + b.height / 2];
      await page.touchscreen.tap(x, y);
      await page.waitForFunction(() => !document.getElementById('panelPlay').hidden);
      await page.touchscreen.tap(x, y);
      await page.clock.runFor(700);
    }
    return starts(handler);
  }

  test('presses nothing on the Listen tab, after a Pandora row', async ({ phone }) => {
    const { page, handler } = phone;
    await answers(page, '/api/pandora/play', {});
    await find(page);
    const before = starts(handler).length;
    expect((await doubleTaps(page, handler, (i) => pandoraRow(page, i + 1).locator('.rec-play'))).slice(before)).toEqual([]);
  });

  test('presses nothing on the Listen tab, after a favourite', async ({ phone }) => {
    const { page, handler } = phone;
    const got = await answers(page, '/api/play', {});
    await find(page);
    const before = starts(handler).length;
    expect((await doubleTaps(page, handler, () => page.locator('#favResults .fav-play').first())).slice(before)).toEqual([]);
    expect(got).toHaveLength(20);
  });

  test('is held off for about 400 ms', async ({ phone }) => {
    const { page } = phone;
    await answers(page, '/api/pandora/play', {});
    const keys = await answers(page, '/api/play/1', {});
    await find(page);
    await freeze(page);
    await pandoraRow(page, 1).locator('.rec-play').click();
    await expect(page.locator('#panelPlay')).toBeVisible();
    const b = await page.locator('#presets .preset').first().boundingBox();
    await page.clock.runFor(300);
    await page.touchscreen.tap(b.x + b.width / 2, b.y + b.height / 2);
    await page.clock.runFor(150);
    await page.touchscreen.tap(b.x + b.width / 2, b.y + b.height / 2);
    await expect.poll(() => keys.length).toBeGreaterThan(0);
    await page.clock.runFor(2000);
    expect(keys).toHaveLength(1);
  });

  test('a second pause is not cut short by the first', async ({ phone }) => {
    const { page } = phone;
    await answers(page, '/api/pandora/play', {});
    const keys = await answers(page, '/api/play/1', {});
    await find(page);
    await freeze(page);
    for (const n of [1, 2]) {
      await page.evaluate(() => window.showTab('Browse'));
      await pandoraRow(page, n).locator('.rec-play').click();
      await page.waitForFunction(() => !document.getElementById('panelPlay').hidden);
      await page.clock.runFor(n === 1 ? 300 : 150);
    }
    const b = await page.locator('#presets .preset').first().boundingBox();
    const at = [b.x + b.width / 2, b.y + b.height / 2];
    await page.touchscreen.tap(...at);
    await page.clock.runFor(300);
    await page.touchscreen.tap(...at);
    await expect.poll(() => keys.length).toBeGreaterThan(0);
    await page.clock.runFor(2000);
    expect(keys).toHaveLength(1);
  });

  test('a tap after that, the keyboard and the tab bar work', async ({ phone }) => {
    const { page } = phone;
    await answers(page, '/api/pandora/play', {});
    const keys = await answers(page, '/api/play/1', {});
    await find(page);
    await page.clock.install();
    const key = page.locator('#presets .preset').first();
    const start = async (n) => {
      await page.evaluate(() => window.showTab('Browse'));
      await pandoraRow(page, n).locator('.rec-play').click();
      await page.waitForFunction(() => !document.getElementById('panelPlay').hidden);
    };
    // The keyboard, and a screen reader's own press, at once.
    await start(1);
    await page.locator('#presets .preset').first().evaluate((n) => { (n.querySelector('.preset-main') || n).click(); });
    await expect.poll(() => keys.length).toBe(1);
    // A finger, half a second later.
    await start(2);
    await page.clock.runFor(500);
    let b = await key.boundingBox();
    await page.touchscreen.tap(b.x + b.width / 2, b.y + b.height / 2);
    await expect.poll(() => keys.length).toBe(2);
    // The tab opened by hand takes a finger at once.
    await page.locator('#tabBrowse').click();
    await page.locator('#tabPlay').click();
    b = await key.boundingBox();
    await page.touchscreen.tap(b.x + b.width / 2, b.y + b.height / 2);
    await expect.poll(() => keys.length).toBe(3);
  });
});

test.describe('the line itself', () => {
  test.describe('with the speaker\'s own words', () => {
    test.use({ phoneLayout: 'unset', viewport: { width: 320, height: 700 } });
    for (const [what, error] of [
      ['a word of 55 characters stays inside the page', 'x'.repeat(55)],
      ['markup is shown as text', '<b>refused</b><img src=x>'],
    ]) {
      test(what, async ({ phone }) => {
        const { page } = phone;
        await expect(page.locator('html')).toHaveClass(/(^|\s)ui2(\s|$)/);
        await answers(page, '/api/pandora/play', { status: 502, body: { error } });
        await find(page);
        const note = pandoraRow(page, 2).locator(ERR);
        await pandoraRow(page, 2).locator('.rec-play').click();
        await expect(note).toHaveText(error);
        expect(await note.evaluate((n) => n.children.length)).toBe(0);
        expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBe(0);
      });
    }
  });

  test('is not shown when the leading speaker\'s card opens instead', async ({ phone }) => {
    const { page } = phone;
    const follower = { status: 409, body: { error: 'box-grouped', stereo: true, masterName: 'Kitchen', masterIP: '192.0.2.51' } };
    await answers(page, '/api/pandora/play', follower);
    await answers(page, '/api/play', follower);
    await find(page);
    await pandoraRow(page, 2).locator('.rec-play').click();
    await expect(page.locator('#panelPlay')).toBeVisible();
    await expect(page.locator('#moveCard')).toContainText('Kitchen');
    await expect(page.locator(ERR)).toHaveCount(0);
    await page.locator('#moveCard button').click();
    await recentRow(page, 'Jazz24').locator('.rec-play').click();
    await expect(page.locator('#moveCard')).toContainText('Kitchen');
    await expect(page.locator(ERR)).toHaveCount(0);
  });
});
