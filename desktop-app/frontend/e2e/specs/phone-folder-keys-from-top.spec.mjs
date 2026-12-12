// Library keys always start at track 1 (#2488) on the phone remote: the same
// switch as in the desktop app, a card on the More tab. Off by default; a tap
// writes it to the speaker, and an agent that does not know it keeps the
// card hidden.
//
//   SHOOT_DIR=<dir> also saves a picture of the card.

import { test, expect } from '../fixtures.mjs';

const SHOOT = process.env.SHOOT_DIR || '';

async function openMore(page) {
  await page.locator('#tabMore').click();
  await expect(page.locator('#panelMore')).toBeVisible();
}

test.describe('phone: library keys from track 1', () => {
  test('the card shows the switch off, and a tap switches it on', async ({ phone }) => {
    const { page, handler } = phone;
    await openMore(page);
    const card = page.locator('#fkCard');
    await expect(card).toBeVisible();
    await expect(card).toContainText('Library keys');
    await expect(card).toContainText('Always start at track 1');
    const box = page.locator('#fkFromTop');
    await expect(box).not.toBeChecked();

    const posted = page.waitForRequest((r) => r.method() === 'POST' && r.url().endsWith('/api/box/folder-keys-from-top'));
    await box.check();
    expect((await posted).postDataJSON()).toEqual({ enabled: true });
    await expect(page.locator('#fkMsg')).toHaveText('Saved.');
    expect(handler.options.folderKeysFromTop).toBe(true);
    if (SHOOT) await card.screenshot({ path: `${SHOOT}/folder-keys-from-top-phone.png`, animations: 'disabled' });
  });

  test.describe('German', () => {
    test.use({ phoneLang: 'de' });
    test('says it in German', async ({ phone }) => {
      const { page } = phone;
      await openMore(page);
      await expect(page.locator('#fkCard')).toContainText('Mediathek-Tasten');
      await expect(page.locator('#lblFkFromTop')).toHaveText('Immer bei Titel 1 starten');
    });
  });

  test.describe('an older agent', () => {
    test.use({ phoneOverrides: { '/api/box/folder-keys-from-top': { status: 404, body: '404 page not found' } } });
    test('keeps the card hidden', async ({ phone }) => {
      const { page } = phone;
      await openMore(page);
      await expect(page.locator('#identCard')).toBeVisible();
      await expect(page.locator('#fkCard')).toBeHidden();
    });
  });
});
