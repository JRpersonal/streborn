// phone-key-login-gone-note: discussion #1587. A Spotify key whose own
// account's login Spotify rejected carries the amber "Sign in again" mark on
// both apps. Pressed, it played with another account, and when Spotify
// refused that one the phone said "Spotify won't stream this account" with
// the support buttons, while the desktop app's mark said to sign the key's
// account in again. The phone now says the mark's words, without the
// support buttons; the mark has the desktop app's colours; and on a device
// that hovers the mark shows the why and the step itself.
//
//   SHOOT_DIR=<dir> also saves a picture of the note and the mark.

import { test, expect } from '../fixtures.mjs';

const GRACE = 'a1b2c3d4e5f6a7b8c9d0e1f2a3';
const ANNA = 'b9c8d7e6f5a4b3c2d1e0f9a8b7';
const list = (id) => `spotify:playlist:37i9dQZF1DX${id}`;

const PRESETS = [
  { slot: 1, name: 'BBC Radio 1', type: 'radio', stream_url: 'http://example.com/bbc1' },
  { slot: 2, name: 'Coffee Shop (G)', type: 'spotify', uri: list('aaaa'), account: GRACE },
  { slot: 3, name: 'Refused Mix', type: 'spotify', uri: list('bbbb'), account: ANNA },
];
const INFO = {
  account: ANNA, canRecall: true,
  blockedAccounts: [
    { account: GRACE, kind: 'loginRejected' },
    { account: ANNA, kind: 'refused', premium: true },
  ],
};

const tile = (page, slot) => page.locator(`#presets .preset[data-slot="${slot}"]`);
const mark = (page, slot) => tile(page, slot).locator('.num .kb');
const card = (page) => page.locator('#keyNoteCard');
const row = (page, slot) => card(page).locator(`.key-note[data-slot="${slot}"]`);
const poll = (page) => page.evaluate(() => window.refreshStatus());

test.describe('phone: a refused press of a key whose own login is gone', () => {
  test.use({ phoneOverrides: { '/api/presets': { body: PRESETS }, '/spotify/info': { body: INFO } } });

  test('says to sign the key\'s account in again, no support buttons', async ({ phone }) => {
    const { page, handler } = phone;
    await expect(mark(page, 2)).toHaveAttribute('data-kind', 'login');
    handler.options.keyNotes = [
      { slot: 2, code: 'spotify-refused', ageSec: 3 },
      { slot: 3, code: 'spotify-refused', ageSec: 3 },
    ];
    await poll(page);
    const T = await page.evaluate(() => ({ login: window.T.kbLogin, step: window.T.kbLoginStep, refused: window.spRefusedLead({ name: '', free: false }) }));
    await expect(row(page, 2)).toContainText(`${T.login} ${T.step}`);
    await expect(row(page, 2)).not.toContainText(T.refused);
    await expect(row(page, 2).locator('#knSupport2Open')).toHaveCount(0);
    // A key whose own account Spotify refuses keeps the refusal and its buttons.
    await expect(row(page, 3)).toContainText(T.refused);
    await expect(row(page, 3).locator('#knSupport3Open')).toHaveCount(1);
    if (process.env.SHOOT_DIR) {
      await card(page).scrollIntoViewIfNeeded();
      await card(page).screenshot({ path: `${process.env.SHOOT_DIR}/phone-key-login-gone-note.png`, animations: 'disabled' });
      await page.locator('#presets').screenshot({ path: `${process.env.SHOOT_DIR}/phone-key-mark-colours.png`, animations: 'disabled' });
    }
  });

  test('the mark has the desktop app\'s amber and red, and a hover text', async ({ phone }) => {
    const { page } = phone;
    await expect(mark(page, 2)).toHaveCount(1);
    const color = (slot) => mark(page, slot).evaluate((el) => getComputedStyle(el).color);
    expect(await color(2)).toBe('rgb(138, 90, 0)'); // --u-warn, light
    expect(await color(3)).toBe('rgb(179, 38, 30)'); // --u-danger, light
    const T = await page.evaluate(() => ({ login: window.T.kbLogin, step: window.T.kbLoginStep }));
    await expect(mark(page, 2)).toHaveAttribute('title', `${T.login} ${T.step}`);
  });
});
