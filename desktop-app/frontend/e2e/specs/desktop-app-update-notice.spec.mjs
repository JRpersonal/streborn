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

// "Remind me in 7 days": every update notice stays away for a week, then
// comes back at the next check (the twelve-hour one here) if still due.
const DAY = 24 * 3600 * 1000;
for (const ui2 of [true, false]) {
  test.describe(`${ui2 ? 'UI 2.0' : 'classic layout'}: Remind me in 7 days`, () => {
    test.use({ ui2, fakeClock: true, scenario: { banners: { appUpdate: true } } });

    test('2. puts the notice off: gone at once, still gone 6 days later, back after 7', async ({ app, mock }) => {
      const { page } = app;
      await settle(page, 9_000);
      await expect(notice(page)).toBeVisible();
      const later = page.locator('#appUpdateSnooze');
      await expect(later).toHaveText(en('banner.remindIn7Days'));
      await later.click();
      await expect(notice(page)).toHaveCount(0);
      // Nothing stands in for it in UI 2.0's sidebar either.
      if (ui2) await expect(page.locator('#ui2UpdateLine')).toBeHidden();
      // Kept across a restart: the moment it ends is in localStorage.
      const until = await page.evaluate(() => Number(localStorage.getItem('str.updateNoticesSnoozedUntil')));
      expect(until - await page.evaluate(() => Date.now())).toBeGreaterThan(7 * DAY - 60_000);

      await mock.resetCalls();
      await page.clock.fastForward(6 * DAY);
      await runFor(page, 1_000);
      await mock.expectCalled('CheckAppUpdate');
      await expect(notice(page)).toHaveCount(0);
      if (ui2) await expect(page.locator('#ui2UpdateLine')).toBeHidden();

      await mock.resetCalls();
      await page.clock.fastForward(DAY + 12 * 3600 * 1000);
      await runFor(page, 1_000);
      await mock.expectCalled('CheckAppUpdate');
      await expect(notice(page)).toBeVisible();
    });

    test('3. the close cross still answers for this version only', async ({ app }) => {
      const { page } = app;
      await settle(page, 9_000);
      await page.locator('#appUpdateDismiss').click();
      await expect(notice(page)).toHaveCount(0);
      expect(await page.evaluate(() => localStorage.getItem('str.updateNoticesSnoozedUntil'))).toBeNull();
      expect(await page.evaluate(() => localStorage.getItem('str.dismissed.appUpdate'))).toContain('v1.0.99');
    });
  });
}

// A copy winget installed: winget-pkgs is days behind a release, so when
// winget does not offer the version the update continues from the download
// at once. Nobody is told to wait or to run a command in a terminal.
const WINGET_CMD = 'winget upgrade --id JRpersonal.STReborn';
const offline = { error: 'dial tcp: i/o timeout' }; // keeps the app from "quitting"
test.describe('a copy winget installed', () => {
  test.describe('when winget does not offer the version yet', () => {
    test.use({
      ui2: true,
      fakeClock: true,
      scenario: {
        banners: { appUpdate: true },
        appInfo: { installedViaWinget: true },
        bindings: {
          UpdateViaWinget: { value: { started: false, fallback: true, command: `${WINGET_CMD} --exact`, reason: 'not-offered' } },
          DownloadUpdate: offline,
        },
      },
    });

    test('4. Install goes on with the download, without a terminal command', async ({ app, mock }) => {
      const { page } = app;
      await settle(page, 9_000);
      await page.locator('#appUpdateBtn').click();
      await mock.expectCalled('UpdateViaWinget', { pred: (c) => c.args[0] === 'v1.0.99', times: 1 });
      await mock.expectCalled('DownloadUpdate', { pred: (c) => c.args[0] === 'v1.0.99', times: 1 });
      await expect(page.locator('#appUpdateBanner')).not.toContainText('winget');
      await expect(page.locator('#appUpdateBtn')).toHaveText(en('banner.retryAppUpdate'));
      // The notice keeps its close cross.
      await expect(page.locator('#appUpdateDismiss')).toBeVisible();
    });
  });

  test.describe('after the winget upgrade of the previous run failed', () => {
    test.use({
      ui2: true,
      fakeClock: true,
      scenario: {
        banners: { appUpdate: true },
        appInfo: { installedViaWinget: true },
        bindings: {
          ConsumeWingetUpgradeFailure: { value: { failed: true, exitCode: '-1978335216', command: WINGET_CMD } },
          UpdateViaWinget: { value: { started: false, fallback: true, command: WINGET_CMD, reason: 'failed-last-run' } },
          DownloadUpdate: offline,
        },
      },
    });

    test('5. the update the user asked for carries on from the download by itself', async ({ app, mock }) => {
      const { page } = app;
      await settle(page, 9_000);
      await mock.expectCalled('DownloadUpdate', { pred: (c) => c.args[0] === 'v1.0.99', times: 1 });
      expect(await mock.count('UpdateViaWinget')).toBe(0);
      await expect(page.locator('#appUpdateBanner .app-update-winget')).toHaveText(en('banner.wingetFallback', { code: '-1978335216' }));
      await expect(page.locator('#appUpdateBanner')).not.toContainText(WINGET_CMD);
    });
  });
});
