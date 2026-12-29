import { describe, it, expect } from 'vitest';
import { AWAIT_GRACE_MS, onlyStrSpeakers, stockCandidateVerdict, strRestartingSince, timeoutMessageKey } from './awaitverdict.js';
import { STR_RESTART_BUDGET_MS, newStrRestartTracker, trackStrRestarts } from './strrestart.js';

const HOST = '192.0.2.60';
const SEC = 1000;
const MIN = 60 * SEC;
const currentFw = { reachable: true, short: '27.0.6', outdated: false };
const stock = (extra = {}) => ({ host: HOST, kind: 'stock', model: 'SoundTouch 10', ...extra });

// One pass of the wait: the speaker was first listed at t=0, its Bose port
// answers, SSH is closed.
const verdictAt = (now, { cand, tracker, fw = currentFw, sshOk = false, lastAnsweredBosePort = now } = {}) =>
  stockCandidateVerdict({ cand, fw, sshOk, now, firstSeenOnNetwork: 0, lastAnsweredBosePort, tracker: tracker || newStrRestartTracker() });

describe('stockCandidateVerdict: a speaker that already runs STR restarting with the stick (#2096)', () => {
  it('does not tell a strNotRunning speaker past the grace that it started without the stick', () => {
    const cand = stock({ strNotRunning: true });
    const v = verdictAt(AWAIT_GRACE_MS + 10 * SEC, { cand });
    expect(v).not.toBe('no-stick');
    expect(v).toBe('str-restarting');
  });

  it('stays neutral for a speaker the tracker saw go quiet, even after discovery degraded it', () => {
    // The field timeline: STR answers, goes quiet when power-cycled, discovery
    // degrades it to stock + strNotRunning two minutes later, the agent is
    // back after 226 s.
    const tr = newStrRestartTracker();
    trackStrRestarts(tr, [{ host: HOST, kind: 'str', version: 'v1.17.3' }], 0);
    trackStrRestarts(tr, [{ host: HOST, kind: 'str', unreachable: true }], 10 * SEC);
    const cand = stock({ strNotRunning: true });
    trackStrRestarts(tr, [cand], 2 * MIN);
    expect(strRestartingSince({ cand, tracker: tr, firstSeenOnNetwork: 2 * MIN })).toBe(10 * SEC);
    // Listed as stock from 2 min on, so the plain grace ran out at 3.5 min.
    const v = stockCandidateVerdict({
      cand, fw: currentFw, sshOk: false, now: 3 * MIN + 40 * SEC,
      firstSeenOnNetwork: 2 * MIN, lastAnsweredBosePort: 3 * MIN + 40 * SEC, tracker: tr,
    });
    expect(v).toBe('str-restarting');
  });

  it('falls through to the usual verdict once the restart budget is used up', () => {
    const cand = stock({ strNotRunning: true });
    expect(verdictAt(STR_RESTART_BUDGET_MS - SEC, { cand })).toBe('str-restarting');
    expect(verdictAt(STR_RESTART_BUDGET_MS + SEC, { cand })).toBe('no-stick');
  });

  it('still unlocks the install at once when SSH is open', () => {
    expect(verdictAt(10 * SEC, { cand: stock({ strNotRunning: true }), sshOk: true })).toBe('ready');
  });
});

describe('stockCandidateVerdict: a genuinely stock speaker is unchanged', () => {
  it('is still booting inside the grace', () => {
    expect(verdictAt(AWAIT_GRACE_MS - SEC, { cand: stock() })).toBe('booting');
  });

  it('started without the stick: past the grace, current firmware, SSH closed', () => {
    expect(verdictAt(AWAIT_GRACE_MS + 10 * SEC, { cand: stock() })).toBe('no-stick');
  });

  it('has firmware too old, or unreadable', () => {
    expect(verdictAt(AWAIT_GRACE_MS + SEC, { cand: stock(), fw: { short: '18.0.5', outdated: true } })).toBe('firmware');
    expect(verdictAt(AWAIT_GRACE_MS + SEC, { cand: stock(), fw: { short: '' } })).toBe('firmware');
  });

  it('is silent when its Bose port never answered, booting when it answered a moment ago', () => {
    expect(verdictAt(AWAIT_GRACE_MS + SEC, { cand: stock(), fw: null, lastAnsweredBosePort: 0 })).toBe('silent');
    expect(verdictAt(2 * MIN, { cand: stock(), fw: null, lastAnsweredBosePort: 2 * MIN - 5 * SEC })).toBe('booting');
  });

  it('is ready when SSH is open', () => {
    expect(verdictAt(0, { cand: stock(), sshOk: true })).toBe('ready');
  });

  it('is not taken for a restarting STR speaker', () => {
    expect(strRestartingSince({ cand: stock(), tracker: newStrRestartTracker(), firstSeenOnNetwork: 0 })).toBeNull();
  });
});

describe('the message once the wait is over (#2734)', () => {
  const str = { host: '192.0.2.61', kind: 'str' };
  it('says every speaker already runs STR instead of doubting the Wi-Fi', () => {
    expect(onlyStrSpeakers([str, { ...str, host: '192.0.2.62' }])).toBe(true);
    expect(timeoutMessageKey({ lastSeenState: '', onlyStr: true })).toBe('setup.awaitTimeoutOnlyStr');
  });
  it('keeps the Wi-Fi checks when no speaker was found, or one without STR', () => {
    expect(onlyStrSpeakers([])).toBe(null);
    expect(onlyStrSpeakers(null)).toBe(null);
    expect(onlyStrSpeakers([str, stock()])).toBe(false);
    expect(timeoutMessageKey({ lastSeenState: '', onlyStr: false })).toBe('setup.awaitTimeoutNeverSeen');
  });
  it('a speaker seen in setup keeps its own message', () => {
    for (const s of ['no-stick', 'firmware', 'booting', 'silent', 'str-restarting']) {
      expect(timeoutMessageKey({ lastSeenState: s, onlyStr: true })).toBe('setup.awaitTimeoutWasOnNetwork');
    }
  });
});
