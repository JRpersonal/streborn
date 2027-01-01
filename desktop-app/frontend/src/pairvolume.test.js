// One volume control for a stereo pair (idea #1093): which speakers the slider
// moves and what it shows. How it moves them: speakerlevels.test.js.
import { describe, it, expect, vi } from 'vitest';
import {
  pairVolumeTarget,
  pairShownLevel,
  makePerHostThrottle,
} from './pairVolume.js';

const L = { host: '192.0.2.19', port: 8888, deviceID: 'AAA' };
const R = { host: '192.0.2.32', port: 8888, deviceID: 'BBB' };
const OTHER = { host: '192.0.2.55', port: 8888, deviceID: 'CCC' };
const boxes = [R, L, OTHER];
const pairLive = {
  AAA: {
    stereo: {
      id: 'str-grp-AAA', masterDeviceID: 'AAA',
      members: [
        { deviceID: 'BBB', ip: '192.0.2.32', role: 'RIGHT' },
        { deviceID: 'AAA', ip: '192.0.2.19', role: 'LEFT' },
      ],
    },
  },
};

describe('pairVolumeTarget', () => {
  it('returns both halves, left first, from either half', () => {
    for (const sel of [L, R]) {
      const got = pairVolumeTarget(sel, pairLive, boxes);
      expect(got).not.toBeNull();
      expect(got.halves.map(b => b.host)).toEqual([L.host, R.host]);
      expect(got.key).toBe('AAA+BBB');
    }
  });

  it('is null for a speaker outside the pair, so it keeps its own slider', () => {
    expect(pairVolumeTarget(OTHER, pairLive, boxes)).toBeNull();
  });

  it('is null for an ordinary multiroom group, which keeps the group panel', () => {
    const groupLive = {
      AAA: { master: 'AAA', members: [{ deviceID: 'AAA' }, { deviceID: 'CCC' }] },
    };
    expect(pairVolumeTarget(L, groupLive, boxes)).toBeNull();
  });

  it('is null when only one half is on the network', () => {
    expect(pairVolumeTarget(L, pairLive, [L, OTHER])).toBeNull();
  });

  it('is null with nothing selected or no zone data', () => {
    expect(pairVolumeTarget(null, pairLive, boxes)).toBeNull();
    expect(pairVolumeTarget(L, null, boxes)).toBeNull();
  });
});

describe('pairShownLevel', () => {
  it('reads the louder half, like the phone pair scope', () => {
    expect(pairShownLevel({ a: 40, b: 36 })).toBe(40);
  });
  it('ignores halves that did not answer', () => {
    expect(pairShownLevel({ a: -1, b: 22 })).toBe(22);
    expect(pairShownLevel({})).toBeNull();
  });
});

describe('makePerHostThrottle', () => {
  it('never lets one half drop the other half\'s pending level', async () => {
    const calls = [];
    const gates = [];
    const fn = (host, port, v) => new Promise((resolve) => { calls.push([host, v]); gates.push(resolve); });
    const send = makePerHostThrottle(fn);
    send('a', 1, 10);
    send('b', 1, 10);
    send('a', 1, 11);
    send('b', 1, 11);
    send('a', 1, 12);
    expect(calls).toEqual([['a', 10], ['b', 10]]);
    gates.splice(0).forEach(r => r());
    await new Promise(r => setTimeout(r, 0));
    // Each host sends only its latest queued level, and neither is lost.
    expect(calls).toEqual([['a', 10], ['b', 10], ['a', 12], ['b', 11]]);
  });

  it('counts as touched until the last level is written, also after a write that failed', async () => {
    const later = Date.now() + 60_000;
    const gates = [];
    const send = makePerHostThrottle(() => new Promise((resolve, reject) => { gates.push({ resolve, reject }); }));
    const quiet = vi.spyOn(console, 'warn').mockImplementation(() => {});
    expect(send.touchedSince(1)).toBe(false);
    send('a', 1, 10);
    send('a', 1, 11);
    gates.shift().reject(new Error('timeout'));
    await new Promise(r => setTimeout(r, 0));
    expect(send.touchedSince(later)).toBe(true);
    const before = Date.now();
    gates.shift().resolve();
    await new Promise(r => setTimeout(r, 0));
    expect(send.touchedSince(later)).toBe(false);
    expect(send.touchedSince(before)).toBe(true);
    // Asked for one speaker, another's writes do not count.
    expect(send.touchedSince(before, 'a')).toBe(true);
    expect(send.touchedSince(before, 'b')).toBe(false);
    send('b', 1, 5);
    expect(send.touchedSince(later, 'b')).toBe(true);
    expect(send.touchedSince(later, 'a')).toBe(false);
    // The level that is on its way, for a speaker that has one.
    expect(send.open('b')).toMatchObject({ level: 5 });
    expect([send.open('a'), send.open('c')]).toEqual([null, null]);
    quiet.mockRestore();
  });
});
