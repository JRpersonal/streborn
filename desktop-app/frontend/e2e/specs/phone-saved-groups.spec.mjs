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
