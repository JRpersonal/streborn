// Minus and plus beside the group volume and beside each speaker's own slider
// under Levels: one press is one step, the speakers keep their distance, and a
// level that is no longer true is read before the step.
//
//   E2E_PORT=4391 npx playwright test specs/desktop-group-volume-steps.spec.mjs --project=desktop

import { test, expect } from '../fixtures.mjs';
import { onHost } from '../helpers/mockclient.mjs';
import { settle, runFor } from '../helpers/clock.mjs';
import { ROSTER, SETTINGS } from '../../testkit/demo-data.mjs';

const [LR, BR, HL] = [ROSTER.livingRoom, ROSTER.bedroom, ROSTER.hall];
const ALL = [LR, BR, HL];
const GROUP = { master: LR.deviceID, senderIP: LR.host, permanent: true, members: ALL.map((b) => ({ deviceID: b.deviceID, ip: b.host })) };
const GROUPED = {
  boxes: ['livingRoom', 'bedroom', 'hall', 'dining'],
  boxPatches: { hall: { volume: 24 } },
  zones: { livingRoom: GROUP, bedroom: GROUP, hall: GROUP },
  playing: { livingRoom: 'PLAY_STATE', bedroom: 'PLAY_STATE', hall: 'PLAY_STATE' },
};
const START = [SETTINGS.volume.actual, 18, 24];

const levels = async (mock) => {
  const { volume } = await mock.state();
  return ALL.map((b, i) => volume[b.host] ?? START[i]);
};
const plus = (n) => START.map((v) => v + n);
const memberStep = (page, b, by) => page.locator(`.group-member-vol .vol-step[data-host="${b.host}"][data-by="${by}"]`);

for (const ui2 of [true, false]) {
  test.describe(ui2 ? 'UI 2.0' : 'classic', () => {
    test.use({ ui2, fakeClock: true, scenario: GROUPED });

    test('one press moves every speaker by one, quick presses add up', async ({ app, mock }) => {
      const { page } = app;
      await settle(page, 12_000);
      const up = page.locator('#groupVolUp');
      await up.click();
      await runFor(page, 300);
      expect(await levels(mock)).toEqual(plus(1));
      for (let i = 0; i < 5; i++) await up.click();
      await runFor(page, 1_000);
      expect(await levels(mock)).toEqual(plus(6));
      for (let i = 0; i < 8; i++) await page.locator('#groupVolDown').click();
      await runFor(page, 1_000);
      expect(await levels(mock)).toEqual(plus(-2));
      await expect(page.locator('#groupVolume')).toHaveValue(String(START[0] - 2));
      await expect(page.locator('#groupVolumeVal')).toHaveText(String(START[0] - 2));
    });

    test('the speakers get their distance back after the group was at 0', async ({ app, mock }) => {
      const { page } = app;
      await settle(page, 12_000);
      for (let i = 0; i < 20; i++) await page.locator('#groupVolDown').click();
      await runFor(page, 300);
      expect(await levels(mock)).toEqual(START.map((v) => Math.max(0, v - 20)));
      for (let i = 0; i < 20; i++) await page.locator('#groupVolUp').click();
      await runFor(page, 300);
      expect(await levels(mock)).toEqual(START);
    });

    test('a level changed at the speaker is read before the step', async ({ app, mock }) => {
      const { page } = app;
      await settle(page, 12_000);
      // The slider holds the focus and an old number.
      await page.locator('#groupVolume').focus();
      await runFor(page, 4_000);
      const at = { [LR.host]: 9, [BR.host]: 5, [HL.host]: 7 };
      await mock.set('BoxSettings', { byHost: Object.fromEntries(Object.entries(at).map(([h, actual]) => [h, { delayMs: 800, value: { ...SETTINGS, volume: { ...SETTINGS.volume, actual } } }])) });
      await mock.resetCalls();
      await page.locator('#groupVolUp').click();
      await page.locator('#groupVolUp').click();
      expect(await mock.count('SetBoxVolume')).toBe(0);
      await runFor(page, 1_000);
      expect(await levels(mock)).toEqual([11, 7, 9]);
      for (const b of ALL) expect(await mock.count('SetBoxVolume', onHost(b.host))).toBe(1);
      await expect(page.locator('#groupVolume')).toHaveValue('11');
    });

    test("a speaker's own buttons move that speaker alone, and the group keeps the new distance", async ({ app, mock }) => {
      const { page } = app;
      await settle(page, 12_000);
      if (ui2) await page.locator('#ui2LevelsBtn').click();
      const up = memberStep(page, BR, 1);
      await expect(up).toHaveAccessibleName(`Louder: ${BR.friendlyName}`);
      await up.click();
      await up.click();
      await memberStep(page, HL, -1).click();
      await runFor(page, 300);
      expect(await levels(mock)).toEqual([START[0], START[1] + 2, START[2] - 1]);
      await expect(page.locator(`.group-member-vol input[data-host="${BR.host}"]`)).toHaveValue(String(START[1] + 2));
      await page.locator('#groupVolDown').click();
      await runFor(page, 300);
      expect(await levels(mock)).toEqual([START[0] - 1, START[1] + 1, START[2] - 2]);
    });

    test('the keyboard reaches minus, the slider and plus in that order', async ({ app, mock }) => {
      const { page } = app;
      await settle(page, 12_000);
      await page.locator('#groupVolDown').focus();
      await page.keyboard.press('Tab');
      await expect(page.locator('#groupVolume')).toBeFocused();
      await page.keyboard.press('Tab');
      await expect(page.locator('#groupVolUp')).toBeFocused();
      await expect(page.locator('#groupVolUp')).toHaveAccessibleName('Louder: Group volume');
      await page.keyboard.press('Enter');
      await page.keyboard.press('Enter');
      await runFor(page, 300);
      expect(await levels(mock)).toEqual(plus(2));
    });
  });
}

test.describe('no speaker of the group answers', () => {
  test.use({ ui2: true, fakeClock: true, scenario: { ...GROUPED, bindings: { BoxSettings: { error: 'timeout' } } } });

  test('a press sends no guessed level', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 12_000);
    await mock.resetCalls();
    await page.locator('#groupVolUp').click();
    await runFor(page, 1_000);
    expect(await mock.count('SetBoxVolume')).toBe(0);
  });
});

for (const [width, height, scale] of [[1000, 536, '1'], [1024, 640, '3'], [760, 620, '3']]) {
  test.describe(`${width} x ${height}, text size ${scale}`, () => {
    test.use({ ui2: true, fakeClock: true, scale, appLocale: 'de', scenario: GROUPED, viewport: { width, height } });

    test('every button is whole, 40px and takes its press', async ({ app }) => {
      const { page } = app;
      await settle(page, 12_000);
      await page.locator('#ui2LevelsBtn').click();
      const bad = await page.locator('#ui2Player .vol-step:visible').evaluateAll((els) => els.map((el) => {
        const b = el.getBoundingClientRect();
        const hit = [[b.x + b.width / 2, b.y + b.height / 2], [b.x + b.width / 2, b.y + 4]].every(([x, y]) => document.elementFromPoint(x, y) === el);
        return b.width >= 39.5 && b.height >= 39.5 && b.right <= innerWidth && b.bottom <= innerHeight && hit ? '' : `${el.id || el.dataset.host} ${JSON.stringify(b)} hit ${hit}`;
      }).filter(Boolean));
      expect(bad).toEqual([]);
      await expect(page.locator('#ui2LevelsPop .vol-step')).toHaveCount(6);
      const name = await page.locator('.group-vol-label').evaluate((el) => el.scrollWidth - el.clientWidth);
      expect(name, 'the name of the group slider is whole').toBeLessThanOrEqual(0);
    });
  });
}
