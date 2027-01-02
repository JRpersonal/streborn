// keyshare/model.js: sharing ONE key onto keys of other speakers.
//
// Jens, 2026-12-20: every key in the desktop app gets a Share button. It opens
// one compact overview of every speaker and what sits on each of its keys, the
// user picks target keys on several speakers at once, sees what will change
// and shares. The writes go through ShareKey (app_presets_keyshare.go), which
// runs the same plan and the same agent rules as the copy of chosen keys, so
// a duplicate, a missing second row or any other refusal is reported per
// target and nothing is written around a rule.
//
// One key per speaker: a station may sit on one key of a speaker only (the
// agent's duplicate guard, #836), so a second key on the same speaker could
// only be refused. Picking another key in a row moves the choice there.
//
// On the key's OWN speaker the same choice moves it (Jens, 2026-12-26: no menu
// entry of its own for that): onto an empty key it moves, with a taken one it
// trades places. A copy there would be the duplicate the agent refuses.
//
// Pure (no DOM, no api.js, no i18n import: t comes in as an argument), so the
// selection and the review are unit-tested.

import { ROW_SIZE, boxPresetRows, keyIn, keyLabel, keyNum } from '../presetrows.js';
import { nativeServiceBadge, isNativeServicePreset } from '../nativeservice.js';

// Row states. 'ok' rows take a copy; 'source' is the speaker the key comes
// from, whose other keys take a move.
export const ROW_OK = 'ok';
export const ROW_SOURCE = 'source';
export const ROW_OFFLINE = 'offline';
export const ROW_STOCK = 'stock';
export const ROW_UNREADABLE = 'unreadable';

// The i18n key of the reason a row cannot take a choice.
const ROW_REASON = {
  [ROW_SOURCE]: 'keyShare.rowSource',
  [ROW_OFFLINE]: 'keyShare.rowOffline',
  [ROW_STOCK]: 'keyShare.rowStock',
  [ROW_UNREADABLE]: 'keyShare.rowUnreadable',
};

export function rowReasonKey(state) {
  return ROW_REASON[state] || '';
}

const lower = (s) => String(s || '').trim().toLowerCase();

// shareRows builds the overview: the source speaker first, then every other
// speaker in the order of the list. boxes is the app's speaker list,
// presetsByHost what each speaker answered (an Error, or a missing entry, for
// one that did not), label names a speaker. Each row carries its keys 1..6,
// and 7..12 where the speaker keeps the keys pressed twice.
export function shareRows(boxes, presetsByHost, sourceHost, label = (b) => (b && (b.friendlyName || b.name || b.host)) || '', srcSlot = 0) {
  const list = (boxes || []).filter((b) => b && b.host);
  const src = list.filter((b) => b.host === sourceHost);
  const rest = list.filter((b) => b.host !== sourceHost);
  return [...src, ...rest].map((b) => {
    const answer = presetsByHost ? presetsByHost[b.host] : undefined;
    const presets = Array.isArray(answer) ? answer : [];
    let state = ROW_OK;
    if (b.host === sourceHost) state = ROW_SOURCE;
    else if (b.kind === 'stock') state = ROW_STOCK;
    else if (b.offline) state = ROW_OFFLINE;
    else if (!Array.isArray(answer)) state = ROW_UNREADABLE;
    const rows = state === ROW_STOCK ? 1 : boxPresetRows(b, presets);
    const keys = [];
    for (let slot = 1; slot <= rows * ROW_SIZE; slot++) {
      const p = presets.find((x) => x && x.slot === slot && x.name);
      keys.push(p ? { slot, name: p.name, type: p.type || '', art: p.art || '', preset: p } : { slot, name: '', empty: true });
    }
    return { host: b.host, port: b.port || 8888, name: label(b), model: b.model || '', state, rows, keys, ...(state === ROW_SOURCE ? { srcSlot } : {}) };
  });
}

// selectable says whether a cell may be chosen.
export function selectable(rows, host, slot) {
  const row = (rows || []).find((r) => r.host === host);
  return !!row && (row.state === ROW_OK || row.state === ROW_SOURCE)
    && slot !== row.srcSlot && row.keys.some((k) => k.slot === slot);
}

// copyable is a cell a whole column may choose: a move is only ever chosen on
// its own key.
function copyable(rows, r, slot) {
  return r.state === ROW_OK && selectable(rows, r.host, slot);
}

// toggleCell chooses key slot on speaker host, or takes the choice back when
// it was already chosen. One key per speaker: a choice in a row replaces the
// row's earlier one. Returns a new selection (a Map host -> slot).
export function toggleCell(sel, rows, host, slot) {
  const next = new Map(sel || []);
  if (!selectable(rows, host, slot)) return next;
  if (next.get(host) === slot) next.delete(host);
  else next.set(host, slot);
  return next;
}

// columnChosen says whether key slot is chosen on every speaker that can take
// it (and there is at least one).
export function columnChosen(sel, rows, slot) {
  const able = (rows || []).filter((r) => copyable(rows, r, slot));
  return able.length > 0 && able.every((r) => sel && sel.get(r.host) === slot);
}

// toggleColumn chooses key slot on every speaker that can take it, or takes
// those choices back when the column was fully chosen already.
export function toggleColumn(sel, rows, slot) {
  const next = new Map(sel || []);
  const able = (rows || []).filter((r) => copyable(rows, r, slot));
  if (columnChosen(sel, rows, slot)) {
    for (const r of able) next.delete(r.host);
  } else {
    for (const r of able) next.set(r.host, slot);
  }
  return next;
}

// moveTarget is the chosen key on the key's own speaker, or null:
// { host, port, name, slot, old }, old being what the key holds now.
export function moveTarget(sel, rows) {
  const r = (rows || []).find((x) => x.state === ROW_SOURCE);
  const slot = r && sel && sel.get(r.host);
  if (!slot || !selectable(rows, r.host, slot)) return null;
  return { host: r.host, port: r.port, name: r.name, slot, old: r.keys.find((k) => k.slot === slot).name };
}

// targets lists the keys to copy to in the overview's order: { host, port, slot, name }.
export function targets(sel, rows) {
  const out = [];
  for (const r of rows || []) {
    const slot = sel && sel.get(r.host);
    if (slot && copyable(rows, r, slot)) out.push({ host: r.host, port: r.port, slot, name: r.name });
  }
  return out;
}

// spotifyLoginMissing says whether a shared Spotify key would find no login to
// play with on the target. The share sends the source speaker's stored login
// along (as a copy does), so the key is fine when that login, or the one the
// target keeps, belongs to the key's account. A key saved without an account
// plays with whatever account is logged in, so it only lacks one when neither
// speaker keeps any. Unknown answers (null) never warn: no guessing.
export function spotifyLoginMissing(preset, srcLogin, dstLogin) {
  if (!preset || preset.type !== 'spotify') return false;
  if (srcLogin == null || dstLogin == null) return false;
  const acct = lower(preset.account);
  if (!acct) return !lower(srcLogin) && !lower(dstLogin);
  return lower(srcLogin) !== acct && lower(dstLogin) !== acct;
}

// serviceNote is the one sentence a native service key (Deezer, Pandora,
// iHeartRadio) needs: it plays only where that service is signed in. '' for
// every other key.
export function serviceNote(preset, t) {
  if (!isNativeServicePreset(preset)) return '';
  const service = nativeServiceBadge(preset);
  return service ? t('keyShare.serviceNote', { service }) : '';
}

// The review sentence of one target, from PreviewKeyShare's step: the copy
// review's own wording (keycopyreview.js), so a share and a copy say the same
// thing for the same outcome. kind marks the line: 'change' (written),
// 'replace' (overwrites another station), 'skip' (left alone), 'unknown'.
const REVIEW_LINE = {
  copy: ['ui2.keyReview.copy', 'change'],
  replace: ['ui2.keyReview.replace', 'replace'],
  same: ['ui2.keyReview.same', 'skip'],
  onOtherKey: ['ui2.keyReview.onOtherKey', 'skip'],
  notKept: ['ui2.keyReview.notKept', 'skip'],
};

export function reviewLine(step, t) {
  if (step && step.error) {
    return { text: t('ui2.keyReview.unchecked', { reason: step.error }), kind: 'unknown' };
  }
  const [key, kind] = REVIEW_LINE[step && step.action] || REVIEW_LINE.copy;
  return {
    text: t(key, {
      key: keyLabel(step.slot, t),
      name: step.name || '',
      old: step.replaces || '',
      n: step.onSlot ? keyNum(step.onSlot, t) : '',
    }),
    kind,
  };
}

// writesSomething says whether the review has at least one target the share
// would change (or could not check, where the share still tries).
export function writesSomething(steps) {
  return (steps || []).some((s) => s && (s.error || s.action === 'copy' || s.action === 'replace'));
}

// resultLine is what one target answered (ShareKey's KeyCopyResult, or the
// error it threw), in the copy's own result wording (keycopyreport.js).
// kind: 'ok', 'skip' or 'error'.
export function resultLine(target, res, err, t) {
  const who = target.name;
  const key = keyIn(target.slot, t);
  if (err) {
    return { text: t('presets.keyCopyFailed', { target: who, reason: String((err && err.message) || err) }), kind: 'error' };
  }
  const r = res || {};
  if ((r.copied || []).length) return { text: t('presets.keyCopyCopied', { target: who, keys: key }), kind: 'ok' };
  if ((r.same || []).length) return { text: t('presets.keyCopySame', { target: who, keys: key }), kind: 'ok' };
  if ((r.notKept || []).length) return { text: t('presets.keyCopyNotKept', { target: who, keys: key }), kind: 'skip' };
  const s = (r.skipped || [])[0];
  if (s && s.onSlot) return { text: t('presets.keyCopyOnOtherKey', { target: who, key, name: s.name || '', n: keyNum(s.onSlot, t) }), kind: 'skip' };
  if (s) return { text: t('presets.keyCopyRefused', { target: who, key, reason: s.reason || '' }), kind: 'error' };
  return { text: t('presets.keyCopyNothing', { target: who }), kind: 'skip' };
}

// keyShareKeys is every i18n key this feature brings, for the bundle check.
export function keyShareKeys() {
  return [
    'keyShare.btnTitle', 'keyShare.title', 'keyShare.intro', 'keyShare.loading',
    'keyShare.rowSource', 'keyShare.rowOffline', 'keyShare.rowStock', 'keyShare.rowUnreadable',
    'keyShare.empty', 'keyShare.sourceKey', 'keyShare.column', 'keyShare.cell', 'keyShare.cellEmpty',
    'keyShare.chosen', 'keyShare.noneChosen', 'keyShare.next', 'keyShare.back',
    'keyShare.reviewIntro', 'keyShare.checking', 'keyShare.shareBtn', 'keyShare.progress', 'keyShare.doneTitle',
    'keyShare.spotifyNoLogin', 'keyShare.serviceNote',
    'keyMove.hint', 'keyMove.reviewSwap', 'keyMove.swapped',
  ];
}
