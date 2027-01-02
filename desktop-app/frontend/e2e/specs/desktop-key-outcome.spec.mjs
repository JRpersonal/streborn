// What a Spotify key press ended with in the background (discussion #2318,
// internal/webui/keyoutcome.go, src/keyoutcome.js): a hardware key, a Home
// Assistant press or an app press whose answer already returned gives up or
// changes course after the fact, and the app says why and what to do in a
// note right under the keys, once, until it is dismissed.
//
// The mock serves the notes inside the Status answer the way the agent does
// (scenario.keyNotes, testkit/desktop-mock.mjs).
//
//   E2E_PORT=4187 npx playwright test specs/desktop-key-outcome.spec.mjs
//   E2E_SHOTS=../../../docs/screenshots ... writes the screenshots

import { test, expect } from '../fixtures.mjs';
import { settle } from '../helpers/clock.mjs';
import { KILL_ANIM } from '../helpers/a11y.mjs';

const ALL_CODES = {
  livingRoom: [
    { slot: 2, code: 'no-login', ageSec: 20 },
    { slot: 3, code: 'not-reachable', ageSec: 15 },
    { slot: 4, code: 'spotify-refused', ageSec: 12 },
    { slot: 12, code: 'account-refused-played-current', ageSec: 8, account: 'Grace' },
  ],
};

const TEXT = {
  'no-login': 'Spotify did not play: this speaker has no Spotify login it can use. Pick it once in the Spotify app: '
    + 'tap the devices icon and choose the entry ending in (STR).',
  'not-reachable': 'Spotify was not reachable, so the key did not play. Press it again in a moment.',
  // The speaker's entries by name (#2464).
  'spotify-refused': "Spotify won't stream this account on “Living Room (STR)”. If the Spotify app also lists "
    + '“Living Room” without (STR), that one still plays it.',
  'account-refused-played-current': "Spotify refused Grace's login on this speaker, so the key played with the speaker's "
    + "current account instead. Grace can pick the speaker's entry ending in (STR) in the Spotify app to bring their account back.",
};

const note = (page) => page.locator('#keyOutcomeNote');
const item = (page, slot) => note(page).locator(`.key-note-item[data-slot="${slot}"]`);
const shot = (loc, name) => (process.env.E2E_SHOTS ? loc.screenshot({ path: `${process.env.E2E_SHOTS}/${name}` }) : null);

for (const [label, ui2] of [['current layout', false], ['UI 2.0', true]]) {
  test.describe(`key outcome notes, ${label}`, () => {
    test.use({ ui2, fakeClock: true, scenario: { keyNotes: ALL_CODES } });

    test('each code says why and what to do, right under the keys', async ({ app }) => {
      const { page } = app;
      await settle(page, 9_000);
      await page.addStyleTag({ content: KILL_ANIM });
      await expect(note(page)).toBeVisible();
      // Right under the key grid.
      expect(await page.evaluate(() => document.getElementById('presets').nextElementSibling.id)).toBe('keyOutcomeNote');
      await expect(note(page).locator('.key-note-item')).toHaveCount(4);
      await expect(item(page, 2).locator('strong')).toHaveText('2Key 2');
      await expect(item(page, 12).locator('strong')).toHaveText('66Key 6, press twice');
      for (const n of ALL_CODES.livingRoom) {
        await expect(item(page, n.slot).locator('.small')).toHaveText(TEXT[n.code]);
      }
      await shot(note(page), ui2 ? 'key-outcome-ui2.png' : 'key-outcome-classic.png');
    });

    test('dismissed, it does not come back on the next polls', async ({ app }) => {
      const { page } = app;
      await settle(page, 9_000);
      await item(page, 12).getByRole('button', { name: 'Dismiss the note on Key 6 (twice)' }).click();
      await expect(item(page, 12)).toHaveCount(0);
      await expect(note(page).locator('.key-note-item')).toHaveCount(3);
      await page.clock.runFor(20_000);
      await expect(item(page, 12)).toHaveCount(0);
      for (const slot of [2, 3, 4]) {
        await item(page, slot).locator('.key-note-dismiss').click();
      }
      await expect(note(page)).toHaveCount(0);
      await page.clock.runFor(20_000);
      await expect(note(page)).toHaveCount(0);
    });
  });
}

test.describe('key outcome notes, the key\'s account refused', () => {
  test.use({
    ui2: true,
    fakeClock: true,
    scenario: { keyNotes: { livingRoom: [{ slot: 12, code: 'account-refused-played-current', ageSec: 8, account: 'Grace' }] } },
  });

  test('the key\'s account case alone, for the screenshot', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    await page.addStyleTag({ content: KILL_ANIM });
    await expect(item(page, 12)).toBeVisible();
    await expect(item(page, 12).locator('.small')).toHaveText(TEXT['account-refused-played-current']);
    await shot(page.locator('#presets').locator('xpath=..'), 'key-outcome-account-refused.png');
  });

  test('a note that was seen is not shown again after the app restarts', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    await expect(item(page, 12)).toBeVisible();
    await page.reload();
    await settle(page, 9_000);
    await expect(page.locator('#presets .preset').first()).toBeVisible();
    await expect(note(page)).toHaveCount(0);
  });
});

test.describe('key outcome notes, the key pressed again', () => {
  test.use({ fakeClock: true, scenario: { keyNotes: { livingRoom: [{ slot: 3, code: 'not-reachable', ageSec: 15 }] } } });

  test('a new press of the key takes its note away', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    await expect(item(page, 3)).toBeVisible();
    await page.locator('#presets .preset[data-slot="3"] .preset-body').click();
    await page.clock.runFor(10_000);
    await expect(note(page)).toHaveCount(0);
  });
});

test.describe('key outcome notes that are not shown', () => {
  test.use({
    fakeClock: true,
    scenario: {
      keyNotes: {
        livingRoom: [
          { slot: 2, code: 'some-future-code', ageSec: 5 },
          { slot: 3, code: 'no-login', ageSec: 121 },
        ],
        bedroom: [{ slot: 1, code: 'no-login', ageSec: 5 }],
      },
    },
  });

  test('an unknown code, a press older than two minutes, another speaker\'s note', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    await expect(page.locator('#presets .preset').first()).toBeVisible();
    await expect(note(page)).toHaveCount(0);
    await expect(page.getByText('some-future-code')).toHaveCount(0);
  });
});

// #2694: an update the app was closed in the middle of left three speakers
// without their Spotify engine, and every Spotify key on them said "press it
// again in a moment", which could never help. The speaker now says why.
test.describe('key outcome notes, the Spotify engine is missing', () => {
  test.use({
    ui2: true,
    fakeClock: true,
    scenario: { keyNotes: { livingRoom: [{ slot: 3, code: 'engine-missing', ageSec: 6 }] } },
  });

  test('says the engine is missing and that the speaker update brings it back', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    await page.addStyleTag({ content: KILL_ANIM });
    await expect(item(page, 3)).toBeVisible();
    await expect(item(page, 3).locator('.small')).toHaveText(
      "This speaker's Spotify engine is missing, so Spotify keys can't play. "
      + 'Run the speaker update again (Update all speakers) and it comes back.');
    await shot(page.locator('#presets').locator('xpath=..'), 'key-outcome-engine-missing.png');
  });
});
