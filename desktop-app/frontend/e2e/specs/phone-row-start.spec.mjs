// phone-row-start: what a tapped Recently played or Pandora row of the phone
// remote does between the tap and the speaker's answer. One start per station,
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
// release().
async function answers(page, path, ...list) {
  const got = [];
  const held = [];
  got.release = async () => {
    await expect.poll(() => held.length).toBeGreaterThan(0);
    held.shift()();
  };
  await page.route((u) => u.pathname === path, async (route) => {
    const a = list[Math.min(got.length, list.length - 1)];
    got.push(route.request().postDataJSON());
    if (a.hold) await new Promise((r) => { held.push(r); });
    await (a.abort ? route.abort('connectionrefused')
      : route.fulfill({ status: a.status || 200, contentType: 'application/json', body: JSON.stringify(a.body || { ok: true }) }));
  });
  return got;
}
const REFUSED = { status: 502, body: { error: 'refused' } };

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
    await page.clock.install();
    await page.clock.pauseAt(await page.evaluate(() => Date.now() + 1000));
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
