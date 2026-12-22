// The app always opens with a speaker selected (src/speakerautopick.js): the
// one you chose last, else the first reachable speaker with STR in the list.
// No "No speaker chosen" card with a button to the speaker list; a reload
// brings back the speaker you chose; a speaker picked for you is not
// remembered as your choice; only Bose originals leave nothing to select, and
// then the way is Set up STR.
//
//   E2E_PORT=4183 npx playwright test specs/desktop-ui2-preselect-speaker.spec.mjs

import { test, expect } from '../fixtures.mjs';
import { en } from '../helpers/i18n.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';

const LR = ROSTER.livingRoom;
const BED = ROSTER.bedroom;
const chosen = (page) => page.locator('#ui2SpkLists .ui2-spk-pick[aria-current="true"]');
const pick = (page, box) => page.locator(`#ui2SpkLists .ui2-spk-pick[data-host="${box.host}"]`);
const lastStored = (page) => page.evaluate(() => localStorage.getItem('lastBoxDeviceID'));

// noDeadEnd: a speaker is in control, the player shows its controls and Radio
// shows no state card in place of the stations.
async function expectSpeakerInControl(page, box) {
  await expect(chosen(page)).toHaveCount(1);
  await expect(chosen(page)).toHaveAttribute('data-host', box.host);
  const player = page.locator('#ui2Player');
  await expect(player.locator('.ui2-player-empty')).toBeHidden();
  await expect(player.locator('.ui2-player-transport')).toBeVisible();
  await expect(page.locator('#ui2RadioState')).toBeHidden();
  await expect(page.locator('.u-state[data-phase="noneChosen"]')).toHaveCount(0);
  await expect(page.locator('[data-state-act="list"]')).toHaveCount(0);
}

test.describe('UI 2.0: a speaker is always chosen', () => {
  test.describe('nothing chosen before', () => {
    // Living Room, Bedroom, Office (offline), Kitchen (a Bose original), and no
    // stored choice: the first reachable speaker with STR by name is Bedroom.
    test.use({ ui2: true, scenario: { current: null } });

    test('1. the first reachable speaker with STR is chosen, and not remembered as yours', async ({ app }) => {
      const { page } = app;
      await expectSpeakerInControl(page, BED);
      expect(await lastStored(page)).toBeNull();
    });
  });

  test.describe('the speaker chosen last is gone', () => {
    test.use({ ui2: true, scenario: { current: null, seed: { extraStorage: { lastBoxDeviceID: 'GONE00000000' } } } });

    test('2. the first reachable speaker with STR stands in, the stored choice stays', async ({ app }) => {
      const { page } = app;
      await expectSpeakerInControl(page, BED);
      expect(await lastStored(page)).toBe('GONE00000000');
    });
  });

  test.describe('a speaker chosen before', () => {
    test.use({ ui2: true });

    test('3. opens on it, and a reload restores the one chosen since', async ({ app, mock }) => {
      const { page } = app;
      await expectSpeakerInControl(page, LR);
      await pick(page, BED).click();
      await expect(chosen(page)).toHaveAttribute('data-host', BED.host);
      expect(await lastStored(page)).toBe(BED.deviceID);

      await page.reload();
      await expect(page.locator('#ui2Shell')).toBeVisible();
      await expectSpeakerInControl(page, BED);
      // The search after the start keeps it: a choice is never overridden.
      await mock.expectCalled('DiscoverBoxes');
      await expect(page.locator('#ui2SpkLists .ui2-spk-row')).toHaveCount(4);
      await expect(chosen(page)).toHaveAttribute('data-host', BED.host);
    });
  });

  test.describe('only Bose originals', () => {
    test.use({ ui2: true, scenario: { boxes: ['kitchen'], current: null } });

    test('4. nothing to choose: the player says no speaker has STR yet and offers Set up STR', async ({ app }) => {
      const { page } = app;
      const empty = page.locator('#ui2Player .ui2-player-empty');
      await expect(empty).toBeVisible();
      await expect(empty.locator('.ui2-player-state-text')).toHaveText(en('ui2.state.noStrTitle'));
      const setup = empty.locator('[data-state-act="add"]');
      await expect(setup).toHaveText(en('ui2.speakers.list.setUp'));
      await expect(page.locator('[data-state-act="list"]')).toHaveCount(0);
      await setup.click();
      await expect(page.locator('#ui2SetupWizard')).toBeVisible();
    });
  });
});
