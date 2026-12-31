// UI 2.0 sidebar: Play/Pause on every playing row (src/shell2/sessionplay.js).
// Each row that plays (a single speaker, a group's master, a stereo pair)
// carries its own Play/Pause, on hover and on keyboard focus. It acts on that
// row's speaker through Pause and Resume, never changes the speaker you
// control, waits for the speaker before it says done, and reports a refusal
// in its own row instead of a toast. A group is paused through its master.
// A speaker in standby gets Play in the same slot, which switches it on the
// way the player's Play does (#2433).
//
//   E2E_PORT=4181 npx playwright test specs/desktop-ui2-session-transport.spec.mjs --project=desktop

import { test, expect } from '../fixtures.mjs';
import { onHost } from '../helpers/mockclient.mjs';
import { settle, runFor } from '../helpers/clock.mjs';
import { en } from '../helpers/i18n.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';
import { mergeScenario, speakersScenario } from '../../testkit/scenario.mjs';

const LR = ROSTER.livingRoom;
const BR = ROSTER.bedroom;
const OFFICE = ROSTER.office;
const KITCHEN = ROSTER.kitchen;
const TL = ROSTER.terraceLeft;
const TR = ROSTER.terraceRight;

const LR_BR_GROUP = {
  master: LR.deviceID,
  senderIP: LR.host,
  members: [{ deviceID: LR.deviceID, ip: LR.host }, { deviceID: BR.deviceID, ip: BR.host }],
};

const row = (page, host) => page.locator('#ui2SpkLists .ui2-spk-row')
  .filter({ has: page.locator(`.ui2-spk-pick[data-host="${host}"]`) });
const tp = (page, host) => row(page, host).locator('.ui2-spk-tp');
const pick = (page, host) => page.locator(`#ui2SpkLists .ui2-spk-pick[data-host="${host}"]`);
const opacity = (loc) => loc.evaluate((el) => getComputedStyle(el).opacity);

test.describe('UI 2.0 sidebar: Play/Pause per playing row', () => {
  test.use({ ui2: true, fakeClock: true, scenario: { playing: { livingRoom: 'PLAY_STATE', bedroom: 'PLAY_STATE' } } });

  test('1. every playing row has its own Play/Pause; offline and Bose original rows have none', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    await expect(tp(page, LR.host)).toHaveCount(1);
    await expect(tp(page, BR.host)).toHaveCount(1);
    await expect(tp(page, LR.host)).toHaveAttribute('aria-label', en('ui2.side.pause', { name: 'Living Room' }));
    await expect(tp(page, BR.host)).toHaveAttribute('aria-label', en('ui2.side.pause', { name: 'Bedroom' }));
    await expect(tp(page, BR.host)).toHaveAttribute('title', en('ui2.side.pause', { name: 'Bedroom' }));
    await expect(tp(page, BR.host)).toHaveAttribute('data-port', String(BR.port));
    await expect(tp(page, OFFICE.host)).toHaveCount(0);
    await expect(tp(page, KITCHEN.host)).toHaveCount(0);
  });

  test('2. Pause on another row pauses that speaker, keeps the one you control, and says done only once it reports it', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 9_000);
    await expect(pick(page, LR.host)).toHaveAttribute('aria-current', 'true');
    await mock.resetCalls();
    await tp(page, BR.host).click();
    await mock.expectCalled('Pause', { pred: onHost(BR.host), times: 1 });
    expect(await mock.count('Pause', onHost(LR.host))).toBe(0);
    expect(await mock.count('Stop')).toBe(0);
    // Sent is not arrived: the button waits and says so.
    await expect(tp(page, BR.host)).toHaveAttribute('aria-busy', 'true');
    await expect(tp(page, BR.host)).toHaveAttribute('aria-label', en('ui2.side.pausing', { name: 'Bedroom' }));
    // The speaker you control is the same one, and the player still names it.
    await expect(pick(page, LR.host)).toHaveAttribute('aria-current', 'true');
    await expect(pick(page, BR.host)).not.toHaveAttribute('aria-current', 'true');
    // The speaker reports the pause on the next read: the row offers Play.
    await runFor(page, 3_500);
    await expect(tp(page, BR.host)).not.toHaveAttribute('aria-busy', 'true');
    await expect(tp(page, BR.host)).toHaveAttribute('data-tp', 'play');
    await expect(tp(page, BR.host)).toHaveAttribute('aria-label', en('ui2.side.play', { name: 'Bedroom' }));
    await expect(page.locator('#ui2SpkLive')).toHaveText(en('ui2.side.paused', { name: 'Bedroom' }));
    await expect(pick(page, LR.host)).toHaveAttribute('aria-current', 'true');
    // Living Room plays on.
    expect((await mock.state()).playing[LR.host]).toBe('PLAY_STATE');

    // Play resumes the same speaker.
    await mock.resetCalls();
    await tp(page, BR.host).click();
    await mock.expectCalled('Resume', { pred: onHost(BR.host), times: 1 });
    await expect(tp(page, BR.host)).toHaveAttribute('aria-label', en('ui2.side.resuming', { name: 'Bedroom' }));
    await runFor(page, 3_500);
    await expect(tp(page, BR.host)).toHaveAttribute('data-tp', 'pause');
    await expect(page.locator('#ui2SpkLive')).toHaveText(en('ui2.side.resumed', { name: 'Bedroom' }));
    await expect(pick(page, LR.host)).toHaveAttribute('aria-current', 'true');
    await expect(page.locator('#toast')).not.toHaveClass(/\bshow\b/);
  });

  test('3. shown on hover and on keyboard focus, reached with the arrow keys, pressed with Enter', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 9_000);
    await page.mouse.move(900, 400);
    expect(await opacity(tp(page, BR.host))).toBe('0');
    await row(page, BR.host).hover();
    expect(await opacity(tp(page, BR.host))).toBe('1');
    await page.mouse.move(900, 400);
    expect(await opacity(tp(page, BR.host))).toBe('0');
    // Keyboard: the name of the row, then Right to its Play/Pause.
    await pick(page, LR.host).focus();
    await page.keyboard.press('ArrowDown');
    await expect(pick(page, BR.host)).toBeFocused();
    await page.keyboard.press('ArrowRight');
    await expect(tp(page, BR.host)).toBeFocused();
    expect(await opacity(tp(page, BR.host))).toBe('1');
    await expect(tp(page, BR.host)).toHaveAttribute('tabindex', '0');
    await mock.resetCalls();
    await page.keyboard.press('Enter');
    await mock.expectCalled('Pause', { pred: onHost(BR.host), times: 1 });
    // The repaints keep the keyboard on the button.
    await runFor(page, 3_500);
    await expect(tp(page, BR.host)).toBeFocused();
    await expect(tp(page, BR.host)).toHaveAttribute('data-tp', 'play');
    // Left goes back to the name; choosing stays a separate key press.
    await page.keyboard.press('ArrowLeft');
    await expect(pick(page, BR.host)).toBeFocused();
    await expect(pick(page, LR.host)).toHaveAttribute('aria-current', 'true');
  });
});

// Where a row's Play/Pause lies: over the speaker's drawing, never in a column
// of its own beside the name (Jens, 2026-12-06: with "+" beside it, a column
// of its own left "Badezimmer" 70 px and the name broke).
const geometry = (rowLoc) => rowLoc.evaluate((li) => {
  const r = (el) => {
    if (!el) return null;
    const b = el.getBoundingClientRect();
    return { left: b.left, right: b.right, top: b.top, bottom: b.bottom, width: b.width, height: b.height };
  };
  const pickEl = li.querySelector('.ui2-spk-pick');
  const bar = getComputedStyle(pickEl, '::before');
  const icons = li.querySelector('.spk-icons');
  const tpEl = li.querySelector('.ui2-spk-tp');
  return {
    li: r(li),
    pick: r(pickEl),
    tp: r(tpEl),
    icons: r(icons),
    text: r(li.querySelector('.ui2-spk-text')),
    act: r(li.querySelector('.ui2-spk-act')),
    // The selected row's accent bar: 4 px wide at the pick's left edge.
    barRight: bar.content === 'none' ? null : pickEl.getBoundingClientRect().left + parseFloat(bar.width),
    iconsShown: getComputedStyle(icons).visibility,
    tpOpacity: tpEl ? getComputedStyle(tpEl).opacity : '',
  };
});
const centerOf = (b) => ({ x: (b.left + b.right) / 2, y: (b.top + b.bottom) / 2 });

test.describe('UI 2.0 sidebar: Play/Pause lies over the speaker drawing', () => {
  test.use({ ui2: true, fakeClock: true, scenario: { playing: { livingRoom: 'PLAY_STATE', bedroom: 'PLAY_STATE' } } });

  test('13. hover and focus show it over the drawing, which gives way; it takes no width from the name', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    // Bedroom plays on its own beside Living Room: Play/Pause and "+".
    await expect(row(page, BR.host).locator('.ui2-spk-act[data-act="add"]')).toHaveCount(1);
    await page.mouse.move(900, 400);
    const rest = await geometry(row(page, BR.host));
    let msg = JSON.stringify(rest);
    expect(rest.tpOpacity, msg).toBe('0');
    expect(rest.iconsShown, msg).toBe('visible');
    // Out of the flow: the pick reaches the "+", nothing between them.
    expect(rest.act.left - rest.pick.right, msg).toBeLessThanOrEqual(4.5);

    await row(page, BR.host).hover();
    const hov = await geometry(row(page, BR.host));
    msg = JSON.stringify(hov);
    expect(hov.tpOpacity, msg).toBe('1');
    expect(hov.iconsShown, msg).toBe('hidden');
    // Over the drawing: the drawing's box lies inside the button's, and the
    // glyph sits on the drawing's centre.
    expect(hov.tp.left, msg).toBeLessThanOrEqual(hov.icons.left);
    expect(hov.tp.right, msg).toBeGreaterThanOrEqual(hov.icons.right);
    expect(Math.abs(centerOf(hov.tp).x - centerOf(hov.icons).x), msg).toBeLessThanOrEqual(1);
    const glyph = await tp(page, BR.host).locator('.ui2-spk-tp-glyph').boundingBox();
    expect(Math.abs(glyph.y + glyph.height / 2 - centerOf(hov.icons).y), `${msg} ${JSON.stringify(glyph)}`).toBeLessThanOrEqual(0.6);
    // A 40 x 40 target that ends where the name's words start and stays in its row.
    expect(hov.tp.width, msg).toBeGreaterThanOrEqual(40);
    expect(hov.tp.height, msg).toBeGreaterThanOrEqual(40);
    expect(hov.tp.right, msg).toBeLessThanOrEqual(hov.text.left + 0.5);
    expect(hov.tp.left, msg).toBeGreaterThanOrEqual(hov.li.left + 4);
    expect(hov.tp.top, msg).toBeGreaterThanOrEqual(hov.li.top - 0.5);
    expect(hov.tp.bottom, msg).toBeLessThanOrEqual(hov.li.bottom + 0.5);
    // Showing it moves nothing: the name and the "+" stay where they were.
    expect(hov.text, msg).toEqual(rest.text);
    expect(hov.act, msg).toEqual(rest.act);
    expect(hov.li, msg).toEqual(rest.li);

    // Keyboard focus shows it the same way.
    await page.mouse.move(900, 400);
    await pick(page, LR.host).focus();
    await page.keyboard.press('ArrowDown');
    await expect(pick(page, BR.host)).toBeFocused();
    const foc = await geometry(row(page, BR.host));
    expect(foc.tpOpacity, JSON.stringify(foc)).toBe('1');
    expect(foc.iconsShown, JSON.stringify(foc)).toBe('hidden');
  });

  test('14. the selected row keeps its accent bar clear; a click on the drawing pauses that speaker only', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 9_000);
    await expect(pick(page, LR.host)).toHaveAttribute('aria-current', 'true');
    await row(page, LR.host).hover();
    const cur = await geometry(row(page, LR.host));
    const msg = JSON.stringify(cur);
    expect(cur.barRight, msg).not.toBeNull();
    expect(cur.tp.left, msg).toBeGreaterThanOrEqual(cur.barRight);
    // The pick stays reachable right of the button: a click on the name chooses.
    expect(cur.text.right - cur.tp.right, msg).toBeGreaterThan(20);
    // A click where the drawing is pauses the row's own speaker.
    const icons = await geometry(row(page, BR.host));
    await mock.resetCalls();
    await row(page, BR.host).hover();
    const c = centerOf(icons.icons);
    await page.mouse.click(c.x, c.y);
    await mock.expectCalled('Pause', { pred: onHost(BR.host), times: 1 });
    expect(await mock.count('Pause', onHost(LR.host))).toBe(0);
    await expect(pick(page, LR.host)).toHaveAttribute('aria-current', 'true');
    // Waiting, it stays in sight and the drawing stays away, pointer or not.
    await page.mouse.move(900, 400);
    await expect(tp(page, BR.host)).toHaveAttribute('aria-busy', 'true');
    const wait = await geometry(row(page, BR.host));
    expect(wait.tpOpacity, JSON.stringify(wait)).toBe('1');
    expect(wait.iconsShown, JSON.stringify(wait)).toBe('hidden');
    // The press repaints the row in place: the rows around it do not move.
    const tops = () => page.locator('#ui2SpkLists .ui2-spk-row').evaluateAll((els) => els.map((el) => el.getBoundingClientRect().top));
    const before = await tops();
    await runFor(page, 3_500);
    await expect(tp(page, BR.host)).toHaveAttribute('data-tp', 'play');
    expect(await tops()).toEqual(before);
    // The click left the keyboard on the button, which keeps it in sight;
    // with the focus and the pointer elsewhere the drawing is back.
    await expect(tp(page, BR.host)).toBeFocused();
    await page.evaluate(() => document.activeElement.blur());
    const done = await geometry(row(page, BR.host));
    expect(done.tpOpacity, JSON.stringify(done)).toBe('0');
    expect(done.iconsShown, JSON.stringify(done)).toBe('visible');
  });

  test('15. Tab goes name, Play/Pause, "+"; Right and Left walk the same row; the focus ring stays inside', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    const act = row(page, BR.host).locator('.ui2-spk-act');
    await pick(page, LR.host).focus();
    await page.keyboard.press('ArrowDown');
    await expect(pick(page, BR.host)).toBeFocused();
    await page.keyboard.press('Tab');
    await expect(tp(page, BR.host)).toBeFocused();
    await page.keyboard.press('Tab');
    await expect(act).toBeFocused();
    await page.keyboard.press('ArrowLeft');
    await expect(tp(page, BR.host)).toBeFocused();
    await page.keyboard.press('ArrowLeft');
    await expect(pick(page, BR.host)).toBeFocused();
    await page.keyboard.press('ArrowRight');
    await page.keyboard.press('ArrowRight');
    await expect(act).toBeFocused();
    // The ring is drawn inside the button: clear of the accent bar and the name.
    await page.keyboard.press('ArrowLeft');
    await expect(tp(page, BR.host)).toBeFocused();
    const ring = await tp(page, BR.host).evaluate((el) => {
      const s = getComputedStyle(el);
      return { offset: parseFloat(s.outlineOffset), width: parseFloat(s.outlineWidth), style: s.outlineStyle };
    });
    expect(ring.style, JSON.stringify(ring)).not.toBe('none');
    expect(ring.offset + ring.width, JSON.stringify(ring)).toBeLessThanOrEqual(0);
  });
});

test.describe('UI 2.0 sidebar: Play/Pause over the drawing, reduced motion', () => {
  test.use({ ui2: true, fakeClock: true, reducedMotion: 'reduce', scenario: { playing: { livingRoom: 'PLAY_STATE', bedroom: 'PLAY_STATE' } } });

  test('16. comes and goes at once, with nothing animated', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    await row(page, BR.host).hover();
    const look = await row(page, BR.host).evaluate((li) => ({
      anims: li.getAnimations({ subtree: true }).length,
      // The app's reduced-motion rule cuts every transition to a microsecond.
      tp: parseFloat(getComputedStyle(li.querySelector('.ui2-spk-tp')).transitionDuration) <= 0.001,
      icons: parseFloat(getComputedStyle(li.querySelector('.spk-icons')).transitionDuration) <= 0.001,
      iconsShown: getComputedStyle(li.querySelector('.spk-icons')).visibility,
    }));
    expect(look, JSON.stringify(look)).toEqual({ anims: 0, tp: true, icons: true, iconsShown: 'hidden' });
  });
});

test.describe('UI 2.0 sidebar: Play/Pause over the drawing, contrast theme', () => {
  test.use({ ui2: true, fakeClock: true, theme: 'contrast', scenario: { playing: { livingRoom: 'PLAY_STATE', bedroom: 'PLAY_STATE' } } });

  test('17. keeps its outline and still replaces the drawing', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    await row(page, BR.host).hover();
    const look = await row(page, BR.host).evaluate((li) => {
      const b = getComputedStyle(li.querySelector('.ui2-spk-tp'));
      return {
        contrast: document.documentElement.classList.contains('a11y-contrast'),
        border: b.borderTopColor,
        style: b.borderTopStyle,
        iconsShown: getComputedStyle(li.querySelector('.spk-icons')).visibility,
      };
    });
    const msg = JSON.stringify(look);
    expect(look.contrast, msg).toBe(true);
    expect(look.style, msg).toBe('solid');
    expect(look.border, msg).not.toMatch(/rgba\(0, 0, 0, 0\)|transparent/);
    expect(look.iconsShown, msg).toBe('hidden');
  });
});

test.describe('UI 2.0 sidebar: a group is paused through its master', () => {
  test.use({
    ui2: true,
    fakeClock: true,
    scenario: {
      playing: { livingRoom: 'PLAY_STATE', bedroom: 'PLAY_STATE' },
      zones: { livingRoom: LR_BR_GROUP, bedroom: LR_BR_GROUP },
    },
  });

  test('4. the master row pauses the group; the member row has no button of its own', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 9_000);
    await expect(tp(page, BR.host)).toHaveCount(0);
    await expect(tp(page, LR.host)).toHaveAttribute('aria-label', en('ui2.side.pauseGroup', { name: 'Living Room' }));
    await mock.resetCalls();
    await tp(page, LR.host).click();
    await mock.expectCalled('Pause', { pred: onHost(LR.host), times: 1 });
    expect(await mock.count('Pause', onHost(BR.host))).toBe(0);
  });
});

test.describe('UI 2.0 sidebar: a stereo pair row', () => {
  test.use({
    ui2: true,
    fakeClock: true,
    scenario: mergeScenario(speakersScenario(), { playing: { terraceLeft: 'PLAY_STATE', terraceRight: 'PLAY_STATE' } }),
  });

  test('5. the pair row pauses the pair through its master', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 9_000);
    const pairRow = row(page, TL.host);
    await expect(pairRow).toHaveClass(/\bis-pair\b/);
    await expect(pairRow.locator('.ui2-spk-tp')).toHaveAttribute('aria-label', en('ui2.side.pause', { name: en('ui2.side.pairName', { name: 'Terrace' }) }));
    // Both drawn halves lie under the one button, which ends where the name starts.
    await expect(pairRow.locator('.spk-icons .spk-ico')).toHaveCount(2);
    await pairRow.hover();
    const g = await geometry(pairRow);
    const msg = JSON.stringify(g);
    expect(g.iconsShown, msg).toBe('hidden');
    expect(g.tp.left, msg).toBeLessThanOrEqual(g.icons.left);
    expect(g.tp.right, msg).toBeGreaterThanOrEqual(g.icons.right);
    expect(g.tp.right, msg).toBeLessThanOrEqual(g.text.left + 0.5);
    expect(Math.abs(centerOf(g.tp).x - centerOf(g.icons).x), msg).toBeLessThanOrEqual(1);
    expect(g.tp.height, msg).toBeGreaterThanOrEqual(40);
    await mock.resetCalls();
    await pairRow.locator('.ui2-spk-tp').click();
    await mock.expectCalled('Pause', { pred: onHost(TL.host), times: 1 });
    expect(await mock.count('Pause', onHost(TR.host))).toBe(0);
    await expect(pick(page, LR.host)).toHaveAttribute('aria-current', 'true');
  });
});

test.describe('UI 2.0 sidebar: a refused Play/Pause', () => {
  test.use({
    ui2: true,
    fakeClock: true,
    scenario: {
      playing: { livingRoom: 'PLAY_STATE', bedroom: 'PLAY_STATE' },
      bindings: { Pause: { byHost: { [BR.host]: { error: 'speaker busy' } } } },
    },
  });

  test('6. says so in its own row, no toast and no dialog, and the button is back', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 9_000);
    await tp(page, BR.host).click();
    await mock.expectCalled('Pause', { pred: onHost(BR.host), times: 1 });
    const note = row(page, BR.host).locator('.ui2-spk-rownote');
    await expect(note).toHaveAttribute('role', 'alert');
    await expect(note).toHaveText(en('ui2.state.player.failPause', { name: 'Bedroom', err: 'speaker busy' }));
    await expect(page.locator('#toast')).not.toHaveClass(/\bshow\b/);
    await expect(page.locator('#errorModal')).toBeHidden();
    await expect(tp(page, BR.host)).not.toHaveAttribute('aria-busy', 'true');
    await expect(tp(page, BR.host)).toHaveAttribute('aria-label', en('ui2.side.pause', { name: 'Bedroom' }));
  });
});

test.describe('UI 2.0 sidebar: a speaker that never reports the change', () => {
  test.use({
    ui2: true,
    fakeClock: true,
    scenario: {
      playing: { livingRoom: 'PLAY_STATE', bedroom: 'PLAY_STATE' },
      // Pause answers fine, but the speaker keeps playing.
      bindings: { Pause: { byHost: { [BR.host]: { value: null } } } },
    },
  });

  test('8. warns in its row after the deadline and never says "paused"', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 9_000);
    await tp(page, BR.host).click();
    await mock.expectCalled('Pause', { pred: onHost(BR.host), times: 1 });
    // The forced reads and a regular round all find it playing: still waiting.
    await runFor(page, 10_000);
    await expect(tp(page, BR.host)).toHaveAttribute('aria-busy', 'true');
    await runFor(page, 6_000);
    const note = row(page, BR.host).locator('.ui2-spk-rownote');
    await expect(note).toHaveText(en('ui2.side.noConfirm', { name: 'Bedroom' }));
    await expect(page.locator('#ui2SpkLive')).toHaveText(en('ui2.side.noConfirm', { name: 'Bedroom' }));
    await expect(page.locator('#ui2SpkLive')).not.toHaveText(en('ui2.side.paused', { name: 'Bedroom' }));
    // The row shows what the speaker reports: it plays, so Pause is back.
    await expect(tp(page, BR.host)).not.toHaveAttribute('aria-busy', 'true');
    await expect(tp(page, BR.host)).toHaveAttribute('data-tp', 'pause');
    await expect(page.locator('#toast')).not.toHaveClass(/\bshow\b/);
  });

  test('9. a failed play-state read after Pause is no proof the speaker paused', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 9_000);
    // From now on the speaker does not answer its play-state read.
    await mock.set('Status', { byHost: { [BR.host]: { error: 'context deadline exceeded' } } });
    await tp(page, BR.host).click();
    await mock.expectCalled('Pause', { pred: onHost(BR.host), times: 1 });
    await runFor(page, 3_500);
    // The failed reads mark it not playing, yet the press is not confirmed.
    await expect(page.locator('#ui2SpkLive')).not.toHaveText(en('ui2.side.paused', { name: 'Bedroom' }));
    await runFor(page, 13_000);
    await expect(row(page, BR.host).locator('.ui2-spk-rownote')).toHaveText(en('ui2.side.noConfirm', { name: 'Bedroom' }));
    await expect(page.locator('#ui2SpkLive')).toHaveText(en('ui2.side.noConfirm', { name: 'Bedroom' }));
  });
});

test.describe('UI 2.0 sidebar: a paused group', () => {
  test.use({
    ui2: true,
    fakeClock: true,
    scenario: {
      playing: { livingRoom: 'PAUSE_STATE', bedroom: 'PAUSE_STATE' },
      zones: { livingRoom: LR_BR_GROUP, bedroom: LR_BR_GROUP },
    },
  });

  test('10. the master row offers Play for the group and resumes through the master only', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 9_000);
    await expect(tp(page, BR.host)).toHaveCount(0);
    await expect(tp(page, LR.host)).toHaveAttribute('data-tp', 'play');
    await expect(tp(page, LR.host)).toHaveAttribute('aria-label', en('ui2.side.playGroup', { name: 'Living Room' }));
    await mock.resetCalls();
    await tp(page, LR.host).click();
    await mock.expectCalled('Resume', { pred: onHost(LR.host), times: 1 });
    expect(await mock.count('Resume', onHost(BR.host))).toBe(0);
    expect(await mock.count('Pause')).toBe(0);
    await runFor(page, 3_500);
    await expect(tp(page, LR.host)).toHaveAttribute('data-tp', 'pause');
    await expect(page.locator('#ui2SpkLive')).toHaveText(en('ui2.side.resumed', { name: 'Living Room' }));
  });
});

test.describe('UI 2.0 sidebar: a slow Resume', () => {
  test.use({
    ui2: true,
    fakeClock: true,
    scenario: {
      playing: { livingRoom: 'PLAY_STATE', bedroom: 'PAUSE_STATE' },
      // A paused music file: the agent watches, then restarts at the paused
      // position, and answers after 14.5 s (resumeCallTimeout is 15 s).
      bindings: { Resume: { byHost: { [BR.host]: { delayMs: 14_500 } } } },
    },
  });

  test('11. waits for the answer past 15 s and then confirms, without a warning', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 9_000);
    await expect(tp(page, BR.host)).toHaveAttribute('data-tp', 'play');
    await tp(page, BR.host).click();
    await mock.expectCalled('Resume', { pred: onHost(BR.host), times: 1 });
    await runFor(page, 15_200);
    // The binding has answered at 14.5 s; the row still waits for the report.
    await expect(row(page, BR.host).locator('.ui2-spk-rownote')).toHaveCount(0);
    await runFor(page, 3_500);
    await expect(tp(page, BR.host)).toHaveAttribute('data-tp', 'pause');
    await expect(tp(page, BR.host)).not.toHaveAttribute('aria-busy', 'true');
    await expect(page.locator('#ui2SpkLive')).toHaveText(en('ui2.side.resumed', { name: 'Bedroom' }));
    await expect(row(page, BR.host).locator('.ui2-spk-rownote')).toHaveCount(0);
  });
});

test.describe('UI 2.0 sidebar: a Resume refused after 15 s', () => {
  test.use({
    ui2: true,
    fakeClock: true,
    scenario: {
      playing: { livingRoom: 'PLAY_STATE', bedroom: 'PAUSE_STATE' },
      bindings: { Resume: { byHost: { [BR.host]: { error: 'context deadline exceeded', delayMs: 15_500 } } } },
    },
  });

  test('12. the late refusal is still said in the row', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 9_000);
    await tp(page, BR.host).click();
    await mock.expectCalled('Resume', { pred: onHost(BR.host), times: 1 });
    await runFor(page, 15_200);
    // Not answered yet: no "has not confirmed it yet" in its place.
    await expect(tp(page, BR.host)).toHaveAttribute('aria-busy', 'true');
    await expect(row(page, BR.host).locator('.ui2-spk-rownote')).toHaveCount(0);
    await runFor(page, 1_000);
    const note = row(page, BR.host).locator('.ui2-spk-rownote');
    await expect(note).toHaveAttribute('role', 'alert');
    await expect(note).toHaveText(en('ui2.state.player.failResume', { name: 'Bedroom', err: 'context deadline exceeded' }));
    await expect(tp(page, BR.host)).toHaveAttribute('data-tp', 'play');
    await expect(page.locator('#toast')).not.toHaveClass(/\bshow\b/);
  });
});

// Discussion #2433: a speaker in standby gets Play in the same slot, and it is
// the player's own Play there: the power button's "on" (SetBoxPower), which
// wakes the speaker and brings back what it played last.
test.describe('UI 2.0 sidebar: Play on a speaker in standby', () => {
  test.use({ ui2: true, fakeClock: true, scenario: { playing: { livingRoom: 'PLAY_STATE', bedroom: 'STANDBY' } } });

  test('18. switches it on like the player\'s Play, keeps the speaker you control, and turns into Pause once it plays', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 9_000);
    await expect(tp(page, BR.host)).toHaveCount(1);
    await expect(tp(page, BR.host)).toHaveAttribute('data-tp', 'play');
    await expect(tp(page, BR.host)).toHaveAttribute('data-wake', '1');
    await expect(tp(page, BR.host)).toHaveAttribute('aria-label', en('ui2.side.wake', { name: 'Bedroom' }));
    await expect(pick(page, LR.host)).toHaveAttribute('aria-current', 'true');
    await mock.resetCalls();
    await tp(page, BR.host).click();
    await mock.expectCalled('SetBoxPower', { pred: (c) => c.args[0] === BR.host && c.args[2] === true, times: 1 });
    expect(await mock.count('Resume')).toBe(0);
    expect(await mock.count('SetBoxPower', onHost(LR.host))).toBe(0);
    await expect(tp(page, BR.host)).toHaveAttribute('aria-label', en('ui2.side.waking', { name: 'Bedroom' }));
    // Never a pick: the speaker you control stays.
    await expect(pick(page, LR.host)).toHaveAttribute('aria-current', 'true');
    await runFor(page, 3_500);
    await expect(tp(page, BR.host)).toHaveAttribute('data-tp', 'pause');
    await expect(tp(page, BR.host)).not.toHaveAttribute('data-wake', '1');
    await expect(page.locator('#ui2SpkLive')).toHaveText(en('ui2.side.resumed', { name: 'Bedroom' }));
    await expect(pick(page, LR.host)).toHaveAttribute('aria-current', 'true');
  });
});

test.describe('classic layout', () => {
  test.use({ ui2: false, scenario: { playing: { livingRoom: 'PLAY_STATE', bedroom: 'PLAY_STATE' } } });

  test('7. has no per-row Play/Pause', async ({ app }) => {
    const { page } = app;
    await expect(page.locator('#pauseBtn')).toBeVisible();
    await expect(page.locator('.ui2-spk-tp')).toHaveCount(0);
  });
});
