import { describe, it, expect } from 'vitest';
import {
  STR_RESTART_BUDGET_MS, strAnswering, newStrRestartTracker, trackStrRestarts, markStrBackSettled,
  strRestartDeadline, stickOnStrVerdict, stickOnStrMessage,
} from './strrestart.js';

const ST10 = '192.0.2.60';
const str = (extra = {}) => ({ host: ST10, port: 8888, kind: 'str', version: 'v1.13.0', name: 'Kitchen', ...extra });
const MIN = 60 * 1000;

describe('strAnswering', () => {
  it('is an STR record that answered on this pass', () => {
    expect(strAnswering(str())).toBe(true);
    expect(strAnswering(str({ unreachable: true }))).toBe(false);
    expect(strAnswering(str({ offline: true }))).toBe(false);
    expect(strAnswering(str({ strSilent: true }))).toBe(false);
    expect(strAnswering({ host: ST10, kind: 'stock' })).toBe(false);
    expect(strAnswering(null)).toBe(false);
  });
});

describe('trackStrRestarts', () => {
  // The #2096 timeline: the ST10 runs STR when the wait starts, the owner
  // power-cycles it with the install stick in, discovery keeps it listed as
  // unreachable, then degrades it to "STR not running", and it answers as STR
  // again three and a half minutes later.
  it('reports a speaker that ran STR, went away and answers as STR again', () => {
    const tr = newStrRestartTracker();
    expect(trackStrRestarts(tr, [str()], 0)).toEqual([]);
    expect(trackStrRestarts(tr, [str({ unreachable: true })], 1 * MIN)).toEqual([]);
    expect(trackStrRestarts(tr, [{ host: ST10, kind: 'stock', strNotRunning: true }], 3 * MIN)).toEqual([]);
    const back = trackStrRestarts(tr, [str({ version: 'v1.13.0' })], 5 * MIN);
    expect(back).toHaveLength(1);
    expect(back[0].box.host).toBe(ST10);
    expect(back[0].before).toBe('v1.13.0');
    expect(back[0].downAt).toBe(1 * MIN);
  });

  it('counts a speaker that dropped off the list as gone', () => {
    const tr = newStrRestartTracker();
    trackStrRestarts(tr, [str()], 0);
    trackStrRestarts(tr, [], 1 * MIN);
    expect(trackStrRestarts(tr, [str()], 4 * MIN).map(b => b.box.host)).toEqual([ST10]);
  });

  it('never reports a speaker that keeps answering', () => {
    const tr = newStrRestartTracker();
    for (let i = 0; i < 5; i++) expect(trackStrRestarts(tr, [str()], i * MIN)).toEqual([]);
  });

  it('leaves stock speakers alone: the fresh install path is unchanged', () => {
    const tr = newStrRestartTracker();
    const stock = { host: '192.0.2.61', kind: 'stock' };
    expect(trackStrRestarts(tr, [stock], 0)).toEqual([]);
    expect(trackStrRestarts(tr, [], 1 * MIN)).toEqual([]);
    expect(trackStrRestarts(tr, [stock], 2 * MIN)).toEqual([]);
    expect(tr.boxes['192.0.2.61']).toBeUndefined();
  });

  it('tracks a speaker already degraded when the wait began', () => {
    const tr = newStrRestartTracker();
    trackStrRestarts(tr, [{ host: ST10, kind: 'stock', strNotRunning: true, version: 'v1.12.1' }], 0);
    const back = trackStrRestarts(tr, [str()], 3 * MIN);
    expect(back).toHaveLength(1);
    expect(back[0].before).toBe('v1.12.1');
  });

  it('keeps reporting a comeback until it is settled', () => {
    const tr = newStrRestartTracker();
    trackStrRestarts(tr, [str()], 0);
    trackStrRestarts(tr, [str({ unreachable: true })], 1 * MIN);
    expect(trackStrRestarts(tr, [str()], 4 * MIN)).toHaveLength(1);
    expect(trackStrRestarts(tr, [str()], 4.1 * MIN)).toHaveLength(1);
    markStrBackSettled(tr, ST10, 'v1.13.0');
    expect(trackStrRestarts(tr, [str()], 4.2 * MIN)).toEqual([]);
  });
});

describe('strRestartDeadline', () => {
  const six = 6 * MIN;

  it('moves the deadline out while a speaker seen running STR in this wait restarts', () => {
    const tr = newStrRestartTracker();
    trackStrRestarts(tr, [str()], 0);
    expect(strRestartDeadline(tr, six, '')).toBe(six);
    trackStrRestarts(tr, [str({ unreachable: true })], 3 * MIN);
    expect(strRestartDeadline(tr, six, '')).toBe(3 * MIN + STR_RESTART_BUDGET_MS);
    // Back and answering: no more reason to wait longer.
    markStrBackSettled(tr, ST10);
    expect(strRestartDeadline(tr, six, '')).toBe(six);
  });

  it('does not move it for a speaker that was already gone when the wait began', () => {
    const tr = newStrRestartTracker();
    trackStrRestarts(tr, [str({ offline: true })], 0);
    expect(strRestartDeadline(tr, six, '')).toBe(six);
  });

  it('only moves it for the picked speaker when one is picked', () => {
    const tr = newStrRestartTracker();
    trackStrRestarts(tr, [str()], 0);
    trackStrRestarts(tr, [str({ unreachable: true })], 3 * MIN);
    expect(strRestartDeadline(tr, six, '192.0.2.99')).toBe(six);
    expect(strRestartDeadline(tr, six, ST10)).toBe(3 * MIN + STR_RESTART_BUDGET_MS);
  });
});

describe('stickOnStrVerdict', () => {
  const downAt = 1 * MIN;
  const now = 5 * MIN; // gone for four minutes

  it('shows the message for a restarted speaker with a stick in it', () => {
    // #2096: the speaker had been up 272 s when the app asked.
    expect(stickOnStrVerdict({ agent: { version: 'v1.13.0', usbStick: 'present', uptimeSec: '230' }, downAt, now })).toBe('show');
  });

  it('asks again when the speaker did not answer', () => {
    expect(stickOnStrVerdict({ agent: null, downAt, now })).toBe('retry');
  });

  it('ignores a speaker that reports no stick', () => {
    expect(stickOnStrVerdict({ agent: { usbStick: 'absent', uptimeSec: '60' }, downAt, now })).toBe('ignore');
  });

  it('ignores a speaker that never restarted (a discovery hiccup)', () => {
    expect(stickOnStrVerdict({ agent: { usbStick: 'present', uptimeSec: '86400' }, downAt, now })).toBe('ignore');
  });

  it('trusts the comeback when an older agent reports neither field', () => {
    expect(stickOnStrVerdict({ agent: { version: 'v0.9.80' }, downAt, now })).toBe('show');
  });
});

describe('stickOnStrMessage', () => {
  it('names both versions when the stick brought a different one', () => {
    expect(stickOnStrMessage({ name: 'Kitchen', before: 'v1.12.1', now: 'v1.13.0', stickRead: 'true' })).toEqual({
      key: 'setup.awaitStickOnStrChanged', vars: { name: 'Kitchen', before: 'v1.12.1', now: 'v1.13.0' },
    });
  });

  it('names one version when it is the same', () => {
    expect(stickOnStrMessage({ name: 'Kitchen', before: 'v1.13.0', now: 'v1.13.0', stickRead: 'true' }).key).toBe('setup.awaitStickOnStrSame');
  });

  it('falls back to the version it knows', () => {
    const m = stickOnStrMessage({ name: '', before: 'v1.13.0', now: '', stickRead: 'true' });
    expect(m.key).toBe('setup.awaitStickOnStrSame');
    expect(m.vars.now).toBe('v1.13.0');
    expect(m.vars.name).toBe('SoundTouch');
  });

  // #2597: a stick in the speaker and a fresh boot are not proof that the
  // speaker read it. Only the agent's stickRead is.
  it('does not claim the stick was read when the agent says it was not', () => {
    expect(stickOnStrMessage({ name: 'Kitchen', before: 'v1.20.0', now: 'v1.20.0', stickRead: 'false' }).key)
      .toBe('setup.awaitStickOnStrSameRestart');
    expect(stickOnStrMessage({ name: 'Kitchen', before: 'v1.19.0', now: 'v1.20.0', stickRead: 'false' }))
      .toEqual({ key: 'setup.awaitStickOnStrChangedRestart', vars: { name: 'Kitchen', before: 'v1.19.0', now: 'v1.20.0' } });
  });

  it('does not claim it either for an agent too old to report stickRead', () => {
    expect(stickOnStrMessage({ name: 'Kitchen', before: 'v1.13.0', now: 'v1.13.0' }).key).toBe('setup.awaitStickOnStrSameRestart');
    expect(stickOnStrMessage({ name: 'Kitchen', before: 'v1.12.1', now: 'v1.13.0' }).key).toBe('setup.awaitStickOnStrChangedRestart');
  });
});
