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
const saying = (actual, extra = {}) => ({ value: { ...SETTINGS, volume: { ...SETTINGS.volume, actual } }, ...extra });
const DEAD = { error: 'timeout', delayMs: 12_000 };
// aged lets every level on screen get old, with the group slider in use (it
// holds the focus, so the polls leave it alone). The speakers then say what is
// in now: another level, late, or nothing.
async function aged(page, mock, now) {
  await page.locator('#groupVolume').focus();
  await runFor(page, 4_000);
  await mock.set('BoxSettings', { byHost: now });
  await mock.resetCalls();
}
const sent = async (mock) => (await mock.calls('SetBoxVolume')).map((c) => [ALL.findIndex((b) => b.host === c.args[0]), c.args[2]]);
const openLevels = async (page, ui2) => { if (ui2 && !await page.locator('.group-member-vol').first().isVisible()) await page.locator('#ui2LevelsBtn').click(); };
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
      // As on a Mac, where a click leaves the focus on the slider.
      for (let i = 0; i < 2; i++) await page.locator('#groupVolUp').evaluate((el) => el.click());
      await expect(page.locator('#groupVolume')).toBeFocused();
      await expect(page.locator('#groupVolUp')).toHaveAttribute('aria-busy', 'true');
      expect(await mock.count('SetBoxVolume')).toBe(0);
      await runFor(page, 1_000);
      expect(await levels(mock)).toEqual([11, 7, 9]);
      for (const b of ALL) expect(await mock.count('SetBoxVolume', onHost(b.host))).toBe(1);
      await expect(page.locator('#groupVolume')).toHaveValue('11');
      await expect(page.locator('#groupVolUp')).not.toHaveAttribute('aria-busy');
    });

    test('a speaker that does not answer holds the others up for a second, and nothing goes out later', async ({ app, mock }) => {
      const { page } = app;
      await settle(page, 12_000);
      await aged(page, mock, { [LR.host]: saying(5), [BR.host]: DEAD, [HL.host]: saying(3) });
      for (let i = 0; i < 9; i++) {
        await page.locator('#groupVolUp').click();
        await runFor(page, 100);
      }
      await runFor(page, 300);
      // Nine presses while it waited turn the group up by three, no more.
      expect(await sent(mock)).toEqual([[0, 8], [2, 6]]);
      await expect(page.locator('#groupVolume')).toHaveValue('8');
      // From here on every press goes out at once.
      await page.locator('#groupVolUp').click();
      await runFor(page, 50);
      expect((await sent(mock)).slice(2)).toEqual([[0, 9], [2, 7]]);
      await runFor(page, 15_000);
      expect(await sent(mock)).toHaveLength(4);
    });

    test('a speaker whose level cannot be read stays where it is', async ({ app, mock }) => {
      const { page } = app;
      await settle(page, 12_000);
      await aged(page, mock, { [LR.host]: saying(5), [BR.host]: { error: 'timeout', delayMs: 100 }, [HL.host]: saying(3) });
      await page.locator('#groupVolUp').click();
      await runFor(page, 1_000);
      expect(await sent(mock)).toEqual([[0, 6], [2, 4]]);
      await openLevels(page, ui2);
      await memberStep(page, BR, 1).click();
      await runFor(page, 1_000);
      expect(await sent(mock)).toHaveLength(2);
      // Once it answers it comes along again, from where it is.
      await mock.set('BoxSettings', { byHost: { [LR.host]: saying(6), [BR.host]: saying(2), [HL.host]: saying(4) } });
      await runFor(page, 4_000);
      await page.locator('#groupVolUp').click();
      await runFor(page, 500);
      expect((await sent(mock)).slice(2)).toEqual([[0, 7], [1, 3], [2, 5]]);
    });

    test('a slider moved during the read takes the place of the step, and the levels read stay', async ({ app, mock }) => {
      const { page } = app;
      await settle(page, 12_000);
      await openLevels(page, ui2);
      await aged(page, mock, { [LR.host]: saying(5, { delayMs: 800 }), [BR.host]: saying(4, { delayMs: 800 }), [HL.host]: saying(3, { delayMs: 800 }) });
      await page.locator('#groupVolUp').click();
      await openLevels(page, ui2);
      await runFor(page, 200);
      const row = page.locator(`.group-member-vol input[data-host="${HL.host}"]`);
      await row.fill('7');
      await runFor(page, 1_500);
      expect(await sent(mock)).toEqual([[2, 7]]);
      await page.locator('#groupVolUp').click();
      await runFor(page, 200);
      expect((await sent(mock)).slice(1)).toEqual([[0, 6], [1, 5], [2, 8]]);
    });

    test("a speaker's own buttons read that speaker alone, and start from what its other sliders set", async ({ app, mock }) => {
      const { page } = app;
      await settle(page, 12_000);
      await openLevels(page, ui2);
      await aged(page, mock, { [LR.host]: DEAD, [BR.host]: saying(4, { delayMs: 100 }), [HL.host]: DEAD });
      await openLevels(page, ui2);
      await memberStep(page, BR, 1).click();
      await expect(memberStep(page, BR, 1)).toHaveAttribute('aria-busy', 'true');
      await expect(memberStep(page, HL, 1)).not.toHaveAttribute('aria-busy');
      await runFor(page, 250);
      expect(await sent(mock)).toEqual([[1, 5]]);
      expect((await mock.calls('BoxSettings')).filter((c) => c.args[0] !== BR.host)).toEqual([]);
      // The row under the focus is not repainted; the step counts from the level
      // that was sent last, not from the number it shows.
      const row = page.locator(`.group-member-vol input[data-host="${BR.host}"]`);
      await row.evaluate((el) => { el.value = '60'; });
      await memberStep(page, BR, 1).click();
      await runFor(page, 100);
      expect((await sent(mock)).slice(1)).toEqual([[1, 6]]);
      await expect(row).toHaveValue('6');
    });

    test('a step while a level is still on its way starts from that level', async ({ app, mock }) => {
      const { page } = app;
      await settle(page, 12_000);
      await mock.set('SetBoxVolume', { delayMs: 8_000 });
      await page.locator('#groupVolUp').click();
      await aged(page, mock, Object.fromEntries(ALL.map((b, i) => [b.host, saying(START[i])])));
      await page.locator('#groupVolUp').click();
      expect(await mock.count('BoxSettings')).toBe(0);
      await runFor(page, 20_000);
      expect(await sent(mock)).toEqual(START.map((v, i) => [i, v + 2]));
    });

    test('a step on a muted group brings the sound back', async ({ app }) => {
      const { page } = app;
      await settle(page, 12_000);
      const asked = [];
      await page.route('**/api/box/zone/mute*', (r) => {
        const { muted } = r.request().postDataJSON();
        asked.push(muted);
        return r.fulfill({ json: { ok: true, muted, members: ALL.map((b) => ({ ip: b.host, isSelf: b === LR, muted, answered: true })) } });
      });
      const mute = page.locator(ui2 ? '#volMute' : '#groupMute');
      await mute.click();
      await expect.poll(() => asked).toEqual([true]);
      await expect(mute).toBeEnabled();
      await runFor(page, 2_000);
      await page.locator('#groupVolUp').click();
      await expect.poll(() => asked).toEqual([true, false]);
    });

    test('the group slider leaves out a speaker whose last read failed, until it answers', async ({ app, mock }) => {
      const { page } = app;
      await settle(page, 12_000);
      const slider = page.locator('#groupVolume');
      const ok = { [LR.host]: saying(START[0]), [HL.host]: saying(START[2]) };
      await mock.set('BoxSettings', { byHost: { ...ok, [BR.host]: { error: 'timeout' } } });
      // Past the read of the next poll.
      await runFor(page, 16_000);
      await mock.resetCalls();
      await slider.press('ArrowRight');
      await runFor(page, 200);
      expect(await sent(mock)).toEqual([[0, START[0] + 1], [2, START[2] + 1]]);
      // The slider asks it again, and it comes along from where it is by then.
      await mock.set('BoxSettings', { byHost: { ...ok, [BR.host]: saying(2) } });
      await runFor(page, 4_000);
      await mock.resetCalls();
      await slider.press('ArrowRight');
      await runFor(page, 200);
      await slider.press('ArrowRight');
      await runFor(page, 200);
      expect((await sent(mock)).filter(([i]) => i === 1)).toEqual([[1, 3]]);
    });

    test('a level read while another speaker is moved still counts for the group slider', async ({ app, mock }) => {
      const { page } = app;
      await settle(page, 12_000);
      await openLevels(page, ui2);
      await mock.set('BoxSettings', { byHost: { [LR.host]: saying(5, { delayMs: 3_000 }), [BR.host]: saying(4, { delayMs: 3_000 }), [HL.host]: saying(3, { delayMs: 3_000 }) } });
      await mock.resetCalls();
      for (let i = 0; i < 40 && !await mock.count('BoxSettings', onHost(BR.host)); i++) await runFor(page, 500);
      await openLevels(page, ui2);
      await page.locator(`.group-member-vol input[data-host="${HL.host}"]`).fill('7');
      await runFor(page, 4_000);
      await mock.resetCalls();
      await page.locator('#groupVolume').press('ArrowRight');
      await runFor(page, 200);
      expect(await sent(mock)).toEqual([[0, 6], [1, 5], [2, 8]]);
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
    const shown = await page.locator('#groupVolume').inputValue();
    await page.locator('#groupVolUp').click();
    await runFor(page, 1_500);
    expect(await mock.count('SetBoxVolume')).toBe(0);
    await expect(page.locator('#groupVolume')).toHaveValue(shown);
  });
});

test.describe('another speaker chosen while a press waits', () => {
  test.use({ ui2: true, fakeClock: true, scenario: GROUPED });
  const DR = ROSTER.dining;
  const choose = (page, b) => page.locator(`#ui2SpkLists .ui2-spk-pick[data-host="${b.host}"]`).click();
  const late = (b, v) => [b.host, saying(v, { delayMs: 900 })];

  test('the group does not get the presses when it is back on screen', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 12_000);
    await aged(page, mock, Object.fromEntries([late(LR, 5), late(BR, 4), late(HL, 3), [DR.host, saying(9)]]));
    await page.locator('#groupVolUp').click();
    await page.locator('#groupVolUp').click();
    await choose(page, DR);
    await runFor(page, 200);
    await choose(page, LR);
    await runFor(page, 3_000);
    expect(await mock.count('SetBoxVolume')).toBe(0);
  });

  test('nor does a single speaker, and the next one is left alone', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 12_000);
    await choose(page, DR);
    await runFor(page, 6_000);
    await mock.set('BoxSettings', { byHost: Object.fromEntries([late(DR, 9), late(LR, 5), late(BR, 4), late(HL, 3)]) });
    await page.locator('#musicVolume').focus();
    await runFor(page, 4_000);
    await mock.resetCalls();
    for (const back of [false, true]) {
      await page.locator('#volUp').click();
      await expect(page.locator('#volUp')).toHaveAttribute('aria-busy', 'true');
      await choose(page, LR);
      await runFor(page, 200);
      if (!back) await runFor(page, 3_000);
      await choose(page, DR);
      await runFor(page, 6_500);
      expect(await mock.count('SetBoxVolume'), back ? 'back at once' : 'back later').toBe(0);
    }
  });
});

test.describe('the speaker\'s own minus and plus', () => {
  test.use({ ui2: true, fakeClock: true });

  test('do not send an old level when the speaker does not answer', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 12_000);
    await mock.set('BoxSettings', DEAD);
    await runFor(page, 20_000);
    await mock.resetCalls();
    await page.locator('#volUp').click();
    await expect(page.locator('#volUp')).toHaveAttribute('aria-busy', 'true');
    await runFor(page, 15_000);
    await expect(page.locator('#volUp')).not.toHaveAttribute('aria-busy');
    expect(await mock.count('SetBoxVolume')).toBe(0);
  });
});

for (const [appLocale, width] of [['de', 1000], ['en', 1000], ['ar', 1000], ['de', 1280]]) {
  test.describe(`classic, Extra large text, ${appLocale}, ${width}px`, () => {
    test.use({ ui2: false, fakeClock: true, scale: '3', appLocale, viewport: { width, height: 740 }, scenario: { ...GROUPED, boxPatches: { hall: { volume: 24, friendlyName: 'A Bedroom with a Very Long Name Upstairs' } } } });

    test('the rows of the speakers stay inside their panel, sliders in line', async ({ app }) => {
      const { page } = app;
      await settle(page, 12_000);
      const r = await page.evaluate(() => {
        const p = document.querySelector('#groupControl').getBoundingClientRect();
        const out = [...document.querySelectorAll('#groupControl :is(.group-vol-row, .group-member-vol) > *')]
          .filter((el) => { const b = el.getBoundingClientRect(); return b.width && (b.left < p.left - 0.5 || b.right > p.right + 0.5); }).map((el) => el.className || el.id);
        const at = [...document.querySelectorAll('.group-member-vol input')].map((el) => { const b = el.getBoundingClientRect(); return `${Math.round(b.left)} ${Math.round(b.width)}`; });
        return { out, at: [...new Set(at)], least: Math.min(...[...document.querySelectorAll('.group-member-vol input')].map((el) => el.getBoundingClientRect().width)) };
      });
      expect(r.out).toEqual([]);
      expect(r.at).toHaveLength(1);
      expect(r.least).toBeGreaterThan(75);
    });
  });
}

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
