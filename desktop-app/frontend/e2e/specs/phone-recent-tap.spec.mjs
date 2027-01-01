// phone-recent-tap: a row in the phone remote's Recently played list plays
// with a tap on its name, the way a favourite does (discussion #1587). The
// row's separate Play button is gone. A row the page cannot start (a Spotify
// card whose playlist sits on no key) stays plain history and does not look
// tappable, the star, the thumb and the Spotify search are their own controls
// and never play the row, and a finger that scrolls the list starts nothing.
//
//   E2E_PORT=4197 npx playwright test specs/phone-recent-tap.spec.mjs

import { test, expect } from '../fixtures.mjs';
import { PHONE } from '../../testkit/demo-data.mjs';

const ROWS = '#recentList > .station';

const plays = (handler, before) => handler.calls.slice(before)
  .filter((c) => c.method === 'POST' && new URL(c.url).pathname === '/api/play').length;

const lastPlay = (handler) => JSON.parse(handler.calls.filter((c) => c.method === 'POST' && new URL(c.url).pathname === '/api/play').pop().body);

async function ready(page) {
  await expect(page.locator(ROWS)).toHaveCount(3);
  await page.waitForLoadState('networkidle');
}

test('a tap on the name plays the row, and the row has no Play button any more', async ({ phone }) => {
  const { page, handler } = phone;
  await ready(page);
  const row = page.locator(ROWS).filter({ hasText: 'Jazz24' });
  await expect(row.locator('.play-ic')).toHaveCount(0);
  const name = row.getByRole('button', { name: /^Play: Jazz24/ });
  await expect(name).toBeVisible();
  const box = await name.boundingBox();
  expect(box.height).toBeGreaterThanOrEqual(44);
  const before = handler.calls.length;
  await name.click();
  await expect.poll(() => plays(handler, before)).toBe(1);
  expect(lastPlay(handler)).toMatchObject({ url: 'http://example.com/jazz24', title: 'Jazz24' });
});

test('a double tap plays the row once, and it can be tapped again', async ({ phone }) => {
  const { page, handler } = phone;
  await ready(page);
  const name = page.locator(ROWS).filter({ hasText: 'Jazz24' }).locator('.rec-play');
  const before = handler.calls.length;
  await name.dblclick();
  await expect.poll(() => page.evaluate(() => Object.keys(window.rowStarts).length)).toBe(0);
  expect(plays(handler, before)).toBe(1);
  await name.click();
  await expect.poll(() => plays(handler, before)).toBe(2);
});

test('the keyboard plays the row too', async ({ phone }) => {
  const { page, handler } = phone;
  await ready(page);
  const name = page.locator(ROWS).filter({ hasText: 'Jazz24' }).getByRole('button', { name: /^Play: Jazz24/ });
  const before = handler.calls.length;
  await name.focus();
  await page.keyboard.press('Enter');
  await expect.poll(() => plays(handler, before)).toBe(1);
});

test('the thumb, the Spotify search and the remove button never play the row', async ({ phone }) => {
  const { page, handler } = phone;
  await ready(page);
  const row = page.locator(ROWS).filter({ hasText: 'Jazz24' });
  // They sit beside the name, never inside its button.
  await expect(row.locator('.rec-play button, .rec-play a')).toHaveCount(0);
  await expect(row.locator('.rec-spsearch')).toHaveCount(1);
  const before = handler.calls.length;
  await row.locator('button.ss-thumb').click();
  // The thumb's own save request has gone out, so its press is fully handled.
  await expect.poll(() => handler.calls.slice(before).filter((c) => new URL(c.url).pathname.startsWith('/api/saved-songs')).length).toBeGreaterThan(0);
  expect(plays(handler, before)).toBe(0);
});

for (const lang of ['en', 'ar']) {
  test.describe(`at 320 px, ${lang}`, () => {
    test.use({ viewport: { width: 320, height: 844 }, phoneLang: lang });
    test('a row is removed with the wastebasket, not a cross', async ({ phone }) => {
      const { page } = phone;
      await ready(page);
      const label = await page.evaluate(() => window.T.recDel);
      const del = page.locator(ROWS).getByRole('button', { name: `${label}: Jazz24` });
      await expect(del).toHaveText('');
      await expect(del.locator('svg path')).toHaveAttribute('d', 'M4 7h16M9 7V4h6v3M6.5 7l1 13h9l1-13M10 11v5M14 11v5');
      const b = await del.boundingBox();
      const g = await del.locator('svg').boundingBox();
      expect(Math.min(b.width, b.height)).toBeGreaterThanOrEqual(44);
      expect(Math.abs(b.x + b.width / 2 - g.x - g.width / 2)).toBeLessThan(1);
      expect(Math.abs(b.y + b.height / 2 - g.y - g.height / 2)).toBeLessThan(1);
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(320);
    });
  });
}

test('a row the page cannot start stays plain history', async ({ phone }) => {
  const { page, handler } = phone;
  await ready(page);
  const spotify = { ts: '2026-10-23T19:10:00Z', source: 'spotify', cardKey: 'spotify:playlist:demo-not-on-a-key', cardName: 'Demo Playlist Not On A Key', cardURL: '', track: 'The Demo Band - Paper Moon' };
  handler.options.overrides = { ...handler.options.overrides, '/api/recent': { body: [...PHONE.RECENT, spotify] } };
  await page.evaluate(() => window.loadRecent());
  const row = page.locator(ROWS).filter({ hasText: 'Demo Playlist Not On A Key' });
  await expect(row).toHaveCount(1);
  await expect(row.locator('.rec-play')).toHaveCount(0);
  await expect(row.locator('.sname')).toHaveJSProperty('tagName', 'DIV');
  await expect(row.locator('.sname')).toHaveCSS('cursor', 'auto');
  // Its song can still be searched and saved.
  await expect(row.locator('.rec-spsearch')).toHaveCount(1);
});

test('a finger that scrolls across a row starts nothing', async ({ phone }) => {
  const { page, handler } = phone;
  await ready(page);
  const name = page.locator(ROWS).filter({ hasText: 'Jazz24' }).getByRole('button', { name: /^Play: Jazz24/ });
  await name.scrollIntoViewIfNeeded();
  const b = await name.boundingBox();
  const x = b.x + b.width / 2;
  const y = b.y + b.height / 2;
  const cdp = await page.context().newCDPSession(page);
  const before = handler.calls.length;
  await cdp.send('Input.dispatchTouchEvent', { type: 'touchStart', touchPoints: [{ x, y }] });
  for (let i = 1; i <= 8; i += 1) {
    await cdp.send('Input.dispatchTouchEvent', { type: 'touchMove', touchPoints: [{ x, y: y - i * 15 }] });
  }
  await cdp.send('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [] });
  // A list reload queued after the touch has answered, so any click the touch
  // could have caused has run by now.
  await page.evaluate(() => window.loadRecent());
  await expect.poll(() => handler.calls.slice(before).filter((c) => new URL(c.url).pathname === '/api/recent').length).toBeGreaterThan(0);
  expect(plays(handler, before)).toBe(0);
});
