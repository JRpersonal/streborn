// "Update" on a sidebar row updates that speaker (discussion #1587). The blue
// chip looked exactly like the update card's "Update all 3 now", and pressing
// it only chose the speaker. Now a button lies over the chip: a press there
// starts that speaker's update (the single-speaker path, on its page), a
// press anywhere else on the row still chooses the speaker, and a double
// press starts one update.
//
//   E2E_PORT=4232 npx playwright test specs/desktop-ui2-row-update.spec.mjs --project=desktop
//   E2E_SHOTS=<dir> also saves the sidebar with the button in focus.

import { test, expect } from '../fixtures.mjs';
import { onHost } from '../helpers/mockclient.mjs';
import { settle } from '../helpers/clock.mjs';
import { KILL_ANIM } from '../helpers/a11y.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';

const LR = ROSTER.livingRoom;
const OLD = ROSTER.oldAgent;
const SHOTS = process.env.E2E_SHOTS || '';

const row = (page, host) => page.locator('#ui2SpkLists .ui2-spk-row').filter({ has: page.locator(`.ui2-spk-pick[data-host="${host}"]`) });
const pick = (page, host) => page.locator(`#ui2SpkLists .ui2-spk-pick[data-host="${host}"]`);
const upd = (page, host) => page.locator(`#ui2SpkLists .ui2-spk-upd[data-host="${host}"]`);

test.describe('Update on a sidebar row', () => {
  test.use({
    ui2: true,
    fakeClock: true,
    scenario: {
      boxes: ['livingRoom', 'bedroom', 'office', 'oldAgent'],
      current: 'livingRoom',
      // The speaker takes its time: the update stays on for the whole test.
      bindings: { RunSpeakerUpdate: { delayMs: 120_000 } },
    },
  });

  test('lies over the chip, is named and is in the row\'s keyboard order', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 9_000);
    await page.addStyleTag({ content: KILL_ANIM });
    const chip = pick(page, OLD.host).locator('[data-chip="update"]');
    const btn = upd(page, OLD.host);
    await expect(chip).toBeVisible();
    await expect(btn).toHaveAccessibleName(`Update STR on ${OLD.friendlyName}`);
    await expect(btn).toHaveAttribute('title', /^Hallway runs v1\.0\.10, this app brings v/);
    // Exactly over the chip.
    const c = await chip.boundingBox();
    const b = await btn.boundingBox();
    for (const k of ['x', 'y', 'width', 'height']) expect(Math.abs(b[k] - c[k]), `${k}: chip ${JSON.stringify(c)}, button ${JSON.stringify(b)}`).toBeLessThanOrEqual(1);
    // A speaker that is up to date has none, and neither has one not reachable.
    await expect(upd(page, LR.host)).toHaveCount(0);
    await expect(upd(page, ROSTER.office.host)).toHaveCount(0);
    // Right and Left move along the row: the name, Play (a speaker in
    // standby offers it), "Update", "+".
    const order = await row(page, OLD.host).evaluate((li) => [...li.querySelectorAll('.ui2-spk-pick, .ui2-spk-tp, .ui2-spk-upd, .ui2-spk-act')]
      .map((el) => el.className.split(' ').find((c) => c.startsWith('ui2-spk-'))));
    expect(order).toEqual(['ui2-spk-pick', 'ui2-spk-tp', 'ui2-spk-upd', 'ui2-spk-act']);
    await pick(page, OLD.host).focus();
    await page.keyboard.press('ArrowRight');
    await page.keyboard.press('ArrowRight');
    await expect(btn).toBeFocused();
    if (SHOTS) await page.locator('#ui2SpkLists').screenshot({ path: `${SHOTS}/ui2-sidebar-update-button-focus.png` });
    await page.keyboard.press('ArrowRight');
    await expect(row(page, OLD.host).locator('.ui2-spk-act')).toBeFocused();
    await page.keyboard.press('ArrowLeft');
    await expect(btn).toBeFocused();
    // Enter on it starts the update, as a click does.
    await page.keyboard.press('Enter');
    await mock.expectCalled('RunSpeakerUpdate', { pred: onHost(OLD.host), times: 1 });

  });

  test('a press on it updates that speaker once, on its page, and keeps the speaker you control', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 9_000);
    await expect(pick(page, LR.host)).toHaveAttribute('aria-current', 'true');
    await upd(page, OLD.host).dblclick();
    await mock.expectCalled('RunSpeakerUpdate', { pred: onHost(OLD.host), times: 1 });
    // The progress shows on the speaker's page.
    await expect(page.locator('#ui2MainInner > #view-settings')).toBeVisible();
    await expect(page.locator('#ui2SpkPageName')).toHaveText(OLD.friendlyName);
    await expect(page.locator('#ui2SpkPageState .u-pill')).toHaveText('Update running');
    // The press was not a pick: the speaker you control stays.
    await expect(pick(page, LR.host)).toHaveAttribute('aria-current', 'true');
    await expect(pick(page, OLD.host)).not.toHaveAttribute('aria-current', 'true');
    // The row says the update runs; nothing on it starts a second one.
    await expect(row(page, OLD.host).locator('.u-pill')).toHaveText('Update running');
    await expect(upd(page, OLD.host)).toHaveCount(0);
    expect(await mock.count('RunSpeakerUpdate')).toBe(1);
  });

  test('a press anywhere else on the row still chooses the speaker', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 9_000);
    await pick(page, OLD.host).locator('.ui2-spk-text').click();
    await expect(pick(page, OLD.host)).toHaveAttribute('aria-current', 'true');
    expect(await mock.count('RunSpeakerUpdate')).toBe(0);
  });
});
