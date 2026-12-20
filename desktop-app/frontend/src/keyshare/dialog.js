// keyshare/dialog.js: the Share dialog of one key (model.js says why and how).
//
// Three steps in one window: the overview of every speaker and its keys with
// the choice of target keys, the review of what the share will do on each,
// and the results. Nothing is written before Share in the review. The writes
// go one target after another, never two at once, and each target says what
// it answered.

import { GetPresets, PreviewKeyShare, ShareKey, SpotifyStoredLogins } from '../api.js';
import { t } from '../i18n/index.js';
import { monogramDataUri } from '../logos.js';
import { keyLabel } from '../presetrows.js';
import { state } from '../state.js';
import { escapeAttr, escapeHtml, friendlyErrorText } from '../utils.js';
import { isStr, labelOf, strBoxes } from '../boxes.js';
import {
  ROW_OK, ROW_SOURCE, columnChosen, resultLine, reviewLine, rowReasonKey, serviceNote, shareRows,
  spotifyLoginMissing, targets, toggleCell, toggleColumn, writesSomething,
} from './model.js';
import './keyshare.css';

const $ = (id) => document.getElementById(id);

// SHARE_ICON is the share glyph (three joined dots) of a key's Share button.
export const SHARE_ICON = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" width="13" height="13" aria-hidden="true"><circle cx="18" cy="5" r="3"></circle><circle cx="6" cy="12" r="3"></circle><circle cx="18" cy="19" r="3"></circle><line x1="8.59" y1="13.51" x2="15.42" y2="17.49"></line><line x1="15.41" y1="6.51" x2="8.59" y2="10.49"></line></svg>';

// canShare says whether box has another STR speaker to share a key with.
export function canShare(box, boxes = state.boxes) {
  if (!box || !isStr(box)) return false;
  return strBoxes(boxes).some((b) => b.host && b.host !== box.host);
}

// shareButtonHTML is the Share button in a key's head, beside rename and clear.
export function shareButtonHTML(slot) {
  const name = t('keyShare.btnTitle', { n: slot });
  return `<span class="share" data-slot="${slot}" role="button" tabindex="0" title="${escapeAttr(name)}" aria-label="${escapeAttr(name)}">${SHARE_ICON}</span>`;
}

export function keyShareModalHTML() {
  return `<div class="modal hidden" id="keyShareModal">
    <div class="modal-content keyshare-modal" role="dialog" aria-modal="true" aria-labelledby="keyShareTitle">
      <h3 id="keyShareTitle"></h3>
      <p class="modal-sub" id="keyShareIntro"></p>
      <div class="keyshare-body" id="keyShareBody"></div>
      <p class="keyshare-status" id="keyShareStatus" role="status" aria-live="polite"></p>
      <div class="share-foot">
        <button class="btn" id="keyShareClose" type="button">${escapeHtml(t('common.cancel'))}</button>
        <button class="btn hidden" id="keyShareBack" type="button">${escapeHtml(t('keyShare.back'))}</button>
        <button class="btn btn-primary" id="keyShareNext" type="button" disabled>${escapeHtml(t('keyShare.next'))}</button>
        <button class="btn btn-primary hidden" id="keyShareGo" type="button">${escapeHtml(t('keyShare.shareBtn'))}</button>
      </div>
    </div>
  </div>`;
}

// What the open dialog works on; run tells a late answer from an earlier
// opening apart from the current one.
let run = 0;
let model = null;
let returnFocus = null;

const say = (text) => { const el = $('keyShareStatus'); if (el) el.textContent = text || ''; };

const show = (id, on) => { const el = $(id); if (el) el.classList.toggle('hidden', !on); };

function cellImg(k) {
  const art = String(k.art || '').split('|')[0].trim();
  const src = /^data:image\//i.test(art) ? art : monogramDataUri(k.name || '?');
  return `<img alt="" src="${escapeAttr(src)}">`;
}

// gridHTML is the overview: one row per speaker, one column per key.
function gridHTML(m) {
  const cols = Math.max(6, ...m.rows.filter((r) => r.state === ROW_OK || r.state === ROW_SOURCE).map((r) => r.keys.length));
  const head = [];
  for (let slot = 1; slot <= cols; slot++) {
    const label = keyLabel(slot, t);
    const able = m.rows.some((r) => r.state === ROW_OK && r.keys.some((k) => k.slot === slot));
    const pressed = columnChosen(m.sel, m.rows, slot);
    const title = t('keyShare.column', { key: label });
    head.push(`<th scope="col"><button type="button" class="keyshare-col" data-col="${slot}" aria-pressed="${pressed}" title="${escapeAttr(title)}" aria-label="${escapeAttr(title)}"${able ? '' : ' disabled'}>${slot}</button></th>`);
  }
  const body = m.rows.map((r) => {
    const reason = rowReasonKey(r.state);
    const sub = [r.model, reason ? t(reason) : ''].filter(Boolean).join(' · ');
    const cells = [];
    // A speaker that cannot take the key shows no keys: its reason says why.
    const known = r.state === ROW_OK || r.state === ROW_SOURCE;
    for (let slot = 1; slot <= cols; slot++) {
      const k = known ? r.keys.find((x) => x.slot === slot) : null;
      if (!k) { cells.push('<td class="keyshare-na"></td>'); continue; }
      const key = keyLabel(slot, t);
      const isSource = r.state === ROW_SOURCE && slot === m.srcSlot;
      const chosen = m.sel.get(r.host) === slot;
      const label = isSource
        ? `${r.name}, ${key}: ${k.name} (${t('keyShare.sourceKey')})`
        : k.empty ? t('keyShare.cellEmpty', { speaker: r.name, key }) : t('keyShare.cell', { speaker: r.name, key, name: k.name });
      const cls = ['keyshare-cell', k.empty ? 'is-empty' : '', isSource ? 'is-source' : '', m.done.has(`${r.host}|${slot}`) ? 'is-done' : ''].filter(Boolean).join(' ');
      const inner = k.empty
        ? `<span class="keyshare-name">${escapeHtml(t('keyShare.empty'))}</span>`
        : `${cellImg(k)}<span class="keyshare-name">${escapeHtml(k.name)}${isSource ? `<br><span class="keyshare-mark">${escapeHtml(t('keyShare.sourceKey'))}</span>` : ''}</span>`;
      const disabled = r.state !== ROW_OK || m.busy;
      cells.push(`<td><button type="button" class="${cls}" data-host="${escapeAttr(r.host)}" data-slot="${slot}" aria-pressed="${chosen}" aria-label="${escapeAttr(label)}" title="${escapeAttr(label)}"${disabled ? ' disabled' : ''}>${inner}</button></td>`);
    }
    return `<tr class="${r.state === ROW_OK || r.state === ROW_SOURCE ? '' : 'keyshare-row-off'}" data-host="${escapeAttr(r.host)}"><th scope="row" class="keyshare-speaker"><div class="keyshare-speaker-in"><strong title="${escapeAttr(r.name)}">${escapeHtml(r.name)}</strong><span class="muted" title="${escapeAttr(sub)}">${escapeHtml(sub)}</span></div></th>${cells.join('')}</tr>`;
  }).join('');
  return `<table class="keyshare-grid"><thead><tr><th scope="col"></th>${head.join('')}</tr></thead><tbody>${body}</tbody></table>`;
}

function syncChoice(m) {
  const n = targets(m.sel, m.rows).length;
  const next = $('keyShareNext');
  if (next) next.disabled = n === 0 || m.busy;
  say(n ? t('keyShare.chosen', { count: n }) : t('keyShare.noneChosen'));
}

function drawGrid(m) {
  m.step = 'grid';
  $('keyShareIntro').textContent = t('keyShare.intro', { name: m.preset.name });
  $('keyShareBody').innerHTML = gridHTML(m);
  show('keyShareBack', false);
  show('keyShareGo', false);
  show('keyShareNext', true);
  $('keyShareClose').textContent = t('common.cancel');
  syncChoice(m);
}

// onGridClick takes a choice: a cell, or a whole column.
function onGridClick(e) {
  const m = model;
  if (!m || m.step !== 'grid' || m.busy) return;
  const col = e.target.closest('[data-col]');
  const cell = e.target.closest('.keyshare-cell');
  if (col && !col.disabled) {
    m.sel = toggleColumn(m.sel, m.rows, Number(col.dataset.col));
  } else if (cell && !cell.disabled) {
    m.sel = toggleCell(m.sel, m.rows, cell.dataset.host, Number(cell.dataset.slot));
  } else {
    return;
  }
  const focus = col ? `[data-col="${col.dataset.col}"]` : `.keyshare-cell[data-host="${CSS.escape(cell.dataset.host)}"][data-slot="${cell.dataset.slot}"]`;
  $('keyShareBody').innerHTML = gridHTML(m);
  const again = $('keyShareBody').querySelector(focus);
  if (again) again.focus();
  syncChoice(m);
}

async function review(mine) {
  const m = model;
  if (!m) return;
  m.step = 'review';
  m.targets = targets(m.sel, m.rows);
  $('keyShareIntro').textContent = t('keyShare.reviewIntro', { name: m.preset.name });
  $('keyShareBody').innerHTML = '';
  show('keyShareNext', false);
  show('keyShareBack', true);
  show('keyShareGo', true);
  $('keyShareGo').disabled = true;
  say(t('keyShare.checking'));
  let steps = [];
  let fail = null;
  try {
    steps = await PreviewKeyShare(m.box.host, m.box.port, m.srcSlot, m.targets.map(({ host, port, slot }) => ({ host, port, slot }))) || [];
  } catch (err) { fail = err; }
  let logins = null;
  if (!fail && m.preset.type === 'spotify') {
    try {
      const boxes = [{ host: m.box.host, port: m.box.port, name: '' }, ...m.targets.map(({ host, port }) => ({ host, port, name: '' }))];
      const ans = await SpotifyStoredLogins(boxes);
      if (Array.isArray(ans)) logins = new Map(ans.map((x) => [x.host, x.account || '']));
    } catch { logins = null; }
  }
  if (mine !== run || model !== m || m.step !== 'review') return;
  if (fail) {
    $('keyShareBody').innerHTML = `<p class="keyshare-line is-error">${escapeHtml(t('ui2.keyReview.sourceUnchecked', { source: m.sourceName, reason: friendlyErrorText(String((fail && fail.message) || fail)) }))}</p>`;
    say('');
    return;
  }
  m.steps = steps;
  const parts = [];
  const note = serviceNote(m.preset, t);
  if (note) parts.push(`<p class="keyshare-note">${escapeHtml(note)}</p>`);
  m.targets.forEach((tg, i) => {
    const step = steps[i] || { slot: tg.slot, name: m.preset.name, action: 'copy' };
    const line = reviewLine(step, t);
    let extra = '';
    if (logins && spotifyLoginMissing(m.preset, logins.get(m.box.host), logins.get(tg.host))) {
      extra = `<p class="keyshare-line is-warn">${escapeHtml(t('keyShare.spotifyNoLogin', { target: tg.name }))}</p>`;
    }
    parts.push(`<div class="keyshare-review" data-host="${escapeAttr(tg.host)}"><h4>${escapeHtml(tg.name)}</h4><p class="keyshare-line is-${line.kind}" data-slot="${tg.slot}">${escapeHtml(line.text)}</p>${extra}</div>`);
  });
  $('keyShareBody').innerHTML = parts.join('');
  const go = writesSomething(steps);
  $('keyShareGo').disabled = !go;
  say(go ? '' : t('ui2.keyReview.nothing'));
  const title = $('keyShareTitle');
  if (title) title.focus();
}

async function share(mine) {
  const m = model;
  if (!m || m.busy) return;
  m.busy = true;
  m.step = 'run';
  ['keyShareGo', 'keyShareBack', 'keyShareClose'].forEach((id) => { const el = $(id); if (el) el.disabled = true; });
  const lines = [];
  const list = m.targets.slice();
  for (let i = 0; i < list.length; i++) {
    const tg = list[i];
    say(t('keyShare.progress', { target: tg.name, i: i + 1, count: list.length }));
    let res = null;
    let err = null;
    try { res = await ShareKey(m.box.host, m.box.port, m.srcSlot, tg.host, tg.port, tg.slot); } catch (e) { err = friendlyErrorText(String((e && e.message) || e)); }
    if (mine !== run) return;
    const line = resultLine(tg, res, err, t);
    lines.push(line);
    if (line.kind === 'ok') {
      m.done.add(`${tg.host}|${tg.slot}`);
      const row = m.rows.find((r) => r.host === tg.host);
      const k = row && row.keys.find((x) => x.slot === tg.slot);
      if (k) Object.assign(k, { name: m.preset.name, art: m.preset.art || '', type: m.preset.type, empty: false });
    }
  }
  m.busy = false;
  m.step = 'done';
  m.sel = new Map();
  $('keyShareTitle').textContent = t('keyShare.doneTitle', { name: m.preset.name });
  $('keyShareIntro').textContent = '';
  $('keyShareBody').innerHTML = `<ul class="keyshare-results">${lines.map((l) => `<li class="keyshare-line is-${l.kind}">${escapeHtml(l.text)}</li>`).join('')}</ul>${gridHTML(m)}`;
  say('');
  show('keyShareGo', false);
  show('keyShareBack', false);
  show('keyShareNext', false);
  const close = $('keyShareClose');
  close.disabled = false;
  close.textContent = t('common.close');
  close.focus();
}

export function closeKeyShare() {
  const m = model;
  if (m && m.busy) return;
  const modal = $('keyShareModal');
  if (modal) modal.classList.add('hidden');
  run++;
  model = null;
  if (returnFocus && typeof returnFocus.focus === 'function') {
    try { returnFocus.focus({ preventScroll: true }); } catch { /* gone */ }
  }
  returnFocus = null;
}

// openKeyShare opens the dialog for key slot of the speaker the app shows.
export async function openKeyShare(slot) {
  const modal = $('keyShareModal');
  const box = state.currentBox;
  const preset = (state.presets || []).find((p) => p && p.slot === slot && p.name);
  if (!modal || !box || !preset) return;
  const mine = ++run;
  returnFocus = document.activeElement;
  const m = {
    box: { host: box.host, port: box.port || 8888 },
    sourceName: labelOf(box), srcSlot: slot, preset,
    rows: [], sel: new Map(), steps: [], targets: [], done: new Set(), busy: false, step: 'load',
  };
  model = m;
  $('keyShareTitle').textContent = t('keyShare.title', { key: keyLabel(slot, t), name: preset.name });
  $('keyShareTitle').tabIndex = -1;
  $('keyShareIntro').textContent = '';
  $('keyShareBody').innerHTML = '';
  ['keyShareGo', 'keyShareBack', 'keyShareClose'].forEach((id) => { const el = $(id); if (el) el.disabled = false; });
  show('keyShareBack', false);
  show('keyShareGo', false);
  show('keyShareNext', true);
  $('keyShareNext').disabled = true;
  $('keyShareClose').textContent = t('common.cancel');
  $('keyShareClose').onclick = closeKeyShare;
  $('keyShareNext').onclick = () => { review(run); };
  $('keyShareBack').onclick = () => { if (model && !model.busy) drawGrid(model); };
  $('keyShareGo').onclick = () => { share(run); };
  $('keyShareBody').onclick = onGridClick;
  modal.onclick = (e) => { if (e.target === modal) closeKeyShare(); };
  modal.onkeydown = (e) => {
    if (e.key === 'Escape') { e.preventDefault(); closeKeyShare(); return; }
    if (e.key !== 'Tab') return;
    const focusables = [...modal.querySelectorAll('button')].filter((el) => !el.disabled && el.offsetParent !== null);
    if (!focusables.length) return;
    const first = focusables[0];
    const last = focusables[focusables.length - 1];
    if (e.shiftKey && document.activeElement === first) { e.preventDefault(); last.focus(); }
    else if (!e.shiftKey && document.activeElement === last) { e.preventDefault(); first.focus(); }
  };
  modal.classList.remove('hidden');
  $('keyShareClose').focus();
  say(t('keyShare.loading'));

  // One read per speaker, all speakers at once: no speaker is asked twice.
  // The source's keys are the ones the app just drew.
  const boxes = (state.boxes || []).filter((b) => b && b.host);
  const answers = {};
  answers[box.host] = state.presets || [];
  await Promise.all(boxes.filter((b) => b.host !== box.host && isStr(b) && !b.offline).map(async (b) => {
    try {
      const list = await GetPresets(b.host, b.port || 8888);
      answers[b.host] = Array.isArray(list) ? list : [];
    } catch { /* unreadable: the row says so */ }
  }));
  if (mine !== run || model !== m) return;
  if (!boxes.some((b) => b.host === box.host)) boxes.unshift(box);
  m.rows = shareRows(boxes, answers, box.host, labelOf);
  if (!m.rows.some((r) => r.state === ROW_OK)) {
    m.step = 'grid';
    $('keyShareBody').innerHTML = gridHTML(m);
    say(t('keyShare.noOthers'));
    return;
  }
  drawGrid(m);
}
