// Minus and plus beside the group volume, beside each speaker's own slider under
// Levels and beside the speaker's own volume, also of a stereo pair: one press is
// one step, the speakers keep their distance, and no step starts from a level
// that is not the speaker's any more. The rules: src/speakerlevels.js.
//
//   E2E_PORT=4391 npx playwright test specs/desktop-group-volume-steps.spec.mjs --project=desktop
//   E2E_LATER=11000 starts every test that much later against the app's polls.

import { test, expect } from '../fixtures.mjs';
import { settle as settleAt, runFor } from '../helpers/clock.mjs';
import { speakers } from '../helpers/speakers.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';

const settle = (page, ms) => settleAt(page, ms + Number(process.env.E2E_LATER || 0));
const [LR, BR, HL, DR] = [ROSTER.livingRoom, ROSTER.bedroom, ROSTER.hall, ROSTER.dining];
const ALL = [LR, BR, HL];
const GROUP = { master: LR.deviceID, senderIP: LR.host, permanent: true, members: ALL.map((b) => ({ deviceID: b.deviceID, ip: b.host })) };
const GROUPED = {
  boxes: ['livingRoom', 'bedroom', 'hall', 'dining'],
  zones: { livingRoom: GROUP, bedroom: GROUP, hall: GROUP },
  playing: { livingRoom: 'PLAY_STATE', bedroom: 'PLAY_STATE', hall: 'PLAY_STATE' },
};
const PAIR = { stereo: { id: 'p1', masterDeviceID: LR.deviceID, name: 'Pair', members: [{ deviceID: LR.deviceID, ip: LR.host, role: 'LEFT' }, { deviceID: BR.deviceID, ip: BR.host, role: 'RIGHT' }] } };
const PAIRED = { boxes: ['livingRoom', 'bedroom', 'dining'], playing: { livingRoom: 'PLAY_STATE' }, zones: { livingRoom: PAIR, bedroom: PAIR } };
const ALONE = { boxes: ['livingRoom', 'dining'], playing: { livingRoom: 'PLAY_STATE', dining: 'PLAY_STATE' } };

// start opens the app on the Living Room, with these speakers at these levels.
async function start(page, boxes, levels) {
  await settle(page, 12_000);
  return speakers(page, Object.fromEntries(boxes.map((b, i) => [b.host, levels[i]])));
}
const all = (boxes, v) => Object.fromEntries(boxes.map((b) => [b.host, v]));
const openLevels = async (page, ui2) => { if (ui2 && !await page.locator('.group-member-vol').first().isVisible()) await page.locator('#ui2LevelsBtn').click(); };
const memberStep = (page, b, by) => page.locator(`.group-member-vol .vol-step[data-host="${b.host}"][data-by="${by}"]`);
const row = (page, b) => page.locator(`.group-member-vol input[data-host="${b.host}"]`);
const press = async (page, sel, times = 1, every = 60) => { for (let i = 0; i < times; i++) { await page.locator(sel).click(); await runFor(page, every); } };
const noAnswer = (page, b) => expect(page.locator('#toast')).toContainText(`${b.friendlyName} did not answer in time`);
// hold presses the pointer on a slider, as a drag begins; slide moves it on.
const hold = (page, sel, type = 'pointerdown') => page.locator(sel).evaluate((el, ty) => { el.dispatchEvent(new PointerEvent(ty, { bubbles: true })); }, type);
const slide = (page, sel, to) => page.locator(sel).evaluate((el, v) => { el.value = String(v); el.dispatchEvent(new Event('input', { bubbles: true })); }, to);

// pull drags a speaker's own slider to a level.
const pull = async (page, b, to) => {
  const sel = `.group-member-vol input[data-host="${b.host}"]`;
  await hold(page, sel);
  await slide(page, sel, to);
  await hold(page, sel, 'pointerup');
};

for (const ui2 of [true, false]) {
  test.describe(ui2 ? 'UI 2.0' : 'classic', () => {
    test.use({ ui2, fakeClock: true });

    const choose = (page, b) => page.locator(ui2 ? `#ui2SpkLists .ui2-spk-pick[data-host="${b.host}"]` : `.box-btn[data-host="${b.host}"]`).first().click();

    test.describe('a group', () => {
      test.use({ scenario: GROUPED });

      test('one press moves every speaker by one, quick presses add up, and the distance comes back after 0', async ({ app }) => {
        const { page } = app;
        const box = await start(page, ALL, [32, 18, 24]);
        await press(page, '#groupVolUp');
        await runFor(page, 200);
        expect(await box.at()).toEqual([33, 19, 25]);
        await press(page, '#groupVolUp', 5);
        await press(page, '#groupVolDown', 8);
        await runFor(page, 200);
        expect(await box.at()).toEqual([30, 16, 22]);
        await expect(page.locator('#groupVolume')).toHaveValue('30');
        await expect(page.locator('#groupVolumeVal')).toHaveText('30');
        await press(page, '#groupVolDown', 32);
        expect(await box.at()).toEqual([0, 0, 0]);
        await press(page, '#groupVolUp', 30);
        await runFor(page, 200);
        expect(await box.at()).toEqual([30, 16, 22]);
      });

      test('levels changed at the speakers are read before the step', async ({ app }) => {
        const { page } = app;
        const box = await start(page, ALL, [32, 18, 24]);
        // The slider holds the focus and an old number, as after a click on a Mac.
        await page.locator('#groupVolume').focus();
        await box.old();
        await box.set({ level: { [LR.host]: 9, [BR.host]: 5, [HL.host]: 7 }, readMs: all(ALL, 800) });
        for (let i = 0; i < 2; i++) await page.locator('#groupVolUp').evaluate((el) => el.click());
        await expect(page.locator('#groupVolUp')).toHaveAttribute('aria-busy', 'true');
        expect(await box.sent()).toEqual([]);
        await runFor(page, 1_000);
        expect(await box.sent()).toEqual(['0:9>11', '1:5>7', '2:7>9']);
        await expect(page.locator('#groupVolume')).toHaveValue('11');
        await expect(page.locator('#groupVolUp')).not.toHaveAttribute('aria-busy');
      });

      test('a speaker that does not answer holds nobody up, stays where it is and is named', async ({ app }) => {
        const { page } = app;
        const box = await start(page, ALL, [32, 38, 24]);
        await box.old();
        await box.set({ level: { [LR.host]: 5, [BR.host]: 4, [HL.host]: 3 }, readMs: { [BR.host]: 12_000 }, readFails: { [BR.host]: true } });
        await press(page, '#groupVolUp', 9, 100);
        await runFor(page, 500);
        expect(await box.at()).toEqual([14, 4, 12]);
        await noAnswer(page, BR);
        // Its old number does not stand on the slider either.
        await expect(page.locator('#groupVolume')).toHaveValue('14');
        await press(page, '#groupVolDown');
        await runFor(page, 30_000);
        expect(await box.at()).toEqual([13, 4, 11]);
      });

      test('a slow speaker is turned down with the others, and never up late', async ({ app }) => {
        const { page } = app;
        const box = await start(page, ALL, [30, 30, 30]);
        await box.set({ readMs: { [BR.host]: 2_500 } });
        await box.old();
        await press(page, '#groupVolDown', 4, 100);
        await runFor(page, 200);
        expect(await box.at()).toEqual([26, 30, 26]);
        await runFor(page, 6_000);
        expect(await box.at()).toEqual([26, 26, 26]);
        await box.old();
        await press(page, '#groupVolUp', 2);
        await runFor(page, 10_000);
        expect(await box.at()).toEqual([28, 26, 28]);
      });

      test('a speaker whose level cannot be read comes along again once it answers', async ({ app }) => {
        const { page } = app;
        const box = await start(page, ALL, [32, 38, 24]);
        await openLevels(page, ui2);
        await box.set({ readFails: { [BR.host]: true } });
        await box.old();
        await box.set({ level: { [BR.host]: 2 } });
        await openLevels(page, ui2);
        await memberStep(page, BR, -1).click();
        await runFor(page, 200);
        expect(await box.sent()).toEqual([]);
        await noAnswer(page, BR);
        await box.set({ readFails: { [BR.host]: false } });
        await press(page, '#groupVolUp');
        await runFor(page, 200);
        expect(await box.at()).toEqual([33, 3, 25]);
      });

      test('a level set outright takes the place of a waiting step, for that speaker', async ({ app }) => {
        const { page } = app;
        const box = await start(page, ALL, [32, 18, 24]);
        await openLevels(page, ui2);
        await box.old();
        await box.set({ level: { [LR.host]: 5, [BR.host]: 4, [HL.host]: 3 }, readMs: all(ALL, 800) });
        await page.locator('#groupVolUp').click();
        await openLevels(page, ui2);
        await pull(page, HL, 7);
        await runFor(page, 1_500);
        expect(await box.at()).toEqual([6, 5, 7]);
        await press(page, '#groupVolUp');
        await runFor(page, 200);
        expect(await box.at()).toEqual([7, 6, 8]);
      });

      test("a speaker's own buttons read and move that speaker alone, and the group keeps the new distance", async ({ app }) => {
        const { page } = app;
        const box = await start(page, ALL, [32, 18, 24]);
        await openLevels(page, ui2);
        await box.old();
        await box.set({ level: { [BR.host]: 4 }, readMs: { [BR.host]: 100 } });
        await openLevels(page, ui2);
        const up = memberStep(page, BR, 1);
        await expect(up).toHaveAccessibleName(`Louder: ${BR.friendlyName}`);
        await box.forget();
        await up.click();
        expect(await box.asked()).toEqual([1]);
        await expect(up).toHaveAttribute('aria-busy', 'true');
        await expect(memberStep(page, HL, 1)).not.toHaveAttribute('aria-busy');
        await runFor(page, 250);
        expect(await box.sent()).toEqual(['1:4>5']);
        await expect(row(page, BR)).toHaveValue('5');
        // It counts from the level, not from the number the row happens to show.
        await row(page, BR).evaluate((el) => { el.value = '60'; });
        await up.click();
        await runFor(page, 250);
        await expect(row(page, BR)).toHaveValue('6');
        await press(page, '#groupVolDown');
        await runFor(page, 250);
        expect(await box.at()).toEqual([31, 5, 23]);
      });

      test('a step while a level is still on its way starts from that level', async ({ app }) => {
        const { page } = app;
        const box = await start(page, ALL, [32, 18, 24]);
        await box.set({ writeMs: all(ALL, 8_000) });
        await box.old();
        await page.locator('#groupVolDown').click();
        await runFor(page, 5_000);
        await page.locator('#groupVolDown').click();
        await runFor(page, 20_000);
        expect(await box.at()).toEqual([30, 16, 22]);
      });

      test('one speaker that does not take levels is not turned up by presses that piled up', async ({ app }) => {
        const { page } = app;
        const box = await start(page, ALL, [20, 20, 20]);
        await box.set({ writeMs: { [BR.host]: 10_000 } });
        await press(page, '#groupVolUp', 12, 700);
        await noAnswer(page, BR);
        await runFor(page, 25_000);
        const [a, b, c] = await box.at();
        expect([a, c]).toEqual([32, 32]);
        expect(b).toBeLessThanOrEqual(26);
      });

      test('a step on a muted group brings the sound back', async ({ app }) => {
        const { page } = app;
        const box = await start(page, ALL, [32, 18, 24]);
        const asked = [];
        await page.route('**/api/box/zone/mute*', async (r) => {
          const { muted } = r.request().postDataJSON();
          await box.set({ muted: all(ALL, muted) });
          asked.push(muted);
          return r.fulfill({ json: { ok: true, muted, members: ALL.map((b) => ({ ip: b.host, isSelf: b === LR, muted, answered: true })) } });
        });
        const mute = page.locator(ui2 ? '#volMute' : '#groupMute');
        await mute.click();
        await expect.poll(() => asked).toEqual([true]);
        await expect(mute).toHaveAttribute('aria-pressed', 'true');
        // Past the time in which a read may not say otherwise.
        await runFor(page, 2_000);
        await expect(mute).toHaveAttribute('aria-pressed', 'true');
        await page.locator('#groupVolUp').click();
        await runFor(page, 200);
        await expect.poll(() => asked).toEqual([true, false]);
      });

      test('the group slider moves nobody from an old level', async ({ app }) => {
        const { page } = app;
        const box = await start(page, ALL, [40, 40, 40]);
        await box.old();
        await box.set({ level: { [BR.host]: 5 }, readMs: { [BR.host]: 300 } });
        await hold(page, '#groupVolume');
        // Read as soon as it is grabbed.
        expect(await box.asked()).toEqual([0, 1, 2]);
        await slide(page, '#groupVolume', 39);
        await slide(page, '#groupVolume', 38);
        await runFor(page, 500);
        // A press on - or + does nothing while the slider is held.
        await page.locator('#groupVolDown').evaluate((el) => el.click());
        await openLevels(page, false);
        await memberStep(page, HL, -1).evaluate((el) => el.click());
        await runFor(page, 200);
        await hold(page, '#groupVolume', 'pointerup');
        await runFor(page, 200);
        expect(await box.at()).toEqual([38, 3, 38]);
      });

      test('the group slider leaves out a speaker that cannot be read, but 0 is 0 for all', async ({ app }) => {
        const { page } = app;
        const box = await start(page, ALL, [40, 38, 30]);
        await box.set({ readFails: { [BR.host]: true } });
        await box.old();
        await hold(page, '#groupVolume');
        await slide(page, '#groupVolume', 35);
        await runFor(page, 200);
        expect(await box.at()).toEqual([35, 38, 25]);
        await slide(page, '#groupVolume', 0);
        await hold(page, '#groupVolume', 'pointerup');
        await runFor(page, 200);
        expect(await box.at()).toEqual([0, 0, 0]);
      });

      test('a level of one speaker counts although another is moved while it is read', async ({ app }) => {
        const { page } = app;
        const box = await start(page, ALL, [32, 18, 24]);
        await openLevels(page, ui2);
        await box.old();
        await box.set({ level: { [LR.host]: 5, [BR.host]: 4 }, readMs: all(ALL, 900) });
        await page.locator('#groupVolDown').click();
        await runFor(page, 300);
        await openLevels(page, ui2);
        await pull(page, HL, 7);
        await runFor(page, 1_000);
        expect(await box.at()).toEqual([4, 3, 7]);
      });

      test('after the group or a row was turned down, the own minus starts from there', async ({ app }) => {
        const { page } = app;
        const box = await start(page, ALL, [40, 30, 20]);
        const own = page.locator('#volDown');
        const down = () => own.evaluate((el) => el.click());
        for (const how of ['group', 'row']) {
          await box.set({ level: { [LR.host]: 40 } });
          await box.old();
          if (how === 'group') await press(page, '#groupVolDown', 15, 40);
          else await row(page, LR).evaluate((el) => { el.value = '25'; el.dispatchEvent(new Event('input', { bubbles: true })); });
          await runFor(page, 300);
          await expect(page.locator('#musicVolume')).toHaveValue('25');
          await down();
          await runFor(page, 300);
          expect((await box.at())[0], how).toBe(24);
        }
      });

      test('minus right after a speaker was turned down by hand never makes it louder', async ({ app }) => {
        const { page } = app;
        const box = await start(page, ALL, [40, 40, 40]);
        await openLevels(page, ui2);
        const rowDown = `.group-member-vol .vol-step[data-host="${LR.host}"][data-by="-1"]`;
        const wheelDown = (sel) => page.locator(sel).evaluate((el) => { el.dispatchEvent(new WheelEvent('wheel', { deltaY: 1, deltaMode: 1, bubbles: true, cancelable: true })); });
        const keyDown = (sel) => page.locator(sel).evaluate((el) => { el.focus(); el.value = String(Number(el.value) - 1); el.dispatchEvent(new Event('input', { bubbles: true })); el.dispatchEvent(new Event('change', { bubbles: true })); });
        const click = (sel) => page.locator(sel).evaluate((el) => el.click());
        const own = `.group-member-vol input[data-host="${LR.host}"]`;
        const ways = [
          ['group minus', () => click('#groupVolDown')], ['row minus', () => click(rowDown)], ['own minus', () => click('#volDown')],
          ['group key', () => keyDown('#groupVolume')], ['row key', () => keyDown(own)], ['own key', () => keyDown('#musicVolume')],
          ['group drag', async () => { await hold(page, '#groupVolume'); await slide(page, '#groupVolume', 39); await hold(page, '#groupVolume', 'pointerup'); }],
          ...(ui2 ? [['group wheel', () => wheelDown('#groupVolume')], ['row wheel', () => wheelDown(own)], ['own wheel', () => wheelDown('#musicVolume')]] : []),
        ];
        for (const [name, press] of ways) {
          for (const ago of [0, 1_000]) {
            // The app sent 40 itself just now.
            await box.set({ level: all(ALL, 39) });
            await runFor(page, 2_500);
            await pull(page, LR, 40);
            await runFor(page, 1_500);
            await box.set({ level: { [LR.host]: 5 } });
            await runFor(page, ago);
            await box.forget();
            await press();
            await runFor(page, 700);
            expect((await box.sent()).filter((s) => s.startsWith('0:')), `${name}, ${ago} ms after`).toEqual(['0:5>4']);
          }
        }
      });

      test('a press on minus waits for one short read, and a quick series keeps its steps', async ({ app }) => {
        const { page } = app;
        const box = await start(page, ALL, [40, 40, 40]);
        await box.set({ readMs: all(ALL, 50), writeMs: all(ALL, 50) });
        await box.old();
        await page.locator('#groupVolDown').click();
        await runFor(page, 45);
        expect(await box.sent()).toEqual([]);
        await runFor(page, 10);
        expect(await box.sent()).toEqual(['0:40>39', '1:40>39', '2:40>39']);
        await press(page, '#groupVolDown', 9, 60);
        await runFor(page, 300);
        expect(await box.at()).toEqual([30, 30, 30]);
      });

      test('a group drawn anew starts from the speakers, not from an old number', async ({ app }) => {
        const { page } = app;
        const box = await start(page, ALL, [50, 8, 8]);
        await box.old();
        await box.set({ level: { [LR.host]: 20, [BR.host]: 6, [HL.host]: 6 } });
        await page.locator('.group-chips').evaluate((el) => el.remove());
        for (let i = 0; i < 80 && !await page.locator('.group-chips').count(); i++) await runFor(page, 250);
        await runFor(page, 500);
        await page.locator('#groupVolume').press('ArrowRight');
        await runFor(page, 500);
        expect(await box.at()).toEqual([21, 7, 7]);
      });

      test('a press that waits is dropped for good when another speaker is chosen, also one of the group', async ({ app }) => {
        const { page } = app;
        const box = await start(page, ALL, [32, 18, 24]);
        for (const other of [DR, BR]) {
          for (const sel of ['#groupVolUp', '#groupVolDown']) {
            await box.set({ readMs: all(ALL, 0) });
            await box.old();
            await box.set({ readMs: all(ALL, 900) });
            await page.locator(sel).click();
            await choose(page, other);
            await runFor(page, 200);
            await choose(page, LR);
            await runFor(page, 3_000);
            expect(await box.sent(), `${sel}, ${other.friendlyName}`).toEqual([]);
          }
        }
      });

      test('the keyboard reaches minus, the slider and plus in that order', async ({ app }) => {
        const { page } = app;
        const box = await start(page, ALL, [32, 18, 24]);
        await page.locator('#groupVolDown').focus();
        await page.keyboard.press('Tab');
        await expect(page.locator('#groupVolume')).toBeFocused();
        await page.keyboard.press('Tab');
        await expect(page.locator('#groupVolUp')).toBeFocused();
        await expect(page.locator('#groupVolUp')).toHaveAccessibleName('Louder: Group volume');
        await page.keyboard.press('Enter');
        await page.keyboard.press('Enter');
        await runFor(page, 300);
        expect(await box.at()).toEqual([34, 20, 26]);
        await page.locator('#groupVolume').press('ArrowRight');
        await runFor(page, 300);
        expect(await box.at()).toEqual([35, 21, 27]);
      });
    });

    test.describe('a stereo pair', () => {
      test.use({ scenario: PAIRED });

      for (const [by, sel] of [[1, '#volUp'], [-1, '#volDown']]) {
        test(`${by < 0 ? 'minus' : 'plus'} starts from where the halves are`, async ({ app }) => {
          const { page } = app;
          const box = await start(page, [LR, BR], [40, 36]);
          await expect(page.locator('#musicVolume')).toHaveValue('40');
          await press(page, sel);
          await runFor(page, 200);
          expect(await box.at()).toEqual([40 + by, 36 + by]);
          for (const [what, net, right] of [
            ['the other half answers late', { readMs: { [BR.host]: 1_500 } }, by < 0 ? 4 : 5],
            ['it does not answer', { readMs: { [BR.host]: 6_000 }, readFails: { [BR.host]: true } }, 5],
            ['it fails at once', { readMs: { [BR.host]: 50 }, readFails: { [BR.host]: true } }, 5],
          ]) {
            await box.set({ level: { [LR.host]: 40, [BR.host]: 36 }, readMs: { [BR.host]: 0 }, readFails: { [BR.host]: false } });
            await runFor(page, 20_000);
            await box.old();
            // Both turned to 5 by hand.
            await box.set({ level: { [LR.host]: 5, [BR.host]: 5 }, ...net });
            await press(page, sel);
            await runFor(page, 9_000);
            expect(await box.at(), what).toEqual([5 + by, right]);
          }
        });

        test(`${by < 0 ? 'minus' : 'plus'} moves nothing when neither half answers, and says so`, async ({ app }) => {
          const { page } = app;
          const box = await start(page, [LR, BR], [40, 36]);
          await box.old();
          await box.set({ level: { [LR.host]: 5, [BR.host]: 5 }, readFails: all([LR, BR], true) });
          await press(page, sel);
          await runFor(page, 300);
          expect(await box.sent()).toEqual([]);
          await noAnswer(page, { friendlyName: `${LR.friendlyName}, ${BR.friendlyName}` });
        });
      }

      test('the slider keeps the distance of the halves, from their own levels', async ({ app }) => {
        const { page } = app;
        const box = await start(page, [LR, BR], [40, 36]);
        await box.old();
        await box.set({ level: { [LR.host]: 40, [BR.host]: 10 }, readMs: { [BR.host]: 200 } });
        await hold(page, '#musicVolume');
        expect(await box.asked()).toEqual([0, 1]);
        for (const v of [38, 34, 30]) { await slide(page, '#musicVolume', v); await runFor(page, 40); }
        await runFor(page, 400);
        // No step while it is held.
        await page.locator('#volUp').evaluate((el) => el.click());
        await runFor(page, 200);
        await hold(page, '#musicVolume', 'pointerup');
        await runFor(page, 200);
        expect(await box.at()).toEqual([30, 0]);
        // 0 is 0 for both, also for a half that cannot be read.
        await box.set({ level: { [BR.host]: 20 }, readFails: { [BR.host]: true } });
        await box.old();
        await hold(page, '#musicVolume');
        await slide(page, '#musicVolume', 0);
        await hold(page, '#musicVolume', 'pointerup');
        await runFor(page, 200);
        expect(await box.at()).toEqual([0, 0]);
      });
    });

    test.describe('a stereo pair turned down by hand', () => {
      test.use({ scenario: PAIRED });
      test('a half never gets louder by minus right after it', async ({ app }) => {
        const { page } = app;
        const box = await start(page, [LR, BR], [40, 36]);
        await press(page, '#volUp');
        await runFor(page, 1_500);
        await box.set({ level: { [LR.host]: 5, [BR.host]: 5 } });
        await box.forget();
        await press(page, '#volDown', 2, 40);
        await runFor(page, 300);
        expect(await box.sent()).toEqual(['0:5>4', '1:5>4', '0:4>3', '1:4>3']);
      });
    });

    test.describe('one speaker', () => {
      test.use({ scenario: ALONE });

      test('every minus counts on a slow speaker, however long it takes', async ({ app }) => {
        const { page } = app;
        const box = await start(page, [LR, DR], [40, 45]);
        await box.old();
        await box.set({ readMs: { [LR.host]: 3_500 } });
        await press(page, '#volDown');
        await expect(page.locator('#volDown')).toHaveAttribute('aria-busy', 'true');
        await press(page, '#volDown', 9, 250);
        await runFor(page, 8_000);
        await expect(page.locator('#volDown')).not.toHaveAttribute('aria-busy');
        expect(await box.at()).toEqual([30, 45]);
        // Plus says that it did nothing.
        await box.set({ readMs: { [LR.host]: 0 } });
        await box.old();
        await box.set({ readMs: { [LR.host]: 3_500 } });
        await press(page, '#volUp');
        await runFor(page, 6_000);
        expect(await box.at()).toEqual([30, 45]);
        await noAnswer(page, LR);
      });

      test('a read that fails sends no old level, and is said', async ({ app }) => {
        const { page } = app;
        const box = await start(page, [LR, DR], [40, 45]);
        await box.set({ readFails: { [LR.host]: true } });
        await box.old();
        await box.set({ level: { [LR.host]: 5 } });
        await press(page, '#volDown');
        await runFor(page, 200);
        await noAnswer(page, LR);
        await press(page, '#volUp', 3);
        await runFor(page, 2_000);
        expect(await box.sent()).toEqual([]);
      });

      test('shown 40, really 10, and the read fails: minus sends nothing, however fresh the 40 is', async ({ app }) => {
        const { page } = app;
        const box = await start(page, [LR, DR], [40, 45]);
        await press(page, '#volUp');
        await runFor(page, 200);
        await box.set({ level: { [LR.host]: 10 }, readFails: { [LR.host]: true } });
        await box.forget();
        await press(page, '#volDown', 3);
        await runFor(page, 500);
        await noAnswer(page, LR);
        expect(await box.sent()).toEqual([]);
        // It answers again: from where it is.
        await box.set({ readFails: { [LR.host]: false } });
        await press(page, '#volDown');
        await runFor(page, 500);
        expect(await box.sent()).toEqual(['0:10>9']);
      });

      test('levels it does not take do not add up', async ({ app }) => {
        const { page } = app;
        const box = await start(page, [LR, DR], [10, 45]);
        await box.set({ writeFails: { [LR.host]: true }, writeMs: { [LR.host]: 300 } });
        await press(page, '#volUp', 12, 500);
        await noAnswer(page, LR);
        await runFor(page, 500);
        await expect(page.locator('#musicVolume')).toHaveValue('10');
        await box.set({ writeFails: { [LR.host]: false } });
        await press(page, '#volUp');
        await runFor(page, 1_000);
        expect((await box.at())[0]).toBe(11);
        await box.set({ writeMs: { [LR.host]: 12_000 } });
        await press(page, '#volUp', 12, 500);
        await runFor(page, 40_000);
        expect((await box.at())[0]).toBeLessThanOrEqual(15);
      });

      test('chosen a moment ago: its own level counts, not the one before it, nor an answer from before a drag', async ({ app }) => {
        const { page } = app;
        const box = await start(page, [LR, DR], [40, 9]);
        await box.set({ readMs: { [DR.host]: 700 } });
        await choose(page, DR);
        await press(page, '#volUp');
        await runFor(page, 2_000);
        expect(await box.at()).toEqual([40, 10]);
        await choose(page, LR);
        await runFor(page, 4_000);
        await box.set({ level: { [DR.host]: 45 }, readMs: { [DR.host]: 2_500 } });
        await choose(page, DR);
        await runFor(page, 800);
        await hold(page, '#musicVolume');
        await slide(page, '#musicVolume', 10);
        await hold(page, '#musicVolume', 'pointerup');
        await runFor(page, 1_800);
        await expect(page.locator('#musicVolume')).toHaveValue('10');
        await press(page, '#volDown');
        await runFor(page, 3_000);
        expect((await box.at())[1]).toBe(9);
      });

      test('a press that waits is dropped for good when another speaker is chosen', async ({ app }) => {
        const { page } = app;
        const box = await start(page, [LR, DR], [40, 45]);
        for (const sel of ['#volUp', '#volDown']) {
          for (const back of [100, 3_000]) {
            await box.set({ readMs: all([LR, DR], 0) });
            await box.old();
            await box.set({ readMs: all([LR, DR], 900) });
            await press(page, sel);
            await expect(page.locator(sel)).toHaveAttribute('aria-busy', 'true');
            await choose(page, DR);
            await runFor(page, back);
            await choose(page, LR);
            await runFor(page, 3_000);
            expect(await box.sent(), `${sel}, back after ${back} ms`).toEqual([]);
          }
        }
      });
    });
  });
}

test.describe('the speaker settings', () => {
  test.use({ ui2: true, fakeClock: true, scenario: ALONE });

  test('turned down there, the player starts from that level', async ({ app }) => {
    const { page } = app;
    const box = await start(page, [LR, DR], [40, 45]);
    await page.locator('#ui2Tabs .ui2-nav-item[data-view="speakers"]').click();
    await page.locator('#ui2SpkAll').click();
    await page.locator(`#view-speakers .spl-open[data-host="${LR.host}"]`).click();
    await page.locator('#ui2SpkTab-sound').click();
    const slider = page.locator('#boxVolume');
    await expect(slider).toBeVisible();
    await box.old();
    await slider.evaluate((el) => { el.value = '10'; el.dispatchEvent(new Event('input', { bubbles: true })); });
    await runFor(page, 300);
    await expect(page.locator('#musicVolume')).toHaveValue('10');
    await page.locator('#volDown').evaluate((el) => el.click());
    await runFor(page, 300);
    expect((await box.at())[0]).toBe(9);
    // A key or the wheel down right after it was turned down by hand.
    for (const how of ['key', 'wheel']) {
      await box.set({ level: { [LR.host]: 20 } });
      await runFor(page, 16_000);
      await expect(slider).toHaveValue('20');
      await slider.evaluate((el) => { el.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true })); el.value = '40'; el.dispatchEvent(new Event('input', { bubbles: true })); el.dispatchEvent(new PointerEvent('pointerup', { bubbles: true })); });
      await runFor(page, 1_500);
      await box.set({ level: { [LR.host]: 5 } });
      if (how === 'key') await slider.press('ArrowLeft');
      else await slider.evaluate((el) => { el.dispatchEvent(new WheelEvent('wheel', { deltaY: 1, deltaMode: 1, bubbles: true, cancelable: true })); });
      await runFor(page, 1_000);
      expect((await box.at())[0], how).toBe(4);
      await expect(slider).toHaveValue('4');
    }
  });
});

for (const [appLocale, width] of [['de', 1000], ['en', 1000], ['ar', 1000], ['de', 1280]]) {
  test.describe(`classic, Extra large text, ${appLocale}, ${width}px`, () => {
    test.use({ ui2: false, fakeClock: true, scale: '3', appLocale, viewport: { width, height: 740 }, scenario: { ...GROUPED, boxPatches: { hall: { friendlyName: 'A Bedroom with a Very Long Name Upstairs' } } } });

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
