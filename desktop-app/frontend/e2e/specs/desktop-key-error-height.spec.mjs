// A long error on a key (discussion #2694, ST10, v1.22.2): "The speaker is not
// responding yet ..." ran to nine lines and the whole row of keys grew with
// it. A key shows two lines of an error; the tooltip has all of it, on hover
// and on keyboard focus. A speaker without its Spotify engine says so.
//
//   E2E_PORT=4194 npx playwright test specs/desktop-key-error-height.spec.mjs --project=desktop
//   E2E_SHOTS=<dir> also saves the keys with the tooltip open.

import { test, expect } from '../fixtures.mjs';
import { en } from '../helpers/i18n.mjs';
import { mergeScenario } from '../../testkit/scenario.mjs';

const SHOTS = process.env.E2E_SHOTS || '';
const tile = (page, slot) => page.locator(`#presets .preset[data-slot="${slot}"]`);
const tip = (page) => page.locator('#keyBlockedTip');

for (const ui2 of [true, false]) {
  for (const [code, key] of [['box_not_ready', 'play.errNoAnswerWhilePlaying'], ['spotify-engine-missing: The Spotify engine is missing', 'keyNote.engineMissing']]) {
    test.describe(`${code.split(':')[0]}, ${ui2 ? 'UI 2.0' : 'classic'}`, () => {
      test.use({ ui2, viewport: { width: 1240, height: 900 }, scenario: mergeScenario({}, { bindings: { PlaySlot: { error: code } } }) });

      test('the key grows by two lines at most and the tooltip has the whole error', async ({ app }) => {
        const { page } = app;
        const before = (await tile(page, 3).boundingBox()).height;
        await tile(page, 3).click();
        const line = tile(page, 3).locator('.preset-state.state-err');
        await expect(line).toContainText(en(key));
        const lineHeight = await line.evaluate((el) => {
          const cs = getComputedStyle(el);
          return parseFloat(cs.lineHeight) || parseFloat(cs.fontSize) * 1.5;
        });
        expect((await line.boundingBox()).height).toBeLessThanOrEqual(lineHeight * 2 + 4);
        const after = (await tile(page, 3).boundingBox()).height;
        expect(after - before).toBeLessThanOrEqual(lineHeight * 2 + 8);
        await line.locator('.key-err-tip').focus();
        await expect(tip(page)).toHaveText(en(key));
        await expect(line.locator('.key-err-tip')).toHaveAccessibleName(en(key));
        if (SHOTS) await page.screenshot({ path: `${SHOTS}/key-error-${ui2 ? 'ui2' : 'classic'}-${key}.png` });
      });
    });
  }
}
