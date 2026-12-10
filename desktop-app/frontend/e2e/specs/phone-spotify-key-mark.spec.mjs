// phone-spotify-key-mark: a Spotify key that stays silent gets a small mark on
// the phone remote, as it gets a badge in the desktop app (discussion #2318):
// red for an account Spotify refuses or a free one, amber for a login Spotify
// rejected, no mark for a key the speaker plays with another account. The
// words are in the key's editor (the pencil), not on the tile.
//
// Read from /spotify/info blockedAccounts and each key's account, the same
// rule as spotifykeyblock.js; one read when the keys are drawn.
//
//   E2E_PORT=4186 npx playwright test specs/phone-spotify-key-mark.spec.mjs
//   SHOOT_DIR=<dir> ... saves a picture of the keys and of the editor.

import { test, expect } from '../fixtures.mjs';

// Opaque ids, the kind a modern Spotify account has: never printed.
const ANNA = 'a1b2c3d4e5f6a7b8c9d0e1f2a3';
const BEN = 'b9c8d7e6f5a4b3c2d1e0f9a8b7';
const CARL = 'c0ffee0c0ffee0c0ffee0c0ffe';
const DORA = 'd0d0d0d0d0d0d0d0d0d0d0d0d0';
const list = (id) => `spotify:playlist:37i9dQZF1DX${id}`;

const PRESETS = [
  { slot: 1, name: 'BBC Radio 1', type: 'radio', stream_url: 'http://example.com/bbc1' },
  { slot: 2, name: 'Morning Mix', type: 'spotify', uri: list('aaaa'), account: ANNA },
  { slot: 3, name: 'Old Login', type: 'spotify', uri: list('bbbb'), account: CARL },
  { slot: 4, name: 'Free Picks', type: 'spotify', uri: list('cccc'), account: BEN },
  { slot: 5, name: 'Plays Anyway', type: 'spotify', uri: list('dddd'), account: DORA },
  { slot: 6, name: 'Daily Mix', type: 'spotify', uri: list('eeee'), account: '' },
];
const INFO = {
  account: '', canRecall: true,
  blockedAccounts: [
    { account: CARL, kind: 'loginRejected' },
    { account: ANNA, kind: 'refused', premium: true },
    { account: BEN, kind: 'refused', free: true },
    { account: DORA, kind: 'refused', keysPlay: true },
  ],
};

const tile = (page, slot) => page.locator(`#presets .preset[data-slot="${slot}"]`);
const mark = (page, slot) => tile(page, slot).locator('.num .kb');

test.describe('phone: Spotify key mark', () => {
  test.use({ phoneOverrides: { '/api/presets': { body: PRESETS }, '/spotify/info': { body: INFO } } });

  test('marks the silent keys by the app\'s rule, red or amber, and names it for a screen reader', async ({ phone }) => {
    const { page, handler } = phone;
    await expect(mark(page, 2)).toHaveCount(1);
    await expect(mark(page, 2)).toHaveAttribute('data-kind', 'refused');
    await expect(mark(page, 3)).toHaveAttribute('data-kind', 'login');
    await expect(mark(page, 4)).toHaveAttribute('data-kind', 'free');
    // The speaker plays key 5 with another account, and nobody is logged in
    // to judge key 6 by: no mark, never a guess. The radio key has none.
    await expect(mark(page, 5)).toHaveCount(0);
    await expect(mark(page, 6)).toHaveCount(0);
    await expect(mark(page, 1)).toHaveCount(0);

    const color = (slot) => mark(page, slot).evaluate((el) => getComputedStyle(el).color);
    expect(await color(2)).toBe(await color(4));
    expect(await color(3)).not.toBe(await color(2));

    // No new control: the tile stays the one button, the word is in its name.
    await expect(tile(page, 2).locator('button')).toHaveCount(1); // the pencil
    await expect(tile(page, 2).locator('.num .vh')).toHaveText(', Blocked,');
    await expect(tile(page, 3).locator('.num .vh')).toHaveText(', Sign in again,');

    // The keys are drawn once more after the answer, and the page asks once.
    const reads = handler.calls.filter((c) => new URL(c.url).pathname === '/spotify/info').length;
    expect(reads).toBe(1);
    if (process.env.SHOOT_DIR) {
      await page.locator('#presets').screenshot({ path: `${process.env.SHOOT_DIR}/spotify-key-mark-phone.png`, animations: 'disabled' });
    }
  });

  test('the key\'s editor says why, with the Premium sentence for a refused account read as Premium', async ({ phone }) => {
    const { page } = phone;
    await expect(mark(page, 2)).toHaveCount(1);
    await tile(page, 2).locator('.ren').click();
    const why = page.locator('#presets .preset.renaming .kbwhy');
    await expect(why).toHaveAttribute('data-kind', 'refused');
    await expect(why.locator('p')).toHaveText([
      'This key stays silent: Spotify blocks its account on (STR) speakers.',
      'Only Spotify can lift this. Tell Spotify support, and the more people report it, the likelier they act.',
      'A Premium subscription that has run out shows up like this too, and then the account needs Premium again.',
    ]);
    if (process.env.SHOOT_DIR) {
      await page.locator('#presets').screenshot({ path: `${process.env.SHOOT_DIR}/spotify-key-mark-phone-editor.png`, animations: 'disabled' });
    }
    await page.locator('#presets .preset.renaming .renrow .btn').nth(1).click();

    await tile(page, 3).locator('.ren').click();
    await expect(why.locator('p')).toHaveText([
      'This key stays silent: Spotify rejected the login of its account.',
      'To log it in again, open the Spotify app with this account and tap the speaker\'s entry ending in (STR) once.',
    ]);
    await page.locator('#presets .preset.renaming .renrow .btn').nth(1).click();

    await tile(page, 5).locator('.ren').click();
    await expect(page.locator('#presets .preset.renaming')).toHaveCount(1);
    await expect(why).toHaveCount(0);
  });
});

test.describe('phone: Spotify key mark, German', () => {
  test.use({ phoneLang: 'de', phoneOverrides: { '/api/presets': { body: PRESETS }, '/spotify/info': { body: INFO } } });

  test('speaks du-form in the editor', async ({ phone }) => {
    const { page } = phone;
    await expect(mark(page, 4)).toHaveCount(1);
    await expect(tile(page, 4).locator('.num .vh')).toHaveText(', Gesperrt,');
    await tile(page, 2).locator('.ren').click();
    const why = page.locator('#presets .preset.renaming .kbwhy p');
    await expect(why.nth(0)).toHaveText('Diese Taste bleibt stumm: Spotify sperrt ihr Konto auf (STR)-Lautsprechern.');
    await expect(why.nth(2)).toHaveText('Ein abgelaufenes Premium-Abo zeigt sich genauso, dann braucht das Konto wieder Premium.');
  });
});

test.describe('phone: no answer', () => {
  test.use({ phoneOverrides: { '/api/presets': { body: PRESETS }, '/spotify/info': { status: 500, body: {} } } });

  test('marks nothing', async ({ phone }) => {
    const { page, handler } = phone;
    await expect(tile(page, 2)).toBeVisible();
    await expect.poll(() => handler.calls.filter((c) => new URL(c.url).pathname === '/spotify/info').length).toBeGreaterThan(0);
    await expect(page.locator('#presets .kb')).toHaveCount(0);
  });
});

// Key 6 has no account and plays with the account logged in now. With that
// account refused, its mark is the amber "No account" and its editor says how
// to give it one, never "tell Spotify support" (#2318).
test.describe('phone: a key without an account', () => {
  test.use({ phoneOverrides: { '/api/presets': { body: PRESETS }, '/spotify/info': { body: { ...INFO, account: ANNA } } } });

  test('says it has no account and how to fix it', async ({ phone }) => {
    const { page } = phone;
    await expect(mark(page, 6)).toHaveAttribute('data-kind', 'noAccount');
    await expect(tile(page, 6).locator('.num .vh')).toHaveText(', No account,');
    const color = (slot) => mark(page, slot).evaluate((el) => getComputedStyle(el).color);
    expect(await color(6)).toBe(await color(3));
    expect(await color(6)).not.toBe(await color(2));
    await tile(page, 6).locator('.ren').click();
    const why = page.locator('#presets .preset.renaming .kbwhy');
    await expect(why).toHaveAttribute('data-kind', 'noAccount');
    await expect(why.locator('p')).toHaveText([
      'This key was saved without a Spotify account, so it plays with the account logged in on the speaker right now, and that account does not play here.',
      'To fix it, play the playlist once from the Spotify app on the speaker\'s entry ending in (STR), then save the key again.',
    ]);
    await expect(why).not.toContainText('support');
    if (process.env.SHOOT_DIR) {
      await page.locator('#presets').screenshot({ path: `${process.env.SHOOT_DIR}/spotify-key-mark-phone-no-account.png`, animations: 'disabled' });
    }
  });
});
