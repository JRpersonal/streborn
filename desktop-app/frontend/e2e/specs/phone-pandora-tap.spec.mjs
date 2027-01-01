// phone-pandora-tap: a row of "Your Pandora stations" on the phone remote plays
// with a tap on its name, like Recently played and the favourites, and does not
// repeat the word Pandora under the heading that says it (discussion #2796).
//
//   E2E_PORT=4198 npx playwright test specs/phone-pandora-tap.spec.mjs

import { test, expect } from '../fixtures.mjs';

const LONG = 'A Station With A Really Long Name That Never Seems To End And Goes On For Quite Some Time And Then Some More Radio';
const stations = ['Shuffle', 'Jazz Radio', LONG].map((name, i) => ({ name, location: String(100 + i), type: 'stationurl', art: '' }));

// The last one has no name of its own, only the itemName the speaker gave it.
const ITEM_ONLY = { itemName: 'Blues Radio', location: '103', type: 'stationurl', art: '' };
const sent = (handler) => posts(handler, '/api/pandora/play').map((c) => JSON.parse(c.body));
const posts = (handler, path) => handler.calls.filter((c) => c.method === 'POST' && new URL(c.url).pathname === path);

async function openList(page) {
  await page.evaluate(() => window.showTab('Browse'));
  await expect(page.locator('#pandoraResults > .station')).toHaveCount(3);
  await page.waitForLoadState('networkidle');
}

test.use({ viewport: { width: 360, height: 844 }, phoneOverrides: {
  '/api/pandora/stations': { body: { stations } },
  '/api/pandora/play': { body: { ok: true } },
} });

test('a row is the name and its star, and a tap on the name plays it', async ({ phone }) => {
  const { page, handler } = phone;
  await openList(page);
  const list = page.locator('#pandoraResults');
  await expect(list).not.toContainText('Pandora');
  await expect(list.locator('.play-ic')).toHaveCount(0);
  const name = list.getByRole('button', { name: 'Play: Jazz Radio' });
  expect((await name.boundingBox()).height).toBeGreaterThanOrEqual(44);
  await name.click();
  await expect.poll(() => sent(handler)).toEqual([{ location: '101', name: 'Jazz Radio', type: 'stationurl' }]);
  await expect(page.locator('#panelPlay')).toBeVisible();
});

test('a tapped row shows that it is pressed', async ({ phone }) => {
  const { page } = phone;
  await openList(page);
  const [before, pressed] = await page.getByRole('button', { name: 'Play: Jazz Radio' }).evaluate((n) => {
    const was = getComputedStyle(n).opacity;
    n.click();
    return [was, getComputedStyle(n).opacity].map(Number);
  });
  expect(pressed).toBeLessThan(before);
});

test('a double tap starts the station once, and the row can be tapped again', async ({ phone }) => {
  const { page, handler } = phone;
  await openList(page);
  const name = page.locator('#pandoraResults > .station').filter({ hasText: 'Jazz Radio' }).locator('.rec-play');
  await name.evaluate((n) => { n.click(); n.click(); });
  await expect(page.locator('#panelPlay')).toBeVisible();
  // The answer is in, the double tap may still be under way.
  await name.evaluate((n) => n.click());
  await expect.poll(() => page.evaluate(() => Object.keys(window.rowStarts).length)).toBe(0);
  expect(sent(handler)).toHaveLength(1);
  await page.evaluate(() => window.showTab('Browse'));
  await name.click();
  await expect.poll(() => sent(handler).length).toBe(2);
});

test.describe('a station with only an itemName', () => {
  test.use({ phoneOverrides: {
    '/api/pandora/stations': { body: { stations: [...stations.slice(0, 2), ITEM_ONLY] } },
    '/api/pandora/play': { body: { ok: true } },
  } });
  test('plays under that name', async ({ phone }) => {
    const { page, handler } = phone;
    await openList(page);
    await page.getByRole('button', { name: 'Play: Blues Radio' }).click();
    await expect(page.locator('#status')).toContainText('Blues Radio');
    expect(sent(handler)).toEqual([{ location: '103', name: 'Blues Radio', type: 'stationurl' }]);
  });
});

test('the keyboard plays the row too', async ({ phone }) => {
  const { page, handler } = phone;
  await openList(page);
  await page.getByRole('button', { name: 'Play: Shuffle' }).focus();
  await page.keyboard.press('Enter');
  await expect.poll(() => posts(handler, '/api/pandora/play').length).toBe(1);
});

test('the star keeps the station and plays nothing', async ({ phone }) => {
  const { page, handler } = phone;
  await openList(page);
  await expect(page.locator('#pandoraResults .rec-play button')).toHaveCount(0);
  await page.locator('#pandoraResults > .station').filter({ hasText: 'Jazz Radio' }).locator('.fav-star').click();
  await expect.poll(() => posts(handler, '/api/favorites').length).toBe(1);
  expect(posts(handler, '/api/pandora/play')).toHaveLength(0);
});

test('a long name is shown in full beside its star', async ({ phone }) => {
  const { page } = phone;
  await openList(page);
  const row = page.locator('#pandoraResults > .station').filter({ hasText: LONG });
  const name = row.locator('.rec-play');
  // The text's own lines against the box that may cut them off.
  const cut = await row.locator('.rec-play > span:last-child').evaluate((n) => {
    const text = document.createRange();
    text.selectNodeContents(n);
    return Math.max(text.getBoundingClientRect().bottom - n.getBoundingClientRect().bottom, n.scrollHeight - n.offsetHeight);
  });
  expect(cut).toBeLessThanOrEqual(1);
  const [n, s, r] = [await name.boundingBox(), await row.locator('.fav-star').boundingBox(), await row.boundingBox()];
  expect(s.x).toBeGreaterThanOrEqual(n.x + n.width);
  expect(s.x + s.width).toBeLessThanOrEqual(r.x + r.width + 0.5);
});

// onScreen: the element's middle is in the window and nothing, the tab bar
// included, lies over it.
const onScreen = (loc) => loc.evaluate((n) => {
  const r = n.getBoundingClientRect();
  const top = document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2);
  return !!top && n.contains(top);
});

test.describe('the speaker refuses', () => {
  const many = Array.from({ length: 20 }, (_, i) => ({ name: `Station ${i + 1}`, location: String(200 + i), type: 'stationurl', art: '' }));
  const refuse = (status, body) => ({ '/api/pandora/stations': { body: { stations: many } }, '/api/pandora/play': { status, body } });
  test.use({ phoneOverrides: refuse(502, { error: 'refused' }) });

  test('the tapped row says so where the tap was, and a new tap tries again', async ({ phone }) => {
    const { page, handler } = phone;
    await page.evaluate(() => window.showTab('Browse'));
    for (const n of [10, 1]) {
      const row = page.locator('#pandoraResults > .station').nth(n - 1);
      // The row ends right at the tab bar, so its line starts out under it.
      await row.locator('.rec-play').evaluate((x) => {
        const r = x.closest('.station').getBoundingClientRect();
        window.scrollBy(0, r.bottom - document.querySelector('.tabbar').getBoundingClientRect().top);
        x.click();
      });
      const note = row.getByRole('status');
      await expect(note).toHaveText('Could not start');
      await expect(page.locator('#panelBrowse')).toBeVisible();
      expect(await onScreen(note)).toBe(true);
      // Its own line under the name and the star, which stay where they were.
      const [b, s] = [await note.boundingBox(), await row.locator('.fav-star').boundingBox()];
      expect(b.y).toBeGreaterThanOrEqual(s.y + s.height);
    }
    const row = page.locator('#pandoraResults > .station').first();
    await expect.poll(() => page.evaluate(() => Object.keys(window.rowStarts).length)).toBe(0);
    handler.options.overrides = { ...handler.options.overrides, '/api/pandora/play': { body: { ok: true } } };
    await row.locator('.rec-play').click();
    await expect(page.locator('#panelPlay')).toBeVisible();
    // The Find tab is hidden now, so the line is looked for by its class.
    await expect(page.locator('#pandoraResults .rec-err')).toHaveCount(0);
    expect(sent(handler)).toHaveLength(3);
  });

  test('an unreachable speaker frees the row too', async ({ phone }) => {
    const { page, handler } = phone;
    handler.options.overrides = { ...handler.options.overrides, '/api/pandora/play': { abort: true } };
    await page.evaluate(() => window.showTab('Browse'));
    const row = page.locator('#pandoraResults > .station').first();
    await row.locator('.rec-play').click();
    await expect(row.getByRole('status')).toHaveText('Could not start');
    await expect.poll(() => page.evaluate(() => Object.keys(window.rowStarts).length)).toBe(0);
  });

  test('a Recently played station says so in its row', async ({ phone }) => {
    const { page, handler } = phone;
    const card = { ts: '2026-10-23T19:10:00Z', source: 'pandora', cardKey: 'pandora:101', cardName: 'Jazz Radio', cardURL: '101', itemType: 'stationurl', track: '' };
    handler.options.overrides = { ...handler.options.overrides, '/api/recent': { body: [card] } };
    await page.evaluate(() => window.loadRecent());
    const row = page.locator('#recentList > .station');
    await row.getByRole('button', { name: /^Play: Jazz Radio/ }).click();
    await expect(row.getByRole('status')).toHaveText('Could not start');
    expect(await onScreen(row.getByRole('status'))).toBe(true);
  });

  test('a favourite says so at the top, scrolled into view', async ({ phone }) => {
    const { page, handler } = phone;
    handler.options.favorites = many.map((s) => ({ stationuuid: `pandora:${s.location}`, name: s.name, source: 'pandora', location: s.location, itemType: s.type }));
    await page.evaluate(() => { window.showTab('Browse'); return window.loadFavorites(); });
    await page.locator('#favResults .fav-play').last().click();
    const msg = page.locator('#searchMsg');
    await expect(msg).toHaveText('Could not start');
    expect(await onScreen(msg)).toBe(true);
  });

  test.describe('as half of a broken pair', () => {
    test.use({ phoneOverrides: refuse(409, { error: 'stereo-incomplete' }) });
    test('the row says that', async ({ phone }) => {
      const { page } = phone;
      await page.evaluate(() => window.showTab('Browse'));
      const row = page.locator('#pandoraResults > .station').last();
      await row.locator('.rec-play').click();
      await expect(row.getByRole('status')).toHaveText(await page.evaluate(() => window.T.pairBroken));
    });
  });
});

test.describe('the speaker never answers', () => {
  test('the row is free again after half a minute', async ({ phone }) => {
    const { page } = phone;
    await openList(page);
    await page.clock.install();
    const name = page.getByRole('button', { name: 'Play: Jazz Radio' });
    let asked = 0;
    await page.route('**/api/pandora/play', () => { asked += 1; });
    await name.click();
    await expect.poll(() => asked).toBe(1);
    await page.clock.runFor(29_000);
    await name.click();
    expect(asked).toBe(1);
    await page.clock.runFor(2_000);
    await name.click();
    await expect.poll(() => asked).toBe(2);
  });
});
