// phone-find-cards (idea #2586): on the Find tab the favourites, the Pandora
// stations and the music library each have a card of their own, like every
// section on Listen, and a section that has nothing shows no empty card.
//
//   E2E_PORT=4397 npx playwright test specs/phone-find-cards.spec.mjs

import { test, expect } from '../fixtures.mjs';

const cardOf = (page, id) => page.evaluate((x) => {
  const c = document.getElementById(x).closest('.card');
  return c ? c.id : '';
}, id);

async function openFind(page) {
  await expect(page.locator('#presets .preset.has-art')).toHaveCount(6);
  await page.locator('#tabBrowse').click();
  await expect(page.locator('#panelBrowse')).toBeVisible();
}

test.describe('everything set up', () => {
  test.use({ phoneOverrides: { '/api/pandora/stations': { body: { stations: [{ name: 'Lang Lang Radio', location: '1234', type: 'station' }] } } } });

  test('each section stands in its own card, the search hits stay with the search', async ({ phone }) => {
    const { page } = phone;
    await openFind(page);
    for (const id of ['favCard', 'pandoraCard', 'browseCard']) await expect(page.locator(`#${id}`)).toBeVisible();
    expect(await cardOf(page, 'favResults')).toBe('favCard');
    expect(await cardOf(page, 'pandoraResults')).toBe('pandoraCard');
    expect(await cardOf(page, 'browseList')).toBe('browseCard');
    expect(await cardOf(page, 'libResults')).toBe(await cardOf(page, 'q'));
    // The headings start at the same height in their cards.
    const tops = await page.evaluate(() => [['favCard', 'favEdit'], ['pandoraCard', 'lblPandoraSec'], ['browseCard', 'lblBrowseHead']]
      .map(([c, h]) => Math.round(document.getElementById(h).getBoundingClientRect().top - document.getElementById(c).getBoundingClientRect().top)));
    expect(new Set(tops).size).toBe(1);
    if (process.env.SHOOT_DIR) await page.screenshot({ path: `${process.env.SHOOT_DIR}/phone-find-cards.png`, fullPage: true });
  });
});

test.describe('nothing but the search', () => {
  test.use({ phoneOverrides: { '/api/favorites': { body: [] }, '/api/pandora/stations': { status: 404, body: {} }, '/api/library/servers': { status: 500, body: {} } } });

  test('no empty card', async ({ phone }) => {
    const { page } = phone;
    await openFind(page);
    await expect(page.locator('#panelBrowse .card:visible')).toHaveCount(1);
  });
});
