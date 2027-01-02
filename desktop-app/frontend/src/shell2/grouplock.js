// shell2/grouplock.js: the lock of the group that plays, in the sidebar. Open
// with "Group" it is a group for now, closed with "Fixed group" it forms by
// itself whenever its main speaker plays. A press turns one into the other on
// the speaker that leads it (SetGroupPermanent): only the saved record changes,
// so the music goes on and no speaker wakes. No question before it; the note
// after it says what changed and offers Undo.
//
// A speaker whose STR software cannot do this does not report permanentToggle,
// and a main speaker that is unreachable could not answer: both get the plain
// "Fixed group" line of speakers.js, never a button that does nothing.
//
// The markup is pure; createGroupLock is the press, with everything it touches
// handed in, so grouplock.test.js covers it without a DOM.

import { t, getLocale } from '../i18n/index.js';
import { LOCK_ICON, LOCK_OPEN_ICON } from '../glyphs.js';
import { isFixedGroup } from '../groups.js';
import { escapeAttr, escapeHtml } from '../utils.js';

// How long a note stays; longer while the pointer or the keyboard is on it.
export const LOCK_NOTE_MS = 12000;
// A second press this soon after the first is the other half of a double
// click: it would open the lock the first one just closed. And the note that
// comes or goes with the press moves the list under the pointer, so it can land
// on Undo or on another row.
export const LOCK_REPRESS_MS = 600;

// lockModel is the lock of the pinned group, or null for the plain mark.
//   entry  the main speaker's zone answer (state.zoneLive)
//   busy   the hosts whose press has no answer yet (a Set)
export function lockModel({ grouped, groupSize, master, entry, busy }) {
  if (!grouped || !(groupSize > 1) || !master || !master.host || master.offline) return null;
  if (!entry || entry.permanentToggle !== true) return null;
  return {
    fixed: isFixedGroup(entry),
    host: master.host,
    port: master.port,
    busy: !!(busy && busy.has(master.host)),
  };
}

// lockNoteModel is the note under the group, or null: a failure stands as long
// as its speaker is the pinned one (the group may be gone, which is the news),
// a success only while the group is still what it says.
export function lockNoteModel(note, { master, lock }) {
  if (!note || !master || note.host !== master.host) return null;
  if (note.tone !== 'error' && (!lock || lock.fixed !== note.fixed)) return null;
  return note;
}

export function lockHTML(lock) {
  if (!lock) return '';
  const name = t(lock.fixed ? 'ui2.side.lock.release' : 'ui2.side.lock.makeFixed');
  const words = t(lock.fixed ? 'ui2.speakers.groups.pillFixed' : 'ui2.side.lock.group');
  return '<li class="ui2-spk-lockrow">'
    + `<button type="button" class="u-btn ui2-spk-lock" aria-pressed="${lock.fixed ? 'true' : 'false'}"`
    + ` data-host="${escapeAttr(lock.host)}" data-port="${escapeAttr(lock.port)}"`
    + ` aria-label="${escapeAttr(name)}" title="${escapeAttr(name)}"${lock.busy ? ' aria-busy="true" aria-disabled="true"' : ''}>`
    + `${lock.fixed ? LOCK_ICON : LOCK_OPEN_ICON}<span>${escapeHtml(words)}</span></button></li>`;
}

// A success is said through the sidebar's live region (mount.js), so only the
// failure is an alert of its own.
export function lockNoteHTML(note) {
  if (!note) return '';
  const undo = note.tone === 'error' ? ''
    : `<button type="button" class="u-btn u-btn--secondary ui2-spk-lockundo" data-host="${escapeAttr(note.host)}"`
      + ` data-port="${escapeAttr(note.port)}" data-want="${note.fixed ? 'loose' : 'fixed'}">${escapeHtml(t('savedSongs.undo'))}</button>`;
  return `<div class="ui2-spk-locknote" data-tone="${escapeAttr(note.tone)}"${note.tone === 'error' ? ' role="alert"' : ''}>`
    + `<p>${escapeHtml(note.text)}</p>${undo}</div>`;
}

// nameList joins speaker names the way the language does ("Kitchen and Bath").
export function nameList(names, locale = getLocale()) {
  const list = (names || []).filter(Boolean);
  try { return new Intl.ListFormat(locale, { type: 'conjunction' }).format(list); } catch (_) { return list.join(', '); }
}

export function changedText(fixed, main, members) {
  if (!fixed) return t('ui2.side.lock.nowLoose');
  return t(members.length === 1 ? 'ui2.side.lock.nowFixedOne' : 'ui2.side.lock.nowFixed', { main, members: nameList(members) });
}

const FAILS = {
  'no-group': 'ui2.side.lock.failNoGroup',
  'stereo-pair': 'ui2.side.lock.failPair',
  'save-failed': 'ui2.side.lock.failSave',
  'too-old': 'ui2.side.lock.failOld',
};

// failText says in plain words why the lock went back. An answer with a code
// this app does not know is a speaker that did not do it; no answer at all
// (code '') leaves open whether it did, so it points at the lock.
export function failText(code, name) {
  return t(FAILS[code] || (code ? 'ui2.side.lock.failSave' : 'ui2.side.lock.failNoAnswer'), { name });
}

// createGroupLock is the press. io:
//   send(host, port, fixed, undo)  SetGroupPermanent; undo puts back exactly
//                             what the speaker had saved before its last toggle
//   hold(box, fixed)          groups.js holdPermanent: shows the new state at
//                             once and keeps older zone answers from undoing it
//   boxFor(host)              the speaker, or null when it left the list
//   nameOf(box)               its name
//   memberNames(box, members) the names of the saved followers of an answer
//   repaint(), say(text), refresh(), lingers()
// It returns press, busy, note(), and for the list around it:
//   doubleClick()  true while a click is the second half of a double one on the
//                  lock or on Undo, wherever it lands
//   confirm(lock)  after every read of the speaker: a press without an answer
//                  that did work says so; true when the note changed
export function createGroupLock(io) {
  const busy = new Set();
  const now = io.now || (() => performance.now()); // never set back, unlike the time of day
  const later = io.later || setTimeout;
  let note = null;
  let last = { host: '', at: -Infinity };

  function show(next) {
    note = next;
    const drop = () => {
      if (note !== next) return;
      if (io.lingers()) { later(drop, 2000); return; }
      note = null;
      io.repaint();
    };
    later(drop, LOCK_NOTE_MS);
  }

  async function press(host, fixed, { undo = false } = {}) {
    const box = io.boxFor(host);
    if (!box || busy.has(host)) return;
    if (!undo && last.host === host && now() - last.at < LOCK_REPRESS_MS) return;
    last = { host, at: now() };
    busy.add(host);
    note = null;
    const before = io.memberNames(box, null);
    const held = io.hold(box, fixed);
    io.repaint();
    let res = null;
    let code = '';
    try {
      res = await io.send(box.host, box.port, fixed, undo);
      if (!res || res.ok !== true) code = (res && res.code) || 'unknown';
    } catch (_) { res = null; }
    busy.delete(host);
    if (res && res.ok === true) {
      const is = typeof res.permanent === 'boolean' ? isFixedGroup(res) : fixed;
      held.done(is);
      const text = changedText(is, io.nameOf(box), io.memberNames(box, res.members));
      // Undone is undone: the lock shows it, and a note with another Undo
      // would only go round in circles.
      if (!undo) show({ host, port: box.port, tone: 'ok', fixed: is, text });
      io.say(text);
    } else {
      held.failed();
      // Without an answer the speaker may have done it all the same.
      const open = code ? null : { fixed, undo, text: changedText(fixed, io.nameOf(box), before) };
      show({ host, port: box.port, tone: 'error', text: failText(code, io.nameOf(box)), open });
    }
    io.repaint();
    io.refresh();
  }

  function confirm(lock) {
    const open = note && note.open;
    if (!open || !lock || lock.host !== note.host || lock.busy || lock.fixed !== open.fixed) return false;
    if (open.undo) note = null;
    else show({ host: note.host, port: note.port, tone: 'ok', fixed: open.fixed, text: open.text });
    io.say(open.text);
    return true;
  }

  const doubleClick = () => now() - last.at < LOCK_REPRESS_MS;

  return { press, busy, note: () => note, confirm, doubleClick };
}
