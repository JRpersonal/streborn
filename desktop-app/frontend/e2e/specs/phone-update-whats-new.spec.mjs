// phone-update-whats-new: the update card on the phone page links to the
// release page of the version on offer, and shows no link when the speaker is
// up to date (discussion #2730).

import { test, expect } from '../fixtures.mjs';

const SU = '/api/agent/self-update';
const status = (o) => ({ body: { state: 'idle', current: 'v1.22.1', engine: 'ok', ...o } });

test.describe('an update is waiting', () => {
  test.use({ phoneOverrides: { [SU]: status({ latest: 'v1.22.2', available: true }) } });

  test('the card links to what is new', async ({ phone }) => {
    const { page } = phone;
    await page.locator('#tabMore').click();
    const link = page.locator('#suNotes');
    await expect(link).toHaveText("What's new in v1.22.2");
    await expect(link).toHaveAttribute('href', 'https://github.com/JRpersonal/streborn/releases/tag/v1.22.2');
    if (process.env.SHOOT_DIR) await page.locator('#suCard').screenshot({ path: `${process.env.SHOOT_DIR}/phone-whats-new.png` });
  });
});

test.describe('the speaker is up to date', () => {
  test.use({ phoneOverrides: { [SU]: status({ latest: 'v1.22.1', available: false }) } });

  test('there is no link', async ({ phone }) => {
    const { page } = phone;
    await page.locator('#tabMore').click();
    await expect(page.locator('#suStatus')).toContainText('v1.22.1');
    await expect(page.locator('#suNotes')).toBeHidden();
  });
});
