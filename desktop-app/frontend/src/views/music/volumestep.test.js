import { describe, expect, it, vi } from 'vitest';
import { STEP_FRESH_MS, createStepper, stepNeedsFreshRead } from './volumestep.js';

describe('stepNeedsFreshRead', () => {
  it('reads first when the slider was never synced', () => {
    expect(stepNeedsFreshRead(10_000, 0)).toBe(true);
  });
  it('steps at once right after a read or an own write', () => {
    expect(stepNeedsFreshRead(10_000, 10_000 - STEP_FRESH_MS + 1)).toBe(false);
  });
  it('reads first once the number is older than the window (#2181)', () => {
    expect(stepNeedsFreshRead(20_000, 20_000 - STEP_FRESH_MS - 1)).toBe(true);
  });
});

describe('createStepper', () => {
  // A level of 30 on screen, 20 on the speaker; the read answers when told to.
  const setup = () => {
    const s = { shown: 30, stale: true, who: 'a', answer: null, fail: null };
    const read = vi.fn(() => new Promise((resolve, reject) => {
      s.answer = () => { s.shown = 20; s.stale = false; resolve(); };
      s.fail = () => reject(new Error('timeout'));
    }));
    const moves = [];
    const step = createStepper({
      target: () => s.who,
      needsRead: () => s.stale,
      read,
      same: (who) => who === s.who,
      move: (who, by) => { s.shown += by; moves.push(by); },
    });
    return { s, read, moves, step };
  };

  it('moves at once from a fresh level, one step per press', async () => {
    const { s, read, moves, step } = setup();
    s.stale = false;
    await step(1);
    await step(1);
    await step(-1);
    expect(read).not.toHaveBeenCalled();
    expect(moves).toEqual([1, 1, -1]);
  });

  it('reads an old level first and steps from what it read', async () => {
    const { s, step } = setup();
    const press = step(-1);
    expect(s.shown).toBe(30);
    s.answer();
    await press;
    expect(s.shown).toBe(19);
  });

  it('adds up the presses that come during the read, with one read', async () => {
    const { s, read, moves, step } = setup();
    const press = step(1);
    step(1);
    step(1);
    step(-1);
    s.answer();
    await press;
    expect(read).toHaveBeenCalledTimes(1);
    expect(moves).toEqual([2]);
    expect(s.shown).toBe(22);
  });

  it('drops the presses when something else is on screen after the read', async () => {
    const { s, moves, step } = setup();
    const press = step(1);
    s.who = 'b';
    s.answer();
    await press;
    expect(moves).toEqual([]);
  });

  it('steps from the last known level when the read fails, and reads again next time', async () => {
    const { s, read, step } = setup();
    const press = step(1);
    s.fail();
    await press;
    expect(s.shown).toBe(31);
    const again = step(1);
    expect(read).toHaveBeenCalledTimes(2);
    s.answer();
    await again;
    expect(s.shown).toBe(21);
  });

  it('does nothing without a speaker', async () => {
    const { s, read, moves, step } = setup();
    s.who = null;
    await step(1);
    expect(read).not.toHaveBeenCalled();
    expect(moves).toEqual([]);
  });
});
