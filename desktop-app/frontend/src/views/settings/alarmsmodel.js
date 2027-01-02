// views/settings/alarmsmodel.js: the pure half of the alarm clock in Speaker
// settings (discussion #2090: "set the alarm in the PC app too, not only on the
// speaker's page").
//
// The alarm clock runs on the speaker (internal/webui/alarms.go); the app and
// the phone page are two editors of the same document behind GET/PUT
// /api/alarms. Everything here follows the phone page's editor
// (internal/webui/assets/index.html, renderAlarms and friends) so the two
// agree: the same new-alarm defaults, the same switch-off steps, the same
// revision handshake (discussion #1918) so neither overwrites a change the
// other just made.
//
// No DOM and no api.js here, so all of it is unit-tested.

// Weekdays as the speaker stores them: 0 = Sunday, matching Go's time.Weekday.
// SHOWN Monday first, the way a European week reads (the phone does the same).
export const DAY_ORDER = Object.freeze([1, 2, 3, 4, 5, 6, 0]);

// The switch-off choices in minutes, up to the agent's MaxAutoOffMinutes (12 h).
export const OFF_STEPS = Object.freeze([15, 30, 60, 120, 240, 480, 720]);

// The snooze lengths the agent accepts (alarm.SnoozeChoices); 9 when unset.
export const SNOOZE_CHOICES = Object.freeze([5, 9, 10, 15]);
export const SNOOZE_DEFAULT = 9;

// What a fresh alarm starts as, the phone page's defaults. A new alarm fades in
// (Ideas discussion #1994); one saved before the option has no fadeIn field and
// rings at its volume at once, as it always did.
export function newAlarm() {
  return { id: '', enabled: true, hour: 7, minute: 0, days: [1, 2, 3, 4, 5], slot: 1, volume: 0, autoOff: 60, snooze: SNOOZE_DEFAULT, fadeIn: true };
}

// fadeInUsable says whether the fade-in can act at a volume: it rises to the
// alarm's volume, so with "Leave as it is" (0) there is nothing to rise to and
// the editor greys the option out.
export function fadeInUsable(volume) {
  return Number(volume) > 0;
}

// dayNames splits the translated "Su Mo Tu We Th Fr Sa" (Sunday first, as
// stored) into seven names, the English ones when the translation is broken.
export function dayNames(dow) {
  const n = String(dow || '').trim().split(/\s+/);
  return n.length === 7 ? n : ['Su', 'Mo', 'Tu', 'We', 'Th', 'Fr', 'Sa'];
}

// daysLabel is an alarm's days in display order: "Mo Tu We Th Fr".
export function daysLabel(a, names) {
  return [...((a && a.days) || [])]
    .sort((x, y) => DAY_ORDER.indexOf(x) - DAY_ORDER.indexOf(y))
    .map((d) => names[d])
    .filter(Boolean)
    .join(' ');
}

const pad2 = (n) => String(Number(n) || 0).padStart(2, '0');

// hhmm is the value of a time input, always 24 h "07:05".
export function hhmm(a) {
  return `${pad2(a && a.hour)}:${pad2(a && a.minute)}`;
}

// parseHHMM reads a time input's value; null when it is not a time.
export function parseHHMM(v) {
  const m = /^(\d{1,2}):(\d{2})/.exec(String(v || ''));
  if (!m) return null;
  const hour = Number(m[1]);
  const minute = Number(m[2]);
  if (hour > 23 || minute > 59) return null;
  return { hour, minute };
}

// timeLabel is an alarm's time the way the list shows it, 12 h or 24 h as the
// computer's own settings say (the convention the time input follows too).
export function timeLabel(a, locale) {
  try {
    const hc = new Intl.DateTimeFormat(locale, { hour: 'numeric' }).resolvedOptions().hourCycle;
    const hour = hc === 'h23' || hc === 'h24' ? '2-digit' : 'numeric';
    return new Intl.DateTimeFormat(locale, { hour, minute: '2-digit', timeZone: 'UTC' })
      .format(new Date(Date.UTC(2000, 0, 1, Number(a.hour) || 0, Number(a.minute) || 0)));
  } catch {
    return hhmm(a);
  }
}

// nextLabel is the next alarm for the "Next:" line, in the SPEAKER's zone (the
// zone the list's times are in), without seconds. Falls back to the
// computer's zone when this browser does not know the speaker's.
export function nextLabel(iso, zone, locale) {
  const when = new Date(iso);
  if (Number.isNaN(when.getTime())) return String(iso || '');
  const opts = { weekday: 'short', day: 'numeric', month: 'short', hour: 'numeric', minute: '2-digit' };
  if (zone) {
    try { return when.toLocaleString(locale, { ...opts, timeZone: zone }); } catch { /* unknown zone */ }
  }
  try { return when.toLocaleString(locale, opts); } catch { return when.toISOString(); }
}

// readDoc turns the speaker's answer into the editor's document, or null when
// it is not one. An agent from before the alarm clock answers /api/alarms with
// its whole web page as a string (the path falls through to the index), which
// must read as "no alarm clock here", not as a speaker without alarms.
export function readDoc(d) {
  if (!d || typeof d !== 'object' || !Array.isArray(d.alarms)) return null;
  return {
    zone: d.zone || '',
    alarms: d.alarms.map((a) => ({ ...a, days: Array.isArray(a.days) ? [...a.days] : [] })),
    skipDates: Array.isArray(d.skipDates) ? [...d.skipDates] : [],
    // null against an agent from before revisions: the save then goes
    // without one, the way the phone page always did.
    rev: typeof d.rev === 'number' ? d.rev : null,
    status: d.status && typeof d.status === 'object' ? d.status : {},
  };
}

// putBody is what a save sends: the whole document, the revision it was read
// at, and the computer's zone only when the speaker has none yet (so two
// editors in different places never keep re-homing each other's alarms).
// skipDates always goes along, [] included: the agent keeps its stored list
// only when the field is missing.
export function putBody(doc, localZone) {
  const body = { zone: doc.zone || localZone || '', alarms: doc.alarms, skipDates: doc.skipDates || [] };
  if (typeof doc.rev === 'number') body.rev = doc.rev;
  return body;
}

// indexById finds an alarm by id, -1 when the document has none such.
export function indexById(doc, id) {
  if (!id || !doc) return -1;
  return doc.alarms.findIndex((a) => a && a.id === id);
}

// commitChange saves ONE change the user made. change(doc) applies it to a
// copy of the document (by alarm id or by day, never by position) and returns
// false when there is nothing left to apply it to. put(body) sends the PUT and
// resolves to { status, data }.
//
// When another editor saved in between, the speaker answers 409 with its
// current document; the change is applied to that one and saved once more
// (discussion #1918: an alarm switched off in one app came back on when the
// other saved its stale copy).
//
// Resolves to { ok, doc, status, data, unchanged }: doc is the document the
// speaker now holds when ok.
export async function commitChange(doc, change, put, localZone) {
  let work = clone(doc);
  if (change(work) === false) return { ok: true, doc, unchanged: true };
  let r = await put(putBody(work, localZone));
  if (r && r.status === 409) {
    const fresh = readDoc(r.data);
    if (fresh) {
      work = clone(fresh);
      if (change(work) === false) return { ok: true, doc: fresh, unchanged: true };
      r = await put(putBody(work, localZone));
    }
  }
  const saved = r && r.status >= 200 && r.status < 300 ? readDoc(r.data) : null;
  return { ok: !!saved, doc: saved || doc, status: r ? r.status : 0, data: r ? r.data : null };
}

function clone(doc) {
  return JSON.parse(JSON.stringify({ zone: doc.zone, alarms: doc.alarms, skipDates: doc.skipDates, rev: doc.rev, status: doc.status }));
}

// refusalText is the speaker's reason for a 400, first letter upper case, or ''.
// It reaches the user verbatim (the agent writes it for that, e.g. an empty key).
export function refusalText(status, data) {
  if (status !== 400 || typeof data !== 'string') return '';
  const why = data.trim();
  return why ? why.charAt(0).toUpperCase() + why.slice(1) : '';
}

// offChoices is the switch-off list for an alarm: the fixed steps, plus a saved
// value outside them (set through the API) so opening and saving the alarm
// does not quietly reset it.
export function offChoices(saved) {
  const steps = [...OFF_STEPS];
  const n = Number(saved) || 0;
  if (n > 0 && !steps.includes(n)) steps.push(n);
  return steps.sort((x, y) => x - y);
}

// offLabel names one switch-off step with the translated "{n} min" / "{n} h".
export function offLabel(minutes, t) {
  const hours = minutes >= 60 && minutes % 60 === 0;
  return hours ? t('alarms.offHours', { n: minutes / 60 }) : t('alarms.offMin', { n: minutes });
}

// offAtDefault is where the "at a set time" switch-off starts: an hour after
// the alarm.
export function offAtDefault(a) {
  return `${pad2(((Number(a.hour) || 0) + 1) % 24)}:${pad2(a.minute)}`;
}

// draftProblem is why a draft cannot be saved yet, as an i18n key, or ''. The
// speaker refuses both too; saying so here names the fix one round trip
// earlier and keeps the editor open.
export function draftProblem(draft, keyIsEmpty) {
  if (!draft.days || !draft.days.length) return 'alarms.fail';
  if (keyIsEmpty(draft.slot)) return 'alarms.keyEmptyFail';
  return '';
}

// keyIsEmptyIn says whether a key is KNOWN to hold nothing. Until the key list
// has been read (presets null) it says false and the speaker's own check on
// save decides instead.
export function keyIsEmptyIn(presets, slot) {
  if (!Array.isArray(presets)) return false;
  return !presets.some((p) => p && Number(p.slot) === Number(slot));
}

// presetName is the station on a key, or '' when the list does not know it.
export function presetName(presets, slot) {
  if (!Array.isArray(presets)) return '';
  const p = presets.find((x) => x && Number(x.slot) === Number(slot));
  return (p && p.name) || '';
}

// todayISO is today in the SPEAKER's zone, the calendar it skips days by.
export function todayISO(zone, now = new Date()) {
  try {
    const opts = { year: 'numeric', month: '2-digit', day: '2-digit' };
    if (zone) opts.timeZone = zone;
    const p = new Intl.DateTimeFormat('en-CA', opts).formatToParts(now);
    const get = (type) => (p.find((x) => x.type === type) || {}).value || '';
    return `${get('year')}-${get('month')}-${get('day')}`;
  } catch {
    return `${now.getFullYear()}-${pad2(now.getMonth() + 1)}-${pad2(now.getDate())}`;
  }
}

// skipLabel shows a "2026-12-24" day as a short local date.
export function skipLabel(iso, locale) {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(String(iso));
  if (!m) return String(iso);
  const d = new Date(Number(m[1]), Number(m[2]) - 1, Number(m[3]));
  try {
    return d.toLocaleDateString(locale, { weekday: 'short', day: 'numeric', month: 'short', year: 'numeric' });
  } catch {
    return String(iso);
  }
}

// addSkipDay and removeSkipDay are the changes for commitChange: by the day,
// never by position, so they still apply after a 409 brought another list.
export function addSkipDay(iso) {
  return (doc) => {
    const list = [...(doc.skipDates || [])];
    if (list.includes(iso)) return false;
    list.push(iso);
    list.sort();
    doc.skipDates = list;
    return true;
  };
}

export function removeSkipDay(iso) {
  return (doc) => {
    const list = [...(doc.skipDates || [])];
    const i = list.indexOf(iso);
    if (i < 0) return false;
    list.splice(i, 1);
    doc.skipDates = list;
    return true;
  };
}

// Ranges of days without an alarm (Ideas discussion #2312: "pick whole weeks
// at once, not every day on its own").
//
// The speaker keeps single days, and a range is saved as the run of days it
// covers. That keeps the stored document what every editor already reads (an
// older app, a phone page still cached, the STR Remote apps), so none of them
// can drop or misread a range; only the cap went up (alarm.MaxSkipDates, 120).
// The list shows each run of consecutive days as one chip, so 14 days of
// holiday read "24.12. to 6.1." and go with one tap.

const ISO_DAY = /^(\d{4})-(\d{2})-(\d{2})$/;

// isoDay is a "2026-12-24" as a UTC midnight, or null when it is not a date.
// UTC so adding days never trips over a DST change.
function isoDay(iso) {
  const m = ISO_DAY.exec(String(iso || ''));
  if (!m) return null;
  const d = new Date(Date.UTC(Number(m[1]), Number(m[2]) - 1, Number(m[3])));
  return d.toISOString().slice(0, 10) === iso ? d : null;
}

// addDaysISO is the day n days after iso ("2026-12-31" + 1 = "2027-01-01").
export function addDaysISO(iso, n) {
  const d = isoDay(iso);
  if (!d) return '';
  d.setUTCDate(d.getUTCDate() + n);
  return d.toISOString().slice(0, 10);
}

// skipRangeDays is every day from `from` to `to`, both included; [] when
// either is not a date or `to` comes first. An empty `to` is the single day.
export function skipRangeDays(from, to) {
  const last = to || from;
  if (!isoDay(from) || !isoDay(last) || last < from) return [];
  const out = [];
  for (let day = from; day <= last; day = addDaysISO(day, 1)) out.push(day);
  return out;
}

// skipRuns groups a skip list into runs of consecutive days, sorted:
// [{ from, to, days }]. A run of one day has from === to.
export function skipRuns(list) {
  const days = [...new Set((list || []).filter((d) => isoDay(d)))].sort();
  const runs = [];
  for (const day of days) {
    const last = runs[runs.length - 1];
    if (last && addDaysISO(last.to, 1) === day) {
      last.to = day;
      last.days.push(day);
    } else {
      runs.push({ from: day, to: day, days: [day] });
    }
  }
  return runs;
}

// skipRangeProblem checks a range before it is saved: { key, vars } naming
// what is wrong as an i18n key (an empty key for input that is not a date at
// all, which the date fields never produce), or null when it can go. today trims the
// range (a past day would only drop off on the speaker), max is the speaker's
// cap counted over the list as it would be AFTER the save, so a range that
// overlaps days already on it is not refused for them.
export function skipRangeProblem(list, from, to, today, max) {
  if (!isoDay(from) || (to && !isoDay(to))) return { key: '', vars: {} };
  if (to && to < from) return { key: 'alarms.skipOrder', vars: {} };
  const days = skipRangeDays(from < today ? today : from, to || from);
  const have = new Set(list || []);
  const total = have.size + days.filter((d) => !have.has(d)).length;
  if (total > max) return { key: 'alarms.skipRangeFull', vars: { total, n: max } };
  return null;
}

// addSkipRange and removeSkipRange are the changes for commitChange, by the
// days themselves, so they still apply after a 409 brought another list.
// Days before today are left out: the speaker would drop them anyway.
export function addSkipRange(from, to, today) {
  return (doc) => {
    const days = skipRangeDays(today && from < today ? today : from, to || from);
    const have = new Set(doc.skipDates || []);
    const add = days.filter((d) => !have.has(d));
    if (!add.length) return false;
    doc.skipDates = [...have, ...add].sort();
    return true;
  };
}

export function removeSkipRange(from, to) {
  return (doc) => {
    const list = doc.skipDates || [];
    const kept = list.filter((d) => d < from || d > (to || from));
    if (kept.length === list.length) return false;
    doc.skipDates = kept;
    return true;
  };
}

// runEndLabel is one end of a range as day and month only, the way a date is
// written by hand: "24.12." in German, "12/24" in US English.
export function runEndLabel(iso, locale) {
  const d = isoDay(iso);
  if (!d) return String(iso);
  try {
    return d.toLocaleDateString(locale, { day: 'numeric', month: 'numeric', timeZone: 'UTC' });
  } catch {
    return String(iso);
  }
}

// runLabel names a run in the list: a single day the long way skipLabel
// writes it, a range compactly with the translated "{from} to {to}".
export function runLabel(run, locale, t) {
  if (run.from === run.to) return skipLabel(run.from, locale);
  return t('alarms.skipRange', { from: runEndLabel(run.from, locale), to: runEndLabel(run.to, locale) });
}

// saveAlarm puts a draft back: in place by id, or appended when it is new or
// was deleted from another editor meanwhile (saving is what the user asked for).
export function saveAlarm(draft, isNew) {
  return (doc) => {
    const copy = JSON.parse(JSON.stringify(draft));
    const i = isNew ? -1 : indexById(doc, draft.id);
    if (i >= 0) doc.alarms[i] = copy;
    else doc.alarms.push(copy);
    return true;
  };
}

// volumeOverMax says whether an alarm's volume is above the speaker's max volume
// (0: none set, or a speaker that does not report one), which the speaker then
// stops at.
export function volumeOverMax(volume, max) {
  return Number(max) > 0 && Number(volume) > Number(max);
}

// slotOnOther is the key of another speaker that holds what this alarm plays,
// or 0 when none does. step is PreviewPresetKeyCopy's answer for the alarm's key,
// the same comparison a copy of keys makes. It says "copy" for an empty key and
// for the same station under another name alike, so that speaker's keys decide.
export function slotOnOther(step, otherPresets) {
  if (!step) return 0;
  if (step.action === 'same') return Number(step.slot) || 0;
  if (step.action === 'onOtherKey') return Number(step.onSlot) || 0;
  if (step.action === 'copy' && presetName(otherPresets, step.slot)) return Number(step.slot);
  return 0;
}

// copyAlarm is the change that puts an alarm onto ANOTHER speaker ("Also on
// ..."), on its key slot. before is the alarm as it was before this edit, null
// for a new one. An alarm that speaker already has at the same time on the same
// days is brought in line instead of doubled, and so is the copy made from
// before the edit: same old time, same days, same key.
export function copyAlarm(draft, slot, before) {
  const days = (a) => [...((a && a.days) || [])].sort().join();
  const sameTime = (a, b) => !!b && a.hour === b.hour && a.minute === b.minute && days(a) === days(b);
  return (doc) => {
    const copy = { ...JSON.parse(JSON.stringify(draft)), id: '', slot };
    let i = doc.alarms.findIndex((a) => sameTime(a, draft));
    if (i < 0) i = doc.alarms.findIndex((a) => sameTime(a, before) && Number(a.slot) === Number(slot));
    if (i >= 0) doc.alarms[i] = { ...copy, id: doc.alarms[i].id };
    else doc.alarms.push(copy);
    return true;
  };
}

export function deleteAlarm(id) {
  return (doc) => {
    const i = indexById(doc, id);
    if (i < 0) return false;
    doc.alarms.splice(i, 1);
    return true;
  };
}

export function setEnabled(id, on) {
  return (doc) => {
    const i = indexById(doc, id);
    if (i < 0) return false;
    doc.alarms[i].enabled = !!on;
    return true;
  };
}
