// views/settings/alarms.js: the alarm clock in Speaker settings (discussion
// #2090). Until now alarms could only be set on the speaker's own phone page;
// this is the same editor in the app, against the same agent endpoint
// (GET/PUT /api/alarms), so both always show the same alarms. The scheduler
// runs on the speaker: nothing here has to be open when an alarm goes off.
//
// The logic (document handling, the 409 retry, labels) lives in
// alarmsmodel.js and is unit-tested; this file only draws and wires.

import { escapeHtml, escapeAttr } from '../../utils.js';
import { TRASH_ICON } from '../../glyphs.js';
import { t, getLocale } from '../../i18n/index.js';
import { state } from '../../state.js';
import { boxFetch, GetPresets, PreviewPresetKeyCopy } from '../../api.js';
import { boxUnreachable, fetchZoneLive, groupPeersOf, onZoneLive } from '../../groups.js';
import { ROW_SIZE, boxPresetRows, keyLabel, keyNum } from '../../presetrows.js';
import { reportDone, reportError, revealInSettings, settingsBoxLabel } from './shared.js';
import { onMaxVolume } from './basics.js';
import {
  DAY_ORDER, SNOOZE_CHOICES, SNOOZE_DEFAULT,
  newAlarm, dayNames, daysLabel, hhmm, parseHHMM, timeLabel, nextLabel,
  readDoc, commitChange, refusalText, offChoices, offLabel, offAtDefault,
  draftProblem, keyIsEmptyIn, presetName, todayISO, skipLabel, fadeInUsable,
  removeSkipDay, saveAlarm, deleteAlarm, setEnabled,
  skipRuns, skipRangeProblem, addSkipRange, removeSkipRange, runLabel,
  volumeOverMax, slotOnOther, copyAlarm,
} from './alarmsmodel.js';
import './alarms.css';

// One speaker's editor at a time, like the rest of Speaker settings.
// also: the addresses of the group members the open alarm is to go onto as well.
let cur = { box: null, doc: null, presets: null, draft: null, isNew: false, busy: false, gen: 0, also: new Set() };
// The speaker's max volume, 0 for none (basics.js, from the same page).
let maxVolume = 0;

export function renderAlarmSections(ctx) {
  const { box } = ctx;
  // A stock speaker has no agent and so no alarm clock.
  if (!box || box.kind === 'stock') return { group: 'alarms', html: '' };
  return {
    group: 'alarms',
    html: `
    <div data-ui2-sec="alarms" class="settings-section" id="alarmsSection">
      <h3>${escapeHtml(t('alarms.heading'))}</h3>
      <div class="alarms-warn" id="alarmsWarn" hidden></div>
      <div class="muted small" id="alarmsSum">${escapeHtml(t('common.loading'))}</div>
      <div id="alarmsList" class="alarms-list"></div>
      <div class="alarms-msg" id="alarmsMsg" role="status" hidden></div>
      <div class="setting-row" id="alarmsAddRow" hidden>
        <button class="btn btn-mini" type="button" id="alarmsAdd">${escapeHtml(t('alarms.add'))}</button>
      </div>
      <div id="alarmsSkip"></div>
      <small class="muted small" id="alarmsZone"></small>
      <small class="muted small">${escapeHtml(t('alarms.help'))}</small>
    </div>`,
  };
}

export function wireAlarmSections(ctx) {
  const section = document.getElementById('alarmsSection');
  if (!section) return;
  cur = { box: ctx.box, doc: null, presets: null, draft: null, isNew: false, busy: false, gen: cur.gen + 1, also: new Set() };
  onMaxVolume((v) => { maxVolume = v; paintMaxHint(); });
  const gen = cur.gen;
  const add = document.getElementById('alarmsAdd');
  if (add) add.onclick = () => {
    openEditor(newAlarm(), true);
  };
  load(gen);
}

function openEditor(draft, isNew) {
  cur.draft = draft;
  cur.isNew = isNew;
  cur.also = new Set();
  paint();
  // The group hint needs the groups as they are now; the lists that read them
  // all the time answer within this age (onZoneLive below repaints).
  fetchZoneLive(state.boxes || [], { maxAgeMs: 8000, minBoxes: 2 }).catch(() => {});
}

// An alarm set louder than the speaker's max volume stays at that level: say so
// where the volume is picked, with the way to the setting (#3074).
function paintMaxHint() {
  const el = document.getElementById('alarmsMaxHint');
  const vol = document.getElementById('alarmsVol');
  if (!el || !vol) return;
  el.hidden = !volumeOverMax(vol.value, maxVolume);
  const text = el.querySelector('span');
  if (text) text.textContent = el.hidden ? '' : t('alarms.overMax', { n: maxVolume });
}

// An alarm wakes its own speaker only, also in a group (#3074). Said only where
// there is a group, with a button per member that puts the alarm there too.
function paintGroupHint() {
  const el = document.getElementById('alarmsGroupHint');
  if (!el || !cur.draft) return;
  const { grouped, peers } = groupPeersOf(cur.box, state.zoneLive || {}, state.boxes || []);
  const offer = peers.filter((b) => b.kind !== 'stock' && !boxUnreachable(b));
  // A speaker whose button is gone is not written to either.
  for (const host of cur.also) if (!offer.some((b) => b.host === host)) cur.also.delete(host);
  const html = !grouped ? '' : `<small class="muted small">${escapeHtml(t('alarms.groupOnly'))}</small>
    ${offer.length ? `<div class="alarms-days">${offer.map((b) => {
    const on = cur.also.has(b.host);
    return `<button class="btn btn-mini toggle-btn${on ? ' active' : ''}" type="button" data-alarm-also="${escapeAttr(b.host)}" aria-pressed="${on}">${escapeHtml(t('alarms.alsoOn', { name: settingsBoxLabel(b) }))}</button>`;
  }).join('')}</div>` : ''}`;
  el.hidden = !grouped;
  // Every zone round comes by here: nothing is redrawn under a finger or the
  // keyboard focus unless the group changed.
  if (el.dataset.drawn === html) return;
  el.dataset.drawn = html;
  el.innerHTML = html;
  el.querySelectorAll('[data-alarm-also]').forEach((b) => {
    b.onclick = () => {
      const host = b.dataset.alarmAlso;
      const on = !cur.also.has(host);
      if (on) cur.also.add(host); else cur.also.delete(host);
      paintGroupHint();
      const again = [...el.querySelectorAll('[data-alarm-also]')].find((x) => x.dataset.alarmAlso === host);
      if (again) again.focus();
    };
  });
}
onZoneLive(paintGroupHint);

// copyToOther puts the saved alarm onto one more speaker and answers why it is
// not there, '' when it is. It rings a key, so that speaker needs one with the
// same station or music; its number may differ.
async function copyToOther(from, to, draft, before) {
  const unreachable = t('alarms.unreachable');
  try {
    const preview = await PreviewPresetKeyCopy(from.host, from.port, to.host, to.port, [draft.slot]);
    const step = ((preview && preview.steps) || [])[0];
    const keys = step && step.action === 'copy' ? await GetPresets(to.host, to.port) : null;
    const slot = slotOnOther(step, keys);
    if (!slot) return t('alarms.alsoNoKey');
    const doc = readDoc(await readBody(await boxFetch(to, '/api/alarms')));
    if (!doc) return t('alarms.unsupported');
    const res = await commitChange(doc, copyAlarm(draft, slot, before), (body) => put(body, to), localZone());
    return res.ok ? '' : refusalText(res.status, res.data) || unreachable;
  } catch {
    return unreachable;
  }
}

// copyToOthers does that for every speaker picked and answers the sentences
// about those that did not take it.
async function copyToOthers(draft, before) {
  const from = cur.box;
  const targets = (state.boxes || []).filter((b) => b && cur.also.has(b.host));
  const lines = await Promise.all(targets.map(async (to) => {
    const why = await copyToOther(from, to, draft, before);
    return why && `${t('alarms.alsoFail', { name: settingsBoxLabel(to) })} ${why}`;
  }));
  return lines.filter(Boolean).join(' ');
}

async function load(gen) {
  const box = cur.box;
  // The key names come with the presets; the editor works without them (the
  // speaker checks an empty key itself on save), so this never blocks.
  GetPresets(box.host, box.port).then((list) => {
    if (gen !== cur.gen) return;
    cur.presets = Array.isArray(list) ? list : null;
    paint();
  }).catch(() => {});
  let doc = null;
  let reached = true;
  try {
    const r = await boxFetch(box, '/api/alarms');
    doc = readDoc(await readBody(r));
  } catch {
    reached = false;
  }
  if (gen !== cur.gen) return;
  const sum = document.getElementById('alarmsSum');
  if (!doc) {
    if (sum) sum.textContent = t(reached ? 'alarms.unsupported' : 'alarms.unreachable');
    return;
  }
  cur.doc = doc;
  paint();
}

// readBody reads an agent answer: JSON for the document (200 and 409), the
// speaker's own sentence for a refusal (400).
async function readBody(r) {
  const text = await r.text();
  try { return JSON.parse(text); } catch { return text; }
}

async function put(body, box = cur.box) {
  const r = await boxFetch(box, '/api/alarms', {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
  });
  return { status: r.status, data: await readBody(r) };
}

function localZone() {
  try { return Intl.DateTimeFormat().resolvedOptions().timeZone || ''; } catch { return ''; }
}

// commit saves one change and repaints from what the speaker now holds. A save
// that failed must never look like one that worked: the card goes back to the
// speaker's document and says why.
async function commit(change, anchor) {
  if (!cur.doc || cur.busy) return false;
  cur.busy = true;
  const gen = cur.gen;
  let res;
  try {
    res = await commitChange(cur.doc, change, (body) => put(body), localZone());
  } catch (e) {
    cur.busy = false;
    if (gen === cur.gen) reportError(anchor, t('alarms.unreachable'));
    return false;
  }
  cur.busy = false;
  if (gen !== cur.gen) return false;
  cur.doc = res.doc;
  if (!res.ok) {
    const why = refusalText(res.status, res.data);
    reportError(anchor, why ? `${t('alarms.fail')} ${why}` : t('alarms.fail'));
    paint();
    return false;
  }
  if (!res.unchanged) reportDone(anchor, t('alarms.saved'));
  return true;
}

// say puts a hint in the card itself: a missing day or an empty key is a fix
// the user makes right here, not an error worth a dialog.
function say(text) {
  const el = document.getElementById('alarmsMsg');
  if (!el) return;
  el.textContent = text || '';
  el.hidden = !text;
}

function keyName(slot) {
  const name = presetName(cur.presets, slot);
  const label = keyLabel(slot, t);
  if (keyIsEmptyIn(cur.presets, slot)) return t('alarms.keyEmpty', { n: keyNum(slot) });
  return name ? `${label} · ${name}` : label;
}

function paint() {
  say('');
  const doc = cur.doc;
  const list = document.getElementById('alarmsList');
  const sum = document.getElementById('alarmsSum');
  if (!doc || !list || !sum) return;
  const warn = document.getElementById('alarmsWarn');
  const zone = document.getElementById('alarmsZone');
  const addRow = document.getElementById('alarmsAddRow');
  const skip = document.getElementById('alarmsSkip');
  const st = doc.status || {};
  // The clock warning matters most: an alarm that cannot go off must never
  // look armed.
  if (warn) {
    warn.hidden = st.clockTrusted !== false;
    warn.textContent = st.clockTrusted === false ? t('alarms.clockBad') : '';
  }
  // Always shown: an empty zone silently means UTC, the one failure that looks
  // fine until an alarm rings an hour late.
  if (zone) zone.textContent = t('alarms.zone', { zone: doc.zone || 'UTC' });

  if (cur.draft) {
    sum.textContent = '';
    if (addRow) addRow.hidden = true;
    if (skip) skip.innerHTML = '';
    list.innerHTML = editorHtml(cur.draft);
    wireEditor();
    return;
  }
  if (addRow) addRow.hidden = false;
  const loc = getLocale();
  if (!doc.alarms.length) sum.textContent = t('alarms.none');
  else if (st.nextFire) sum.textContent = t('alarms.next', { when: nextLabel(st.nextFire, doc.zone, loc) });
  else sum.textContent = t('alarms.none');

  const names = dayNames(t('alarms.dow'));
  list.innerHTML = doc.alarms.map((a, i) => {
    const what = `${daysLabel(a, names)} · ${keyName(a.slot)}`;
    const time = timeLabel(a, loc);
    return `<div class="alarms-row">
      <label class="alarms-switch" title="${escapeAttr(t('alarms.enabledAria', { time }))}">
        <input type="checkbox" data-alarm-on="${i}"${a.enabled ? ' checked' : ''} aria-label="${escapeAttr(t('alarms.enabledAria', { time }))}">
      </label>
      <strong class="alarms-time">${escapeHtml(time)}</strong>
      <span class="alarms-what" title="${escapeAttr(what)}">${escapeHtml(what)}</span>
      <button class="btn btn-mini" type="button" data-alarm-edit="${i}">${escapeHtml(t('alarms.edit'))}</button>
    </div>`;
  }).join('');
  list.querySelectorAll('[data-alarm-edit]').forEach((b) => {
    b.onclick = () => {
      const a = cur.doc.alarms[Number(b.dataset.alarmEdit)];
      if (!a) return;
      openEditor(JSON.parse(JSON.stringify(a)), false);
    };
  });
  list.querySelectorAll('[data-alarm-on]').forEach((c) => {
    c.onchange = async () => {
      const a = cur.doc.alarms[Number(c.dataset.alarmOn)];
      if (!a) return;
      if (c.checked && keyIsEmptyIn(cur.presets, a.slot)) {
        // Switched on, it would be skipped when it comes due: say so instead.
        c.checked = false;
        say(t('alarms.keyEmptyFail', { n: keyNum(a.slot) }));
        return;
      }
      await commit(setEnabled(a.id, c.checked), c);
      paint();
    };
  });
  if (skip) {
    skip.innerHTML = skipHtml();
    wireSkip(skip);
  }
}

function editorHtml(a) {
  const names = dayNames(t('alarms.dow'));
  const days = DAY_ORDER.map((d) => {
    const on = (a.days || []).includes(d);
    return `<button class="btn btn-mini toggle-btn${on ? ' active' : ''}" type="button" data-alarm-day="${d}" aria-pressed="${on}">${escapeHtml(names[d])}</button>`;
  }).join('');
  const maxSlot = boxPresetRows(cur.box, cur.presets) * 6;
  const last = Math.max(maxSlot, Number(a.slot) || 1);
  let slots = '';
  for (let i = 1; i <= last; i++) {
    // Keys 11 to 66 stand under "Pressed twice", which says what they are.
    if (i === ROW_SIZE + 1) slots += `<optgroup label="${escapeAttr(t('ui2.speakers.keyEditor.rowTwice'))}">`;
    slots += `<option value="${i}"${Number(a.slot) === i ? ' selected' : ''}>${escapeHtml(keyName(i))}</option>`;
  }
  if (last > ROW_SIZE) slots += '</optgroup>';
  const savedOff = Number(a.autoOff) || 0;
  const offAt = String(a.offAt || '');
  let offs = `<option value="0"${!offAt && !savedOff ? ' selected' : ''}>${escapeHtml(t('alarms.offNever'))}</option>`;
  offs += offChoices(savedOff).map((n) =>
    `<option value="${n}"${!offAt && savedOff === n ? ' selected' : ''}>${escapeHtml(offLabel(n, t))}</option>`).join('');
  offs += `<option value="at"${offAt ? ' selected' : ''}>${escapeHtml(t('alarms.offAt'))}</option>`;
  const snoozeNow = Number(a.snooze) || SNOOZE_DEFAULT;
  const snoozes = SNOOZE_CHOICES.map((n) =>
    `<option value="${n}"${snoozeNow === n ? ' selected' : ''}>${escapeHtml(t('alarms.offMin', { n }))}</option>`).join('');
  const vol = Number(a.volume) || 0;
  return `<div class="alarms-editor">
    <div class="alarms-field">
      <label class="muted small" for="alarmsTime">${escapeHtml(t('alarms.time'))}</label>
      <input type="time" id="alarmsTime" value="${escapeAttr(hhmm(a))}">
    </div>
    <div class="alarms-field">
      <span class="muted small">${escapeHtml(t('alarms.days'))}</span>
      <div class="alarms-days" id="alarmsDays">${days}</div>
    </div>
    <div class="alarms-field">
      <label class="muted small" for="alarmsSlot">${escapeHtml(t('alarms.preset'))}</label>
      <select id="alarmsSlot">${slots}</select>
    </div>
    <div class="alarms-field">
      <label class="muted small" for="alarmsVol">${escapeHtml(t('alarms.vol'))}: <span id="alarmsVolVal">${escapeHtml(vol > 0 ? String(vol) : t('alarms.volKeep'))}</span></label>
      <input type="range" id="alarmsVol" min="0" max="100" step="1" value="${vol}">
      <div class="alarms-hint" id="alarmsMaxHint" role="status" hidden>
        <span></span>
        <button class="btn btn-mini" type="button" id="alarmsMaxGo">${escapeHtml(t('settingsView.maxVolLabel'))}</button>
      </div>
    </div>
    <div class="alarms-field">
      <label class="alarms-check${fadeInUsable(vol) ? '' : ' is-off'}" id="alarmsFadeInRow">
        <input type="checkbox" id="alarmsFadeIn"${a.fadeIn ? ' checked' : ''}${fadeInUsable(vol) ? '' : ' disabled'}>
        <span>${escapeHtml(t('alarms.fadeIn'))}</span>
      </label>
      <small class="muted small">${escapeHtml(t('alarms.fadeInHint'))}</small>
    </div>
    <div class="alarms-field">
      <label class="muted small" for="alarmsOff">${escapeHtml(t('alarms.off'))}</label>
      <select id="alarmsOff">${offs}</select>
      <div id="alarmsOffAtRow"${offAt ? '' : ' hidden'}>
        <input type="time" id="alarmsOffAt" value="${escapeAttr(offAt || offAtDefault(a))}" aria-label="${escapeAttr(t('alarms.offAt'))}">
        <small class="muted small">${escapeHtml(t('alarms.offAtHint'))}</small>
      </div>
    </div>
    <div class="alarms-field">
      <label class="muted small" for="alarmsSnooze">${escapeHtml(t('alarms.snooze'))}</label>
      <select id="alarmsSnooze">${snoozes}</select>
      <small class="muted small">${escapeHtml(t('alarms.snoozeHint'))}</small>
    </div>
    <div class="alarms-field" id="alarmsGroupHint" hidden></div>
    <div class="setting-row alarms-buttons">
      <button class="btn btn-mini" type="button" id="alarmsSave">${escapeHtml(t('alarms.save'))}</button>
      <button class="btn btn-mini" type="button" id="alarmsCancel">${escapeHtml(t('alarms.cancel'))}</button>
      ${cur.isNew ? '' : `<button class="btn btn-mini" type="button" id="alarmsDelete">${escapeHtml(t('alarms.delete'))}</button>`}
    </div>
  </div>`;
}

// capture copies the editor's fields into the draft; the day buttons write
// into it directly.
function capture() {
  const d = cur.draft;
  if (!d) return;
  const tm = parseHHMM((document.getElementById('alarmsTime') || {}).value);
  if (tm) { d.hour = tm.hour; d.minute = tm.minute; }
  const slot = document.getElementById('alarmsSlot');
  if (slot) d.slot = Number(slot.value) || 1;
  const vol = document.getElementById('alarmsVol');
  if (vol) d.volume = Number(vol.value) || 0;
  const fade = document.getElementById('alarmsFadeIn');
  if (fade) d.fadeIn = !!fade.checked;
  const off = document.getElementById('alarmsOff');
  if (off) {
    if (off.value === 'at') {
      const at = parseHHMM((document.getElementById('alarmsOffAt') || {}).value);
      if (at) d.offAt = `${String(at.hour).padStart(2, '0')}:${String(at.minute).padStart(2, '0')}`;
      d.autoOff = 0;
    } else {
      delete d.offAt;
      d.autoOff = Number(off.value) || 0;
    }
  }
  const snz = document.getElementById('alarmsSnooze');
  if (snz) d.snooze = Number(snz.value) || SNOOZE_DEFAULT;
}

function wireEditor() {
  document.querySelectorAll('[data-alarm-day]').forEach((b) => {
    b.onclick = () => {
      const d = Number(b.dataset.alarmDay);
      const days = cur.draft.days || (cur.draft.days = []);
      const at = days.indexOf(d);
      if (at >= 0) days.splice(at, 1); else days.push(d);
      const on = at < 0;
      b.classList.toggle('active', on);
      b.setAttribute('aria-pressed', String(on));
    };
  });
  const vol = document.getElementById('alarmsVol');
  if (vol) vol.oninput = () => {
    const lab = document.getElementById('alarmsVolVal');
    if (lab) lab.textContent = Number(vol.value) > 0 ? vol.value : t('alarms.volKeep');
    // Without a volume there is nothing to fade in to.
    const fade = document.getElementById('alarmsFadeIn');
    const row = document.getElementById('alarmsFadeInRow');
    if (fade) fade.disabled = !fadeInUsable(vol.value);
    if (row) row.classList.toggle('is-off', !fadeInUsable(vol.value));
    paintMaxHint();
  };
  const go = document.getElementById('alarmsMaxGo');
  if (go) go.onclick = () => {
    revealInSettings(document.getElementById('boxMaxVolRow'));
    const box = document.getElementById('boxMaxVolOn');
    if (box) box.focus({ preventScroll: true });
  };
  paintMaxHint();
  paintGroupHint();
  const off = document.getElementById('alarmsOff');
  if (off) off.onchange = () => {
    const row = document.getElementById('alarmsOffAtRow');
    if (row) row.hidden = off.value !== 'at';
  };
  const save = document.getElementById('alarmsSave');
  if (save) save.onclick = async () => {
    capture();
    const draft = cur.draft;
    draft.enabled = true;
    const problem = draftProblem(draft, (slot) => keyIsEmptyIn(cur.presets, slot));
    if (problem) {
      // The editor stays open so the fix (a day, another key) can be made.
      say(t(problem, { n: keyNum(draft.slot) }));
      return;
    }
    save.disabled = true;
    const gen = cur.gen;
    const before = cur.isNew ? null : cur.doc.alarms.find((a) => a.id === draft.id) || null;
    const ok = await commit(saveAlarm(draft, cur.isNew), save);
    const missed = ok && cur.also.size ? await copyToOthers(draft, before) : '';
    if (gen !== cur.gen) return;
    save.disabled = false;
    if (ok) { cur.draft = null; cur.isNew = false; }
    paint();
    say(missed);
  };
  const cancel = document.getElementById('alarmsCancel');
  if (cancel) cancel.onclick = () => { cur.draft = null; cur.isNew = false; paint(); };
  const del = document.getElementById('alarmsDelete');
  if (del) del.onclick = async () => {
    const id = cur.draft.id;
    del.disabled = true;
    const ok = await commit(deleteAlarm(id), del);
    del.disabled = false;
    if (ok) { cur.draft = null; cur.isNew = false; }
    paint();
  };
}

// Days without an alarm (discussion #1491): holidays and days off, one list
// for every alarm on this speaker; past days drop off by themselves. A whole
// range goes on in one step (Ideas discussion #2312): "From" alone is one day,
// "From" and "To" every day in between. Consecutive days show as one chip,
// "24.12. to 6.1.", whose wastebasket removes them all; the chip's label opens the
// single days, for taking one of them back out.
const openRuns = new Set();

function skipHtml() {
  const doc = cur.doc;
  const loc = getLocale();
  const today = todayISO(doc.zone);
  const chip = (label, from, to, inner, cls = '') =>
    `<span class="alarms-chip${from !== to ? ' alarms-chip-run' : ''}${cls}">${inner || escapeHtml(label)}<button type="button" class="alarms-chip-x" data-skip-del="${escapeAttr(from)}" data-skip-del-to="${escapeAttr(to)}" title="${escapeAttr(`${t('alarms.skipRemove')} ${label}`)}" aria-label="${escapeAttr(`${t('alarms.skipRemove')} ${label}`)}">${TRASH_ICON}</button></span>`;
  const chips = skipRuns(doc.skipDates).map((run) => {
    const label = runLabel(run, loc, t);
    if (run.from === run.to) return chip(label, run.from, run.to);
    const open = openRuns.has(run.from);
    const toggle = `<button type="button" class="alarms-chip-open" data-skip-open="${escapeAttr(run.from)}" aria-expanded="${open}" title="${escapeAttr(t('alarms.skipRunOpen', { n: run.days.length }))}">${escapeHtml(label)}</button>`;
    const days = open ? run.days.map((d) => chip(skipLabel(d, loc), d, d, '', ' alarms-chip-day')).join('') : '';
    return chip(label, run.from, run.to, toggle) + days;
  }).join('');
  return `<div class="alarms-skip">
    <span class="muted small"><strong>${escapeHtml(t('alarms.skip'))}</strong></span>
    ${chips ? `<div class="alarms-chips">${chips}</div>` : ''}
    <div class="setting-row alarms-skip-add">
      <label class="alarms-skip-field"><span class="muted small">${escapeHtml(t('alarms.skipFrom'))}</span>
        <input type="date" id="alarmsSkipDate" min="${escapeAttr(today)}" aria-label="${escapeAttr(`${t('alarms.skip')}: ${t('alarms.skipFrom')}`)}"></label>
      <label class="alarms-skip-field"><span class="muted small">${escapeHtml(t('alarms.skipTo'))}</span>
        <input type="date" id="alarmsSkipTo" min="${escapeAttr(today)}" aria-label="${escapeAttr(`${t('alarms.skip')}: ${t('alarms.skipTo')}`)}"></label>
      <button class="btn btn-mini" type="button" id="alarmsSkipAdd">${escapeHtml(t('alarms.skipAdd'))}</button>
    </div>
    <small class="muted small">${escapeHtml(t('alarms.skipHint'))} ${escapeHtml(t('alarms.skipRangeHint'))}</small>
  </div>`;
}

function wireSkip(root) {
  const fromIn = root.querySelector('#alarmsSkipDate');
  const toIn = root.querySelector('#alarmsSkipTo');
  // The last day cannot come before the first: the picker opens there.
  if (fromIn && toIn) fromIn.onchange = () => { toIn.min = fromIn.value || fromIn.min; };
  const add = root.querySelector('#alarmsSkipAdd');
  if (add) add.onclick = async () => {
    const from = fromIn ? String(fromIn.value || '') : '';
    const to = toIn ? String(toIn.value || '') : '';
    if (!from) return;
    const today = todayISO(cur.doc.zone);
    const max = (cur.doc.status && cur.doc.status.maxSkipDates) || 60;
    const problem = skipRangeProblem(cur.doc.skipDates, from, to, today, max);
    if (problem) {
      if (!problem.key) return;
      // One day over the cap keeps the message it always had.
      if (problem.key === 'alarms.skipRangeFull' && (!to || to === from)) say(t('alarms.skipFull', { n: max }));
      else say(t(problem.key, problem.vars));
      return;
    }
    await commit(addSkipRange(from, to, today), add);
    paint();
  };
  root.querySelectorAll('[data-skip-open]').forEach((b) => {
    b.onclick = () => {
      const key = b.dataset.skipOpen;
      if (openRuns.has(key)) openRuns.delete(key);
      else openRuns.add(key);
      paint();
    };
  });
  root.querySelectorAll('[data-skip-del]').forEach((b) => {
    b.onclick = async () => {
      const from = b.dataset.skipDel;
      const to = b.dataset.skipDelTo || from;
      await commit(from === to ? removeSkipDay(from) : removeSkipRange(from, to), b);
      paint();
    };
  });
}
