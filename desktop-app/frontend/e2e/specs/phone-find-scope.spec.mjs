// phone-find-scope: the Find tab of the phone remote while the music library
// is still being searched, and the "Search in" picker that chooses what a
// search covers (discussion #1710). Station hits came back at once and the
// library ones 15 to 20 s later with nothing on screen in between, so people
// left before their music turned up. The library section now says it is
// still searching, and the picker under the search field offers both,
// stations only and the music library only. Its album, artist and track
// choices are gone (#2632): the library search covers all three at once.
// #2632 moved the library hits above the favourites (an album search answered
// out of sight) and made every search end in rows or a line, and #1587 asked
// for edits to clear a stale line and an emptied box to clear the list.

import { test, expect } from '../fixtures.mjs';
import { PHONE } from '../../testkit/demo-data.mjs';

const SONG = { title: 'Morning Light', artist: 'The Demo Band', album: 'Demo Album', server: 'Living Room NAS',
  url: 'http://192.0.2.60:9790/music/morning-light.flac', mime: 'audio/flac' };

// holdLibrary answers the library search only when release() is called, and
// records every request it got.
async function holdLibrary(page, answer) {
  const seen = [];
  let release;
  const gate = new Promise((r) => { release = r; });
  await page.route('**/api/library/search**', async (route) => {
    seen.push(new URL(route.request().url()));
    await gate;
    await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(answer) });
  });
  return { seen, release: () => release() };
}

async function openFind(page) {
  await expect(page.locator('#presets .preset.has-art')).toHaveCount(6);
  await page.locator('#tabBrowse').click();
  await expect(page.locator('#panelBrowse')).toBeVisible();
  // The picker shows once the server list said a music server is known.
  await expect(page.locator('#libField')).toBeVisible();
}

const radioCalls = (handler) => handler.calls.filter((c) => /radio-browser\.info/.test(c.url)).length;

test.describe('Find, a music server known', () => {
  test('says the library is still being searched, then shows its hits', async ({ phone }) => {
    const { page } = phone;
    const lib = await holdLibrary(page, { registered: 1, results: [SONG] });
    await openFind(page);
    await expect(page.locator('#libField')).toHaveValue('any');
    await page.locator('#q').fill('light');
    await page.locator('#btnSearch').click();
    await expect(page.locator('#results .station')).toHaveCount(PHONE.STATIONS.length);
    await expect(page.locator('#lblLibSec')).toHaveText('From your music library');
    await expect(page.locator('#libMsg')).toHaveText('Searching your music library…');
    lib.release();
    await expect(page.locator('#libResults .station')).toHaveCount(1);
    await expect(page.locator('#libResults .station')).toContainText('Morning Light');
    await expect(page.locator('#libMsg')).toBeHidden();
  });

  test('a miss replaces the searching line with the nothing-found note', async ({ phone }) => {
    const { page } = phone;
    const lib = await holdLibrary(page, { registered: 1, results: [] });
    await openFind(page);
    await page.locator('#q').fill('nothing');
    await page.locator('#btnSearch').click();
    await expect(page.locator('#libMsg')).toHaveText('Searching your music library…');
    lib.release();
    await expect(page.locator('#libMsg')).toHaveText('Nothing found on your media servers.');
  });

  test('a miss names the servers searched, and the one that was away (#2632)', async ({ phone }) => {
    const { page } = phone;
    const lib = await holdLibrary(page, { registered: 2, results: [], searched: ['Living Room NAS'], offline: ['Office PC'] });
    lib.release();
    await openFind(page);
    await page.locator('#q').fill('apple');
    await page.locator('#btnSearch').click();
    await expect(page.locator('#libMsg')).toHaveText('Nothing found on your media servers. Searched: Living Room NAS. Media server unavailable: Office PC. Nothing there was searched, which is not the same as an empty library.');
    if (process.env.E2E_SHOTS) await page.locator('#panelBrowse').screenshot({ path: `${process.env.E2E_SHOTS}/find-miss.png` });
  });

  test('stations only skips the library, and the choice is kept', async ({ phone }) => {
    const { page, handler } = phone;
    const lib = await holdLibrary(page, { registered: 1, results: [SONG] });
    lib.release();
    await openFind(page);
    await page.locator('#libField').selectOption('stations');
    await page.locator('#q').fill('rock');
    await page.locator('#btnSearch').click();
    await expect(page.locator('#results .station')).toHaveCount(PHONE.STATIONS.length);
    expect(lib.seen.length, 'the library was searched').toBe(0);
    await expect(page.locator('#lblLibSec')).toBeHidden();
    expect(radioCalls(handler)).toBeGreaterThan(0);
    await page.reload();
    await openFind(page);
    await expect(page.locator('#libField')).toHaveValue('stations');
  });

  test('the picker offers three choices, and the library searches album, artist and track together (#2632)', async ({ phone }) => {
    const { page, handler } = phone;
    const lib = await holdLibrary(page, { registered: 1, results: [SONG] });
    lib.release();
    await openFind(page);
    await expect(page.locator('#libField option')).toHaveText(['Stations and music library', 'Stations only', 'Music library only']);
    if (process.env.E2E_SHOTS) {
      // A closed select shows one choice; open it as a list for the picture.
      await page.locator('#libField').evaluate((el) => { el.size = 3; });
      await page.locator('#libFieldRow').screenshot({ path: `${process.env.E2E_SHOTS}/phone-find-three-scopes.png` });
      await page.locator('#libField').evaluate((el) => { el.size = 0; });
    }
    await page.locator('#libField').selectOption('lib');
    await page.locator('#q').fill('demo');
    await page.locator('#btnSearch').click();
    await expect(page.locator('#libResults .station')).toHaveCount(1);
    expect(lib.seen.at(-1).searchParams.get('field')).toBe('any');
    expect(radioCalls(handler), 'the station directory was searched').toBe(0);
    await expect(page.locator('#results .station')).toHaveCount(0);
  });

  test('the search box says what it searches, in short words (#2615, #1587)', async ({ phone }) => {
    const { page } = phone;
    const lib = await holdLibrary(page, { registered: 1, results: [] });
    lib.release();
    await openFind(page);
    await expect(page.locator('#lblFind')).toHaveText('Find stations & music');
    const want = { any: 'Station or track', stations: 'Station name', lib: 'Artist or track' };
    for (const [scope, ph] of Object.entries(want)) {
      await page.locator('#libField').selectOption(scope);
      await expect(page.locator('#q')).toHaveAttribute('placeholder', ph);
    }
  });

  test('an album search two servers answer shows its hits in sight, each Play naming its server (#2632)', async ({ phone }) => {
    const { page } = phone;
    const copy = (server, host) => ({ title: 'Big Money', artist: 'The Demo Band', album: 'Power Windows', server,
      url: `http://${host}:9791/music/big-money.flac`, mime: 'audio/flac' });
    const lib = await holdLibrary(page, { registered: 2, results: [copy('Birch', '192.0.2.61'), copy('Cedar', '192.0.2.62')] });
    lib.release();
    await openFind(page);
    await expect(page.locator('#favHead')).toBeVisible();
    await page.locator('#libField').selectOption('lib');
    await page.locator('#q').fill('Power Windows');
    await page.locator('#btnSearch').click();
    const rows = page.locator('#libResults .station');
    await expect(rows).toHaveCount(2);
    // Under the favourites the hits answered out of sight and Search looked
    // dead; they now come first, right under the picker.
    await expect(rows.first()).toBeInViewport();
    const libTop = await rows.first().evaluate((el) => el.getBoundingClientRect().top);
    const favTop = await page.locator('#favHead').evaluate((el) => el.getBoundingClientRect().top);
    expect(libTop, 'the library hits sit under the favourites').toBeLessThan(favTop);
    await expect(rows.nth(0).getByRole('button', { name: 'Play Big Money from Birch' })).toBeVisible();
    await expect(rows.nth(1).getByRole('button', { name: 'Play Big Money from Cedar' })).toBeVisible();
  });

  test('a library search without an answer says so (#2632)', async ({ phone }) => {
    const { page } = phone;
    await page.route('**/api/library/search**', (route) => route.fulfill({ status: 500, body: 'boom' }));
    await openFind(page);
    await page.locator('#libField').selectOption('lib');
    await page.locator('#q').fill('Power Windows');
    await page.locator('#btnSearch').click();
    await expect(page.locator('#libMsg')).toHaveText('The music library did not answer. Search again.');
    await expect(page.locator('#libMsg')).toBeInViewport();
  });

  test('the no-match line goes when the words change, and an emptied box clears the list (#2632, #1587)', async ({ phone }) => {
    const { page } = phone;
    const lib = await holdLibrary(page, { registered: 1, results: [SONG] });
    lib.release();
    await openFind(page);
    await page.locator('#libField').selectOption('stations');
    await page.route(/radio-browser\.info/, (route) => route.fulfill({ status: 200, contentType: 'application/json', body: '[]' }));
    await page.locator('#q').fill('xzx');
    await page.locator('#btnSearch').click();
    await expect(page.locator('#searchMsg')).toHaveText('No station matches.');
    await page.locator('#q').fill('xz');
    await expect(page.locator('#searchMsg')).toHaveText('');
    await page.unroute(/radio-browser\.info/);

    await page.locator('#libField').selectOption('any');
    await page.locator('#q').fill('top 100');
    await page.locator('#btnSearch').click();
    await expect(page.locator('#results .station')).toHaveCount(PHONE.STATIONS.length);
    await expect(page.locator('#libResults .station')).toHaveCount(1);
    await page.locator('#q').fill('');
    await expect(page.locator('#results .station')).toHaveCount(0);
    await expect(page.locator('#libResults .station')).toHaveCount(0);
    await expect(page.locator('#lblLibSec')).toBeHidden();
    await expect(page.locator('#searchMsg')).toHaveText('');
  });
});

test.describe('Find in German at 320px', () => {
  test.use({ phoneLang: 'de', viewport: { width: 320, height: 700 } });

  test('the picker reads German and the tab does not scroll sideways', async ({ phone }) => {
    const { page } = phone;
    const lib = await holdLibrary(page, { registered: 1, results: [] });
    await openFind(page);
    await expect(page.locator('#lblLibIn')).toHaveText('Suchen in');
    await expect(page.locator('#libField option[value="stations"]')).toHaveText('Nur Sender');
    await page.locator('#q').fill('jazz');
    await page.locator('#btnSearch').click();
    await expect(page.locator('#libMsg')).toHaveText('Deine Musikbibliothek wird durchsucht…');
    const w = await page.evaluate(() => document.documentElement.scrollWidth);
    expect(w, 'the Find tab scrolls sideways').toBeLessThanOrEqual(320);
    lib.release();
  });

  test('the search box follows the picker in German', async ({ phone }) => {
    const { page } = phone;
    const lib = await holdLibrary(page, { registered: 1, results: [] });
    lib.release();
    await openFind(page);
    await expect(page.locator('#lblFind')).toHaveText('Sender & Musik finden');
    await page.locator('#libField').selectOption('stations');
    await expect(page.locator('#q')).toHaveAttribute('placeholder', 'Sendername');
    await page.locator('#libField').selectOption('lib');
    await expect(page.locator('#q')).toHaveAttribute('placeholder', 'Interpret, Titel');
  });
});

// The box is narrowest beside a long Search button on a 320px phone. Arial (or
// Liberation Sans, same widths) stands in for the phone's own font, so the
// answer does not depend on the machine. A search field keeps room at its end
// for the clear cross even while it is empty.
const CLEAR_CROSS = 15;
for (const lang of ['en', 'de', 'nl', 'fr', 'es', 'pl', 'cs', 'tr', 'ar', 'ja', 'lt', 'lv', 'uk', 'zh', 'pt', 'sv', 'da', 'nb', 'fi', 'it', 'zh-Hant']) {
  test.describe(`Find at 320px, ${lang}`, () => {
    test.use({ phoneLang: lang, viewport: { width: 320, height: 700 } });

    test('the search box words are not cut off (#1587)', async ({ phone }) => {
      const { page } = phone;
      await openFind(page);
      await page.addStyleTag({ content: '*{font-family:Arial,"Liberation Sans",sans-serif !important}' });
      for (const scope of ['any', 'stations', 'lib']) {
        await page.locator('#libField').selectOption(scope);
        const { text, need, room } = await page.locator('#q').evaluate((q) => {
          const s = getComputedStyle(q);
          const span = document.createElement('span');
          span.style.cssText = `position:absolute;white-space:pre;font-size:${s.fontSize}`;
          span.textContent = q.placeholder;
          document.body.append(span);
          const need = span.getBoundingClientRect().width;
          span.remove();
          return { text: q.placeholder, need, room: q.clientWidth - parseFloat(s.paddingLeft) - parseFloat(s.paddingRight) };
        });
        expect(need, `"${text}" is cut off`).toBeLessThanOrEqual(room - CLEAR_CROSS);
        if (process.env.E2E_SHOTS) await page.locator('.srch').first().screenshot({ path: `${process.env.E2E_SHOTS}/box-${lang}-${scope}.png` });
      }
    });
  });
}

test.describe('Find, no music server', () => {
  test.use({ phoneOverrides: { '/api/library/servers': { body: [] } } });

  test('has no picker and no searching line', async ({ phone }) => {
    const { page } = phone;
    const lib = await holdLibrary(page, { registered: 0, results: [] });
    await expect(page.locator('#presets .preset.has-art')).toHaveCount(6);
    await page.locator('#tabBrowse').click();
    // Without a music server the card names stations only (#1587).
    await expect(page.locator('#lblFind')).toHaveText('Find stations');
    await expect(page.locator('#lblFindSum')).toHaveText(/^Play stations (here|on .+)\.$/);
    await page.locator('#q').fill('rock');
    await page.locator('#btnSearch').click();
    await expect(page.locator('#results .station')).toHaveCount(PHONE.STATIONS.length);
    await expect(page.locator('#libFieldRow')).toBeHidden();
    await expect(page.locator('#libMsg')).toBeHidden();
    // A station search does not mention the library, not after the answer either (#2632).
    const answered = page.waitForResponse('**/api/library/search**');
    lib.release();
    await (await answered).finished();
    // Two frames later the page has handled the answer.
    await page.evaluate(() => new Promise((r) => { requestAnimationFrame(() => requestAnimationFrame(r)); }));
    await expect(page.locator('#lblLibSec')).toBeHidden();
    await expect(page.locator('#libMsg')).toBeHidden();
  });
});

// A search made before any music server was set up asked for stations as well
// and said that no server is there. Then one was added, the picker appeared
// with the choice kept from earlier, and the old answer stood under "Music
// library only" (#2632, v1.22.2).
test.describe('Find, a music server added after the search', () => {
  const server = [{ udn: 'uuid:demo', name: 'Living Room NAS' }];

  async function searchWithoutServer(page, kept) {
    let list = [];
    let answer = { registered: 0, results: [] };
    await page.addInitScript((v) => { try { localStorage.setItem('strFindScope', v); } catch { /* no storage */ } }, kept);
    await page.route('**/api/library/servers**', (r) => r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(list) }));
    await page.route('**/api/library/search**', (r) => r.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(answer) }));
    await page.reload();
    await expect(page.locator('#presets .preset.has-art')).toHaveCount(6);
    await page.locator('#tabBrowse').click();
    await expect(page.locator('#lblFind')).toHaveText('Find stations');
    await page.locator('#q').fill('light');
    await page.locator('#btnSearch').click();
    await expect(page.locator('#results .station')).toHaveCount(PHONE.STATIONS.length);
    await expect(page.locator('#lblLibSec')).toBeHidden();
    await expect(page.locator('#libMsg')).toBeHidden();
    list = server;
    answer = { registered: 1, results: [SONG] };
  }
  const again = (page) => page.evaluate(() => window.loadBrowseServers());

  test('the search on screen runs again with the kept choice', async ({ phone }) => {
    const { page } = phone;
    await searchWithoutServer(page, 'lib');
    await again(page);
    await expect(page.locator('#libField')).toHaveValue('lib');
    await expect(page.locator('#results .station')).toHaveCount(0);
    await expect(page.locator('#libResults .station')).toHaveCount(1);
  });

  test('words edited since are not searched, their old answer goes', async ({ phone }) => {
    const { page } = phone;
    await searchWithoutServer(page, 'lib');
    await page.locator('#q').fill('ligh');
    await again(page);
    await expect(page.locator('#libField')).toBeVisible();
    await expect(page.locator('#results .station')).toHaveCount(0);
    await expect(page.locator('#libResults .station')).toHaveCount(0);
    await expect(page.locator('#lblLibSec')).toBeHidden();
  });

  test('a library answer that brings the picker leaves out the stations', async ({ phone }) => {
    const { page } = phone;
    await searchWithoutServer(page, 'lib');
    // The server list is not read again; the next search answers from it.
    await page.locator('#btnSearch').click();
    await expect(page.locator('#libField')).toBeVisible();
    await expect(page.locator('#libResults .station')).toHaveCount(1);
    await expect(page.locator('#results .station')).toHaveCount(0);
  });
});
