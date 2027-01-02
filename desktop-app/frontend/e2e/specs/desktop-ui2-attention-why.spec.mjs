// "Needs attention" on a sidebar row says why (discussion #1587). The chip
// stood there for up to an hour after a long press the speaker could not
// keep, without a tooltip and without a way to the message. Now a button lies
// over it: its tooltip is the reason, a press opens the speaker's card with
// the same words, and a refused long press can be dismissed there.
//
//   E2E_PORT=4351 npx playwright test specs/desktop-ui2-attention-why.spec.mjs --project=desktop
//   E2E_SHOTS=<dir> also saves the whole window in both sizes.

import { test, expect } from '../fixtures.mjs';
import { settle, runFor } from '../helpers/clock.mjs';
import { KILL_ANIM } from '../helpers/a11y.mjs';
import { en } from '../helpers/i18n.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';

const LR = ROSTER.livingRoom;
const BR = ROSTER.bedroom;
const OLD = ROSTER.oldAgent;
const SHOTS = process.env.E2E_SHOTS || '';
const WHY = en('speaker.holdRefusedBannerGeneric', { name: BR.friendlyName, slot: '3' });
const ON_KEY = `${WHY} ${en('preset.alreadyOnKey', { n: '1' })}`;

const pick = (page, host) => page.locator(`#ui2SpkLists .ui2-spk-pick[data-host="${host}"]`);
const why = (page, host) => page.locator(`#ui2SpkLists .ui2-spk-why[data-host="${host}"]`);
const card = (page, host) => page.locator(`#view-speakers .spl-item[data-host="${host}"]`);
const refused = { holdRefusedSource: 'LOCAL_INTERNET_RADIO', holdRefusedSlot: '3' };

async function exactlyOver(btn, chip) {
  const c = await chip.boundingBox();
  const b = await btn.boundingBox();
  for (const k of ['x', 'y', 'width', 'height']) expect(Math.abs(b[k] - c[k]), `${k}: chip ${JSON.stringify(c)}, button ${JSON.stringify(b)}`).toBeLessThanOrEqual(1);
}

for (const size of [{ width: 1000, height: 536 }, { width: 1240, height: 740 }]) {
  test.describe(`why a speaker needs attention, ${size.width}x${size.height}`, () => {
    test.use({
      ui2: true,
      fakeClock: true,
      viewport: size,
      scenario: {
        boxes: ['livingRoom', 'bedroom', 'office', 'oldAgent', 'dining'],
        boxPatches: { bedroom: { ...refused, holdRefusedOnKey: '1' }, oldAgent: refused },
      },
    });

    test('the chip tells the reason, opens the card, and the message can be put away', async ({ app }) => {
      const { page } = app;
      await settle(page, 9_000);
      await page.addStyleTag({ content: KILL_ANIM });
      const btn = why(page, BR.host);
      await expect(btn).toHaveAttribute('title', ON_KEY);
      // An older agent does not say why: the sentence stands alone.
      await expect(why(page, OLD.host)).toHaveAttribute('title', WHY.replace(BR.friendlyName, OLD.friendlyName));
      await expect(btn).toHaveAccessibleName(`${BR.friendlyName}, Needs attention`);
      await expect(btn).toHaveAccessibleDescription(ON_KEY);
      await exactlyOver(btn, pick(page, BR.host).locator('[data-chip="attention"]'));
      // Beside "Update", each button lies over its own chip.
      await exactlyOver(why(page, OLD.host), pick(page, OLD.host).locator('[data-chip="attention"]'));
      await exactlyOver(page.locator(`#ui2SpkLists .ui2-spk-upd[data-host="${OLD.host}"]`), pick(page, OLD.host).locator('[data-chip="update"]'));

      // By keyboard: along the row, and the tooltip shows with the focus.
      await pick(page, BR.host).focus();
      for (let i = 0; i < 3 && !(await btn.evaluate((b) => b === document.activeElement)); i++) await page.keyboard.press('ArrowRight');
      await expect(btn).toBeFocused();
      await expect(page.locator('#focusTip')).toHaveText(ON_KEY);
      if (SHOTS) await page.screenshot({ path: `${SHOTS}/attention-tooltip-${size.width}.png` });

      // A press opens the card with the same words; the speaker you control stays.
      await page.keyboard.press('Enter');
      await runFor(page, 200);
      const note = card(page, BR.host).locator('.spl-attn');
      await expect(note).toContainText(ON_KEY);
      await expect(note).toBeInViewport({ ratio: 1 });
      await expect(pick(page, LR.host)).toHaveAttribute('aria-current', 'true');
      if (SHOTS) await page.screenshot({ path: `${SHOTS}/attention-card-${size.width}.png` });

      await note.getByRole('button', { name: en('speaker.issueDismiss') }).click();
      await expect(btn).toHaveCount(0);
      await expect(note).toHaveCount(0);
      // The next look at the speakers does not bring it back.
      await runFor(page, 62_000);
      await expect(btn).toHaveCount(0);
      await expect(why(page, OLD.host)).toHaveCount(1);
    });
  });
}

test.describe('the classic banner', () => {
  test.use({ fakeClock: true, scenario: { boxes: ['livingRoom', 'bedroom'], boxPatches: { bedroom: { ...refused, holdRefusedOnKey: '1' } } } });

  test('says it too, and can be dismissed', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    const banner = page.locator('#boxIssueBanner');
    await expect(banner).toContainText(ON_KEY);
    await page.locator('#boxIssueDismissBtn').click();
    await expect(banner).toBeHidden();
    await runFor(page, 62_000);
    await expect(banner).toBeHidden();
  });

  test('two speakers each keep their own key and reason, and a dismissal outlives a new address', async ({ app, mock }) => {
    const { page } = app;
    const both = [{ ...LR, ...refused, holdRefusedSlot: '5', holdRefusedOnKey: '2' }, { ...BR, ...refused, holdRefusedOnKey: '1' }];
    const list = async (value) => { for (const name of ['RefreshKnownBoxes', 'DiscoverBoxes']) await mock.set(name, { value }); await runFor(page, 62_000); };
    await settle(page, 9_000);
    await list(both);
    const banner = page.locator('#boxIssueBanner');
    await expect(banner).toContainText(ON_KEY);
    await expect(banner).toContainText(`${en('speaker.holdRefusedBannerGeneric', { name: LR.friendlyName, slot: '5' })} ${en('preset.alreadyOnKey', { n: '2' })}`);
    await page.locator('#boxIssueDismissBtn').click();
    await list([both[0], { ...both[1], host: '192.0.2.77' }]);
    await expect(banner).toBeHidden();
    // Another key on one of them is a new message, about that one only.
    await list([both[0], { ...both[1], holdRefusedSlot: '4' }]);
    await expect(banner).toContainText(BR.friendlyName);
    await expect(banner).not.toContainText(LR.friendlyName);
  });
});

test.describe('the same key refused for another source', () => {
  test.use({ ui2: true, fakeClock: true, scenario: { boxes: ['livingRoom', 'bedroom'], boxPatches: { bedroom: refused } } });

  test('is a new message after the first was dismissed', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 9_000);
    await why(page, BR.host).click();
    await runFor(page, 200);
    await card(page, BR.host).getByRole('button', { name: en('speaker.issueDismiss') }).click();
    await expect(why(page, BR.host)).toHaveCount(0);
    for (const name of ['RefreshKnownBoxes', 'DiscoverBoxes']) await mock.set(name, { value: [LR, { ...BR, ...refused, holdRefusedSource: 'SPOTIFY' }] });
    await runFor(page, 62_000);
    await expect(why(page, BR.host)).toHaveAttribute('title', /Spotify/);
  });
});
