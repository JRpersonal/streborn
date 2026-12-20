// The ST Reborn mobile app beta on the phone page (#1123): a one-time note at
// the top and the first card under More, with only this phone's way in, both
// hidden until the speaker says the beta is open (/api/mobile-beta).
//
//   SHOOT_DIR=<dir> also saves pictures of the note and the card.

import { test, expect } from '../fixtures.mjs';

const BETA = {
  state: 'beta',
  ios: 'https://testflight.apple.com/join/AbCdEf12',
  androidGroup: 'https://groups.google.com/g/st-reborn-beta',
  androidOptIn: 'https://play.google.com/apps/testing/de.streborn.app',
  feedback: 'https://github.com/JRpersonal/streborn/discussions/9999',
};

test.describe('phone: while the beta is not open', () => {
  test('shows neither the note nor the card', async ({ phone }) => {
    const { page } = phone;
    await expect(page.locator('#appBetaNote')).toBeHidden();
    await page.locator('#tabMore').click();
    await expect(page.locator('#appBetaCard')).toBeHidden();
    await expect(page.locator('#appBetaDot')).toHaveCount(0);
  });
});

test.describe('phone: the beta open, on an iPhone', () => {
  test.use({ phoneOverrides: { '/api/mobile-beta': { body: BETA } } });

  test('the note leads to the card, which shows only the iPhone way, once', async ({ phone }) => {
    const { page } = phone;
    const T = await page.evaluate(() => ({ note: window.T.abNoteBeta, open: window.T.abNoteOpen, ios: window.T.abIphoneBtn, android: window.T.abGroupBtn }));
    const note = page.locator('#appBetaNote');
    await expect(note).toBeVisible();
    await expect(note).toContainText(T.note);
    await expect(page.locator('#appBetaDot')).toHaveCount(1);
    if (process.env.SHOOT_DIR) await page.screenshot({ path: `${process.env.SHOOT_DIR}/phone-mobile-app-note.png`, animations: 'disabled' });

    await note.getByRole('button', { name: T.open }).click();
    const card = page.locator('#appBetaCard');
    await expect(card).toBeVisible();
    await expect(card.getByRole('link', { name: T.ios })).toHaveAttribute('href', BETA.ios);
    await expect(card.getByRole('link', { name: T.android })).toHaveCount(0);
    await expect(page.locator('#appBetaDot')).toHaveCount(0);
    if (process.env.SHOOT_DIR) await page.screenshot({ path: `${process.env.SHOOT_DIR}/phone-mobile-app-card.png`, animations: 'disabled' });

    await page.reload();
    await expect(page.locator('#appBetaNote')).toBeHidden();
    await expect(page.locator('#appBetaDot')).toHaveCount(0);
  });
});
