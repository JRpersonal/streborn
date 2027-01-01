// phone-spotify-key-premium: a Spotify key whose account has no login on the
// speaker, while the account logged in there is a free one, plays with that
// free account and stays silent (discussion #1587, ST10, v1.22.0). The
// desktop app said "Needs Spotify Premium" on the key after a press, the
// phone remote said nothing. Both now mark such a key from /spotify/info
// (the key's account listed as noLogin, the logged-in one as a free blocked
// account), the phone with its small mark: "Needs Premium" for a screen
// reader, and the why and the step as the mark's title on a device that
// hovers and in the key's editor.
//
//   E2E_PORT=4192 npx playwright test specs/phone-spotify-key-premium.spec.mjs
//   SHOOT_DIR=<dir> ... saves a picture of the keys.

import { test, expect } from '../fixtures.mjs';

// Placeholder ids.
const FREE = 'free00account00id000001';
const GONE = 'gone00account00id000002';
const FALLS = 'fall00account00id000003';
const list = (id) => `spotify:playlist:37i9dQZF1DX${id}`;

const PRESETS = [
  { slot: 1, name: 'BBC Radio 1', type: 'radio', stream_url: 'http://example.com/bbc1' },
  { slot: 2, name: 'Free Picks', type: 'spotify', uri: list('aaaa'), account: FREE },
  { slot: 3, name: 'Liked Songs', type: 'spotify', uri: 'spotify:playlist:37i9dQZF1F5p3rmiWPIYgZ', account: GONE },
  { slot: 4, name: 'Punch Mix', type: 'spotify', uri: list('bbbb'), account: GONE },
  { slot: 5, name: 'Plays Anyway', type: 'spotify', uri: list('cccc'), account: FALLS },
];
const INFO = {
  account: FREE, canRecall: true, product: 'free', premiumRequired: true,
  blockedAccounts: [
    { account: GONE, kind: 'noLogin' },
    { account: FALLS, kind: 'noLogin', keysPlay: true },
    { account: FREE, kind: 'refused', free: true },
  ],
};
const WHY = "This key plays with the Spotify account signed in on this speaker, and that is a free account. Spotify keys need Premium: open the Spotify app with a Premium account and tap this speaker's entry ending in (STR) once.";

const tile = (page, slot) => page.locator(`#presets .preset[data-slot="${slot}"]`);
const mark = (page, slot) => tile(page, slot).locator('.num .kb');

test.describe('phone: a key that needs Premium', () => {
  test.use({ phoneOverrides: { '/api/presets': { body: PRESETS }, '/spotify/info': { body: INFO } } });

  test('is marked like the app\'s badge, with the why as its tooltip', async ({ phone }) => {
    const { page } = phone;
    await expect(mark(page, 4)).toHaveCount(1);
    await expect(mark(page, 4)).toHaveAttribute('data-kind', 'needsPremium');
    await expect(mark(page, 4)).toHaveAttribute('title', WHY);
    await expect(tile(page, 4).locator('.num .vh')).toHaveText(', Needs Premium,');
    // The free account's own key keeps its mark; a Liked Songs key, which
    // never plays with another account, waits for its own account (#2737), and a key
    // the speaker plays with another account gets no mark.
    await expect(mark(page, 2)).toHaveAttribute('data-kind', 'free');
    await expect(mark(page, 3)).toHaveAttribute('data-kind', 'noLogin');
    await expect(mark(page, 5)).toHaveCount(0);
    await expect(mark(page, 1)).toHaveCount(0);
    if (process.env.SHOOT_DIR) {
      await page.locator('#presets').screenshot({ path: `${process.env.SHOOT_DIR}/spotify-key-premium-phone.png`, animations: 'disabled' });
    }
  });

  test('the key\'s editor says why and what to do', async ({ phone }) => {
    const { page } = phone;
    await expect(mark(page, 4)).toHaveCount(1);
    await tile(page, 4).locator('.ren').click();
    const why = page.locator('#presets .preset.renaming .kbwhy');
    await expect(why).toHaveAttribute('data-kind', 'needsPremium');
    await expect(why.locator('p')).toHaveText([WHY]);
  });
});

test.describe('phone: a key that needs Premium, German', () => {
  test.use({ phoneLang: 'de', phoneOverrides: { '/api/presets': { body: PRESETS }, '/spotify/info': { body: INFO } } });

  test('speaks du-form', async ({ phone }) => {
    const { page } = phone;
    await expect(mark(page, 4)).toHaveCount(1);
    await expect(tile(page, 4).locator('.num .vh')).toHaveText(', Braucht Premium,');
    await expect(mark(page, 4)).toHaveAttribute('title', /^Diese Taste spielt mit dem Spotify-Konto, das auf diesem Lautsprecher angemeldet ist.*tippe einmal auf den Eintrag dieses Lautsprechers mit \(STR\) am Ende\.$/);
  });
});
