// views/music/keynote.js: the note under the keys that says what became of a
// Spotify key press that went on in the background (keyoutcome.js, #2318).
//
// Inline, under the key grid, in the amber of the other key notices and with
// the same dismiss cross: no dialog for something the owner only reads (UI
// 2.0, docs/UI-2.0.md). Fed by the status poll the Music view runs anyway; it
// asks the speaker nothing of its own.

import { labelOf } from '../../boxes.js';
import { t } from '../../i18n/index.js';
import {
  dismissKeyNote,
  keyNoteText,
  keyNotesFromStatus,
  keyNotesToShow,
  markKeyNotesShown,
  seenAfterRestart,
} from '../../keyoutcome.js';
import { spotifyAccountIdPrefix, spotifyAccountName } from '../../spotifyaccountlabel.js';
import { refusalMoreHTML } from '../../spotifyrefused.js';
import { installRefusalSupport } from '../../spotifyrefusedsupport.js';
import { keyNumHTML } from '../../presetrows.js';
import { state } from '../../state.js';
import { keyBlockOn } from './keyblocks.js';
import { engineMissingFor, refreshEngineState } from '../../enginestate.js';
import { $, escapeAttr, escapeHtml } from '../../utils.js';

const SEEN_KEY = 'keyNotesSeen';

function loadSeen() {
  if (state.keyNotesSeen) return state.keyNotesSeen;
  let seen = {};
  try {
    const raw = localStorage.getItem(SEEN_KEY);
    const parsed = raw ? JSON.parse(raw) : null;
    // What was on screen when the app last ran has been seen.
    seen = seenAfterRestart(parsed);
  } catch { /* a private window: the record lives for this session only */ }
  state.keyNotesSeen = seen;
  return seen;
}

function saveSeen(seen) {
  state.keyNotesSeen = seen;
  try { localStorage.setItem(SEEN_KEY, JSON.stringify(seen)); } catch { /* see loadSeen */ }
}

// noteKeyBlock is the mark on the note's key (keyblocks.js), so a refused
// press of a key whose own login is gone says what its mark says (#1587).
function noteKeyBlock(host, slot, st = state) {
  const p = (st.presets || []).find((x) => x && x.slot === slot);
  return p ? keyBlockOn(host, p) : null;
}

// noteKeyAccount is what the app calls the account the note's key was saved
// under: its name, else the first characters of its id. Not "Account 316r7m…",
// the sentence has the word already.
function noteKeyAccount(slot, st = state) {
  const p = (st.presets || []).find((x) => x && x.slot === slot);
  return p ? spotifyAccountName(p.account, st.spotifyAccountNames) || spotifyAccountIdPrefix(p.account) : '';
}

// playingSpotifySlot is the Spotify key the speaker plays from STR's engine,
// 0 when it plays something else or a start from the Spotify app.
function playingSpotifySlot(st) {
  const m = /\/spotify\/stream-(\d+)\.ogg/.exec(st.nowLocation || '');
  return m ? Number(m[1]) : 0;
}

// keyFreeHTML is a free account's key in its three parts (keyoutcome.js
// keyFreeWords): the title, why, and how to fix it.
function keyFreeHTML(words) {
  return `<strong>${escapeHtml(words.title)}</strong>`
    + `<div class="small">${escapeHtml(words.why)}</div>`
    + `<div class="small key-note-fix"><b>${escapeHtml(words.fixLabel)}</b> ${escapeHtml(words.fix)}</div>`;
}

// keyFreeHead is what the now-playing notice of a refused account opens
// with while the key that plays belongs to a free account: the key's own story
// (#1077). null without such a press, '' while the note under the keys is on
// screen and says it already.
export function keyFreeHead(st = state) {
  const k = st.keyFreeNote;
  if (!k || !st.currentBox || k.host !== st.currentBox.host) return null;
  if (playingSpotifySlot(st) !== k.note.slot) return null;
  const item = document.querySelector(`#keyOutcomeNote .key-note-item[data-slot="${k.note.slot}"][data-code="${k.note.code}"]`);
  if (item && item.offsetParent) return '';
  return keyFreeHTML(keyNoteText(k.note, t, { account: noteKeyAccount(k.note.slot, st) }));
}

// keepKeyFreeNote remembers the last press that ended that way for as long as
// the speaker stays on it: the agent hands a note out for two minutes only.
function keepKeyFreeNote(host, notes) {
  for (const note of notes) {
    const kept = state.keyFreeNote;
    if (note.keyFree) state.keyFreeNote = { host, note };
    else if (kept && kept.host === host && kept.note.slot === note.slot) state.keyFreeNote = null;
  }
}

// keyNoteSpeaker is the speaker's name in the Spotify app, for the words of
// a refusal note (#2464): what the engine advertises when the app has read
// it, else the speaker's own name (boxes.js labelOf, friendly name first).
// It read the agent name first, which is "str-<ip>" on most speakers, so the
// note said "str-192.0.2.239 (STR)" where the Spotify app listed
// "Bose (Grace left) (STR)" (discussion #2534).
export function keyNoteSpeaker(box, st = state) {
  if (!box) return '';
  const r = st.spotifyRefusal;
  if (r && r.host === box.host && r.speaker) return r.speaker;
  return String(labelOf(box)).trim();
}

// noteKeyOutcomes takes one /api/status body of the speaker in view and
// draws its notes. xml null (no answer) keeps what is on screen.
export function noteKeyOutcomes(xml, box = state.currentBox) {
  if (typeof xml !== 'string' || !box) return;
  state.keyNotes = { host: box.host, notes: keyNotesFromStatus(xml) };
  keepKeyFreeNote(box.host, state.keyNotes.notes);
  renderKeyNotes();
}

// renderKeyNotes draws the notes for the speaker in view, or removes the
// element when there is none. Also called when the speaker changes, so a
// note never sits under another speaker's keys.
export function renderKeyNotes() {
  if (typeof document === 'undefined') return;
  const grid = $('presets');
  // No keys on screen: nothing is drawn, and nothing counts as seen.
  if (!grid) return;
  const box = state.currentBox;
  const host = box ? box.host : '';
  const kn = state.keyNotes && state.keyNotes.host === host ? state.keyNotes.notes : [];
  const seen = loadSeen();
  const shown = keyNotesToShow(kn, seen, host);
  saveSeen(markKeyNotesShown(seen, shown, host));
  let el = $('keyOutcomeNote');
  if (!shown.length) {
    if (el) el.remove();
    return;
  }
  if (!el) {
    el = document.createElement('div');
    el.id = 'keyOutcomeNote';
    el.className = 'key-note';
    el.setAttribute('role', 'status');
  }
  // Right under the grid, wherever the layout put it.
  if (grid.nextElementSibling !== el) grid.insertAdjacentElement('afterend', el);
  const speaker = keyNoteSpeaker(box);
  // A not-reachable press on a speaker whose engine state the app has not
  // read lately: read it once, then draw again (enginestate.js, #2694).
  const engineMissing = engineMissingFor(host);
  if (engineMissing === undefined && shown.some((n) => n.code === 'not-reachable')) {
    refreshEngineState(box).then((m) => { if (m === true && state.currentBox && state.currentBox.host === host) renderKeyNotes(); });
  }
  const html = shown.map((n) => {
    const words = keyNoteText(n, t, { speaker, block: noteKeyBlock(host, n.slot), engineMissing, account: noteKeyAccount(n.slot) });
    return `<div class="loss-notice key-note-item" data-slot="${n.slot}" data-code="${escapeAttr(n.code)}">`
      + '<div class="loss-notice-body">'
      // With why Spotify refuses the other account, and how to tell its
      // support, folded under it.
      + (n.keyFree ? `${keyFreeHTML(words)}<div class="small">${refusalMoreHTML({ free: false }, t)}</div>`
        : `<strong class="key-note-key">${keyNumHTML(n.slot, t, escapeHtml)}</strong><div class="small">${escapeHtml(words.text)}</div>`)
      + '</div>'
      + `<button type="button" class="loss-notice-dismiss key-note-dismiss" data-id="${escapeAttr(n.id)}" data-slot="${n.slot}"`
      + ` aria-label="${escapeAttr(t('keyNote.dismiss', { key: words.key }))}">&times;</button>`
      + '</div>';
  }).join('');
  // Drawn again only when the words change, so the poll never snaps the fold
  // shut. By what was written, not by what the element holds: an open fold
  // reads back differently.
  const sig = [host, ...shown.map((n) => n.id), html].join('|');
  if (el.dataset.sig === sig) return;
  el.dataset.sig = sig;
  el.innerHTML = html;
  if (shown.some((n) => n.keyFree)) installRefusalSupport();
  el.querySelectorAll('.key-note-dismiss').forEach((btn) => {
    btn.addEventListener('click', () => {
      const note = shown.find((n) => n.id === btn.dataset.id && String(n.slot) === btn.dataset.slot);
      if (note) saveSeen(dismissKeyNote(loadSeen(), host, note));
      renderKeyNotes();
    });
  });
}
