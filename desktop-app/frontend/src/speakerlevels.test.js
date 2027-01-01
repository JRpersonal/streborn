// What a press or a slider sends, against speakers that answer late, not at all
// or with another level than the one on screen.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { makePerHostThrottle } from './pairVolume.js';
import { STEP_FRESH_MS, STEP_PILE_UP, STEP_READ_MS, createSpeakerLevels } from './speakerlevels.js';

beforeEach(() => { vi.useFakeTimers({ now: 1_000_000 }); vi.spyOn(console, 'warn').mockImplementation(() => {}); });
afterEach(() => { vi.useRealTimers(); vi.restoreAllMocks(); });

const run = (ms) => vi.advanceTimersByTimeAsync(ms);
const A = { host: 'a', port: 1 };
const B = { host: 'b', port: 1 };

// at: the speakers' levels; readMs, readFails, writeMs, writeFails per host.
function world(at) {
  const w = { at: { ...at }, readMs: {}, readFails: {}, writeMs: {}, writeFails: {}, sent: [], reads: [], said: [], told: [], here: true };
  const late = (ms) => new Promise((r) => { if (ms) setTimeout(r, ms); else r(); });
  const throttle = makePerHostThrottle(async (host, port, v) => {
    w.sent.push(`${host}${v}`);
    const fails = w.writeFails[host];
    await late(w.writeMs[host]);
    if (fails) throw new Error('timeout');
    w.at[host] = v;
  }, (...args) => w.levels.heard(...args));
  w.levels = createSpeakerLevels({
    read: async (host) => {
      w.reads.push(host);
      const fails = w.readFails[host];
      await late(w.readMs[host]);
      if (fails) throw new Error('timeout');
      return { value: w.at[host] };
    },
    write: throttle,
  });
  w.levels.onSay((h) => w.said.push(h));
  w.levels.onChange((h, cause) => w.told.push(`${h} ${cause} ${w.levels.level(h)}`));
  w.step = (box, by, opts) => w.levels.shift(box, by, { still: () => w.here, ...opts });
  w.group = (by, opts) => [A, B].forEach((b) => w.step(b, by, { group: true, ...opts }));
  w.know = async (...boxes) => { boxes.forEach((b) => w.levels.read(b)); await run(1); w.reads.length = 0; };
  return w;
}

describe('a step from a level just read', () => {
  it('goes out at once, one per press', async () => {
    const w = world({ a: 20 });
    await w.know(A);
    w.step(A, 1);
    w.step(A, 1);
    await run(10);
    expect(w.at.a).toBe(22);
    expect(w.reads).toEqual([]);
  });

  it('reads first once the level is older than the window (#2181)', async () => {
    const w = world({ a: 40 });
    await w.know(A);
    w.at.a = 5;
    await run(STEP_FRESH_MS + 1);
    w.step(A, -1);
    expect(w.sent).toEqual([]);
    expect(w.levels.waits('a')).toBe(true);
    await run(10);
    expect(w.sent).toEqual(['a4']);
    expect(w.levels.waits('a')).toBe(false);
  });

  it('steps from a level still on its way, not from the one the speaker has yet to leave (#2929)', async () => {
    const w = world({ a: 60 });
    w.writeMs.a = 5000;
    w.levels.set(A, 20);
    await run(4000);
    w.step(A, -1);
    await run(10_000);
    expect(w.sent).toEqual(['a20', 'a19']);
    // Asked once the 20 had arrived, not before.
    expect(w.reads).toEqual(['a']);
  });

  it('starts from a level any other slider sent', async () => {
    const w = world({ a: 40 });
    await w.know(A);
    w.levels.set(A, 25);
    await run(300);
    w.step(A, -1);
    await run(10);
    expect(w.sent).toEqual(['a25', 'a24']);
  });
});

describe('down never makes a speaker louder', () => {
  // By hand, any time before the press and however fresh the level known is.
  for (const ago of [0, 10, 500, 2_900, 10_000]) {
    it(`turned down by hand ${ago} ms before the press`, async () => {
      const w = world({ a: 40, b: 30 });
      await w.know(A, B);
      w.levels.set(A, 41);
      await run(1_500);
      Object.assign(w.at, { a: 5, b: 3 });
      await run(ago);
      w.step(A, -1);
      w.step(B, -1, { group: true });
      await run(10);
      expect(w.at).toEqual({ a: 4, b: 2 });
      expect(w.sent).toEqual(['a41', 'a4', 'b2']);
    });
  }

  it('turned down by hand in the middle of a series', async () => {
    const w = world({ a: 40 });
    w.readMs.a = 30;
    w.writeMs.a = 30;
    for (let i = 0; i < 12; i++) {
      if (i === 6) w.at.a = 5;
      w.step(A, -1);
      await run(100);
    }
    // 40 to 34, then from 5 on, every press counted.
    expect(w.sent).toEqual(['a39', 'a38', 'a37', 'a36', 'a35', 'a34', 'a4', 'a3', 'a2', 'a1', 'a0']);
  });

  it('an answer asked for before the press does not count', async () => {
    const w = world({ a: 40 });
    const first = new Promise((r) => { w.answer = r; });
    let n = 0;
    const slow = createSpeakerLevels({
      read: () => (++n === 1 ? first : Promise.resolve({ value: w.at.a })),
      write: makePerHostThrottle(async (_h, _p, v) => { w.sent.push(v); w.at.a = v; }),
    });
    slow.read(A);
    w.at.a = 5;
    slow.shift(A, -1, { still: () => true });
    w.answer({ value: 40 });
    await run(10);
    expect(w.sent).toEqual([4]);
  });

  it('a speaker that still reports the level from before is not turned back up', async () => {
    const w = world({ a: 60 });
    const levels = createSpeakerLevels({
      read: async () => ({ value: 45 }),
      write: makePerHostThrottle(async (_h, _p, v) => { w.sent.push(v); }, (...args) => levels.heard(...args)),
    });
    levels.set(A, 20);
    await run(50);
    levels.shift(A, -1, { still: () => true });
    await run(10);
    expect(w.sent).toEqual([20, 19]);
  });

  it('down joins a press on + that waits for an earlier answer: asked again', async () => {
    const w = world({ a: 40 });
    const levels = createSpeakerLevels({
      read: async () => { const v = w.at.a; await new Promise((r) => { setTimeout(r, 300); }); return { value: v }; },
      write: makePerHostThrottle(async (_h, _p, v) => { w.sent.push(v); }, (...args) => levels.heard(...args)),
    });
    levels.shift(A, 1, { still: () => true });
    await run(100);
    w.at.a = 5;
    levels.shift(A, -2, { still: () => true });
    await run(1_000);
    expect(w.sent).toEqual([4]);
  });

  // An answer from before a level was sent, or while it was on its way, says
  // where the speaker was, not where it is.
  for (const [name, writeMs, first] of [['still on its way', 5_000, 'write'], ['sent and taken meanwhile', 0, 'read']]) {
    it(`an answer does not replace a level ${name}`, async () => {
      const w = world({ a: 60 });
      const levels = createSpeakerLevels({
        read: async () => { await new Promise((r) => { setTimeout(r, 100); }); return { value: 60 }; },
        write: makePerHostThrottle(async () => { await new Promise((r) => { setTimeout(r, writeMs); }); }, (...args) => levels.heard(...args)),
      });
      if (first === 'write') levels.set(A, 20);
      levels.read(A);
      if (first === 'read') levels.set(A, 20);
      await run(300);
      expect(levels.level('a')).toBe(20);
      await run(10_000);
      expect(w.sent).toEqual([]);
    });
  }

  it('down and up together, down for the most part, count as down', async () => {
    const w = world({ a: 40 });
    await w.know(A);
    w.at.a = 5;
    w.step(A, -3, { drag: true, group: true });
    w.step(A, 2, { drag: true, group: true });
    await run(10);
    expect(w.sent).toEqual(['a4']);
  });

  it('presses made during the read go out together, with one read', async () => {
    const w = world({ a: 40 });
    await w.know(A);
    w.readMs.a = 60;
    for (let i = 0; i < 4; i++) w.step(A, -1);
    await run(100);
    expect(w.sent).toEqual(['a36']);
    expect(w.reads).toEqual(['a']);
  });

  it('a slider that says a level outright: a key or the wheel down is a press, the pointer is not', async () => {
    const w = world({ a: 40, b: 40 });
    await w.know(A, B);
    Object.assign(w.at, { a: 5, b: 5 });
    w.levels.slide(A, 40, 39, { pointer: false, still: () => true });
    w.levels.slide(B, 40, 39, { pointer: true, still: () => true });
    await run(10);
    expect(w.at).toEqual({ a: 4, b: 39 });
    w.levels.slide(A, 4, 5, { pointer: false, still: () => true });
    await run(10);
    expect(w.at.a).toBe(5);
    w.levels.slide(A, 5, 0, { pointer: false, still: () => true });
    await run(10);
    expect(w.at.a).toBe(0);
  });
});

// Random presses, drags, changes by hand, slow and silent speakers. A level that
// goes out without a move up since the one before must not be above where the
// speaker is, as far as its last answer after the press could say.
describe('down never makes a speaker louder, at random', () => {
  for (const seed of [1, 2, 3, 4, 5, 6, 7, 8]) {
    it(`seed ${seed}`, async () => {
      let x = seed * 7919;
      const r = () => { x = (x * 48271) % 2147483647; return x / 2147483647; };
      const pick = (list) => list[Math.floor(r() * list.length)];
      const at = { a: 40, b: 30, c: 20 };
      const net = { a: {}, b: {}, c: {} };
      const ups = { a: 0, b: 0, c: 0 };
      const answered = { a: 100, b: 100, c: 100 };
      const way = { a: null, b: null, c: null };
      const bad = [];
      let down = 0;
      const wait = (ms) => new Promise((done) => { setTimeout(done, ms || 0); });
      const read = async (h) => {
        const { readMs, early, silent } = net[h];
        const before = at[h];
        await wait(readMs);
        if (silent) throw new Error('timeout');
        // The speaker may have been asked at any time of the way.
        answered[h] = early ? before : at[h];
        return { value: answered[h] };
      };
      const throttle = makePerHostThrottle(async (h, _p, v) => {
        way[h] = v;
        const { writeMs, refuses } = net[h];
        await wait(writeMs);
        way[h] = null;
        if (refuses) throw new Error('timeout');
        at[h] = v;
        answered[h] = v;
      }, (...args) => levels.heard(...args));
      const write = Object.assign((h, p, v) => {
        if (!ups[h]) {
          down++;
          // By hand while the answer or a level is on its way: nobody can know.
          if (v > Math.max(at[h], answered[h], way[h] ?? 0)) bad.push(`${h} ${at[h]} to ${v}`);
        }
        ups[h] = 0;
        throttle(h, p, v);
      }, throttle);
      const levels = createSpeakerLevels({ read, write });
      const boxes = ['a', 'b', 'c'].map((host) => ({ host, port: 8888 }));
      const move = (b, d, opts) => {
        if (d > 0) ups[b.host]++;
        levels.shift(b, d, { still: () => true, ...opts });
      };
      for (let i = 0; i < 400; i++) {
        const b = pick(boxes);
        const what = r();
        if (what < 0.2) {
          at[b.host] = Math.floor(r() * (r() < 0.7 ? 10 : 70));
          answered[b.host] = Math.min(answered[b.host], at[b.host]);
        } else if (what < 0.25) {
          net[b.host] = { readMs: pick([0, 30, 300, 2500]), early: r() < 0.5, silent: r() < 0.1, writeMs: pick([0, 30, 600]), refuses: r() < 0.1 };
        } else if (what < 0.35) {
          const drag = { drag: true, group: true };
          for (let k = 0; k < 4; k++) { const d = pick([-3, -1, 2]); boxes.forEach((o) => move(o, d, drag)); await run(pick([0, 40])); }
          levels.release();
        } else {
          const d = r() < 0.3 ? 1 : -1;
          const list = r() < 0.5 ? boxes : [b];
          for (let k = pick([1, 1, 4]); k > 0; k--) { list.forEach((o) => move(o, d, { group: list === boxes })); await run(pick([20, 120])); }
        }
        await run(pick([0, 50, 1000, 4000]));
      }
      expect(bad).toEqual([]);
      expect(down).toBeGreaterThan(100);
    });
  }
});

describe('presses while the level is read', () => {
  it('down waits as long as it takes, and all of them count', async () => {
    const w = world({ a: 40 });
    w.readMs.a = 9000;
    for (let i = 0; i < 6; i++) { w.step(A, -1); await run(300); }
    await run(9000);
    expect(w.sent).toEqual(['a34']);
    expect(w.reads).toEqual(['a']);
    expect(w.said).toEqual([]);
  });

  it('up waits a second, and says when the speaker took longer', async () => {
    const w = world({ a: 40 });
    w.readMs.a = 1500;
    w.step(A, 1);
    await run(STEP_READ_MS + 60);
    expect(w.said).toEqual(['a']);
    await run(1000);
    expect(w.sent).toEqual([]);
    // What came late is good for the next press.
    w.step(A, 1);
    await run(10);
    expect(w.sent).toEqual(['a41']);
  });

  it('up turns it up by a few steps at most', async () => {
    const w = world({ a: 40 });
    w.readMs.a = 900;
    for (let i = 0; i < 9; i++) w.step(A, 1);
    await run(1000);
    expect(w.sent).toEqual([`a${40 + STEP_PILE_UP}`]);
  });

  it('are dropped for good when another speaker was on screen meanwhile', async () => {
    for (const by of [1, -1]) {
      const w = world({ a: 40 });
      w.readMs.a = 800;
      w.step(A, by);
      w.here = false;
      await run(100);
      w.here = true;
      await run(2000);
      expect(w.sent).toEqual([]);
    }
  });

  it('give way to a level set outright', async () => {
    const w = world({ a: 40 });
    w.readMs.a = 800;
    w.step(A, -1);
    await run(100);
    w.levels.set(A, 10);
    await run(3000);
    expect(w.sent).toEqual(['a10']);
    expect(w.levels.level('a')).toBe(10);
  });

  it('a read that fails moves nothing and is said, also for down', async () => {
    const w = world({ a: 40 });
    await w.know(A);
    await run(STEP_FRESH_MS + 1);
    w.readFails.a = true;
    w.step(A, -1);
    await run(10);
    expect(w.sent).toEqual([]);
    expect(w.said).toEqual(['a']);
    expect(w.levels.level('a')).toBe(null);
    expect(w.levels.waits('a')).toBe(false);
  });

  it('a read asked long before the press is asked again', async () => {
    const w = world({ a: 45 });
    w.readMs.a = 6000;
    w.levels.read(A);
    await run(4000);
    // Turned down by hand; the answer on its way still says 45.
    w.at.a = 5;
    w.step(A, -1);
    w.readMs.a = 100;
    await run(4000);
    expect(w.reads).toEqual(['a', 'a']);
    expect(w.sent).toEqual(['a4']);
  });

  it('an answer that took long is no level to step from later', async () => {
    const w = world({ a: 45 });
    w.readMs.a = 6000;
    w.levels.read(A);
    await run(6500);
    expect(w.levels.level('a')).toBe(45);
    expect(w.levels.isFresh('a')).toBe(false);
  });

  it('a read asked before the last level was sent does not count', async () => {
    const w = world({ a: 45 });
    w.readMs.a = 2500;
    w.levels.read(A);
    await run(500);
    w.at.a = 45;
    w.levels.set(A, 10);
    await run(5000);
    expect(w.levels.level('a')).toBe(10);
    // Joined by a press, it is asked again.
    w.readMs.a = 5000;
    w.levels.read(A);
    w.levels.set(A, 12);
    await run(4000);
    w.at.a = 30;
    w.readMs.a = 100;
    w.step(A, -1);
    await run(2000);
    expect(w.sent.at(-1)).toBe('a29');
  });
});

describe('a speaker that does not take a level', () => {
  it('refused: the next press reads where it is', async () => {
    const w = world({ a: 10 });
    await w.know(A);
    w.writeFails.a = true;
    for (let i = 0; i < 20; i++) { w.step(A, 1); await run(500); }
    w.writeFails.a = false;
    w.step(A, 1);
    await run(500);
    expect(w.at.a).toBe(11);
    expect(w.said.length).toBeGreaterThan(0);
  });

  it('refused: the level is read again, so the slider goes back', async () => {
    const w = world({ a: 10 });
    await w.know(A);
    w.writeFails.a = true;
    w.levels.set(A, 30);
    await run(200);
    expect(w.levels.level('a')).toBe(10);
  });

  it('refused while a read was out: it is asked once more', async () => {
    const w = world({ a: 10 });
    await w.know(A);
    w.writeFails.a = true;
    w.readMs.a = 400;
    w.levels.read(A);
    await run(50);
    w.levels.set(A, 30);
    await run(2000);
    expect(w.levels.level('a')).toBe(10);
    expect(w.reads).toHaveLength(2);
  });

  it('refused in the moment of the answer: it is asked again a little later, not at once', async () => {
    const w = world({ a: 10 });
    await w.know(A);
    w.writeFails.a = true;
    w.readMs.a = 100;
    w.writeMs.a = 100;
    w.levels.set(A, 30);
    w.levels.read(A);
    // From now on it answers at once, in the same millisecond.
    // A loop would end after 20 of them, so the test fails instead of hanging.
    let asked = 0;
    Object.defineProperty(w.readMs, 'a', { get: () => (++asked > 20 ? 60_000 : 0) });
    await run(1000);
    expect(asked).toBeLessThan(5);
    expect(w.levels.level('a')).toBe(10);
  });

  it('hanging: up stops a few steps above, down does not', async () => {
    const w = world({ a: 10 });
    await w.know(A);
    w.writeMs.a = 12_000;
    for (let i = 0; i < 20; i++) { w.step(A, 1); await run(i < 10 ? 50 : 500); }
    expect(w.said).toContain('a');
    await run(30_000);
    expect(w.sent).toEqual(['a11', `a${11 + STEP_PILE_UP}`]);
    await w.know(A);
    w.sent.length = 0;
    w.at.a = 40;
    w.levels.set(A, 40);
    for (let i = 0; i < 20; i++) { w.step(A, -1); await run(100); }
    await run(30_000);
    expect(w.sent).toEqual(['a40', 'a20']);
  });
});

describe('several speakers at once', () => {
  it('a slow one does not hold up the others and gets its own steps', async () => {
    const w = world({ a: 30, b: 30 });
    w.readMs.b = 1500;
    for (let i = 0; i < 10; i++) { w.group(-1); await run(7300); }
    expect(w.at).toEqual({ a: 20, b: 20 });
  });

  it('one that is silent stays where it is, from no old level', async () => {
    for (const by of [1, -1]) {
      const w = world({ a: 40, b: 36 });
      await w.know(A, B);
      w.at = { a: 5, b: 5 };
      await run(STEP_FRESH_MS + 1);
      w.readFails.b = true;
      w.readMs.b = 6000;
      w.group(by);
      await run(8000);
      expect(w.at).toEqual({ a: 5 + by, b: 5 });
      expect(w.said).toEqual(['b']);
    }
  });

  it('get their distance back after one ran into the end of the scale', async () => {
    const w = world({ a: 20, b: 10 });
    await w.know(A, B);
    for (let i = 0; i < 15; i++) w.group(-1);
    await run(10);
    expect(w.at).toEqual({ a: 5, b: 0 });
    for (let i = 0; i < 15; i++) { w.group(1); await run(50); }
    expect(w.at).toEqual({ a: 20, b: 10 });
  });

  it('a speaker moved on its own starts from its own level again', async () => {
    const w = world({ a: 20, b: 3 });
    await w.know(A, B);
    for (let i = 0; i < 9; i++) w.group(-1);
    await run(10);
    w.step(B, 1);
    await run(10);
    expect(w.at).toEqual({ a: 11, b: 1 });
  });

  it('at the bottom of the slider all go to 0, also one whose level is not known', async () => {
    const w = world({ a: 20, b: 38 });
    w.readFails.b = true;
    await w.know(A, B);
    w.levels.zero(A, -20);
    w.levels.zero(B, -20);
    await run(10);
    expect(w.at).toEqual({ a: 0, b: 0 });
  });
});

describe('a drag', () => {
  const drag = { drag: true, group: true };
  it('takes an old level from the speaker, and down counts whenever it answers', async () => {
    const w = world({ a: 40, b: 40 });
    await w.know(A, B);
    w.at.b = 5;
    w.readMs.b = 2000;
    await run(STEP_FRESH_MS + 1);
    w.group(-1, drag);
    await run(50);
    w.group(-1, drag);
    await run(3000);
    expect(w.at).toEqual({ a: 38, b: 3 });
  });

  it('does not turn a speaker up long after the move, and says nothing', async () => {
    const w = world({ a: 5 });
    w.readMs.a = 2000;
    w.step(A, 20, drag);
    await run(3000);
    expect(w.sent).toEqual([]);
    expect(w.said).toEqual([]);
  });

  it('makes up for a level that was not taken in the middle of it', async () => {
    const w = world({ a: 30 });
    await w.know(A);
    w.writeFails.a = true;
    w.step(A, 20, drag);
    await run(10);
    w.writeFails.a = false;
    w.step(A, -30, drag);
    await run(10);
    w.levels.release();
    await run(100);
    expect(w.at.a).toBe(20);
    expect(w.said).toEqual([]);
  });

  it('released on a level that was not taken: it is read again', async () => {
    const w = world({ a: 30 });
    await w.know(A);
    w.writeFails.a = true;
    w.step(A, 20, drag);
    await run(10);
    w.levels.release();
    await run(100);
    expect(w.levels.level('a')).toBe(30);
    expect(w.said).toEqual(['a']);
  });

  it('asks a silent speaker now and then, not at every pixel', async () => {
    const w = world({ a: 30 });
    w.readFails.a = true;
    for (let i = 0; i < 100; i++) { w.step(A, 1, drag); await run(40); }
    expect(w.reads.length).toBeLessThanOrEqual(2);
  });
});

it('the slider of several shows the loudest one that answers', async () => {
  const w = world({ a: 10, b: 36 });
  await w.know(A, B);
  await run(STEP_FRESH_MS + 1);
  expect(w.levels.loudest(['a', 'b'])).toBe(36);
  w.readMs.b = 6000;
  w.group(-1);
  await run(100);
  expect(w.levels.loudest(['a', 'b'])).toBe(9);
  await run(6000);
  expect(w.levels.loudest(['a', 'b'])).toBe(35);
  expect(w.levels.loudest(['c'])).toBe(null);
});

it('tells the controls about every level read and sent', async () => {
  const w = world({ a: 30 });
  await w.know(A);
  w.levels.set(A, 31);
  w.levels.note('b', 7);
  expect(w.told).toEqual(['a read 30', 'a sent 31', 'b sent 7']);
});
