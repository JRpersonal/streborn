// UI 2.0 as the default layout and the one-time note about the new look
// (ui2look.js): somebody who used the app before and never picked a layout
// gets the note, a newcomer and somebody who picked one do not.
//
//   E2E_PORT=4186 npx playwright test specs/desktop-ui2-look.spec.mjs
//   E2E_SHOTS=<dir> adds screenshots.

import { test, expect, OLD_READY, UI2_READY } from '../fixtures.mjs';
import { en, bundle } from '../helpers/i18n.mjs';

const SHOTS = process.env.E2E_SHOTS;
const note = (page) => page.locator('#ui2Banners #ui2LookBanner');
const stored = (page, key) => page.evaluate((k) => localStorage.getItem(k), key);
const reboot = async (page, ready) => {
  await page.reload();
  await expect(page.locator(ready).first()).toBeVisible();
};

test.describe('used before, no layout picked', () => {
  // The seed stores cachedBoxes, which every earlier version left behind.
  test.use({ ui2: null });

  test('opens in the new layout with the note, and Keep ends it for good', async ({ app }) => {
    const { page } = app;
    await expect(note(page)).toBeVisible();
    await expect(note(page)).toHaveAttribute('role', 'region');
    await expect(note(page)).toContainText(en('ui2.look.title'));
    await expect(note(page)).toContainText(en('ui2.look.text', { layout: en('ui2.preview.label') }));
    if (SHOTS) await page.screenshot({ path: `${SHOTS}/desktop-note.png` });
    // Not answered: it is still there on the next start.
    await reboot(page, UI2_READY);
    await expect(note(page)).toBeVisible();

    await note(page).getByRole('button', { name: en('ui2.look.keep') }).click();
    await expect(note(page)).toBeHidden();
    expect(await stored(page, 'str.ui2Preview')).toBe('1');
    await reboot(page, UI2_READY);
    await expect(page.locator('#ui2LookBanner')).toBeHidden();
  });

  test('the classic button goes back, and the note stays away in both layouts', async ({ app }) => {
    const { page } = app;
    await note(page).getByRole('button', { name: en('ui2.look.classic') }).click();
    await expect(page.locator(OLD_READY).first()).toBeVisible();
    await expect(page.locator('html')).not.toHaveClass(/\bui2\b/);
    expect(await stored(page, 'str.ui2Preview')).toBe('0');
    if (SHOTS) await page.screenshot({ path: `${SHOTS}/desktop-after-classic.png` });
    await page.locator('#a11yTrigger').click();
    await page.locator('#a11yMenu [data-ui2="1"]').click();
    await expect(page.locator(UI2_READY)).toBeVisible();
    await expect(page.locator('#ui2LookBanner')).toBeHidden();
  });

  test.describe('at a narrow window in light', () => {
    test.use({ theme: 'light', viewport: { width: 900, height: 700 }, appLocale: 'de' });

    test('fits the window', async ({ app }) => {
      const { page } = app;
      await expect(note(page)).toContainText(bundle('de')['ui2.look.title']);
      expect(await note(page).evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1);
      if (SHOTS) await page.screenshot({ path: `${SHOTS}/desktop-note-de-light-narrow.png` });
    });
  });
});

test.describe('a first start', () => {
  test.use({ ui2: null, scenario: { seed: { cachedBoxes: null } } });

  test('opens in the new layout without the note, also on the second start', async ({ app }) => {
    const { page } = app;
    await expect.poll(() => stored(page, 'cachedBoxes')).not.toBeNull();
    await expect(page.locator('#ui2LookBanner')).toBeHidden();
    expect(await stored(page, 'str.ui2Preview')).toBeNull();
    if (SHOTS) await page.screenshot({ path: `${SHOTS}/desktop-first-start.png` });
    await reboot(page, UI2_READY);
    await page.waitForFunction(() => document.querySelectorAll('#ui2SpkLists .ui2-spk-row').length > 0);
    await expect(page.locator('#ui2LookBanner')).toBeHidden();
  });
});

for (const ui2 of [false, true]) {
  test.describe(`picked the ${ui2 ? 'new' : 'classic'} layout before`, () => {
    test.use({ ui2 });

    test('keeps it and sees no note', async ({ app }) => {
      const { page } = app;
      if (ui2) await expect(page.locator('html')).toHaveClass(/\bui2\b/);
      else await expect(page.locator('html')).not.toHaveClass(/\bui2\b/);
      await expect(page.locator('#ui2LookBanner')).toBeHidden();
    });
  });
}
