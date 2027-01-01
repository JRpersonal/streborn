import { afterEach, beforeEach, describe, it, expect, vi } from 'vitest';
import { BURST_MS, LIMIT_MS, SAME_SPOT_PX, SETTLE_MS, guardPresses, sameBurst } from './press.js';

const LAST = { at: 1000, hand: 1000, x: 500, y: 600, place: '', key: false, meaning: 'check', changedAt: 1005 };
// gap: how long after the press, on both clocks.
const click = (gap = 120, o = {}) => ({ at: 1000 + gap, hand: 1000 + gap, x: 502, y: 601, place: '', key: false, meaning: 'install', count: 1, ...o });

describe('sameBurst', () => {
  it('drops the second click of the press that changed the screen', () => {
    for (const gap of [0, 120, 300, 600, 700, 900]) expect(sameBurst(LAST, click(gap)), gap).toBe(true);
  });
  it('lets a deliberate click through: later, or at another spot', () => {
    expect(sameBurst(LAST, click(SETTLE_MS + 5))).toBe(false);
    expect(sameBurst(LAST, click(120, { x: 500 - SAME_SPOT_PX - 1, y: 600 }))).toBe(false);
  });
  it('takes one end of the footer for one place, however wide its button is', () => {
    const last = { ...LAST, place: 'foot-right' };
    for (const off of [60, 90, 200]) expect(sameBurst(last, click(120, { x: 500 + off, place: 'foot-right' })), off).toBe(true);
    expect(sameBurst(last, click(120, { x: 100, place: 'foot-left' }))).toBe(false);
  });
  it('leaves clicks alone while the buttons mean the same', () => {
    expect(sameBurst(LAST, click(120, { meaning: 'check' }))).toBe(false);
    expect(sameBurst(null, click())).toBe(false);
  });
  it('drops a counted burst a little longer, and no longer than that', () => {
    expect(sameBurst(LAST, click(SETTLE_MS + 200, { count: 3 }))).toBe(true);
    expect(sameBurst(LAST, click(BURST_MS + 10, { count: 4 }))).toBe(false);
  });
  it('counts from the change when the answer came later than the press', () => {
    const late = { ...LAST, changedAt: 4000 };
    expect(sameBurst(late, click(3100))).toBe(true);
    expect(sameBurst(late, click(3000 + SETTLE_MS))).toBe(false);
  });
  it('has no spot to compare for the keyboard', () => {
    expect(sameBurst(LAST, click(120, { key: true, x: 0, y: 0, count: 0 }))).toBe(true);
  });
  it('knows a click that only waited behind a slow redraw', () => {
    expect(sameBurst(LAST, click(0, { at: 1120, hand: 2400 }))).toBe(true);
    expect(sameBurst(LAST, click(0, { at: 1120, hand: 1005 + LIMIT_MS }))).toBe(false);
  });
  it('goes by the handling time when one event time is off', () => {
    for (const at of [-5e9, 0, 5e9, NaN]) {
      expect(sameBurst(LAST, click(300, { at })), at).toBe(true);
      expect(sameBurst(LAST, click(SETTLE_MS + 5, { at })), at).toBe(false);
    }
  });
});

// The listeners, on stand-ins for the wizard and the dialog.
describe('guardPresses', () => {
  let t; let on; let area; let meaning; let active; let changed; let got;
  beforeEach(() => {
    vi.useFakeTimers();
    t = 10000; on = {}; got = []; meaning = 'check'; active = true;
    vi.spyOn(performance, 'now').mockImplementation(() => t);
    area = { dataset: {}, addEventListener: (type, fn) => { on[type] = fn; } };
    changed = guardPresses([area], { meaning: () => meaning, active: () => active });
  });
  afterEach(() => { vi.restoreAllMocks(); vi.useRealTimers(); });

  // press clicks at handling time t, with the event clock offset by skew.
  const press = ({ skew = 0, count = 1 } = {}) => {
    let dropped = false;
    const e = { isTrusted: true, detail: count, clientX: 500, clientY: 600, timeStamp: t + skew, target: {}, preventDefault() {}, stopImmediatePropagation() { dropped = true; } };
    on.pointerdown(e);
    on.click(e);
    if (dropped) return false;
    got.push(meaning);
    if (meaning === 'check') { meaning = 'install'; changed(); }
    return true;
  };

  it('works with an event clock that runs behind or ahead', () => {
    for (const skew of [-3600e3, -3e3, 3e3, 3600e3]) {
      got = []; meaning = 'check'; changed(); t += 60000;
      press({ skew });
      t += 300;
      expect(press({ skew }), `${skew} double`).toBe(false);
      t += 1000;
      expect(press({ skew }), `${skew} later`).toBe(true);
      expect(got).toEqual(['check', 'install']);
    }
  });
  it('lets steady presses through: a dropped one does not start the wait anew', () => {
    press();
    t += 800;
    expect(press()).toBe(false);
    t += 800;
    expect(press()).toBe(true);
  });
  it('drops a counted burst as a whole', () => {
    press();
    for (let count = 2; count <= 5; count++) { t += 300; expect(press({ count }), count).toBe(false); }
    t += 400;
    expect(press({ count: 6 })).toBe(true);
  });
  it('stays out of the dialog while another page is open', () => {
    press();
    t += 100;
    active = false;
    expect(press()).toBe(true);
    active = true;
    t += 100;
    expect(press()).toBe(true);
  });
});
