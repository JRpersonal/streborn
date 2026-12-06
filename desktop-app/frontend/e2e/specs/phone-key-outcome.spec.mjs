// phone-key-outcome: the phone remote says what a Spotify key press ended
// with in the background (discussion #2318, internal/webui/keyoutcome.go) in
// its notice area, the same as the desktop app: why, and what to do, once,
// until the cross takes it away. In both layouts and never for a code the
// page does not know.
//
// The mock serves the notes inside /api/status as the agent does
// (testkit/phone-mock.mjs options.keyNotes).
//
//   E2E_SHOTS=<dir> also saves a screenshot of the card.

import { test, expect } from '../fixtures.mjs';

const NOTES = [
  { slot: 2, code: 'no-login', ageSec: 20 },
  { slot: 3, code: 'not-reachable', ageSec: 15 },
  { slot: 4, code: 'spotify-refused', ageSec: 12 },
  { slot: 12, code: 'account-refused-played-current', ageSec: 8, account: 'Grace' },
];

async function bootDone(page) {
  await expect(page.locator('#presets .preset').first()).toBeVisible();
}

async function preview(page) {
  await page.addInitScript(() => { try { localStorage.setItem('str.ui2Preview', '1'); } catch (e) { /* none */ } });
  await page.reload();
  await expect(page.locator('html')).toHaveClass(/(^|\s)ui2(\s|$)/);
}

// poll asks /api/status once now instead of waiting for the 5 s interval.
const poll = (page) => page.evaluate(() => window.refreshStatus());

const card = (page) => page.locator('#keyNoteCard');
const row = (page, slot) => card(page).locator(`.key-note[data-slot="${slot}"]`);

for (const [label, ui2] of [['current layout', false], ['preview', true]]) {
  test.describe(`key outcome notes, ${label}`, () => {
    test('each code says why and what to do', async ({ phone }) => {
      const { page, handler } = phone;
      if (ui2) await preview(page);
      await bootDone(page);
      handler.options.keyNotes = NOTES;
      await poll(page);
      await expect(card(page)).toBeVisible();
      await expect(card(page).locator('.key-note')).toHaveCount(4);
      const T = await page.evaluate(() => ({
        noLogin: window.T.knNoLogin, notReachable: window.T.knNotReachable, refused: window.T.spRefused,
      }));
      await expect(row(page, 2).locator('.label')).toHaveText('Key 2');
      await expect(row(page, 2)).toContainText(T.noLogin);
      await expect(row(page, 3)).toContainText(T.notReachable);
      expect(T.notReachable).toBe('Spotify was not reachable, so the key did not play. Press it again in a moment.');
      // The refused audio key keeps the refusal notice's words (#2306).
      await expect(row(page, 4)).toContainText(T.refused);
      await expect(row(page, 12).locator('.label')).toHaveText('Key 6 twice');
      await expect(row(page, 12)).toContainText("Spotify refused Grace's login on this speaker, so the key played with the speaker's current account instead.");
      if (process.env.E2E_SHOTS && !ui2) {
        await card(page).scrollIntoViewIfNeeded();
        await card(page).screenshot({ path: `${process.env.E2E_SHOTS}/phone-key-outcome.png` });
      }
    });

    test('the cross takes a note away for good', async ({ phone }) => {
      const { page, handler } = phone;
      if (ui2) await preview(page);
      await bootDone(page);
      handler.options.keyNotes = [NOTES[3]];
      await poll(page);
      await expect(row(page, 12)).toBeVisible();
      await row(page, 12).getByRole('button', { name: 'Dismiss the note on Key 6 twice' }).click();
      await expect(card(page)).toBeHidden();
      await poll(page);
      await expect(card(page)).toBeHidden();
    });
  });
}

test.describe('key outcome notes that are not shown', () => {
  test('an unknown code and a press older than two minutes', async ({ phone }) => {
    const { page, handler } = phone;
    await bootDone(page);
    handler.options.keyNotes = [
      { slot: 2, code: 'some-future-code', ageSec: 5 },
      { slot: 3, code: 'no-login', ageSec: 121 },
    ];
    await poll(page);
    await expect(card(page)).toBeHidden();
    await expect(page.getByText('some-future-code')).toHaveCount(0);
  });

  test('a note that left the screen does not come back', async ({ phone }) => {
    const { page, handler } = phone;
    await bootDone(page);
    handler.options.keyNotes = [NOTES[1]];
    await poll(page);
    await expect(row(page, 3)).toBeVisible();
    // The key pressed again: the agent no longer sends it.
    handler.options.keyNotes = [];
    await poll(page);
    await expect(card(page)).toBeHidden();
    // A late answer that still carries it does not bring it back.
    handler.options.keyNotes = [NOTES[1]];
    await poll(page);
    await expect(card(page)).toBeHidden();
  });
});
