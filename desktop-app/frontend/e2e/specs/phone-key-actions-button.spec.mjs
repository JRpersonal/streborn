// phone-key-actions-button (discussion #1587): the phone remote's keys carry
// the desktop app's three dots instead of a pencil called "Rename", because
// the editor behind it renames AND clears. On a speaker without any Spotify
// login every Spotify key is marked too (discussion #2722).
//
//   E2E_PORT=4194 npx playwright test specs/phone-key-actions-button.spec.mjs

import { test, expect } from '../fixtures.mjs';

const PRESETS = [
  { slot: 1, name: 'BBC Radio 1', type: 'radio', stream_url: 'http://example.com/bbc1' },
  { slot: 2, name: 'Road Trip', type: 'spotify', uri: 'spotify:playlist:37i9dQZF1DXaaaa', account: 'anna00account00id000001' },
];
const tile = (page, slot) => page.locator(`#presets .preset[data-slot="${slot}"]`);

test.use({ phoneOverrides: { '/api/presets': { body: PRESETS }, '/spotify/info': { body: { account: '', canRecall: false } } } });

test('the button is called Actions, shows three dots and opens rename and clear', async ({ phone }) => {
  const { page } = phone;
  const more = tile(page, 1).locator('.ren');
  await expect(more).toHaveAttribute('title', 'Actions');
  await expect(more).toHaveAccessibleName(/^Actions: .*BBC Radio 1$/);
  await expect(more.locator('svg circle')).toHaveCount(3);
  if (process.env.SHOOT_DIR) await page.locator('#presets').screenshot({ path: `${process.env.SHOOT_DIR}/phone-key-actions.png`, animations: 'disabled' });
  const before = (await tile(page, 2).boundingBox()).height;
  await more.click();
  await expect(page.locator('#presets .renaming .renin')).toHaveValue('BBC Radio 1');
  await expect(page.locator('#presets .renaming .renclr')).toBeVisible();
  // The key beside the editor keeps its own height instead of being stretched
  // to the editor's (#1587).
  const editor = (await page.locator('#presets .renaming').boundingBox()).height;
  const beside = (await tile(page, 2).boundingBox()).height;
  expect(beside).toBeLessThanOrEqual(before + 1);
  expect(beside).toBeLessThan(editor);
  if (process.env.SHOOT_DIR) await page.locator('#presets').screenshot({ path: `${process.env.SHOOT_DIR}/phone-key-editor.png`, animations: 'disabled' });
});

test('a Spotify key on a speaker without a login is marked, with what to do', async ({ phone }) => {
  const mark = tile(phone.page, 2).locator('.num .kb');
  await expect(mark).toHaveAttribute('data-kind', 'nobody');
  await expect(mark).toHaveAttribute('title', /\(STR\)/);
  await expect(tile(phone.page, 2).locator('.num .vh')).toHaveText(', Not logged in,');
  await expect(tile(phone.page, 1).locator('.num .kb')).toHaveCount(0);
});
