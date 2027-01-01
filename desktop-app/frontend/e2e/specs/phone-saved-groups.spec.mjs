// Saved groups on the phone remote's Speakers tab (#2777): start, stop and
// "starts by itself" for the groups saved in the app.
//
//   E2E_PORT=4198 npx playwright test specs/phone-saved-groups.spec.mjs
//   E2E_SHOTS=<dir> adds pictures.

import { test, expect } from '../fixtures.mjs';

const SHOTS = process.env.E2E_SHOTS;
const card = (page) => page.locator('#savedGroupsCard');
const m = (deviceID, ip, name) => ({ deviceID, ip, name });
const seed = () => ({
  live: [],
  templates: [
    { name: 'Evening', master: m('AAAA', '192.0.2.10', 'Living room'), members: [m('BBBB', '192.0.2.11', 'Kitchen')] },
    { name: 'Party', master: m('AAAA', '192.0.2.10', 'Living room'), members: [m('BBBB', '192.0.2.11', 'Kitchen'), m('CCCC', '192.0.2.12', 'Terrace')] },
  ],
});
const posts = (handler, path) => handler.calls.filter((c) => c.method === 'POST' && c.url.includes(path)).length;

async function open(phone, groups) {
  phone.handler.options.savedGroups = groups;
  await phone.page.evaluate(() => window.loadSavedGroups());
  await phone.page.locator('#tabSpeakers').click();
}

test('no saved group, no card', async ({ phone }) => {
  await phone.page.locator('#tabSpeakers').click();
  await expect(card(phone.page)).toBeHidden();
});

test('a tap starts a group, the next one stops it', async ({ phone }) => {
  const { page, handler } = phone;
  await open(phone, seed());
  await expect(card(page).locator('.sgrow')).toHaveCount(2);
  await expect(card(page)).toContainText('Living room + Kitchen + Terrace');
  await card(page).getByRole('button', { name: 'Start: Evening' }).click();
  await expect(card(page).getByRole('button', { name: 'Stop: Evening' })).toBeEnabled();
  if (SHOTS) await card(page).screenshot({ path: `${SHOTS}/phone-saved-groups.png` });
  await card(page).getByRole('button', { name: 'Stop: Evening' }).click();
  await expect(card(page).getByRole('button', { name: 'Start: Evening' })).toBeEnabled();
  expect(posts(handler, '/api/groupkeys/run')).toBe(2);
});

test('the checkbox switches the automatic start', async ({ phone }) => {
  const { page, handler } = phone;
  await open(phone, seed());
  const box = card(page).getByLabel('Starts by itself when Living room plays').first();
  await box.check();
  await expect(box).toBeChecked();
  expect(posts(handler, '/api/groupkeys/autostart')).toBe(1);
});

test('a refusal says so and leaves the button on Start', async ({ phone }) => {
  const { page } = phone;
  await open(phone, { ...seed(), fail: true });
  await card(page).getByRole('button', { name: 'Start: Evening' }).click();
  await expect(page.locator('#savedGroupsMsg')).toHaveText('That did not work. Try again in a moment.');
  await expect(card(page).getByRole('button', { name: 'Start: Evening' })).toBeEnabled();
});

test('a group is deleted after a question, and its thumbs key is free again', async ({ phone }) => {
  const { page, handler } = phone;
  const groups = { ...seed(), bindings: { thumbsUp: 'Evening', thumbsDown: 'Party' } };
  groups.templates[0].permanent = true;
  await open(phone, groups);
  for (const [w, h] of [[360, 740], [820, 1100], [1800, 900]]) {
    await page.setViewportSize({ width: w, height: h });
    if (SHOTS) await page.screenshot({ path: `${SHOTS}/groups-${w}.png` });
    await card(page).getByRole('button', { name: 'Delete: Evening' }).click();
    await expect(card(page).getByRole('alert')).toContainText('Delete "Evening"?');
    if (SHOTS) await page.screenshot({ path: `${SHOTS}/groups-ask-${w}.png` });
    await card(page).getByRole('button', { name: 'Keep' }).click();
    await expect(card(page).locator('.sgrow')).toHaveCount(2);
  }
  await card(page).getByRole('button', { name: 'Delete: Evening' }).click();
  await card(page).getByRole('button', { name: 'Delete', exact: true }).click();
  await expect(card(page).locator('.sgrow')).toHaveCount(1);
  await expect(card(page)).toContainText('Party');
  expect(posts(handler, '/api/groupkeys/autostart')).toBe(1);
  expect(handler.options.savedGroups.bindings).toEqual({ thumbsDown: 'Party' });
});

test('a refused delete keeps the group and says so', async ({ phone }) => {
  const { page } = phone;
  await open(phone, { ...seed(), fail: true });
  await card(page).getByRole('button', { name: 'Delete: Evening' }).click();
  await card(page).getByRole('button', { name: 'Delete', exact: true }).click();
  await expect(page.locator('#savedGroupsMsg')).toHaveText('That did not work. Try again in a moment.');
  await expect(card(page).locator('.sgrow')).toHaveCount(2);
});

// The group forms while the page is open: one card for it, not a second one that offers to start it.
test('a permanent group that plays has one card, and the other comes back when it ends', async ({ phone }) => {
  const { page, handler } = phone;
  const live = page.locator('#groupCard'), idle = page.locator('#rememberCard');
  const poll = () => page.evaluate(() => window.loadZone());
  handler.options.permanent = true;
  await page.locator('#tabSpeakers').click();
  await page.evaluate(() => window.loadRemembered());
  await expect(idle.locator('#lblRemember')).toHaveText(/Permanent group/);
  await expect(live).toBeHidden();

  handler.options.grouped = true;
  await poll();
  await expect(live.locator('#lblGroup')).toHaveText(/Permanent group/);
  await expect(live.locator('#lblGroup svg')).toHaveCount(1);
  await expect(idle).toBeHidden();
  handler.options.grouped = false; // an answer from before the group formed, arriving late
  await page.evaluate(() => window.loadRemembered());
  await expect(idle).toBeHidden();

  await poll();
  await expect(live).toBeHidden();
  await expect(idle).toBeVisible();
});
