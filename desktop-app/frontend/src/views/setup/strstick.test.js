import { describe, expect, it } from 'vitest';
import { readdirSync, readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import {
  STICK_ASK_MS, markTold, newStickWatch, noStickAnywhere, noteAgent, stickHolders, strToAsk, toldRestarting,
} from './strstick.js';
import { STR_RESTART_BUDGET_MS, newStrRestartTracker, trackStrRestarts } from './strrestart.js';

const str = (n, extra = {}) => ({ host: `192.0.2.${n}`, port: 8888, kind: 'str', version: 'v1.28.1', name: `Box ${n}`, model: 'SoundTouch 10', ...extra });
const A = str(60);
const B = str(61);
const C = str(62);
const ALL = [A, B, C];
const agent = (usbStick, extra = {}) => ({ version: 'v1.28.1', usbStick, stickRead: 'false', uptimeSec: '90000', ...extra });
const answered = (answers, now = 0) => {
  const w = newStickWatch();
  for (const [b, a] of answers) noteAgent(w, b.host, a, now);
  return w;
};

describe('the speaker with the stick (#2734)', () => {
  it('is known after one search and one answer each', () => {
    const w = newStickWatch();
    expect(strToAsk(w, ALL, 0)).toEqual(ALL);
    noteAgent(w, A.host, agent('absent'), 0);
    noteAgent(w, B.host, agent('present'), 0);
    noteAgent(w, C.host, agent('absent'), 0);
    expect(stickHolders(w, ALL)).toEqual([{ box: B, version: 'v1.28.1', read: false }]);
    expect(noStickAnywhere(w, ALL)).toBe(false);
  });

  it('is told apart from one whose last start read the stick', () => {
    expect(stickHolders(answered([[A, agent('present', { stickRead: 'true' })]]), ALL)[0].read).toBe(true);
    // An agent from before that field says nothing about it.
    expect(stickHolders(answered([[A, { version: 'v1.14.0', usbStick: 'present' }]]), ALL)[0].read).toBe(false);
  });

  it('is never a Pi, a model that reads no stick, or one that does not answer', () => {
    const pi = str(63, { piSpeaker: 'true' });
    const bar = str(64, { model: 'SoundTouch 300' });
    const w = answered([[pi, agent('present')], [bar, agent('present')], [A, agent('present')]]);
    expect(stickHolders(w, [pi, bar, { ...A, unreachable: true }, { host: '192.0.2.65', kind: 'stock' }])).toEqual([]);
    expect(strToAsk(newStickWatch(), [pi, { ...A, offline: true }, { host: '192.0.2.65', kind: 'stock' }, null], 0)).toEqual([]);
  });
});

describe('asking the speakers', () => {
  it('asks one speaker at most every ten seconds', () => {
    const w = answered([[A, agent('absent')]]);
    expect(strToAsk(w, [A], STICK_ASK_MS - 1)).toEqual([]);
    expect(strToAsk(w, [A], STICK_ASK_MS)).toEqual([A]);
  });

  it('keeps the last answer when one ask fails, and drops it when the speaker is gone', () => {
    const w = answered([[A, agent('present')]]);
    noteAgent(w, A.host, null, STICK_ASK_MS);
    expect(stickHolders(w, [A])).toHaveLength(1);
    strToAsk(w, [{ ...A, unreachable: true }], STICK_ASK_MS + 1);
    expect(stickHolders(w, [A])).toEqual([]);
    expect(strToAsk(w, [A], STICK_ASK_MS + 2)).toEqual([A]);
  });

  it('notices a restart with the stick that no search saw', () => {
    const w = answered([[A, agent('present', { version: 'v1.27.0' })]]);
    expect(noteAgent(w, A.host, agent('present', { uptimeSec: '90015' }), 15000)).toBeNull();
    noteAgent(w, A.host, agent('present', { version: 'v1.27.0' }), 16000);
    expect(noteAgent(w, A.host, agent('present', { uptimeSec: '70' }), 90000)).toEqual({ before: 'v1.27.0' });
    // Restarted without a stick: nothing to report.
    expect(noteAgent(w, A.host, agent('absent', { uptimeSec: '5' }), 99000)).toBeNull();
  });
});

describe('no stick in any of them', () => {
  it('is only said when every one of them said so', () => {
    const none = [[A, agent('absent')], [B, agent('absent')], [C, agent('absent')]];
    expect(noStickAnywhere(answered(none), ALL)).toBe(true);
    expect(noStickAnywhere(answered(none.slice(1)), ALL)).toBe(false);
    expect(noStickAnywhere(answered([...none.slice(1), [A, { version: 'v1.9.0' }]]), ALL)).toBe(false);
    expect(noStickAnywhere(newStickWatch(), [])).toBe(false);
  });
});

describe('the named speaker going quiet', () => {
  it('is its restart, for as long as a restart may take', () => {
    const w = answered([[A, agent('present')]]);
    const tr = newStrRestartTracker();
    trackStrRestarts(tr, ALL, 0);
    trackStrRestarts(tr, [B, C], 5000);
    expect(toldRestarting(w, tr, 8000)).toBeNull(); // not named yet
    markTold(w, [{ box: A }], (b) => b.name);
    expect(toldRestarting(w, tr, 8000)).toEqual({ host: A.host, name: 'Box 60', downAt: 5000 });
    expect(toldRestarting(w, tr, 5000 + STR_RESTART_BUDGET_MS)).toBeNull();
  });
});

describe('the texts', () => {
  const dir = fileURLToPath(new URL('../../i18n/bundles/', import.meta.url));
  const KEYS = ['awaitStrStick', 'awaitStrStickUpdate', 'awaitStrStickCurrent', 'awaitStrStickRestart', 'awaitStrStickOther', 'awaitOnlyStr', 'awaitOnlyStrNoStick', 'awaitOnlyStrNew'];
  for (const file of readdirSync(dir).filter((f) => f.endsWith('.json'))) {
    it(file, () => {
      const b = JSON.parse(readFileSync(dir + file, 'utf8'));
      for (const k of KEYS) {
        expect(b[`setup.${k}`], k).toBeTruthy();
        expect(b[`setup.${k}`], k).not.toMatch(/[\u2012-\u2015]| - /);
      }
      expect(b['setup.awaitStrStick']).toContain('{{name}}');
      expect(b['setup.awaitStrStick']).toContain('{{version}}');
    });
  }
});
