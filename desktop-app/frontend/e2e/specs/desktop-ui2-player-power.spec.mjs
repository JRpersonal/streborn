// UI 2.0, the power button (Jens, 2026-12-06): it sat in the transport right
// after Stop, round and outlined like Play, Pause and Stop, and read as one
// more music control. Now it sits apart: a small quiet icon button at the
// right end of the player bar, after the volume and past a hairline, in the
// look of "More controls" (#2293). It keeps its name, its tooltip, its state
// and its call; only where it sits and how loud it looks changed.
//
// Discussion #2209: on and standby looked too much alike. On is a solid disc
// in the action colour with a halo now, standby a flat glyph; the classic
// layout's power button follows the same rule with the brand fill.
//
//   E2E_PORT=4194 npx playwright test specs/desktop-ui2-player-power.spec.mjs --project=desktop
//   E2E_SHOTS=<dir> also saves the player bar at 1240 and 1000 px, light and dark.

import { test, expect } from '../fixtures.mjs';
import { settle } from '../helpers/clock.mjs';
import { KILL_ANIM } from '../helpers/a11y.mjs';
import { en } from '../helpers/i18n.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';

const LR = ROSTER.livingRoom;
const SHOTS = process.env.E2E_SHOTS || '';

// lookOf reads what the button paints, with the theme's action pair resolved
// to the same rgb() form getComputedStyle answers in.
const lookOf = (loc) => loc.evaluate((el) => {
  const cs = getComputedStyle(el);
  const probe = document.createElement('span');
  el.parentElement.appendChild(probe);
  probe.style.color = 'var(--u-action)';
  const action = getComputedStyle(probe).color;
  probe.style.color = 'var(--u-on-action)';
  const onAction = getComputedStyle(probe).color;
  probe.remove();
  return { bg: cs.backgroundColor, color: cs.color, border: cs.borderTopColor, shadow: cs.boxShadow, action, onAction };
});

// contrast is the WCAG ratio of two opaque rgb() colours.
function contrast(a, b) {
  const lum = (c) => {
    const [r, g, bl] = c.match(/\d+(\.\d+)?/g).slice(0, 3).map((v) => {
      const x = Number(v) / 255;
      return x <= 0.03928 ? x / 12.92 : ((x + 0.055) / 1.055) ** 2.4;
    });
    return 0.2126 * r + 0.7152 * g + 0.0722 * bl;
  };
  const [x, y] = [lum(a), lum(b)].sort((p, q) => q - p);
  return (x + 0.05) / (y + 0.05);
}

const overlaps = (a, b) => a.x < b.x + b.width - 0.5 && b.x < a.x + a.width - 0.5
  && a.y < b.y + b.height - 0.5 && b.y < a.y + a.height - 0.5;

test.use({ ui2: true, fakeClock: true });

for (const width of [1240, 1000]) {
  for (const theme of ['light', 'dark']) {
    test.describe(`power at ${width}px, ${theme}`, () => {
      test.use({ theme });

      test('sits at the right end after the volume, smaller than Stop, clear of every other control', async ({ app }) => {
        const { page } = app;
        await page.setViewportSize({ width, height: width === 1000 ? 600 : 740 });
        await settle(page, 9_000);
        await page.addStyleTag({ content: KILL_ANIM });
        const power = page.locator('#ui2Player .ui2-player-power > #powerBtn');
        await expect(power).toBeVisible();
        await expect(page.locator('#ui2Player .ui2-player-transport #powerBtn')).toHaveCount(0);

        const box = (sel) => page.locator(sel).boundingBox();
        const player = await box('#ui2Player');
        const p = await power.boundingBox();
        const stop = await box('#ui2Player #stopBtn');
        const pause = await box('#ui2Player #pauseBtn');
        const more = await box('#ui2MoreBtn');
        const val = await box('#ui2Player #musicVolumeVal');
        const up = await box('#ui2Player #volUp');
        const msg = JSON.stringify({ player, p, stop, pause, more, val, up });

        // Smaller than the transport's quiet buttons, never below the 40px target.
        expect(p.width, `power is not smaller than Stop: ${msg}`).toBeLessThan(stop.width);
        expect(p.width).toBeGreaterThanOrEqual(40);
        expect(p.height).toBeGreaterThanOrEqual(40);
        // Apart from the transport: past More and the whole volume, at the end.
        expect(p.x, `power is not after the volume level: ${msg}`).toBeGreaterThanOrEqual(val.x + val.width);
        expect(p.x - (stop.x + stop.width), `power is close to Stop: ${msg}`).toBeGreaterThan(200);
        expect(player.x + player.width - (p.x + p.width), `power is not at the right end: ${msg}`).toBeLessThanOrEqual(24);
        // Inside the bar, and on top of nothing.
        expect(p.y).toBeGreaterThanOrEqual(player.y - 0.5);
        expect(p.y + p.height).toBeLessThanOrEqual(player.y + player.height + 0.5);
        for (const [n, b] of Object.entries({ stop, pause, more, val, up })) {
          expect(overlaps(p, b), `power lies on ${n}: ${msg}`).toBe(false);
        }
        // Lit while the speaker is on: a solid disc in the action colour with
        // the glyph in its on-action colour and a halo, not a tint (#2209).
        await expect(power).toHaveClass(/\bon\b/);
        await page.mouse.move(0, 0);
        const on = await lookOf(power);
        expect(on.bg, 'on is not the solid action fill').toBe(on.action);
        expect(on.color, 'the lit glyph is not the on-action colour').toBe(on.onAction);
        expect(on.border, 'on draws a ring').toBe('rgba(0, 0, 0, 0)');
        expect(on.shadow, 'on has no halo').not.toBe('none');
        expect(contrast(on.color, on.bg), `glyph on the fill: ${JSON.stringify(on)}`).toBeGreaterThanOrEqual(4.5);
        if (SHOTS) await page.locator('#ui2Player').screenshot({ path: `${SHOTS}/ui2-player-power-${width}-${theme}.png` });
        // Standby is flat: no fill, no halo, the muted glyph.
        await power.evaluate((el) => { el.classList.remove('on'); el.setAttribute('aria-pressed', 'false'); });
        const off = await lookOf(power);
        expect(off.bg, 'standby is filled').toBe('rgba(0, 0, 0, 0)');
        expect(off.shadow, 'standby has a halo').toBe('none');
        expect(off.color).not.toBe(on.color);
      });
    });
  }
}

// Grouped, the bar is at its fullest: the group slider and Levels join the
// volume. At the smallest window power still ends the bar on top of nothing.
test.describe('grouped, at the smallest window', () => {
  const GROUP = {
    master: LR.deviceID,
    senderIP: LR.host,
    members: [
      { deviceID: LR.deviceID, ip: LR.host },
      { deviceID: ROSTER.bedroom.deviceID, ip: ROSTER.bedroom.host },
    ],
  };
  test.use({ scenario: { playing: { livingRoom: 'PLAY_STATE', bedroom: 'PLAY_STATE' }, zones: { livingRoom: GROUP, bedroom: GROUP } } });

  test('power ends the bar after Levels, on top of nothing', async ({ app }) => {
    const { page } = app;
    await page.setViewportSize({ width: 1000, height: 600 });
    await settle(page, 20_000);
    await page.addStyleTag({ content: KILL_ANIM });
    await expect(page.locator('#ui2Player')).toHaveClass(/\bis-grouped\b/);
    const box = (sel) => page.locator(sel).boundingBox();
    const power = await box('#ui2Player #powerBtn');
    const levels = await box('#ui2LevelsBtn');
    const slider = await box('#ui2Player #ui2GroupVolSlot input[type="range"]');
    const player = await box('#ui2Player');
    const msg = JSON.stringify({ power, levels, slider, player });
    expect(power.x, `power is not after Levels: ${msg}`).toBeGreaterThanOrEqual(levels.x + levels.width);
    expect(overlaps(power, slider), `power lies on the group slider: ${msg}`).toBe(false);
    expect(power.x + power.width).toBeLessThanOrEqual(player.x + player.width + 0.5);
    if (SHOTS) await page.locator('#ui2Player').screenshot({ path: `${SHOTS}/ui2-player-power-1000-grouped.png` });
  });
});

test('keeps its name and tooltip, and comes after the transport and the volume in the tab order', async ({ app }) => {
  const { page } = app;
  await settle(page, 9_000);
  const power = page.locator('#powerBtn');
  await expect(power).toHaveAccessibleName(en('controls.powerTitle'));
  await expect(power).toHaveAttribute('title', en('controls.powerTitle'));
  const order = await page.evaluate(() => {
    const ids = ['pauseBtn', 'stopBtn', 'ui2MoreBtn', 'musicVolume', 'volUp', 'powerBtn'];
    const els = ids.map((id) => document.getElementById(id));
    return ids.map((id, i) => ({ id, before: i === 0 ? true : !!(els[i - 1].compareDocumentPosition(els[i]) & Node.DOCUMENT_POSITION_FOLLOWING) }));
  });
  for (const o of order) expect(o.before, `${o.id} is out of order: ${JSON.stringify(order)}`).toBe(true);
  // Tab from the volume's plus reaches power next.
  await page.locator('#volUp').focus();
  await page.keyboard.press('Tab');
  await expect(power).toBeFocused();
  const ring = await power.evaluate((el) => getComputedStyle(el).outlineStyle);
  expect(ring, 'no visible focus').not.toBe('none');
});

test('a press still switches the speaker, the same call as before', async ({ app, mock }) => {
  const { page } = app;
  await settle(page, 9_000);
  const power = page.locator('#ui2Player .ui2-player-power > #powerBtn');
  await expect(power).toHaveAttribute('aria-pressed', 'true');
  await mock.resetCalls();
  await power.click();
  await mock.expectCalled('SetBoxPower', { times: 1 });
  expect((await mock.last('SetBoxPower')).args.slice(0, 3)).toEqual([LR.host, LR.port, false]);
  await expect(power).toHaveAttribute('aria-pressed', 'false');
  await expect(power).not.toHaveClass(/\bon\b/);
});

test.describe('in the contrast theme', () => {
  test.use({ theme: 'contrast' });

  test('the button has a visible edge, a solid fill while the speaker is on', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    const power = page.locator('#ui2Player .ui2-player-power > #powerBtn');
    await expect(power).toBeVisible();
    await expect(power).toHaveClass(/\bon\b/);
    const border = await power.evaluate((el) => getComputedStyle(el).borderTopColor);
    expect(border).not.toBe('rgba(0, 0, 0, 0)');
    await page.mouse.move(0, 0);
    const on = await lookOf(power);
    expect(on.bg).toBe(on.action);
    expect(contrast(on.color, on.bg), JSON.stringify(on)).toBeGreaterThanOrEqual(4.5);
    if (SHOTS) await page.locator('#ui2Player').screenshot({ path: `${SHOTS}/ui2-player-power-contrast.png` });
  });
});

test.describe('at a larger text size', () => {
  test.use({ scale: '2' });

  test('the volume takes a row of its own and power ends it, under More', async ({ app }) => {
    const { page } = app;
    await page.setViewportSize({ width: 1000, height: 800 });
    await settle(page, 9_000);
    const box = (sel) => page.locator(sel).boundingBox();
    const power = await box('#ui2Player #powerBtn');
    const more = await box('#ui2MoreBtn');
    const vol = await box('#ui2Player #musicVolume');
    const player = await box('#ui2Player');
    const msg = JSON.stringify({ power, more, vol, player });
    expect(power.y, `power is not under More: ${msg}`).toBeGreaterThanOrEqual(more.y + more.height - 0.5);
    expect(Math.abs((power.y + power.height / 2) - (vol.y + vol.height / 2)), `power is not on the volume row: ${msg}`).toBeLessThanOrEqual(4);
    expect(power.x, `power is not after the slider: ${msg}`).toBeGreaterThan(vol.x + vol.width);
    expect(power.x + power.width).toBeLessThanOrEqual(player.x + player.width + 0.5);
    if (SHOTS) await page.locator('#ui2Player').screenshot({ path: `${SHOTS}/ui2-player-power-scale2.png` });
  });

  // A low window keeps the player to one row: the second one would cost a row
  // of speakers and keys (shell2.css, the small-window rules).
  test('in a low window everything stays on one row, power last', async ({ app }) => {
    const { page } = app;
    await page.setViewportSize({ width: 1000, height: 600 });
    await settle(page, 9_000);
    const box = (sel) => page.locator(sel).boundingBox();
    const power = await box('#ui2Player #powerBtn');
    const more = await box('#ui2MoreBtn');
    const vol = await box('#ui2Player #musicVolume');
    const player = await box('#ui2Player');
    const msg = JSON.stringify({ power, more, vol, player });
    const mid = (b) => b.y + b.height / 2;
    expect(Math.abs(mid(power) - mid(more)), `power is not on the row of More: ${msg}`).toBeLessThanOrEqual(4);
    expect(Math.abs(mid(power) - mid(vol)), `power is not on the volume row: ${msg}`).toBeLessThanOrEqual(4);
    expect(power.x, `power is not after the slider: ${msg}`).toBeGreaterThan(vol.x + vol.width);
    expect(vol.width, `the slider is too short: ${msg}`).toBeGreaterThanOrEqual(90);
    expect(power.x + power.width).toBeLessThanOrEqual(player.x + player.width + 0.5);
  });
});

// The classic layout's power button: the same rule, with the brand fill and
// the glyph in the page colour.
for (const theme of ['light', 'dark', 'contrast']) {
  test.describe(`classic layout, ${theme}`, () => {
    test.use({ ui2: false, theme });

    test('on is a solid brand fill with a readable glyph, standby is not', async ({ app }) => {
      const { page } = app;
      await settle(page, 9_000);
      const power = page.locator('#powerBtn');
      await expect(power).toBeVisible();
      await expect(power).toHaveClass(/\bon\b/);
      await expect(power).toHaveAttribute('aria-pressed', 'true');
      await page.mouse.move(0, 0);
      const read = () => power.evaluate((el) => {
        const cs = getComputedStyle(el);
        const probe = document.createElement('span');
        el.parentElement.appendChild(probe);
        probe.style.color = 'var(--brand)';
        const brand = getComputedStyle(probe).color;
        probe.remove();
        return { bg: cs.backgroundColor, color: cs.color, shadow: cs.boxShadow, brand };
      });
      const on = await read();
      expect(on.bg, JSON.stringify(on)).toBe(on.brand);
      expect(on.shadow).not.toBe('none');
      expect(contrast(on.color, on.bg), JSON.stringify(on)).toBeGreaterThanOrEqual(4.5);
      if (SHOTS) await power.locator('xpath=..').screenshot({ path: `${SHOTS}/classic-power-${theme}-on.png` });
      await power.evaluate((el) => { el.classList.remove('on'); el.setAttribute('aria-pressed', 'false'); });
      const off = await read();
      expect(off.bg).not.toBe(on.bg);
      expect(off.shadow).toBe('none');
    });
  });
}
