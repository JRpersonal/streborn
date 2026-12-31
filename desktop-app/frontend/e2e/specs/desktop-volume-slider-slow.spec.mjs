// The volume sliders against speakers that answer slowly and out of order, and
// against a zone answer that leaves the group out for a moment (#2929): the
// thumb stays under the pointer, a speaker never has two writes open, and it
// ends on the level the slider was released at.
//
//   E2E_PORT=4391 npx playwright test specs/desktop-volume-slider-slow.spec.mjs --project=desktop

import { test, expect } from '../fixtures.mjs';
import { onHost } from '../helpers/mockclient.mjs';
import { settle, runFor } from '../helpers/clock.mjs';
import { ROSTER, SETTINGS } from '../../testkit/demo-data.mjs';

const LR = ROSTER.livingRoom;
const BR = ROSTER.bedroom;
const GROUP = {
  master: LR.deviceID,
  senderIP: LR.host,
  members: [{ deviceID: LR.deviceID, ip: LR.host }, { deviceID: BR.deviceID, ip: BR.host }],
};
const GROUPED = { zones: { livingRoom: GROUP, bedroom: GROUP }, playing: { livingRoom: 'PLAY_STATE', bedroom: 'PLAY_STATE' } };
// Answers between 0.3 and 2.5 s: a later write lands before an earlier one.
const OUT_OF_ORDER = { sequence: Array.from({ length: 400 }, (_, i) => ({ delayMs: [2500, 300, 900, 1800, 400][i % 5] })) };
const RELEASED_AT = 40;

const MEMBER = `.group-member-vol input[data-host="${BR.host}"]`;

// grab presses the mouse on the slider's thumb; the returned drag(level) moves
// it there and lets the page run on, level() reads the slider.
async function grab(page, sel) {
  const slider = page.locator(sel);
  await expect(slider).toBeVisible();
  await slider.scrollIntoViewIfNeeded();
  const b = await slider.boundingBox();
  const level = async () => Number(await slider.inputValue());
  const x = (pct) => b.x + 8 + (b.width - 16) * pct / 100;
  const y = b.y + b.height / 2;
  await page.mouse.move(x(await level()), y);
  await page.mouse.down();
  return {
    level,
    drag: async (pct) => {
      await page.mouse.move(x(pct), y);
      await runFor(page, 80);
      expect(Math.abs(await level() - pct), `the thumb is at ${await level()}, the pointer at ${pct}`).toBeLessThanOrEqual(4);
    },
  };
}

async function sweep(drag, times) {
  for (let r = 0; r < times; r++) {
    for (let k = 0; k <= 20; k++) await drag(r % 2 ? 100 - k * 5 : k * 5);
  }
}

const volumeOf = async (mock, host) => (await mock.state()).volume[host];

for (const ui2 of [true, false]) {
  test.describe(ui2 ? 'UI 2.0' : 'classic', () => {
    test.use({ ui2, fakeClock: true });

    test.describe('grouped, slow answers out of order', () => {
      test.use({ scenario: { ...GROUPED, bindings: { SetBoxVolume: OUT_OF_ORDER } } });

      for (const which of ['group', 'member']) {
        test(`the ${which} slider: one write at a time per speaker, the last level wins`, async ({ app, mock }) => {
          const { page } = app;
          await settle(page, 12_000);
          if (ui2 && which === 'member') await page.locator('#ui2LevelsBtn').click();
          await mock.resetCalls();
          const { drag, level } = await grab(page, which === 'group' ? '#groupVolume' : MEMBER);
          await sweep(drag, 2);
          await drag(RELEASED_AT);
          const released = await level();
          await page.mouse.up();
          await runFor(page, 20_000);

          const hosts = which === 'group' ? [LR.host, BR.host] : [BR.host];
          expect(await mock.maxOpen('SetBoxVolume')).toBeLessThanOrEqual(hosts.length);
          for (const h of hosts) {
            const last = await mock.last('SetBoxVolume', onHost(h));
            expect(await volumeOf(mock, h), `${h} ends on the last level it was sent`).toBe(last.args[2]);
          }
          if (which === 'member') {
            expect(await volumeOf(mock, BR.host)).toBe(released);
            expect(await mock.count('SetBoxVolume', onHost(LR.host))).toBe(0);
          }
          expect(await level()).toBe(released);
        });
      }
    });

    test.describe('a speaker that takes 5 s to answer', () => {
      test.use({ scenario: { bindings: { SetBoxVolume: { delayMs: 5000 } } } });

      test('the music slider stays where it was released', async ({ app, mock }) => {
        const { page } = app;
        await settle(page, 12_000);
        const { drag, level } = await grab(page, '#musicVolume');
        // Two seconds of drag: the first write is still open at the release, and
        // for eight more the speaker reports a level from before it.
        await sweep(drag, 1);
        await drag(RELEASED_AT);
        const released = await level();
        await page.mouse.up();
        for (let i = 0; i < 24; i++) {
          await runFor(page, 500);
          expect(await level(), `${(i + 1) * 500} ms after the release`).toBe(released);
        }
        expect(await volumeOf(mock, LR.host)).toBe(released);
      });

      test('a press on minus steps from the level released, not from one the speaker has yet to leave', async ({ app, mock }) => {
        const { page } = app;
        await settle(page, 12_000);
        const { drag, level } = await grab(page, '#musicVolume');
        await drag(60);
        await drag(10);
        const released = await level();
        await page.mouse.up();
        // The number on the slider is old enough for a step to read it afresh.
        await runFor(page, 3_500);
        await page.locator('#volDown').click();
        await runFor(page, 20_000);
        expect(await volumeOf(mock, LR.host)).toBe(released - 1);
      });
    });

    test.describe('grouped, one speaker\'s level cannot be read', () => {
      test.use({ scenario: { ...GROUPED, bindings: { BoxSettings: { byHost: { [BR.host]: { error: 'timeout' } } } } } });

      test('the group slider leaves that speaker where it is', async ({ app, mock }) => {
        const { page } = app;
        await settle(page, 12_000);
        await mock.resetCalls();
        const { drag } = await grab(page, '#groupVolume');
        await drag(60);
        await page.mouse.up();
        await runFor(page, 1_000);
        expect(await mock.count('SetBoxVolume', onHost(LR.host))).toBeGreaterThan(0);
        expect(await mock.count('SetBoxVolume', onHost(BR.host))).toBe(0);
      });
    });

    test.describe('grouped', () => {
      test.use({ scenario: GROUPED });

      test('the speakers follow the group slider while it is dragged', async ({ app, mock }) => {
        const { page } = app;
        await settle(page, 12_000);
        await mock.resetCalls();
        const { drag } = await grab(page, '#groupVolume');
        await sweep(drag, 1);
        for (const h of [LR.host, BR.host]) expect(await mock.count('SetBoxVolume', onHost(h))).toBeGreaterThan(5);
        await page.mouse.up();
      });

      test('a level read before the drag and answered after it is not taken over', async ({ app, mock }) => {
        const { page } = app;
        await settle(page, 12_000);
        if (ui2) await page.locator('#ui2LevelsBtn').click();
        const row = page.locator(MEMBER);
        await expect(row).toBeVisible();
        await mock.set('BoxSettings', { delayMs: 4000, value: { ...SETTINGS, volume: { ...SETTINGS.volume, actual: 7 } } });
        await mock.resetCalls();
        // Up to the read the next zone poll starts.
        for (let i = 0; i < 40 && !await mock.count('BoxSettings', onHost(BR.host)); i++) await runFor(page, 500);
        expect(await mock.count('BoxSettings', onHost(BR.host))).toBe(1);
        const { drag } = await grab(page, MEMBER);
        await drag(60);
        await page.mouse.up();
        await runFor(page, 5_000);
        await expect(row).toHaveValue(String(await volumeOf(mock, BR.host)));
      });

      for (const which of ['group', 'member']) {
        test(`the ${which} slider stays under the pointer when a zone answer leaves the group out`, async ({ app, mock }) => {
          const { page } = app;
          await settle(page, 12_000);
          if (ui2 && which === 'member') await page.locator('#ui2LevelsBtn').click();
          const { drag } = await grab(page, which === 'group' ? '#groupVolume' : MEMBER);
          await drag(10);
          await runFor(page, 500);
          const at10 = await volumeOf(mock, BR.host);
          await drag(30);
          const zones = await mock.count('GetZoneState');
          await mock.set('GetZoneState', { value: {} });
          // Past the next zone poll (every 15 s), the pointer still down.
          for (let i = 0; i < 20; i++) {
            await runFor(page, 1000);
            await drag(i % 2 ? 30 : 60);
          }
          expect(await mock.count('GetZoneState')).toBeGreaterThan(zones);
          await drag(10);
          await page.mouse.up();
          await runFor(page, 500);
          // The other speaker took part to the end and is not left louder.
          expect(await volumeOf(mock, BR.host)).toBe(at10);
          // Let go, the group is gone and so is its slider.
          await runFor(page, 20_000);
          await expect(page.locator('#groupVolume')).toBeHidden();
        });
      }
    });
  });
}

test.describe('two sliders of one speaker, classic', () => {
  test.use({
    ui2: false,
    fakeClock: true,
    scenario: { ...GROUPED, bindings: { SetBoxVolume: { sequence: [{ delayMs: 4000 }, { delayMs: 300 }] } } },
  });

  test('the level set last wins, not one that waited in the other slider', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 12_000);
    const music = await grab(page, '#musicVolume');
    await music.drag(50);
    await music.drag(80);
    await page.mouse.up();
    const own = await grab(page, `.group-member-vol input[data-host="${LR.host}"]`);
    await own.drag(20);
    const released = await own.level();
    await page.mouse.up();
    await runFor(page, 10_000);
    expect(await volumeOf(mock, LR.host)).toBe(released);
  });
});

test.describe('the group slider after another slider moved one of its speakers, classic', () => {
  test.use({ ui2: false, fakeClock: true, scenario: GROUPED });

  // musicTo drags the main speaker's own music slider, and no panel read
  // follows before the caller goes on.
  async function musicTo(page, pct) {
    const { drag, level } = await grab(page, '#musicVolume');
    await drag(pct);
    const released = await level();
    await page.mouse.up();
    await runFor(page, 200);
    return released;
  }

  for (const how of ['key', 'drag']) {
    test(`it steps from the level set there (${how})`, async ({ app, mock }) => {
      const { page } = app;
      await settle(page, 12_000);
      const released = await musicTo(page, 10);
      const group = page.locator('#groupVolume');
      const from = Number(await group.inputValue());
      if (how === 'key') {
        await group.press('ArrowLeft');
      } else {
        const { drag } = await grab(page, '#groupVolume');
        await drag(from - 6);
        await page.mouse.up();
      }
      await runFor(page, 200);
      const moved = Number(await group.inputValue()) - from;
      expect(moved).toBeLessThan(0);
      expect(await volumeOf(mock, LR.host)).toBe(Math.max(0, released + moved));
    });
  }

  test.describe('that speaker did not take the level', () => {
    test.use({ scenario: { ...GROUPED, bindings: { SetBoxVolume: { byHost: { [LR.host]: { error: 'timeout' } } } } } });

    test('it steps from where it is, not from the level it did not take', async ({ app, mock }) => {
      const { page } = app;
      await settle(page, 12_000);
      await musicTo(page, 10);
      await mock.resetCalls();
      await page.locator('#groupVolume').press('ArrowLeft');
      await runFor(page, 200);
      expect(await mock.count('SetBoxVolume', onHost(BR.host))).toBe(1);
      expect((await mock.calls('SetBoxVolume')).filter(onHost(LR.host)).map((c) => c.args[2])).toEqual([SETTINGS.volume.actual - 1]);
    });
  });

  test.describe('a write fails in the middle of a group drag', () => {
    test.use({ scenario: { ...GROUPED, bindings: { SetBoxVolume: { sequence: [{}, {}, { error: 'timeout' }, { error: 'timeout' }, {}] } } } });

    test('the level released at still reaches both speakers', async ({ app, mock }) => {
      const { page } = app;
      await settle(page, 12_000);
      const before = [SETTINGS.volume.actual, await volumeOf(mock, BR.host)];
      const { drag, level } = await grab(page, '#groupVolume');
      const from = await level();
      await drag(60);
      await drag(70);
      await drag(25);
      const delta = await level() - from;
      await page.mouse.up();
      await runFor(page, 200);
      expect([await volumeOf(mock, LR.host), await volumeOf(mock, BR.host)]).toEqual(before.map((v) => Math.max(0, v + delta)));
    });
  });
});
