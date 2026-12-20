// desktop-os-update-hint: the banner after a system update that cut the app
// off from every speaker it knew (osupdatebanner.js, osupdatehint.go, #2671).
// The backend reports a pending hint when the system version changed since a
// speaker last answered; the banner waits out the start-up searches, names
// what to switch back on for this system, and goes for good once a speaker
// answers or the user closes it.
//
//   E2E_PORT=4191 npx playwright test specs/desktop-os-update-hint.spec.mjs --project=desktop
//   E2E_SHOTS=<dir> also saves the banner in both layouts.

import { test, expect } from '../fixtures.mjs';
import { settle, runFor } from '../helpers/clock.mjs';
import { en } from '../helpers/i18n.mjs';

const SHOTS = process.env.E2E_SHOTS || '';
const MAC = { pending: true, platform: 'darwin', previous: 'macOS 27.2', current: 'macOS 27.3' };
const BANNER = '#osUpdateBanner:not(.hidden)';
const lost = (hint) => ({ bindings: { GetOSUpdateHint: { value: hint }, DiscoverBoxes: { value: [] }, RefreshKnownBoxes: { value: [] } } });

test.use({ fakeClock: true });

for (const ui2 of [false, true]) {
  test.describe(ui2 ? 'UI 2.0 preview' : 'classic layout', () => {
    test.use({ ui2 });

    test.describe('macOS updated, no speaker answers', () => {
      test.use({ scenario: lost(MAC), ready: ui2 ? null : '#view-box' });

      test('waits for the start-up searches, then names the Local Network permission; closing it ends the hint', async ({ app, mock }) => {
        const { page } = app;
        await settle(page, 20_000);
        await expect(page.locator(BANNER)).toHaveCount(0);
        await runFor(page, 22_000);
        const banner = page.locator(BANNER);
        await expect(banner).toBeVisible();
        await expect(banner).toContainText(en('osUpdate.title.mac'));
        await expect(banner).toContainText('Privacy & Security > Local Network');
        if (SHOTS) await page.screenshot({ path: `${SHOTS}/os-update-hint-mac${ui2 ? '-ui2' : ''}.png` });
        await page.locator('#osUpdateDismiss').click();
        await expect(page.locator(BANNER)).toHaveCount(0);
        const calls = await mock.calls('ResolveOSUpdateHint');
        expect(calls.map((c) => c.args[0])).toEqual(['dismissed']);
      });
    });
  });
}

test.describe('Windows updated, no speaker answers', () => {
  test.use({ scenario: lost({ ...MAC, platform: 'windows' }), ready: '#view-box' });

  test('sends the user to the network profile and the firewall', async ({ app }) => {
    const { page } = app;
    await settle(page, 42_000);
    const banner = page.locator(BANNER);
    await expect(banner).toBeVisible();
    await expect(banner).toContainText(en('osUpdate.title.windows'));
    if (SHOTS) await page.screenshot({ path: `${SHOTS}/os-update-hint-windows.png` });
  });
});

test.describe('the speakers still answer after the update', () => {
  test.use({ scenario: { bindings: { GetOSUpdateHint: { value: MAC } } } });

  test('never shows the banner and ends the hint', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 42_000);
    await expect(page.locator(BANNER)).toHaveCount(0);
    const calls = await mock.calls('ResolveOSUpdateHint');
    expect(calls.map((c) => c.args[0])).toContain('reached');
  });
});

test.describe('no system update', () => {
  test.use({ scenario: { bindings: { DiscoverBoxes: { value: [] }, RefreshKnownBoxes: { value: [] } } }, ready: '#view-box' });

  test('an empty list alone shows no system-update banner', async ({ app }) => {
    const { page } = app;
    await settle(page, 42_000);
    await expect(page.locator(BANNER)).toHaveCount(0);
  });
});
