// The sleep timer in the app (sleeptimermodel.js): the minutes on offer, the
// agent's answer, the remaining time, and the calls the two views make.
import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { readFileSync } from 'node:fs';
import {
  SLEEP_CHOICES, SLEEP_DEFAULT, readSleep, entryFrom, isArmed, minutesLeft, leftText, choiceLabel, sleepBody,
  sleepEntry, onSleepChange, loadSleep, setSleep, resetSleepState,
} from './sleeptimermodel.js';
import { t, setLocale } from '../../i18n/index.js';

const NOW = 1_800_000_000_000;

beforeEach(() => { setLocale('en'); resetSleepState(); });
afterEach(() => { resetSleepState(); vi.useRealTimers(); });

describe('the minutes on offer', () => {
  it('are 15, 30, 45, 60 and 90, with 30 picked to start', () => {
    expect([...SLEEP_CHOICES]).toEqual([15, 30, 45, 60, 90]);
    expect(SLEEP_CHOICES).toContain(SLEEP_DEFAULT);
  });

  it('include every time the phone page and the remote key offer', () => {
    // The phone page's buttons (internal/webui/assets/index.html, #sleepChoices).
    const html = readFileSync(new URL('../../../../../internal/webui/assets/index.html', import.meta.url), 'utf8');
    const block = html.slice(html.indexOf('id="sleepChoices"'), html.indexOf('</div>', html.indexOf('id="sleepChoices"')));
    const phone = [...block.matchAll(/data-min="(\d+)"/g)].map((m) => Number(m[1]));
    expect(phone.length).toBeGreaterThan(0);
    for (const n of phone) expect(SLEEP_CHOICES, `phone offers ${n}`).toContain(n);
  });

  it('are all within what the agent accepts (1 to 720)', () => {
    for (const n of SLEEP_CHOICES) expect(n >= 1 && n <= 720).toBe(true);
  });

  it('read as minutes', () => {
    expect(choiceLabel(45, t)).toBe('45 min');
    setLocale('de');
    expect(choiceLabel(45, t)).toBe('45 Min.');
  });
});

describe('the agent answer', () => {
  it('reads a running timer', () => {
    expect(readSleep({ active: true, remainingSec: 1385, group: true, minutes: 30 }))
      .toEqual({ active: true, remainingSec: 1385, minutes: 30, group: true });
  });

  it('reads no timer', () => {
    expect(readSleep({ active: false })).toEqual({ active: false, remainingSec: 0, minutes: 0, group: false });
  });

  it('counts a timer at zero seconds as no longer running', () => {
    expect(readSleep({ active: true, remainingSec: 0 }).active).toBe(false);
  });

  it('refuses what is no timer state: the web UI an older agent answers, or nothing', () => {
    expect(readSleep('<!doctype html><title>STR</title>')).toBeNull();
    expect(readSleep(null)).toBeNull();
    expect(readSleep({ ok: true })).toBeNull();
  });

  it('sends minutes and the group flag, 0 to cancel (never a group cancel)', () => {
    expect(sleepBody(30, true)).toEqual({ minutes: 30, group: true });
    expect(sleepBody(15, false)).toEqual({ minutes: 15, group: false });
    expect(sleepBody(0, true)).toEqual({ minutes: 0, group: false });
    expect(sleepBody(-3)).toEqual({ minutes: 0, group: false });
  });
});

describe('the remaining time', () => {
  const armed = (sec, group = false) => entryFrom({ active: true, remainingSec: sec, minutes: 30, group }, NOW);

  it('is a deadline counted down here, not asked for again', () => {
    const e = armed(23 * 60);
    expect(e.endsAt).toBe(NOW + 23 * 60 * 1000);
    expect(minutesLeft(e, NOW)).toBe(23);
    expect(minutesLeft(e, NOW + 60_000)).toBe(22);
  });

  it('rounds up to whole minutes', () => {
    expect(minutesLeft(armed(22 * 60 + 1), NOW)).toBe(23);
    expect(leftText(armed(22 * 60 + 1), t, NOW)).toBe('Switches off in 23 min');
  });

  it('says "less than a minute" in the last minute', () => {
    expect(leftText(armed(59), t, NOW)).toBe('Switches off in less than a minute');
    expect(leftText(armed(59, true), t, NOW)).toBe('Switches the group off in less than a minute');
  });

  it('names the group when the whole group goes off', () => {
    expect(leftText(armed(600, true), t, NOW)).toBe('Switches the group off in 10 min');
  });

  it('in German, with the abbreviation the phone page uses', () => {
    setLocale('de');
    expect(leftText(armed(23 * 60), t, NOW)).toBe('Schaltet in 23 Min. aus');
    expect(leftText(armed(23 * 60, true), t, NOW)).toBe('Schaltet die Gruppe in 23 Min. aus');
  });

  it('is nothing once the deadline passed (the timer fired)', () => {
    const e = armed(60);
    expect(isArmed(e, NOW + 60_000)).toBe(false);
    expect(leftText(e, t, NOW + 61_000)).toBe('');
    expect(minutesLeft(e, NOW + 61_000)).toBe(0);
  });

  it('is nothing without a timer', () => {
    expect(isArmed(entryFrom({ active: false }, NOW), NOW)).toBe(false);
    expect(leftText(entryFrom(null, NOW), t, NOW)).toBe('');
  });
});

// A fake boxFetch: records the calls and answers like the agent.
function fakeAgent(answer) {
  const calls = [];
  const fetchFn = async (box, path, opts = {}) => {
    calls.push({ host: box.host, path, method: opts.method || 'GET', body: opts.body ? JSON.parse(opts.body) : null });
    const a = typeof answer === 'function' ? answer(opts) : answer;
    if (a instanceof Error) throw a;
    return { ok: a.status ? a.status < 300 : true, text: async () => (typeof a.body === 'string' ? a.body : JSON.stringify(a.body)) };
  };
  return { calls, fetchFn };
}
const BOX = { host: '192.0.2.10', port: 8888 };

describe('the calls', () => {
  it('reads the timer once and keeps it for both views', async () => {
    const { calls, fetchFn } = fakeAgent({ body: { active: true, remainingSec: 600, minutes: 15, group: false } });
    const seen = [];
    onSleepChange((h) => seen.push(h));
    expect(await loadSleep(BOX, fetchFn)).toBe('ok');
    expect(calls).toEqual([{ host: BOX.host, path: '/api/box/sleep', method: 'GET', body: null }]);
    expect(isArmed(sleepEntry(BOX.host))).toBe(true);
    expect(sleepEntry(BOX.host).minutes).toBe(15);
    expect(seen).toEqual([BOX.host]);
  });

  it('tells an agent without the timer from one that does not answer', async () => {
    expect(await loadSleep(BOX, fakeAgent({ body: '<!doctype html>' }).fetchFn)).toBe('unsupported');
    expect(await loadSleep(BOX, fakeAgent(new Error('refused')).fetchFn)).toBe('unreachable');
  });

  it('starts it with POST and the group flag, and takes the answer as the new state', async () => {
    const { calls, fetchFn } = fakeAgent({ body: { active: true, remainingSec: 2700, minutes: 45, group: true } });
    expect(await setSleep(BOX, 45, true, fetchFn)).toBe(true);
    expect(calls[0]).toMatchObject({ method: 'POST', path: '/api/box/sleep', body: { minutes: 45, group: true } });
    expect(minutesLeft(sleepEntry(BOX.host))).toBe(45);
    expect(sleepEntry(BOX.host).group).toBe(true);
  });

  it('cancels with minutes 0', async () => {
    const { calls, fetchFn } = fakeAgent((opts) => ({ body: opts.method === 'POST' ? { active: false } : { active: true, remainingSec: 300, minutes: 15 } }));
    await loadSleep(BOX, fetchFn);
    expect(await setSleep(BOX, 0, false, fetchFn)).toBe(true);
    expect(calls[1].body).toEqual({ minutes: 0, group: false });
    expect(isArmed(sleepEntry(BOX.host))).toBe(false);
  });

  it('never reports a start the speaker did not take', async () => {
    // An older agent answers its web UI with 200.
    expect(await setSleep(BOX, 30, false, fakeAgent({ body: '<!doctype html>' }).fetchFn)).toBe(false);
    // A start answered with no timer running.
    expect(await setSleep(BOX, 30, false, fakeAgent({ body: { active: false } }).fetchFn)).toBe(false);
    expect(await setSleep(BOX, 30, false, fakeAgent({ status: 400, body: 'minutes must be 1..720' }).fetchFn)).toBe(false);
    expect(await setSleep(BOX, 30, false, fakeAgent(new Error('timeout')).fetchFn)).toBe(false);
    expect(isArmed(sleepEntry(BOX.host))).toBe(false);
  });

  it('repaints once a minute while a timer runs and something shows it, without a request', async () => {
    vi.useFakeTimers();
    const { calls, fetchFn } = fakeAgent({ body: { active: true, remainingSec: 150, minutes: 15 } });
    const seen = [];
    onSleepChange((h) => seen.push(h));
    await loadSleep(BOX, fetchFn);
    vi.advanceTimersByTime(60_000);
    vi.advanceTimersByTime(60_000);
    expect(seen).toEqual([BOX.host, '', '']);
    // The deadline passes: one last repaint, then the ticker stops itself.
    vi.advanceTimersByTime(60_000);
    vi.advanceTimersByTime(5 * 60_000);
    expect(seen).toEqual([BOX.host, '', '', '']);
    expect(calls).toHaveLength(1);
  });

  it('has no ticker when nothing shows the timer', async () => {
    vi.useFakeTimers();
    const { fetchFn } = fakeAgent({ body: { active: true, remainingSec: 600, minutes: 15 } });
    await loadSleep(BOX, fetchFn);
    expect(vi.getTimerCount()).toBe(0);
  });
});
