// The phone page about a Spotify key saved under an account on Spotify Free,
// pressed while the Premium account signed in on the speaker is one Spotify
// blocks (discussion #1077): the same three parts as the desktop app
// (desktop-key-free-account.spec.mjs), and no notice about the blocked account
// alone beside it.
//
//   E2E_PORT=4651 npx playwright test specs/phone-key-free-account.spec.mjs
//   SHOOT_DIR=<dir> ... saves whole-page pictures.

import { test, expect } from '../fixtures.mjs';

const PLAYING = { name: 'Road Trip', loc: 'http://192.0.2.50:8888/spotify/stream-6.ogg', key: '6' };
const INFO = {
  track: '', artist: '', account: 'prem00account00id000002', accountNames: { prem00account00id000002: 'Sam' },
  audioKeyRefused: true, accountRefused: true, accountRefusedName: 'Sam', product: 'premium',
};
const NOTE = { slot: 6, code: 'spotify-refused', ageSec: 5, account: 'Grace', keyFree: true };
const WHY = "This key's account (Grace) is on Spotify Free, and Spotify blocks the Premium account signed in on this speaker.";
const poll = (page) => page.evaluate(() => window.refreshStatus());
const row = (page) => page.locator('#keyNoteCard .key-note[data-slot="6"]');
const notice = (page) => page.locator('#statusCard #spRefused');
const shoot = (page, name) => (process.env.SHOOT_DIR
  ? page.screenshot({ path: `${process.env.SHOOT_DIR}/${name}.png`, animations: 'disabled' }) : null);

for (const phoneLayout of ['classic', 'unset']) {
  const layout = phoneLayout === 'unset' ? 'ui2' : 'classic';
  test.describe(`phone: free account's key, ${layout}`, () => {
    test.use({ phoneLayout, phonePlaying: PLAYING, phoneOverrides: { '/spotify/info': { body: INFO } } });

    test('the note says what, why and how to fix it, and the notice repeats it only once the note is gone', async ({ phone }) => {
      const { page, handler } = phone;
      await expect(notice(page)).toBeVisible();
      handler.options.keyNotes = [NOTE];
      await poll(page);
      await expect(row(page).locator('.label')).toHaveText("Can't play Key 6");
      await expect(row(page).locator('.key-free-line').nth(0)).toHaveText(WHY);
      await expect(row(page).locator('.key-free-line').nth(1)).toHaveText(/^How to fix: Open Spotify with a working Premium account, /);
      await expect(notice(page)).toBeHidden();
      for (const [size, vp] of Object.entries({ narrow: { width: 360, height: 740 }, medium: { width: 768, height: 1024 }, wide: { width: 1280, height: 900 } })) {
        await page.setViewportSize(vp);
        await row(page).scrollIntoViewIfNeeded();
        await shoot(page, `phone-${layout}-${size}`);
        expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBeLessThanOrEqual(0);
      }
      await page.setViewportSize({ width: 390, height: 844 });
      await row(page).locator('summary').click();
      await expect(row(page).locator('#knSupport6Copy')).toBeVisible();
      await poll(page);
      await expect(row(page).locator('#knSupport6Copy')).toBeVisible();
      await row(page).scrollIntoViewIfNeeded();
      await shoot(page, `phone-${layout}-unfolded`);

      await row(page).locator('.key-note-dismiss').click();
      await poll(page);
      await expect(notice(page).locator('.label')).toHaveText("Can't play Key 6");
      await expect(notice(page).locator('.key-free-line').nth(0)).toHaveText(WHY);
      await expect(notice(page).locator('details')).toHaveCount(1);
      await shoot(page, `phone-${layout}-dismissed`);
    });
  });
}
