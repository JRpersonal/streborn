// phone-recent-refresh: the phone remote reads its Recently played list again
// on every song change and twice while it opens (once at start, once on the
// first status poll of a playing speaker). Each read used to draw every row
// from scratch, so a tap on Play or x in that moment hit a row that was gone,
// an open "Clear the list?" snapped shut and an open star question vanished.
// A re-read now keeps every row whose content did not change, and only the
// newest read draws.
//
//   E2E_PORT=4196 npx playwright test specs/phone-recent-refresh.spec.mjs

import { test, expect } from '../fixtures.mjs';
import { PHONE } from '../../testkit/demo-data.mjs';

const ROWS = '#recentList > .station';

// markRows tags every row element, so a later check can tell a kept row from
// one drawn again.
function markRows(page) {
  return page.locator(ROWS).evaluateAll((rows) => rows.forEach((r, i) => { r.testMark = `row${i}`; }));
}
function rowMarks(page) {
  return page.locator('#recentList > *').evaluateAll((rows) => rows.map((r) => r.testMark || ''));
}
function recentReads(handler) {
  return handler.calls.filter((c) => c.method === 'GET' && new URL(c.url).pathname === '/api/recent').length;
}

test('a re-read of an unchanged list keeps every row element', async ({ phone }) => {
  const { page, handler } = phone;
  await expect(page.locator(ROWS)).toHaveCount(3);
  // Both reads of the page's start are done before the rows are marked.
  await expect.poll(() => recentReads(handler)).toBeGreaterThanOrEqual(2);
  await page.waitForLoadState('networkidle');
  await markRows(page);
  const before = recentReads(handler);
  // Two overlapping reads, as at the page's start.
  await page.evaluate(() => Promise.all([window.loadRecent(), window.loadRecent()]));
  expect(recentReads(handler) - before).toBe(2);
  expect(await rowMarks(page)).toEqual(['row0', 'row1', 'row2']);
});

test('a song change draws only the row it changed', async ({ phone }) => {
  const { page, handler } = phone;
  await expect(page.locator(ROWS)).toHaveCount(3);
  await page.waitForLoadState('networkidle');
  await markRows(page);
  // The newest card (the ring's last entry, the list's first row) has a new song.
  const next = PHONE.RECENT.map((e, i, all) => (i === all.length - 1 ? { ...e, track: 'The Demo Band - Evening Light' } : e));
  handler.options.overrides = { ...handler.options.overrides, '/api/recent': { body: next } };
  await page.evaluate(() => window.loadRecent());
  await expect(page.locator(ROWS).first().locator('small')).toHaveText('The Demo Band - Evening Light');
  expect(await rowMarks(page)).toEqual(['', 'row1', 'row2']);
  // The redrawn row still plays. Its Play button is the play glyph, not the
  // word (#1587); the word stays its title and the start of its name.
  const before = handler.calls.length;
  const play = page.locator(ROWS).first().getByRole('button', { name: /^Play: / });
  await expect(play).toHaveAttribute('title', 'Play');
  await expect(play.locator('svg[aria-hidden="true"]')).toHaveCount(1);
  await expect(play).toHaveText('');
  await play.click();
  await expect.poll(() => handler.calls.slice(before)
    .filter((c) => c.method === 'POST' && new URL(c.url).pathname === '/api/play').length).toBe(1);
});

test('an older answer that arrives late does not put an outdated list back', async ({ phone }) => {
  const { page } = phone;
  await expect(page.locator(ROWS)).toHaveCount(3);
  await page.waitForLoadState('networkidle');
  const newer = [...PHONE.RECENT, { ts: '2026-10-23T19:00:00Z', source: 'radio', cardKey: 'r:new', cardName: 'Fresh Demo FM', cardURL: 'http://example.com/new', track: '' }];
  // The first read is held back and then answers with the old list; the second
  // answers at once with the newer one.
  let n = 0;
  let releaseOld;
  const oldHeld = new Promise((r) => { releaseOld = r; });
  await page.route('**/api/recent', async (route) => {
    n += 1;
    if (n === 1) {
      await oldHeld;
      await route.fulfill({ json: PHONE.RECENT });
      return;
    }
    await route.fulfill({ json: newer });
  });
  await page.evaluate(() => { window.olderRead = window.loadRecent(); });
  await expect.poll(() => n).toBe(1);
  await page.evaluate(() => window.loadRecent());
  await expect(page.locator(ROWS)).toHaveCount(4);
  releaseOld();
  // The older read has run to its end, with the old list in hand.
  await page.evaluate(() => window.olderRead);
  expect(await page.locator(ROWS).count()).toBe(4);
  await expect(page.locator(ROWS).first()).toContainText('Fresh Demo FM');
});

test('an open "Clear the list?" stays open over a re-read', async ({ phone }) => {
  const { page } = phone;
  await expect(page.locator(ROWS)).toHaveCount(3);
  await page.waitForLoadState('networkidle');
  await page.locator('#btnRecentClear').click();
  await expect(page.locator('#btnRecentClearNo')).toBeVisible();
  await page.evaluate(() => window.loadRecent());
  await expect(page.locator('#btnRecentClearNo')).toBeVisible();
  await expect(page.locator('#btnRecentClearYes')).toBeVisible();
  await page.locator('#btnRecentClearNo').click();
  await expect(page.locator('#btnRecentClear')).toBeVisible();
});

test.describe('with a favourite in the list', () => {
  test.use({ phoneOverrides: {
    '/api/favorites': { body: [{ stationuuid: 'fav-jazz', name: 'Jazz24', url: 'http://example.com/jazz24' }] },
  } });

  test('an open star question stays open over a re-read, and Keep puts the row back', async ({ phone }) => {
    const { page } = phone;
    await expect(page.locator(ROWS)).toHaveCount(3);
    const star = page.locator(ROWS, { hasText: 'Jazz24' }).locator('.fav-star');
    await expect(star).toBeVisible();
    await page.waitForLoadState('networkidle');
    await star.click();
    const ask = page.locator('#recentList > .fav-confirm');
    await expect(ask).toBeVisible();
    await page.evaluate(() => window.loadRecent());
    await expect(ask).toBeVisible();
    await expect(page.locator(ROWS)).toHaveCount(2);
    await ask.locator('button', { hasText: 'Keep' }).click();
    await expect(page.locator(ROWS)).toHaveCount(3);
    await expect(page.locator('#recentList > .fav-confirm')).toHaveCount(0);
    await expect(page.locator('#recentList > *').nth(1)).toContainText('Jazz24');
  });
});
