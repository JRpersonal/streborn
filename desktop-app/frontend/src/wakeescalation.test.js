import { describe, it, expect, beforeEach } from 'vitest';
import { readFileSync, readdirSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { noteNotReady, noteWakeSucceeded, forgetAllWakeFailures, escalationForCount, notReadyMessageKey } from './wakeescalation.js';
import { srcOf } from './test/source.js';

beforeEach(() => forgetAllWakeFailures());

// A sentence that is right on the first attempt is a dead end on the fifth. A
// reporter read the same line over eighty times and had nowhere to go from it.
describe('escalationForCount', () => {
  it('asks for patience on the first two, and never suggests pressing again', () => {
    expect(escalationForCount(1)).toBe('play.errBoxStarting');
    expect(escalationForCount(2)).toBe('play.errBoxStarting');
  });

  it('suggests the power cycle once patience has clearly not worked', () => {
    expect(escalationForCount(3)).toBe('play.errBoxStuckTryPower');
    expect(escalationForCount(4)).toBe('play.errBoxStuckTryPower');
  });

  it('asks for a diagnostic once advice has run out', () => {
    expect(escalationForCount(5)).toBe('play.errBoxStuckSendLog');
    expect(escalationForCount(40)).toBe('play.errBoxStuckSendLog');
  });

  it('never proposes a factory reset at any count', () => {
    // A factory reset wipes the presets and the Wi-Fi credentials. No count
    // justifies steering somebody there for a speaker that is merely asleep.
    for (let n = 1; n <= 100; n++) {
      expect(escalationForCount(n)).not.toContain('Reset');
      expect(escalationForCount(n)).not.toContain('factory');
    }
  });

  it('treats nonsense as a first attempt rather than escalating', () => {
    for (const n of [0, -3, NaN, Infinity, null, undefined, 'x']) {
      expect(escalationForCount(n)).toBe('play.errBoxStarting');
    }
  });
});

describe('the per-speaker run', () => {
  it('counts each speaker separately, so one bad speaker does not escalate another', () => {
    expect(noteNotReady('192.0.2.10')).toBe(1);
    expect(noteNotReady('192.0.2.10')).toBe(2);
    expect(noteNotReady('192.0.2.20')).toBe(1);
    expect(noteNotReady('192.0.2.10')).toBe(3);
  });

  it('starts over once the speaker takes a command', () => {
    noteNotReady('192.0.2.10');
    noteNotReady('192.0.2.10');
    noteNotReady('192.0.2.10');
    noteWakeSucceeded('192.0.2.10');
    // The next failure is a FIRST failure: somebody whose speaker worked ten
    // minutes ago must not be told to pull the plug on the first hiccup.
    expect(noteNotReady('192.0.2.10')).toBe(1);
    expect(escalationForCount(noteNotReady('192.0.2.10'))).toBe('play.errBoxStarting');
  });

  it('survives a missing host instead of losing the escalation', () => {
    expect(noteNotReady(undefined)).toBe(1);
    expect(noteNotReady('')).toBe(2);
  });
});

// #2376: a key pressed while the speaker played turned red with "the speaker is
// not responding yet ... switch it on at the speaker itself" while its music
// went on. A miss on a playing speaker is a busy speaker, not one in standby.
describe('a press the speaker did not answer while it played', () => {
  const here = dirname(fileURLToPath(import.meta.url));
  const bundlesDir = join(here, 'i18n', 'bundles');

  it('gets its own sentence, not the standby ladder', () => {
    for (let i = 0; i < 6; i++) {
      expect(notReadyMessageKey('192.0.2.10', true)).toBe('play.errNoAnswerWhilePlaying');
    }
  });

  it('does not count towards the standby ladder', () => {
    notReadyMessageKey('192.0.2.10', true);
    notReadyMessageKey('192.0.2.10', true);
    notReadyMessageKey('192.0.2.10', true);
    // The first miss on the sleeping speaker is still a first.
    expect(notReadyMessageKey('192.0.2.10', false)).toBe('play.errBoxStarting');
  });

  it('keeps the ladder for a speaker that was not playing', () => {
    expect(notReadyMessageKey('192.0.2.20', false)).toBe('play.errBoxStarting');
    expect(notReadyMessageKey('192.0.2.20', false)).toBe('play.errBoxStarting');
    expect(notReadyMessageKey('192.0.2.20', false)).toBe('play.errBoxStuckTryPower');
  });

  it('is in every locale, short, and without dashes or standby advice', () => {
    const files = readdirSync(bundlesDir).filter((f) => f.endsWith('.json'));
    expect(files.length).toBeGreaterThan(10);
    for (const f of files) {
      const b = JSON.parse(readFileSync(join(bundlesDir, f), 'utf8'));
      const v = b['play.errNoAnswerWhilePlaying'];
      expect(v, f).toBeTruthy();
      expect(v, f).not.toMatch(/[\u2013\u2014]| - /);
      expect(v.length, f).toBeLessThan(130);
    }
    const en = JSON.parse(readFileSync(join(bundlesDir, 'en.json'), 'utf8'))['play.errNoAnswerWhilePlaying'];
    expect(en).not.toMatch(/standby|switch it on|unplug/i);
  });

  it('is what the key press shows for box_not_ready, with the playing state of the press', () => {
    const play = srcOf('play');
    expect(play).toMatch(/const wasPlaying = state\.nowSource !== 'STANDBY' &&/);
    expect(srcOf('friendlyPlayError')).toContain("if (l.includes('box_not_ready')) return t(notReadyMessageKey(host, wasPlaying));");
    expect(play).toContain('friendlyPlayError(errStr, (state.currentBox && state.currentBox.host) || "", wasPlaying)');
  });
});
