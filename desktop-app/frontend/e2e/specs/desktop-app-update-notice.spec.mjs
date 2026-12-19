// The app update notice (appupdate.js): closing it in UI 2.0, and the
// update of a copy winget installed when winget does not offer the release.
//
//   E2E_PORT=4187 npx playwright test specs/desktop-app-update-notice.spec.mjs

import { test, expect } from '../fixtures.mjs';
import { en } from '../helpers/i18n.mjs';
import { settle, runFor } from '../helpers/clock.mjs';

const notice = (page) => page.locator('#appUpdateBanner:not(.hidden):not(.app-update-quiet)');

test.describe('UI 2.0: the update notice closes and stays closed', () => {
  test.use({ ui2: true, fakeClock: true, scenario: { banners: { appUpdate: true } } });

  // Search speakers again used to clear the dismissal on its way, so the
  // notice was back with the next search (Jens, 2026-12-19).
  test('1. the close cross takes it away, and Search speakers again does not bring it back', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 9_000); // the app update check runs 8 s after boot
    await expect(notice(page)).toBeVisible();
    await page.locator('#appUpdateDismiss').click();
    await expect(notice(page)).toHaveCount(0);
    await expect(page.locator('#ui2UpdateLine')).toHaveText(`${en('banner.appUpdateAvail')} v1.0.99`);

    await mock.resetCalls();
    await page.locator('#ui2SpkRescan').click();
    await runFor(page, 3_000);
    await mock.expectCalled('CheckAppUpdate');
    await expect(notice(page)).toHaveCount(0);
    await expect(page.locator('#ui2UpdateLine')).toBeVisible();
  });
});
