// phone-spotify-key-nologin (discussion #2737, ST10, v1.26.4): the one account
// that played was removed from the speaker, which kept only the login of a
// free account. The removed account's keys carried no mark although a press
// could not play them.
//
//   E2E_PORT=4192 npx playwright test specs/phone-spotify-key-nologin.spec.mjs
//   SHOOT_DIR=<dir> ... saves a picture of the keys.

import { test, expect } from '../fixtures.mjs';

const FREE = 'free00account00id000001';
const GONE = 'gone00account00id000002';
const list = (id) => `spotify:playlist:37i9dQZF1DX${id}`;
const PRESETS = [
  { slot: 1, name: 'BBC Radio 1', type: 'radio', stream_url: 'http://example.com/bbc1' },
  { slot: 2, name: 'Free Picks', type: 'spotify', uri: list('aaaa'), account: FREE },
  { slot: 3, name: 'Liked Songs', type: 'spotify', uri: 'spotify:playlist:37i9dQZF1F5p3rmiWPIYgZ', account: GONE },
  { slot: 4, name: 'Punch Mix', type: 'spotify', uri: list('bbbb'), account: GONE },
  { slot: 5, name: 'No Account Mix', type: 'spotify', uri: list('cccc') },
];
const INFO = {
  account: '', canRecall: true, savedLoginBlocked: 'free',
  blockedAccounts: [{ account: GONE, kind: 'noLogin' }, { account: FREE, kind: 'refused', free: true }],
};
const WHY = "Its Spotify account is not on this speaker. To sign it in here, open the Spotify app with this account and tap this speaker's entry ending in (STR) once.";
const tile = (page, slot) => page.locator(`#presets .preset[data-slot="${slot}"]`);
const mark = (page, slot) => tile(page, slot).locator('.num .kb');

test.use({ phoneOverrides: { '/api/presets': { body: PRESETS }, '/spotify/info': { body: INFO } } });

test('the removed account\'s keys are marked, with what brings them back', async ({ phone }) => {
  const { page } = phone;
  for (const s of [3, 4]) {
    await expect(mark(page, s)).toHaveAttribute('data-kind', 'noLogin');
    await expect(mark(page, s)).toHaveAttribute('title', WHY);
    await expect(tile(page, s).locator('.num .vh')).toHaveText(', Not logged in,');
  }
  await expect(mark(page, 2)).toHaveAttribute('data-kind', 'free');
  await expect(mark(page, 5)).toHaveAttribute('data-kind', 'nobody');
  await expect(mark(page, 1)).toHaveCount(0);
  if (process.env.SHOOT_DIR) await page.screenshot({ path: `${process.env.SHOOT_DIR}/key-nologin-phone.png`, animations: 'disabled' });
  await tile(page, 4).locator('.ren').click();
  await expect(page.locator('#presets .preset.renaming .kbwhy p')).toHaveText([WHY]);
});
