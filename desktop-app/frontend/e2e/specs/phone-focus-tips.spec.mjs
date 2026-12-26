// phone-focus-tips: on the phone page a control reached with the keyboard
// shows its tooltip, Escape closes it without moving the focus, and a tap or
// a mouse click shows none (discussion #1587). The desktop app has had this
// since v1.22.3 (desktop-focus-tips.spec.mjs).
//
//   E2E_PORT=4396 npx playwright test specs/phone-focus-tips.spec.mjs

import { test, expect } from '../fixtures.mjs';

const PRESETS = [
  { slot: 1, name: 'BBC Radio 1', type: 'radio', stream_url: 'http://example.com/bbc1' },
  { slot: 2, name: 'Road Trip', type: 'spotify', uri: 'spotify:playlist:37i9dQZF1DXaaaa', account: 'anna00account00id000001' },
];
test.use({ phoneOverrides: { '/api/presets': { body: PRESETS }, '/spotify/info': { body: { account: '', canRecall: false } } } });

const tile = (page, slot) => page.locator(`#presets .preset[data-slot="${slot}"]`);

// tabTo walks with Tab until the locator has the focus.
async function tabTo(page, loc) {
  for (let i = 0; i < 80; i++) {
    await page.keyboard.press('Tab');
    if (await loc.evaluate((el) => el === document.activeElement)) return;
  }
  throw new Error('Tab never reached it');
}

test('Tab shows the tooltip inside the window, Escape hides it and keeps the focus', async ({ phone }) => {
  const { page } = phone;
  const more = tile(page, 1).locator('.ren');
  const tip = page.locator('#focusTip');
  await expect(more).toBeVisible();
  await tabTo(page, more);
  await expect(tip).toHaveText('Actions');
  const box = await tip.boundingBox();
  const at = await more.boundingBox();
  expect(box.x).toBeGreaterThanOrEqual(0);
  expect(box.x + box.width).toBeLessThanOrEqual(page.viewportSize().width);
  // Beside its button, not on it.
  expect(box.y >= at.y + at.height || box.y + box.height <= at.y).toBe(true);
  if (process.env.SHOOT_DIR) await page.screenshot({ path: `${process.env.SHOOT_DIR}/phone-focus-tip.png` });
  await page.keyboard.press('Escape');
  await expect(tip).toBeHidden();
  await expect(more).toBeFocused();
});

test('a marked key says why it stays silent', async ({ phone }) => {
  const { page } = phone;
  await expect(tile(page, 2).locator('.kb')).toBeVisible();
  await tabTo(page, tile(page, 2));
  await expect(page.locator('#focusTip')).toContainText('(STR)');
  // A key without a mark only has its name, which is on it already.
  await tabTo(page, tile(page, 2).locator('.ren'));
  await page.keyboard.press('Shift+Tab');
  await page.keyboard.press('Shift+Tab');
  await page.keyboard.press('Shift+Tab');
  await expect(tile(page, 1)).toBeFocused();
  await expect(page.locator('#focusTip')).toBeHidden();
});

test('the largest text keeps the tooltip at its button', async ({ phone }) => {
  const { page } = phone;
  await page.evaluate(() => document.documentElement.classList.add('a11y-scale-xl'));
  const more = tile(page, 1).locator('.ren');
  await tabTo(page, more);
  const box = await page.locator('#focusTip').boundingBox();
  const at = await more.boundingBox();
  const gap = Math.max(box.y - (at.y + at.height), at.y - (box.y + box.height));
  expect(gap).toBeGreaterThanOrEqual(0);
  expect(gap).toBeLessThan(12);
});

test('a click shows none', async ({ phone }) => {
  const { page } = phone;
  await tile(page, 1).locator('.ren').click();
  await expect(page.locator('#presets .renaming')).toBeVisible();
  await expect(page.locator('#focusTip:not([hidden])')).toHaveCount(0);
});
