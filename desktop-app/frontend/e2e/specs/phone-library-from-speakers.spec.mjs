// The way from the Speakers tab to the music (discussion #3064): a user added
// their media server there and looked for their folders on the same card, which
// only had its name and Remove. The name of an added server now opens its
// folders on the Find tab.
//
//   E2E_PORT=4464 npx playwright test specs/phone-library-from-speakers.spec.mjs
//   SHOOT_DIR=<dir> also saves pictures of the whole Speakers tab.

import { test, expect } from '../fixtures.mjs';

const LONG = 'Synology DiskStation in the basement, music and audiobooks of the whole family';
// The speaker and the browse list may write one id differently (udnKey in Go).
const NAS = { id: 'demo-nas-1', friendlyName: LONG, enabled: true };
const OFFERED = { id: 'demo-nas-2', friendlyName: 'FRITZ!Box 7590', enabled: false };
const LISTED = { udn: 'uuid:DEMO-NAS-1', name: LONG };
const OTHER = { udn: 'uuid:demo-nas-3', name: 'Other server' };
const FOLDERS = { folders: Array.from({ length: 30 }, (_, i) => ({ id: `f${i}`, title: `Folder ${i + 1}` })), tracks: [], count: 30, total: 30 };

const overrides = (listed) => ({
  '/api/box/mediaservers': { body: { servers: [NAS, OFFERED] } },
  '/api/library/servers': { body: listed },
});
const opener = (page) => page.getByRole('button', { name: `Browse the library: ${LONG}` });

async function openSpeakers(page, reply = FOLDERS) {
  const asked = [];
  await page.route('**/api/library/browse*', (route) => {
    asked.push(new URL(route.request().url()).searchParams);
    return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(reply) });
  });
  await page.locator('#tabSpeakers').click();
  await expect(page.locator('#musicLibList .row')).toHaveCount(2);
  return asked;
}

async function onBrowseCard(page) {
  await expect(page.locator('#panelBrowse')).toBeVisible();
  await expect(page.locator('#tabBrowse')).toHaveAttribute('aria-selected', 'true');
  await expect(page.locator('#browseCard')).toBeFocused();
  await expect(page.locator('#browseCard')).toBeInViewport();
}

for (const layout of ['classic', 'unset']) {
  test.describe(`an added server, ${layout} layout`, () => {
    test.use({ phoneLayout: layout, phoneOverrides: overrides([OTHER, LISTED]) });

    test('its name opens its folders on the Find tab', async ({ phone }) => {
      const { page } = phone;
      const asked = await openSpeakers(page);
      await opener(page).click();
      await onBrowseCard(page);
      await expect(page.locator('#browseList .station')).toHaveCount(30);
      await expect(page.locator('#browsePath')).toHaveText(LONG);
      expect(asked.map((q) => [q.get('udn'), q.get('id')])).toEqual([[LISTED.udn, '0']]);
      // The card's top is on screen, its folders below it.
      await expect.poll(() => page.evaluate(() => Math.round(document.getElementById('browseCard').getBoundingClientRect().top))).toBeLessThan(200);
      await expect(page.locator('#browseList .station').first()).toBeInViewport();

      // Back: out of the server, then to Listen, as before.
      expect(await page.evaluate(() => window.strBack())).toBe(true);
      await expect(page.locator('#browseNav')).toBeHidden();
      await expect(page.locator('#panelBrowse')).toBeVisible();
      expect(await page.evaluate(() => window.strBack())).toBe(true);
      await expect(page.locator('#panelPlay')).toBeVisible();
    });

    for (const width of [360, 430, 820]) {
      test(`a long name at ${width} px, ${layout} layout`, async ({ phone }) => {
        const { page } = phone;
        await page.setViewportSize({ width, height: 900 });
        await openSpeakers(page);
        const name = await opener(page).boundingBox();
        const remove = await page.locator('#musicLibList .btn').first().boundingBox();
        expect(name.height).toBeGreaterThanOrEqual(44);
        expect(remove.x).toBeGreaterThanOrEqual(name.x + name.width);
        const span = page.locator('.mlib-open span').first();
        expect(await span.evaluate((e) => e.scrollWidth <= e.clientWidth + 1)).toBe(true);
        expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
        if (process.env.SHOOT_DIR) await page.screenshot({ path: `${process.env.SHOOT_DIR}/speakers-${layout}-${width}.png`, fullPage: true });
      });
    }
  });
}

test.describe('an added server', () => {
  test.use({ phoneOverrides: overrides([LISTED]) });

  test('works from the keyboard; one that is not added stays plain text', async ({ phone }) => {
    const { page } = phone;
    await openSpeakers(page);
    const row = page.locator('#musicLibList .row').nth(1);
    await expect(row.getByRole('button')).toHaveText(['Add']);
    await expect(row.locator('.cut1')).toHaveText(OFFERED.friendlyName);
    await opener(page).focus();
    await page.keyboard.press('Enter');
    await onBrowseCard(page);
    await expect(page.locator('#browseList .station')).toHaveCount(30);
  });

  test('switched off: the library card says so', async ({ phone }) => {
    const { page } = phone;
    await openSpeakers(page, { offline: true, server: LONG });
    await opener(page).click();
    await onBrowseCard(page);
    await expect(page.locator('#browseMsg')).toContainText('is unavailable');
    await expect(page.locator('#browseMsg')).toBeInViewport();
  });
});

test.describe('a server the Find tab does not list', () => {
  test.use({ phoneOverrides: overrides([]) });

  test('still leads to the library card, and opens once it is listed', async ({ phone }) => {
    const { page } = phone;
    const asked = await openSpeakers(page);
    await opener(page).click();
    await onBrowseCard(page);
    await expect(page.locator('#browseNoSrvMsg')).toBeVisible();
    expect(asked).toEqual([]);

    // Added a moment ago: the page's list is old, the speaker's is not.
    await page.locator('#tabSpeakers').click();
    phone.handler.options.overrides['/api/library/servers'] = { body: [LISTED] };
    await opener(page).click();
    await expect(page.locator('#browseList .station')).toHaveCount(30);
  });
});
