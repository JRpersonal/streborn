// phone-pandora-tap: a row of "Your Pandora stations" on the phone remote plays
// with a tap on its name, like Recently played and the favourites, and does not
// repeat the word Pandora under the heading that says it (discussion #2796).
//
//   E2E_PORT=4198 npx playwright test specs/phone-pandora-tap.spec.mjs

import { test, expect } from '../fixtures.mjs';

const LONG = 'A Station With A Really Long Name That Never Seems To End And Goes On For Quite Some Time And Then Some More Radio';
const stations = ['Shuffle', 'Jazz Radio', LONG].map((name, i) => ({ name, location: String(100 + i), type: 'stationurl', art: '' }));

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
  await expect.poll(() => posts(handler, '/api/pandora/play').length).toBe(1);
  await expect(page.locator('#panelPlay')).toBeVisible();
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
  expect(await name.evaluate((n) => n.scrollHeight - n.clientHeight)).toBeLessThanOrEqual(1);
  const [n, s, r] = [await name.boundingBox(), await row.locator('.fav-star').boundingBox(), await row.boundingBox()];
  expect(s.x).toBeGreaterThanOrEqual(n.x + n.width);
  expect(s.x + s.width).toBeLessThanOrEqual(r.x + r.width + 0.5);
});

test.describe('the speaker refuses', () => {
  test.use({ phoneOverrides: {
    '/api/pandora/stations': { body: { stations } },
    '/api/pandora/play': { status: 502, body: { error: 'refused' } },
  } });
  test('the Find tab stays and says so', async ({ phone }) => {
    const { page } = phone;
    await openList(page);
    await page.getByRole('button', { name: 'Play: Jazz Radio' }).click();
    await expect(page.locator('#searchMsg')).toHaveClass(/bad/);
    await expect(page.locator('#searchMsg')).not.toBeEmpty();
    await expect(page.locator('#panelBrowse')).toBeVisible();
  });
});
