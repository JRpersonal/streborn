// shell2/feedback.js: the verdict lines of the UI 2.0 preview's music views
// (#1286 phase 5, docs/UI-2.0.md rule 2: done only when the speaker
// confirmed it).
//
// A play or a key save passes through up to three honest states, and every
// line names the speaker (rule 1):
//   - starting       the request is on its way ("Starting on Kitchen...");
//   - sent           the speaker took the request but does not play it yet
//                    ("Sent to Kitchen. It has not started yet.");
//   - playing        the speaker itself reports that it plays it;
//   - key confirmed  the preset list read back from the speaker holds it.
//
// Pure: strings in, { kind, text } out. No DOM, nothing at module scope but
// constants, so the view modules (and vitest) can import it anywhere.

import { t } from '../i18n/index.js';

// KEY_NOTE_FADE_MS is how long a warning or an error about one key action
// stays in a key's line (the Radio key tiles, ui2radio.js) and in the key
// editor's outcome line (shell2/speakers/keyeditor.js): long enough to read
// four lines, as on the phone page, and then gone. It answers one action;
// what lasts about a key is its badge (discussion #2434).
export const KEY_NOTE_FADE_MS = 20000;

// OK_FADE_MS is how long a success line stays in place: "Saved on key 3 of
// Kitchen", "Diagnostic logs saved", a folder on a key. It confirms one
// action, and a green line that stayed until the view was left made every
// screen busier after each click (discussion #1587). The words are in a live
// region the moment they appear, so a screen reader still hears them; then
// the line empties itself. Errors and warnings stay (or keep their own, longer
// time): they say something is still wrong or still to do.
export const OK_FADE_MS = 4000;

// isOkTone says whether a line is a plain success: the tones and kinds the
// views use for it ('ok', and 'done' on Help and info).
export function isOkTone(tone) {
  return tone === 'ok' || tone === 'done';
}

// fadeOk takes a success line away on its own: OK_FADE_MS (or ms) after it
// was shown it calls clear(), but only while current() still says the line
// on screen is that success. A newer line (a new press, an error after it)
// keeps its own time. Anything that is not a success does not fade here.
// Returns whether a fade was scheduled.
export function fadeOk(tone, current, clear, ms = OK_FADE_MS) {
  if (!isOkTone(tone) || typeof clear !== 'function') return false;
  setTimeout(() => {
    if (typeof current === 'function' && !current()) return;
    clear();
  }, ms);
  return true;
}

// startingVerdict is the line while a play is on its way to the speaker.
export function startingVerdict(speaker) {
  return { kind: 'busy', text: t('ui2.radio.starting', { speaker }) };
}

// sentVerdict is the line of a play the speaker accepted but has not
// started (yet). A warning, not an error: it may still start.
export function sentVerdict(speaker) {
  return { kind: 'warn', text: t('ui2.feedback.sentNotStarted', { speaker }) };
}

// playVerdict is the line once the speaker answered: "Playing" only for a
// play state the speaker reported itself (confirmed), anything else is
// "sent, not started".
export function playVerdict(speaker, confirmed) {
  return confirmed
    ? { kind: 'ok', text: t('ui2.radio.playing', { speaker }) }
    : sentVerdict(speaker);
}

// verdictFromPlayState maps the answer of views/library.js waitForPlayState
// ('playing', 'rejected', 'timeout', 'gone') to the line. 'gone' (no speaker
// selected any more) has nothing left to say: null.
export function verdictFromPlayState(speaker, verdict) {
  if (verdict === 'gone') return null;
  return playVerdict(speaker, verdict === 'playing');
}

// keyHolds reports whether the preset list read back from the speaker holds
// something on slot, and, when a name is given, that name (case and outer
// spaces aside: the agent stores what it was sent, a list may trim it).
export function keyHolds(presets, slot, name = '') {
  const p = (presets || []).find((x) => x && x.slot === slot);
  if (!p) return false;
  const want = String(name || '').trim().toLowerCase();
  if (!want) return true;
  return String(p.name || '').trim().toLowerCase() === want;
}

// keySavingVerdict is the line while a key is written.
export function keySavingVerdict(n, speaker) {
  return { kind: 'busy', text: t('ui2.radio.saving', { n, speaker }) };
}

// keyVerdict is the line after a key was written: confirmed only when the
// read-back holds it (keyHolds), otherwise the speaker did not confirm.
export function keyVerdict(n, speaker, confirmed) {
  return confirmed
    ? { kind: 'ok', text: t('ui2.radio.saved', { n, speaker }) }
    : { kind: 'warn', text: t('ui2.radio.notConfirmed', { n, speaker }) };
}

// keyFailedVerdict is a key change the speaker refused or never got, with
// the reason in the app's words.
export function keyFailedVerdict(n, speaker, reason, kind = 'error') {
  return { kind, text: t('ui2.radio.saveFailed', { n, speaker, error: reason || t('modal.unknownError') }) };
}

// keyFailedNote is keyFailedVerdict as a key tile says it: the reason first
// ("Not changed: The speaker is busy."), since the note already sits in that
// key and a tile shows only two lines of it (discussion #2434). full is the
// whole sentence with the key and the speaker, for the tile's tooltip and its
// screen reader, and for any line that is no tile.
export function keyFailedNote(n, speaker, reason, kind = 'error') {
  const error = reason || t('modal.unknownError');
  return { kind, text: t('ui2.radio.notChanged', { error }), full: t('ui2.radio.saveFailed', { n, speaker, error }) };
}

// keyTileError is any other failed key action the same way: shortKey with the
// reason for the tile, full the sentence that names key and speaker. Without
// a reason there is nothing to put first, and the whole sentence shows.
export function keyTileError(shortKey, full, reason) {
  return reason ? { text: t(shortKey, { reason }), full } : { text: full, full: '' };
}
