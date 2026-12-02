// The one-time note about the UI 2.0 preview (ui2invite.js, discussion #2219):
// in the current layout it says how to switch the preview on, and in the
// preview how to go back, each with the feedback link, and each stays away
// once closed. The mock marks both as seen, so this spec brings them back.
//
//   E2E_PORT=4186 npx playwright test specs/desktop-ui2-invite.spec.mjs
//   E2E_SHOTS=<dir> adds a screenshot of each note.

import { test, expect, UI2_READY } from '../fixtures.mjs';
import { en } from '../helpers/i18n.mjs';

const UNSEEN = { seed: { extraStorage: { 'str.ui2InviteSeen': '0', 'str.ui2BackSeen': '0' } } };
const SHOTS = process.env.E2E_SHOTS;
const note = (page) => page.locator('#ui2InviteBanner');

test.describe('in the current layout', () => {
  test.use({ ui2: false, scenario: UNSEEN });

  test('invites with the way back named, and Try it switches to the preview', async ({ app }) => {
    const { page } = app;
    await expect(note(page)).toBeVisible();
    await expect(note(page)).toContainText(en('ui2.invite.title'));
    await expect(note(page)).toContainText(en('ui2.invite.text', { layout: en('ui2.preview.label') }));
    await expect(note(page)).toHaveAttribute('role', 'region');
    if (SHOTS) await page.screenshot({ path: `${SHOTS}/ui2-invite-classic.png` });

    await note(page).getByRole('button', { name: en('ui2.invite.try') }).click();
    await expect(page.locator(UI2_READY)).toBeVisible();
    // In the preview the note says how to go back, in the shell's banner region.
    const back = page.locator('#ui2Banners #ui2InviteBanner');
    await expect(back).toBeVisible();
    await expect(back).toContainText(en('ui2.invite.backTitle'));
    await expect(back).toContainText(en('ui2.invite.backText', {
      layout: en('ui2.preview.label'), current: en('ui2.preview.current'),
    }));
    await expect(back.getByRole('button', { name: en('ui2.invite.try') })).toHaveCount(0);
    if (SHOTS) await page.screenshot({ path: `${SHOTS}/ui2-invite-back.png` });
  });

  test('stays away after it was closed', async ({ app }) => {
    const { page } = app;
    await note(page).getByRole('button', { name: en('banner.dismiss') }).click();
    await expect(note(page)).toBeHidden();
    await page.reload();
    await expect(page.locator('#appUpdateBanner')).toBeAttached();
    await expect(note(page)).toBeHidden();
  });
});

test.describe('in the preview', () => {
  test.use({ ui2: true, scenario: UNSEEN });

  test('shows only the way back, once', async ({ app }) => {
    const { page } = app;
    const back = page.locator('#ui2Banners #ui2InviteBanner');
    await expect(back).toBeVisible();
    await back.getByRole('button', { name: en('banner.dismiss') }).click();
    await expect(back).toBeHidden();
    await page.reload();
    await expect(page.locator(UI2_READY)).toBeVisible();
    await expect(page.locator('#ui2InviteBanner')).toBeHidden();
  });
});
