import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { STEP_FRESH_MS, STEP_PILE_UP, STEP_READ_MS, createStepper, markStepsBusy, stepNeedsFreshRead } from './volumestep.js';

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
  beforeEach(() => { vi.useFakeTimers(); });
  afterEach(() => { vi.useRealTimers(); });

  // A level of 30 on screen, 20 on the speaker; the read answers when told to.
  const setup = () => {
    const s = { shown: 30, stale: true, who: 'a', sent: 0, answer: null, fail: null, busy: [] };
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
      touched: () => s.sent,
      ready: () => !s.stale,
      move: (who, by) => { s.shown += by; moves.push(by); },
      busy: (on) => s.busy.push(on),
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
    expect(s.busy).toEqual([]);
  });

  it('reads an old level first, says so, and steps from what it read', async () => {
    const { s, step } = setup();
    const press = step(-1);
    expect(s.shown).toBe(30);
    expect(s.busy).toEqual([true]);
    s.answer();
    await press;
    expect(s.shown).toBe(19);
    expect(s.busy).toEqual([true, false]);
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

  it('turns up by a few steps at most for the presses that waited, and down by all of them', async () => {
    for (const [by, moved] of [[1, STEP_PILE_UP], [-1, -8]]) {
      const { s, moves, step } = setup();
      const press = step(by);
      for (let i = 0; i < 7; i++) step(by);
      s.answer();
      await press;
      expect(moves).toEqual([moved]);
    }
  });

  it('waits a second for the level and drops the presses then, also when it comes later', async () => {
    const { s, moves, step } = setup();
    const press = step(1);
    step(1);
    await vi.advanceTimersByTimeAsync(STEP_READ_MS + 60);
    await press;
    expect(s.busy).toEqual([true, false]);
    s.answer();
    await vi.advanceTimersByTimeAsync(12_000);
    expect(moves).toEqual([]);
    // What came late is good for the next press.
    await step(1);
    expect(moves).toEqual([1]);
    expect(s.shown).toBe(21);
  });

  it('drops the presses when something else is on screen after the read', async () => {
    const { s, moves, step } = setup();
    const press = step(1);
    s.who = 'b';
    s.answer();
    await press;
    expect(moves).toEqual([]);
  });

  it('drops them for good when something else was on screen meanwhile', async () => {
    const { s, moves, step } = setup();
    const press = step(1);
    s.who = 'b';
    await vi.advanceTimersByTimeAsync(100);
    s.who = 'a';
    s.answer();
    await press;
    expect(moves).toEqual([]);
  });

  it('keeps a press on the next speaker apart from those waiting for the one before', async () => {
    const { s, read, moves, step } = setup();
    const first = step(1);
    step(1);
    const answerA = s.answer;
    s.who = 'b';
    const second = step(-1);
    expect(read).toHaveBeenCalledTimes(2);
    answerA();
    await first;
    s.answer();
    await second;
    expect(moves).toEqual([-1]);
  });

  it('drops the presses when another slider moved the speaker during the read', async () => {
    const { s, moves, step } = setup();
    const press = step(1);
    s.sent++;
    s.answer();
    await press;
    expect(moves).toEqual([]);
  });

  it('sends nothing when the read fails, and reads again next time', async () => {
    const { s, read, moves, step } = setup();
    const press = step(1);
    s.fail();
    await press;
    expect(moves).toEqual([]);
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

describe('markStepsBusy', () => {
  it('marks the buttons that are there, and takes the mark off again', () => {
    const attrs = new Map();
    const el = { setAttribute: (k, v) => attrs.set(k, v), removeAttribute: (k) => attrs.delete(k) };
    markStepsBusy([el, null], true);
    expect([...attrs]).toEqual([['aria-busy', 'true']]);
    markStepsBusy([el, null], false);
    expect(attrs.size).toBe(0);
  });
});
