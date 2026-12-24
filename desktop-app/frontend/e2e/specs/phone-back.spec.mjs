// phone-back: window.strBack(), which the mobile app asks when the phone's
// Back key is pressed. It undoes the innermost step (a menu, an editor, a
// question, a library folder, a tab) and answers true, or answers false when
// only leaving the page is left. It never sends the speaker a command.
//
//   E2E_PORT=4196 npx playwright test specs/phone-back.spec.mjs

import { test, expect } from '../fixtures.mjs';
import { PHONE } from '../../testkit/demo-data.mjs';

const back = (page) => page.evaluate(() => window.strBack());

async function booted(page) {
  await expect(page.locator('#presets .preset.has-art')).toHaveCount(6);
}

async function openFind(page) {
  await booted(page);
  await page.locator('#tabBrowse').click();
  await expect(page.locator('#panelBrowse')).toBeVisible();
}

// Every request that could change something on the speaker.
function commands(page) {
  const seen = [];
  page.on('request', (r) => { if (r.method() !== 'GET') seen.push(`${r.method()} ${r.url()}`); });
  return seen;
}

test('on Play with nothing open there is no step to undo', async ({ phone }) => {
  const { page } = phone;
  await booted(page);
  expect(await back(page)).toBe(false);
  await expect(page.locator('#panelPlay')).toBeVisible();
});

test('from any other tab it goes to Play, then leaves', async ({ phone }) => {
  const { page } = phone;
  await booted(page);
  for (const t of ['Browse', 'Speakers', 'More']) {
    await page.locator(`#tab${t}`).click();
    await expect(page.locator(`#panel${t}`)).toBeVisible();
    expect(await back(page)).toBe(true);
    await expect(page.locator('#panelPlay')).toBeVisible();
    await expect(page.locator('#tabPlay')).toHaveAttribute('aria-selected', 'true');
    expect(await back(page)).toBe(false);
  }
});

test('the Aa menu closes first, the tab stays', async ({ phone }) => {
  const { page } = phone;
  await booted(page);
  await page.locator('#tabMore').click();
  await page.locator('#a11yTrigger').click();
  await expect(page.locator('#a11yMenu')).toBeVisible();
  expect(await back(page)).toBe(true);
  await expect(page.locator('#a11yMenu')).toBeHidden();
  await expect(page.locator('#a11yTrigger')).toHaveAttribute('aria-expanded', 'false');
  await expect(page.locator('#panelMore')).toBeVisible();
});

test('the key actions menu and the transfer card close', async ({ phone }) => {
  const { page } = phone;
  const sent = commands(page);
  await booted(page);
  await page.locator('#btnKeyActs').click();
  await expect(page.locator('#keyActsMenu')).toBeVisible();
  expect(await back(page)).toBe(true);
  await expect(page.locator('#keyActsMenu')).toBeHidden();
  await page.locator('#btnKeyActs').click();
  await page.locator('#btnXfer').click();
  await expect(page.locator('#xferCard')).toBeVisible();
  expect(await back(page)).toBe(true);
  await expect(page.locator('#xferCard')).toBeHidden();
  expect(await back(page)).toBe(false);
  expect(sent).toEqual([]);
});

test('the key editor closes without saving, also from its Clear question', async ({ phone }) => {
  const { page } = phone;
  const sent = commands(page);
  await booted(page);
  const more = page.locator('#presets .preset .ren').first();
  await more.click();
  await page.locator('#presets .renin').fill('Something else');
  expect(await back(page)).toBe(true);
  await expect(page.locator('#presets .renaming')).toHaveCount(0);
  await expect(page.locator('#presets')).not.toContainText('Something else');
  await more.click();
  await page.locator('#presets .renclr').click();
  await expect(page.locator('#presets .renaming .danger')).toBeVisible();
  expect(await back(page)).toBe(true);
  await expect(page.locator('#presets .renaming')).toHaveCount(0);
  expect(await back(page)).toBe(false);
  expect(sent).toEqual([]);
});

test('the alarm editor and the clear-the-list question close', async ({ phone }) => {
  const { page } = phone;
  const sent = commands(page);
  await booted(page);
  await page.locator('#btnAlarmAdd').click();
  await expect(page.locator('#btnAlarmCancel')).toBeVisible();
  expect(await back(page)).toBe(true);
  await expect(page.locator('#btnAlarmCancel')).toHaveCount(0);
  await page.locator('#btnRecentClear').click();
  await expect(page.locator('#btnRecentClearNo')).toBeVisible();
  expect(await back(page)).toBe(true);
  await expect(page.locator('#btnRecentClear')).toBeVisible();
  expect(await back(page)).toBe(false);
  expect(sent).toEqual([]);
});

test('an editor left open on another tab is not in the way', async ({ phone }) => {
  const { page } = phone;
  await booted(page);
  await page.locator('#btnAlarmAdd').click();
  await page.locator('#tabMore').click();
  expect(await back(page)).toBe(true);
  await expect(page.locator('#panelPlay')).toBeVisible();
  await expect(page.locator('#btnAlarmCancel')).toBeVisible();
});

test('the key picker goes back to the results, then to Play', async ({ phone }) => {
  const { page } = phone;
  await openFind(page);
  await page.locator('#q').fill('rock');
  await page.locator('#btnSearch').click();
  await expect(page.locator('#results .station')).toHaveCount(PHONE.STATIONS.length);
  await page.evaluate(() => window.openSlotPicker(0));
  await expect(page.locator('#results .slotpick')).toBeVisible();
  expect(await back(page)).toBe(true);
  await expect(page.locator('#results .slotpick')).toHaveCount(0);
  await expect(page.locator('#results .station')).toHaveCount(PHONE.STATIONS.length);
  expect(await back(page)).toBe(true);
  await expect(page.locator('#panelPlay')).toBeVisible();
});

test('favourites: the remove question closes with Keep, Edit mode ends', async ({ phone }) => {
  const { page } = phone;
  const sent = commands(page);
  await openFind(page);
  const rows = page.locator('#favResults > *');
  const n = await rows.count();
  expect(n).toBeGreaterThan(1);
  await page.locator('#favResults .fav-star').first().click();
  await expect(page.locator('#favResults > .fav-confirm')).toBeVisible();
  expect(await back(page)).toBe(true);
  await expect(page.locator('#favResults > .fav-confirm')).toHaveCount(0);
  await expect(rows).toHaveCount(n);
  await page.locator('#favEdit').click();
  await expect(page.locator('#favEdit')).toHaveText('Done');
  expect(await back(page)).toBe(true);
  await expect(page.locator('#favEdit')).toHaveText('Edit');
  await expect(page.locator('#panelBrowse')).toBeVisible();
  expect(sent).toEqual([]);
});

test('the library goes up folder by folder, then to Play', async ({ phone }) => {
  const { page } = phone;
  const folders = { 0: [{ id: 'art', title: 'Ada Demo Trio' }], art: [{ id: 'night', title: 'Night Lines' }] };
  await page.route('**/api/library/browse*', (route) => {
    const list = folders[new URL(route.request().url()).searchParams.get('id') || '0'] || [];
    return route.fulfill({ status: 200, contentType: 'application/json',
      body: JSON.stringify({ server: 'Demo NAS', folders: list, tracks: [], total: list.length, start: 0, count: list.length }) });
  });
  const sent = commands(page);
  await openFind(page);
  const row = (title) => page.locator('#browseList .station', { hasText: title });
  await page.locator('#browseSrv button').first().click();
  await row('Ada Demo Trio').locator('button').click();
  await expect(row('Night Lines')).toBeVisible();
  expect(await back(page)).toBe(true);
  await expect(row('Ada Demo Trio')).toBeVisible();
  await expect(page.locator('#panelBrowse')).toBeVisible();
  expect(await back(page)).toBe(true);
  await expect(page.locator('#browseNav')).toBeHidden();
  await expect(page.locator('#panelBrowse')).toBeVisible();
  expect(await back(page)).toBe(true);
  await expect(page.locator('#panelPlay')).toBeVisible();
  expect(await back(page)).toBe(false);
  expect(sent).toEqual([]);
});

test('UI 2.0 preview: the speaker list closes before the tab changes', async ({ phone }) => {
  const { page } = phone;
  await page.addInitScript(() => { try { localStorage.setItem('str.ui2Preview', '1'); } catch (e) { /* none */ } });
  await page.reload();
  await expect(page.locator('html')).toHaveClass(/(^|\s)ui2(\s|$)/);
  await booted(page);
  await page.locator('#tabSpeakers').click();
  await page.locator('#dev').click();
  await expect(page.locator('#u2List')).toBeVisible();
  expect(await back(page)).toBe(true);
  await expect(page.locator('#u2List')).toBeHidden();
  await expect(page.locator('#dev')).toHaveAttribute('aria-expanded', 'false');
  await expect(page.locator('#panelSpeakers')).toBeVisible();
  expect(await back(page)).toBe(true);
  await expect(page.locator('#panelPlay')).toBeVisible();
  expect(await back(page)).toBe(false);
});
