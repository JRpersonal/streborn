// phone-theme-and-keyboard: the page follows the phone when it turns dark
// while the page is open, and a search puts the on-screen keyboard away, which
// covered half the results.
//
//   E2E_PORT=4194 npx playwright test specs/phone-theme-and-keyboard.spec.mjs

import { test, expect } from '../fixtures.mjs';

test.use({ hasTouch: true, isMobile: true, colorScheme: 'light' });

test('an open page follows the phone into dark mode and back', async ({ phone }) => {
  const { page } = phone;
  const html = page.locator('html');
  await page.emulateMedia({ colorScheme: 'light' });
  await expect(html).toHaveClass(/a11y-light/);
  await page.emulateMedia({ colorScheme: 'dark' });
  await expect(html).not.toHaveClass(/a11y-light/);
  await page.emulateMedia({ colorScheme: 'light' });
  await expect(html).toHaveClass(/a11y-light/);
});

test('a theme picked under Aa stays when the phone changes', async ({ phone }) => {
  const { page } = phone;
  await page.evaluate(() => window.a11ySetTheme('light'));
  await page.emulateMedia({ colorScheme: 'dark' });
  await expect(page.locator('html')).toHaveClass(/a11y-light/);
});

test('a search puts the on-screen keyboard away', async ({ phone }) => {
  const { page } = phone;
  await page.locator('#tabBrowse').click();
  const q = page.locator('#q');
  await q.fill('BBC');
  await expect(q).toBeFocused();
  await q.press('Enter');
  await expect(q).not.toBeFocused();
  await expect(q).toHaveValue('BBC');
});
