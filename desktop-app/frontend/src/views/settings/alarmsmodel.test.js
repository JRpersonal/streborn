// The alarm clock in Speaker settings (#2090): the document handling and the
// revision handshake it shares with the phone page (#1918).
import { describe, it, expect } from 'vitest';
import {
  DAY_ORDER, newAlarm, dayNames, daysLabel, hhmm, parseHHMM, readDoc, putBody, indexById,
  commitChange, refusalText, offChoices, offLabel, offAtDefault, draftProblem, keyIsEmptyIn,
  presetName, todayISO, addSkipDay, removeSkipDay, saveAlarm, deleteAlarm, setEnabled, fadeInUsable,
  addDaysISO, skipRangeDays, skipRuns, skipRangeProblem, addSkipRange, removeSkipRange, runEndLabel, runLabel, volumeOverMax, slotOnOther, copyAlarm,
} from './alarmsmodel.js';

const doc = (over = {}) => ({
  zone: 'Europe/Berlin',
  alarms: [
    { id: 'a1', enabled: true, hour: 6, minute: 45, days: [1, 2, 3, 4, 5], slot: 2, volume: 20 },
    { id: 'a2', enabled: false, hour: 9, minute: 0, days: [0, 6], slot: 1 },
  ],
  skipDates: ['2026-12-24'],
  rev: 7,
  status: { clockTrusted: true },
  ...over,
});

describe('days and times', () => {
  it('shows the week Monday first but stores Sunday as 0', () => {
    expect(DAY_ORDER).toEqual([1, 2, 3, 4, 5, 6, 0]);
    const names = dayNames('So Mo Di Mi Do Fr Sa');
    expect(daysLabel({ days: [0, 6, 1] }, names)).toBe('Mo Sa So');
  });

  it('falls back to English day names when the translation is broken', () => {
    expect(dayNames('Mo Di')).toEqual(['Su', 'Mo', 'Tu', 'We', 'Th', 'Fr', 'Sa']);
  });

  it('round-trips a time input value', () => {
    expect(hhmm({ hour: 7, minute: 5 })).toBe('07:05');
    expect(parseHHMM('07:05')).toEqual({ hour: 7, minute: 5 });
    expect(parseHHMM('25:00')).toBeNull();
    expect(parseHHMM('')).toBeNull();
  });

  it('starts a new alarm like the phone page does', () => {
    expect(newAlarm()).toEqual({ id: '', enabled: true, hour: 7, minute: 0, days: [1, 2, 3, 4, 5], slot: 1, volume: 0, autoOff: 60, snooze: 9, fadeIn: true });
  });
});

describe('fade in (#1994)', () => {
  it('is usable only with a volume to rise to', () => {
    expect(fadeInUsable(25)).toBe(true);
    expect(fadeInUsable('1')).toBe(true);
    expect(fadeInUsable(0)).toBe(false);
    expect(fadeInUsable('')).toBe(false);
    expect(fadeInUsable(undefined)).toBe(false);
  });

  it('keeps an old alarm without the field as it is on save', () => {
    const d = doc();
    saveAlarm({ ...d.alarms[0], hour: 7 }, false)(d);
    expect('fadeIn' in d.alarms[0]).toBe(false);
    saveAlarm({ ...d.alarms[0], fadeIn: true }, false)(d);
    expect(d.alarms[0].fadeIn).toBe(true);
  });
});

describe('the document', () => {
  it('reads an old agent answering with its web page as "no alarm clock"', () => {
    expect(readDoc('<!doctype html>...')).toBeNull();
    expect(readDoc({})).toBeNull();
  });

  it('keeps rev null for an agent from before revisions', () => {
    expect(readDoc({ zone: '', alarms: [] }).rev).toBeNull();
    expect(readDoc(doc()).rev).toBe(7);
  });

  it('sends the revision, the skip days and its own zone only when the speaker has none', () => {
    expect(putBody(doc(), 'America/New_York')).toEqual({ zone: 'Europe/Berlin', alarms: doc().alarms, skipDates: ['2026-12-24'], rev: 7 });
    const b = putBody(readDoc({ zone: '', alarms: [] }), 'America/New_York');
    expect(b).toEqual({ zone: 'America/New_York', alarms: [], skipDates: [] });
    expect('rev' in b).toBe(false);
  });

  it('finds alarms by id, never by position', () => {
    expect(indexById(doc(), 'a2')).toBe(1);
    expect(indexById(doc(), 'nope')).toBe(-1);
    expect(indexById(doc(), '')).toBe(-1);
  });
});

describe('commitChange', () => {
  it('saves the change and takes the speaker\'s answer as the new document', async () => {
    const sent = [];
    const put = async (body) => { sent.push(body); return { status: 200, data: { ...body, rev: 8, status: {} } }; };
    const r = await commitChange(readDoc(doc()), setEnabled('a2', true), put, '');
    expect(r.ok).toBe(true);
    expect(sent).toHaveLength(1);
    expect(sent[0].alarms[1].enabled).toBe(true);
    expect(r.doc.rev).toBe(8);
  });

  it('does not touch the original document', async () => {
    const d = readDoc(doc());
    await commitChange(d, setEnabled('a2', true), async (body) => ({ status: 200, data: body }), '');
    expect(d.alarms[1].enabled).toBe(false);
  });

  it('re-applies the change to the newer document after a 409 (#1918)', async () => {
    // Another editor deleted a1 and moved to rev 9 in the meantime.
    const newer = doc({ alarms: [doc().alarms[1]], rev: 9 });
    const sent = [];
    const put = async (body) => {
      sent.push(body);
      if (sent.length === 1) return { status: 409, data: newer };
      return { status: 200, data: { ...body, rev: 10 } };
    };
    const r = await commitChange(readDoc(doc()), setEnabled('a2', true), put, '');
    expect(r.ok).toBe(true);
    expect(sent).toHaveLength(2);
    expect(sent[1].rev).toBe(9);
    expect(sent[1].alarms).toHaveLength(1);
    expect(sent[1].alarms[0]).toMatchObject({ id: 'a2', enabled: true });
  });

  it('stops when the alarm is gone in the newer document', async () => {
    const newer = doc({ alarms: [], rev: 9 });
    let calls = 0;
    const put = async () => { calls++; return { status: 409, data: newer }; };
    const r = await commitChange(readDoc(doc()), setEnabled('a1', false), put, '');
    expect(calls).toBe(1);
    expect(r.unchanged).toBe(true);
    expect(r.doc.alarms).toEqual([]);
  });

  it('reports a refusal and keeps the old document', async () => {
    const d = readDoc(doc());
    const r = await commitChange(d, deleteAlarm('a1'), async () => ({ status: 400, data: 'key 3 is empty\n' }), '');
    expect(r.ok).toBe(false);
    expect(r.doc).toBe(d);
    expect(refusalText(r.status, r.data)).toBe('Key 3 is empty');
  });

  it('sends nothing when there is nothing to change', async () => {
    let calls = 0;
    const r = await commitChange(readDoc(doc()), deleteAlarm('nope'), async () => { calls++; return { status: 200 }; }, '');
    expect(calls).toBe(0);
    expect(r.unchanged).toBe(true);
  });
});

describe('the changes', () => {
  it('saves a new alarm at the end and an edited one in place', () => {
    const d = readDoc(doc());
    saveAlarm({ ...newAlarm(), hour: 5 }, true)(d);
    expect(d.alarms).toHaveLength(3);
    saveAlarm({ ...d.alarms[0], hour: 8 }, false)(d);
    expect(d.alarms[0].hour).toBe(8);
    expect(d.alarms).toHaveLength(3);
  });

  it('brings an alarm back that another editor deleted while it was edited', () => {
    const d = readDoc(doc({ alarms: [] }));
    saveAlarm(doc().alarms[0], false)(d);
    expect(d.alarms.map((a) => a.id)).toEqual(['a1']);
  });

  it('adds and removes skip days by the day, sorted', () => {
    const d = readDoc(doc());
    expect(addSkipDay('2026-12-01')(d)).toBe(true);
    expect(d.skipDates).toEqual(['2026-12-01', '2026-12-24']);
    expect(addSkipDay('2026-12-01')(d)).toBe(false);
    expect(removeSkipDay('2026-12-24')(d)).toBe(true);
    expect(removeSkipDay('2026-12-24')(d)).toBe(false);
    expect(d.skipDates).toEqual(['2026-12-01']);
  });
});

describe('the editor', () => {
  const t = (k, p) => (k === 'alarms.offHours' ? `${p.n} h` : `${p.n} min`);

  it('keeps a switch-off value outside the steps instead of resetting it', () => {
    expect(offChoices(0)).toEqual([15, 30, 60, 120, 240, 480, 720]);
    expect(offChoices(90)).toEqual([15, 30, 60, 90, 120, 240, 480, 720]);
    expect(offLabel(120, t)).toBe('2 h');
    expect(offLabel(90, t)).toBe('90 min');
  });

  it('starts the switch-off time an hour after the alarm', () => {
    expect(offAtDefault({ hour: 23, minute: 30 })).toBe('00:30');
  });

  it('refuses a draft without days or on a known empty key', () => {
    const empty = (slot) => slot === 3;
    expect(draftProblem({ days: [], slot: 1 }, empty)).toBe('alarms.fail');
    expect(draftProblem({ days: [1], slot: 3 }, empty)).toBe('alarms.keyEmptyFail');
    expect(draftProblem({ days: [1], slot: 1 }, empty)).toBe('');
  });

  it('treats a key as empty only once the key list is known', () => {
    expect(keyIsEmptyIn(null, 3)).toBe(false);
    expect(keyIsEmptyIn([{ slot: 1, name: 'NDR 1' }], 3)).toBe(true);
    expect(keyIsEmptyIn([{ slot: 3, name: 'NDR 1' }], 3)).toBe(false);
    expect(presetName([{ slot: 3, name: 'NDR 1' }], 3)).toBe('NDR 1');
    expect(presetName(null, 3)).toBe('');
  });

  it('takes today from the speaker\'s zone', () => {
    // 23:30 UTC is already the next day in Berlin.
    const now = new Date(Date.UTC(2026, 10, 24, 23, 30));
    expect(todayISO('Europe/Berlin', now)).toBe('2026-11-25');
    expect(todayISO('UTC', now)).toBe('2026-11-24');
  });
});

// Ranges of days without an alarm (Ideas discussion #2312).
describe('skip ranges', () => {
  it('counts days across a month, a year and a leap day', () => {
    expect(addDaysISO('2026-12-31', 1)).toBe('2027-01-01');
    expect(addDaysISO('2028-02-28', 1)).toBe('2028-02-29');
    // The day DST ends in Berlin is a day like any other here.
    expect(addDaysISO('2026-10-24', 2)).toBe('2026-10-26');
    expect(addDaysISO('2026-02-30', 1)).toBe('');
  });

  it('expands a range into its days, both ends included', () => {
    const days = skipRangeDays('2026-12-24', '2027-01-06');
    expect(days).toHaveLength(14);
    expect(days[0]).toBe('2026-12-24');
    expect(days[13]).toBe('2027-01-06');
    expect(skipRangeDays('2026-12-24', '')).toEqual(['2026-12-24']);
    expect(skipRangeDays('2026-12-24', '2026-12-24')).toEqual(['2026-12-24']);
    expect(skipRangeDays('2026-12-24', '2026-12-23')).toEqual([]);
    expect(skipRangeDays('24.12.2026', '')).toEqual([]);
  });

  it('groups consecutive days into runs', () => {
    const runs = skipRuns(['2027-01-01', '2026-12-24', '2026-12-25', '2026-12-26', '2026-12-31', '2026-12-25']);
    expect(runs.map((r) => [r.from, r.to, r.days.length])).toEqual([
      ['2026-12-24', '2026-12-26', 3],
      ['2026-12-31', '2027-01-01', 2],
    ]);
    expect(skipRuns([])).toEqual([]);
    expect(skipRuns(undefined)).toEqual([]);
    expect(skipRuns(['2026-12-24'])).toEqual([{ from: '2026-12-24', to: '2026-12-24', days: ['2026-12-24'] }]);
  });

  it('refuses a range that ends before it starts', () => {
    expect(skipRangeProblem([], '2026-12-24', '2026-12-20', '2026-12-01', 120)).toEqual({ key: 'alarms.skipOrder', vars: {} });
    expect(skipRangeProblem([], '', '', '2026-12-01', 120)).toEqual({ key: '', vars: {} });
  });

  it('counts the cap over the list after the save, overlaps once', () => {
    const have = skipRangeDays('2026-12-01', '2026-12-10'); // 10 days
    // 20 days, 5 of them already on the list: 25 in all.
    expect(skipRangeProblem(have, '2026-12-06', '2026-12-25', '2026-12-01', 25)).toBeNull();
    expect(skipRangeProblem(have, '2026-12-06', '2026-12-26', '2026-12-01', 25))
      .toEqual({ key: 'alarms.skipRangeFull', vars: { total: 26, n: 25 } });
    // Past days do not count: they are left out of the save.
    expect(skipRangeProblem([], '2026-11-01', '2026-12-05', '2026-12-01', 5)).toBeNull();
    expect(skipRangeProblem([], '2026-11-01', '2026-12-06', '2026-12-01', 5)).not.toBeNull();
  });

  it('adds a range by its days, sorted, leaving out the past', () => {
    const d = { skipDates: ['2026-12-24', '2027-02-01'] };
    expect(addSkipRange('2026-12-20', '2026-12-27', '2026-12-22')(d)).toBe(true);
    expect(d.skipDates).toEqual(['2026-12-22', '2026-12-23', '2026-12-24', '2026-12-25', '2026-12-26', '2026-12-27', '2027-02-01']);
    // Nothing new: no save.
    expect(addSkipRange('2026-12-23', '2026-12-25', '2026-12-22')(d)).toBe(false);
    // A single day, To left empty.
    expect(addSkipRange('2027-03-01', '', '2026-12-22')(d)).toBe(true);
    expect(d.skipDates.at(-1)).toBe('2027-03-01');
  });

  it('removes a whole run at once and leaves the rest', () => {
    const d = { skipDates: ['2026-12-23', '2026-12-24', '2026-12-25', '2026-12-31'] };
    expect(removeSkipRange('2026-12-23', '2026-12-25')(d)).toBe(true);
    expect(d.skipDates).toEqual(['2026-12-31']);
    expect(removeSkipRange('2026-12-23', '2026-12-25')(d)).toBe(false);
  });

  it('still applies after a 409 brought a list with more days in the range', async () => {
    const newer = doc({ skipDates: ['2026-12-24', '2026-12-25', '2026-12-26'], rev: 9 });
    const sent = [];
    const put = async (body) => {
      sent.push(body);
      if (body.rev === 7) return { status: 409, data: newer };
      return { status: 200, data: { ...body, rev: 10, status: {} } };
    };
    const r = await commitChange(readDoc(doc()), removeSkipRange('2026-12-24', '2026-12-26'), put, '');
    expect(r.ok).toBe(true);
    expect(sent[1].skipDates).toEqual([]);
  });

  it('labels a run compactly and a single day the long way', () => {
    const t = (key, vars) => (key === 'alarms.skipRange' ? `${vars.from} to ${vars.to}` : key);
    expect(runEndLabel('2026-12-24', 'de-DE')).toBe('24.12.');
    expect(runLabel({ from: '2026-12-24', to: '2027-01-06' }, 'de-DE', t)).toBe('24.12. to 6.1.');
    expect(runLabel({ from: '2026-12-24', to: '2026-12-24' }, 'de-DE', t)).toContain('2026');
  });
});

// What people miss about alarms (#3074).
describe('an alarm above the max volume', () => {
  it('counts only with a max volume set and a level above it', () => {
    expect(volumeOverMax('40', 30)).toBe(true);
    expect(volumeOverMax(30, 30)).toBe(false);
    expect(volumeOverMax(0, 30)).toBe(false); // "Leave as it is"
    expect(volumeOverMax(40, 0)).toBe(false); // off, or a speaker that does not report one
    expect(volumeOverMax(40, undefined)).toBe(false);
  });
});

describe('an alarm put onto another speaker of the group', () => {
  it('finds the key that holds the same there', () => {
    expect(slotOnOther({ slot: 2, action: 'same' }, null)).toBe(2);
    expect(slotOnOther({ slot: 2, action: 'onOtherKey', onSlot: 5 }, null)).toBe(5);
    // "copy" is an empty key, or the same station under another name.
    expect(slotOnOther({ slot: 2, action: 'copy' }, [{ slot: 2, name: 'NDR' }])).toBe(2);
    expect(slotOnOther({ slot: 2, action: 'copy' }, [{ slot: 1, name: 'NDR' }])).toBe(0);
    expect(slotOnOther({ slot: 2, action: 'replace' }, [{ slot: 2, name: 'Other' }])).toBe(0);
    expect(slotOnOther({ slot: 8, action: 'notKept' }, [])).toBe(0);
    expect(slotOnOther(undefined, [])).toBe(0);
  });

  const draft = { id: 'a9', enabled: true, hour: 7, minute: 30, days: [2, 1], slot: 4, volume: 25 };

  it('goes on as a new alarm, with no id of the speaker it came from', () => {
    const d = doc();
    copyAlarm(draft, 6, null)(d);
    expect(d.alarms).toHaveLength(3);
    expect(d.alarms[2]).toEqual({ ...draft, id: '', slot: 6 });
    expect(draft.slot).toBe(4);
  });

  it('updates the alarm already there at that time instead of adding a second', () => {
    const d = doc({ alarms: [{ id: 'b1', enabled: false, hour: 7, minute: 30, days: [1, 2], slot: 1 }] });
    copyAlarm(draft, 6, null)(d);
    expect(d.alarms).toEqual([{ ...draft, id: 'b1', slot: 6 }]);
  });

  it('moves the copy made before the time was changed, and no other alarm', () => {
    const before = { ...draft, hour: 7, minute: 0 };
    const d = doc({ alarms: [{ ...before, id: 'b1', slot: 6 }] });
    copyAlarm(draft, 6, before)(d);
    expect(d.alarms).toEqual([{ ...draft, id: 'b1', slot: 6 }]);
    const own = doc({ alarms: [{ ...before, id: 'b2', slot: 3 }] });
    copyAlarm(draft, 6, before)(own);
    expect(own.alarms.map((a) => a.id)).toEqual(['b2', '']);
  });
});
