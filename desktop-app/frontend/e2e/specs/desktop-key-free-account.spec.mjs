// A Spotify key saved under an account on Spotify Free, pressed while the
// Premium account signed in on the speaker is one Spotify blocks (discussion
// #1077): the app starts from the key, says both and how to fix it, and the
// notice about the blocked account alone stays away. And a Spotify key on an
// older speaker without its Spotify engine (discussion #2694): the app says so
// at once and never sends the press.
//
//   E2E_PORT=4651 npx playwright test specs/desktop-key-free-account.spec.mjs
//   SHOOT_DIR=<dir> ... saves whole-window pictures.

import { test, expect } from '../fixtures.mjs';
import { settle, runFor } from '../helpers/clock.mjs';
import { en } from '../helpers/i18n.mjs';
import { PRESETS, ROSTER } from '../../testkit/demo-data.mjs';

const LR = ROSTER.livingRoom;
// Placeholder ids.
const FREE = 'free00account00id000001';
const BLOCKED = 'prem00account00id000002';
const KEY6 = { slot: 6, name: 'Road Trip', type: 'spotify', stream_url: '', uri: 'spotify:playlist:37i9dQZF1DXcBWIGoYBM5M', account: FREE, art: PRESETS[5].art };
const KEYS = [...PRESETS.slice(0, 5), KEY6];
const INFO = {
  bitrate: 0, track: '', artist: '', cover: '', context: KEY6.uri, account: BLOCKED, accountNames: { [BLOCKED]: 'Sam' },
  premiumRequired: false, audioKeyRefused: true, accountRefused: true, accountRefusedName: 'Sam', canRecall: true, product: 'premium',
};
const NOTE = { slot: 6, code: 'spotify-refused', ageSec: 5, keyFree: true };
const WHY = "This key's account (free00…) is on Spotify Free, and Spotify blocks the Premium account signed in on this speaker.";
const SIZES = { narrow: { width: 1000, height: 700 }, medium: { width: 1240, height: 860 }, wide: { width: 1800, height: 1000 } };

const item = (page) => page.locator('#keyOutcomeNote .key-note-item[data-slot="6"]');
const row = (page) => page.locator('#spotifyRefusedRow');
const shoot = (page, name) => (process.env.SHOOT_DIR
  ? page.screenshot({ path: `${process.env.SHOOT_DIR}/${name}.png`, animations: 'disabled' }) : null);

async function pressedKey6(page) {
  await page.evaluate(([h, n]) => {
    const st = window.__strMock.state;
    st.playing[h] = 'STOP_STATE';
    st.item[h] = { source: 'UPNP', location: `http://${h}:8888/spotify/stream-6.ogg`, name: 'Road Trip', art: '' };
    st.keyNotes[h] = [n];
  }, [LR.host, NOTE]);
}

for (const ui2 of [true, false]) {
  const layout = ui2 ? 'ui2' : 'classic';
  test.describe(`free account's key, ${layout}`, () => {
    test.use({
      ui2, fakeClock: true, viewport: SIZES.medium,
      scenario: { presets: { livingRoom: KEYS }, bindings: { SpotifyNowPlaying: { value: INFO } } },
    });

    test('the note says what, why and how to fix it, alone, with Spotify support one click away', async ({ app }) => {
      const { page } = app;
      await settle(page, 9_000);
      await pressedKey6(page);
      await runFor(page, 12_000);
      await expect(item(page).locator('strong')).toHaveText("Can't play Key 6");
      await expect(item(page).locator('.small').nth(0)).toHaveText(WHY);
      await expect(item(page).locator('.key-note-fix')).toHaveText(`${en('keyNote.keyFreeFixLabel')} ${en('keyNote.keyFreeFix')}`);
      await expect(row(page)).toBeHidden();
      for (const [size, vp] of Object.entries(SIZES)) {
        await page.setViewportSize(vp);
        await item(page).scrollIntoViewIfNeeded();
        await shoot(page, `app-${layout}-${size}`);
      }
      await item(page).locator('summary').click();
      await expect(item(page).locator('[data-str-refusal]').first()).toBeVisible();
      // The polls leave it open.
      await runFor(page, 12_000);
      await expect(item(page).locator('[data-str-refusal]').first()).toBeVisible();
      await item(page).scrollIntoViewIfNeeded();
      await shoot(page, `app-${layout}-unfolded`);
      const over = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
      expect(over).toBeLessThanOrEqual(0);
    });

    test('dismissed, the now-playing notice tells the same story, not the blocked account alone', async ({ app }) => {
      const { page } = app;
      await settle(page, 9_000);
      await pressedKey6(page);
      await runFor(page, 12_000);
      await item(page).locator('.key-note-dismiss').click();
      await runFor(page, 12_000);
      await expect(row(page)).toBeVisible();
      await expect(row(page).locator('strong')).toHaveText("Can't play Key 6");
      await expect(row(page)).toContainText(WHY);
      await expect(row(page).locator('.spotify-refused-lead')).toHaveCount(0);
      await expect(row(page).locator('details')).toHaveCount(1);
      await shoot(page, `app-${layout}-dismissed`);
      // A start from the Spotify app is the signed-in account's own.
      await page.evaluate((h) => { window.__strMock.state.item[h].location = `http://${h}:8888/spotify/stream.ogg`; }, LR.host);
      await runFor(page, 12_000);
      await expect(row(page).locator('.spotify-refused-lead')).toHaveText(en('spotify.accountRefusedNamed', { account: 'Sam' }));
    });
  });

  test.describe(`no engine on an older speaker, ${layout}`, () => {
    test.use({
      ui2, viewport: SIZES.medium,
      scenario: {
        presets: { livingRoom: KEYS },
        boxPatches: { livingRoom: { version: 'v1.22.2' } },
        bindings: { BoxAgentVersion: { value: { version: 'v1.22.2', build: '2026-12-01', goLibrespot: 'missing' } }, PendingUpdateIntent: { value: { action: 'engine', name: 'Living Room' } } },
      },
    });

    test('a Spotify key says at once that the engine is missing and is not sent; a station is', async ({ app, mock }) => {
      const { page } = app;
      // The start-up hint about it: two short sentences.
      const hint = page.getByText(en('update.engineMissing', { name: 'Living Room' }));
      await expect(hint).toBeVisible();
      await shoot(page, `app-${layout}-no-engine-hint`);
      const tile = (n) => page.locator(`#presets .preset[data-slot="${n}"]`);
      await tile(6).locator('.preset-body').click();
      await expect(tile(6)).toContainText(en('keyNote.engineMissing'), { timeout: 3_000 });
      expect(await mock.count('PlaySlot')).toBe(0);
      await shoot(page, `app-${layout}-no-engine-key`);
      await tile(1).locator('.preset-body').click();
      await mock.expectCalled('PlaySlot', { pred: (c) => c.args[2] === 1, times: 1 });
    });
  });
}
