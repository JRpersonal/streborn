import { describe, it, expect } from 'vitest';
import { SAME_SPOT_PX, SETTLE_MS, sameBurst } from './press.js';

const LAST = { at: 1000, x: 500, y: 600, key: false, meaning: 'check', changedAt: 1005 };
const click = (o = {}) => ({ at: 1120, x: 502, y: 601, key: false, meaning: 'install', count: 1, ...o });

describe('sameBurst', () => {
  it('drops the further clicks of the press that changed the screen', () => {
    for (const gap of [0, 120, 300, 600, 700, 900]) expect(sameBurst(LAST, click({ at: 1000 + gap })), gap).toBe(true);
  });
  it('lets a deliberate click through: later, or at another spot', () => {
    expect(sameBurst(LAST, click({ at: 1005 + SETTLE_MS }))).toBe(false);
    expect(sameBurst(LAST, click({ x: 500 - SAME_SPOT_PX - 1, y: 600 }))).toBe(false);
  });
  it('leaves clicks alone while the buttons mean the same', () => {
    expect(sameBurst(LAST, click({ meaning: 'check' }))).toBe(false);
    expect(sameBurst(null, click())).toBe(false);
  });
  it('drops what the system counts to the same double-click, however slow', () => {
    expect(sameBurst(LAST, click({ at: 1000 + SETTLE_MS * 2, count: 2 }))).toBe(true);
  });
  it('counts from the change when the answer came later than the press', () => {
    const late = { ...LAST, changedAt: 4000 };
    expect(sameBurst(late, click({ at: 4100 }))).toBe(true);
    expect(sameBurst(late, click({ at: 4000 + SETTLE_MS }))).toBe(false);
  });
  it('has no spot to compare for the keyboard', () => {
    expect(sameBurst(LAST, click({ key: true, x: 0, y: 0, count: 0 }))).toBe(true);
  });
});
