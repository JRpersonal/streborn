// keyoutcome.js: what became of a Spotify key press that went on in the
// background (discussion #2318).
//
// A Spotify key answers the press at once and loads the playlist afterwards,
// so when that later part gives up or changes course the key tile only lit
// up and went dark again. The agent now keeps the last such outcome per key
// (internal/webui/keyoutcome.go) and hands the ones of the last two minutes
// out in /api/status, which this app polls anyway, as
//
//   <strKeyNote slot="12" code="..." id="..." ageSec="14" account="Grace"/>
//
// Only outcomes the agent is certain of have a code:
//
//   no-login                        the speaker has no Spotify login it can use
//   not-reachable                   Spotify was not reachable; press again
//   account-refused-played-current  Spotify refused the key's account; the
//                                   key played with the speaker's current one
//   spotify-refused                 Spotify refuses the account on (STR): the
//                                   same words as the refusal notice
//                                   (spotifyrefused.js). With keyFree="1" the
//                                   key belongs to another account, one on
//                                   Spotify Free (account= its name), and the
//                                   note says both and what helps (#1077)
//   account-busy-played-other       the key's account was playing on another
//                                   device, so the key played with another
//                                   household account (playsAs="Sam")
//   account-busy-continued-other    the key's account started playing on
//                                   another device, so the speaker went on
//                                   with another household account
//   key-account-no-login            the key holds its account's own list
//                                   (Liked Songs) and the speaker has no
//                                   login of that account, so it did not
//                                   play (account="Grace" when known)
//   key-login-missing               the key's account has no login on the
//                                   speaker (Spotify ended it, or it never
//                                   had one), and the account that played
//                                   instead could not open the key's list,
//                                   so it did not play (discussion #1077)
//   engine-missing                  the press could not play because the
//                                   speaker's Spotify engine is not on it
//                                   (an update cut short dropped it): no
//                                   press helps until the update runs again
//                                   (#2694)
//
// A code this app does not know is shown as nothing. A note is shown once,
// close to the keys, until it is dismissed: once it has been on screen and
// left it (dismissed, another speaker chosen, the key pressed again), it does
// not come back, and a note that was on screen when the app last ran counts as
// seen after a restart.

import { keyLabel } from './presetrows.js';
import { refusalText } from './spotifyrefused.js';

// KEY_NOTE_MAX_AGE_SEC is how old a press may be for its note: the agent hands
// out nothing older, and the app does not trust a reading that says otherwise.
export const KEY_NOTE_MAX_AGE_SEC = 120;

const CODES = Object.freeze({
  'no-login': (n, t) => t('keyNote.noLogin'),
  'not-reachable': (n, t) => t('keyNote.notReachable'),
  'engine-missing': (n, t) => t('keyNote.engineMissing'),
  'account-refused-played-current': (n, t) => (n.account
    ? t('keyNote.accountRefusedNamed', { account: n.account })
    : t('keyNote.accountRefused')),
  // The refusal notice's own first line, unnamed: the note is about the
  // press, the full notice with its why and the support step stays in Music
  // services. ctx.speaker names the speaker's entry in the Spotify app
  // (#2464).
  'spotify-refused': (n, t, ctx) => refusalText({ name: '', free: false, speaker: (ctx && ctx.speaker) || '' }, t),
  // Named only when both names are known; one name alone reads oddly.
  'account-busy-played-other': (n, t) => (n.account && n.playsAs
    ? t('keyNote.accountBusyNamed', { account: n.account, playsAs: n.playsAs })
    : t('keyNote.accountBusy')),
  'account-busy-continued-other': (n, t) => (n.account && n.playsAs
    ? t('keyNote.accountBusyContinuedNamed', { account: n.account, playsAs: n.playsAs })
    : t('keyNote.accountBusyContinued')),
  // Under the logged-in account the key would play that person's Liked
  // Songs, so it did not play at all (discussion #1077).
  'key-account-no-login': (n, t) => (n.account
    ? t('keyNote.keyAccountNoLoginNamed', { account: n.account })
    : t('keyNote.keyAccountNoLogin')),
  // The key's own account has no login on the speaker and the one logged
  // in cannot open the key's list, so nothing played (discussion #1077).
  // The note names the one tap that brings the account back.
  'key-login-missing': (n, t) => (n.account
    ? t('keyNote.keyLoginMissingNamed', { account: n.account })
    : t('keyNote.keyLoginMissing')),
});

// PRESS_FAILED are the codes that say a press did not play at all. The
// others (account-refused-played-current, the two busy codes) played, with
// another account.
const PRESS_FAILED = new Set(['no-login', 'not-reachable', 'engine-missing', 'spotify-refused', 'key-account-no-login', 'key-login-missing']);

const known = (code) => Object.prototype.hasOwnProperty.call(CODES, code);

function attr(tag, name) {
  const m = tag.match(new RegExp(`\\s${name}="([^"]*)"`));
  return m ? m[1] : '';
}

function decodeAttr(v) {
  return v
    .replace(/&#34;|&quot;/g, '"')
    .replace(/&#39;|&apos;/g, "'")
    .replace(/&lt;/g, '<')
    .replace(/&gt;/g, '>')
    .replace(/&#x9;|&#9;/g, '\t')
    .replace(/&#xA;|&#10;/g, '\n')
    .replace(/&amp;/g, '&');
}

// keyNotesFromStatus reads the notes out of one /api/status body. Every note
// it returns has a known code, a key number and an age within the window.
export function keyNotesFromStatus(xml) {
  const out = [];
  if (typeof xml !== 'string' || !xml.includes('<strKeyNote')) return out;
  const tags = xml.match(/<strKeyNote\b[^>]*\/>/g) || [];
  for (const tag of tags) {
    const slot = parseInt(attr(tag, 'slot'), 10);
    const code = attr(tag, 'code');
    const id = attr(tag, 'id');
    const ageSec = parseInt(attr(tag, 'ageSec'), 10);
    if (!(slot >= 1 && slot <= 12) || !known(code) || !id) continue;
    if (!(ageSec >= 0 && ageSec <= KEY_NOTE_MAX_AGE_SEC)) continue;
    const note = {
      slot, code, id, ageSec,
      account: decodeAttr(attr(tag, 'account')).trim(),
      playsAs: decodeAttr(attr(tag, 'playsAs')).trim(),
    };
    if (code === 'spotify-refused' && attr(tag, 'keyFree') === '1') note.keyFree = true;
    out.push(note);
  }
  return out.sort((a, b) => a.slot - b.slot);
}

// keyNoteSeenKey is what the "shown once" record remembers a note by.
export function keyNoteSeenKey(host, note) {
  return `${host || ''}|${note.slot}|${note.id}`;
}

// keyNotesToShow is the notes of host still to show: known, fresh and not
// done. seen maps keyNoteSeenKey to 'showing' or 'done'.
export function keyNotesToShow(notes, seen, host) {
  return (notes || []).filter((n) => known(n.code) && (seen || {})[keyNoteSeenKey(host, n)] !== 'done');
}

// markKeyNotesShown records what is on screen now: the shown notes become
// 'showing', and a note that was showing and is not any more (another speaker,
// the key pressed again, aged out) becomes 'done' for good. It returns the
// updated record.
export function markKeyNotesShown(seen, shown, host) {
  const next = { ...(seen || {}) };
  const now = new Set((shown || []).map((n) => keyNoteSeenKey(host, n)));
  for (const k of Object.keys(next)) {
    if (next[k] === 'showing' && !now.has(k)) next[k] = 'done';
  }
  for (const k of now) next[k] = 'showing';
  return pruneSeen(next);
}

// seenAfterRestart is the record as a new start of the app reads it back: a
// note that was on screen when the app last ran has been seen, so it is done.
export function seenAfterRestart(seen) {
  const out = {};
  if (!seen || typeof seen !== 'object') return out;
  for (const [k, v] of Object.entries(seen)) {
    if (v === 'showing' || v === 'done') out[k] = 'done';
  }
  return out;
}

// dismissKeyNote marks one note done.
export function dismissKeyNote(seen, host, note) {
  return pruneSeen({ ...(seen || {}), [keyNoteSeenKey(host, note)]: 'done' });
}

// pruneSeen keeps the record small: a note older than its window can never
// come back, so only the newest entries matter. ids are the agent's
// millisecond times, newest last.
function pruneSeen(seen) {
  const keys = Object.keys(seen);
  if (keys.length <= 40) return seen;
  const id = (k) => Number(k.split('|')[2]) || 0;
  keys.sort((a, b) => id(a) - id(b));
  const out = {};
  for (const k of keys.slice(-40)) out[k] = seen[k];
  return out;
}

// keyNoteText is a note in words: the key ("Key 12", "Key 6 · 2×") and the
// sentence about it. Null for a code this app does not know. ctx.speaker is
// the speaker's name in the Spotify app, for the refusal's words.
// ctx.engineMissing is the app's own reading of the speaker (enginestate.js):
// a speaker on an older agent answers a press without the engine with
// not-reachable, and "press it again" was the wrong advice (#2694).
// ctx.account is what the app calls the key's account ("Grace", "316r7m…"), for a speaker that knows no name for it.
export function keyNoteText(note, t, ctx = {}) {
  if (!note || !known(note.code)) return null;
  // Before the key's own mark: signing a free account in again helps nobody.
  if (note.keyFree) return keyFreeWords(note, t, ctx.account);
  const own = refusedKeyOwnWords(note, t, ctx.block);
  const code = note.code === 'not-reachable' && ctx.engineMissing === true ? 'engine-missing' : note.code;
  return { key: keyLabel(note.slot, t), text: own || CODES[code](note, t, ctx) };
}

// keyFreeWords is a keyFree note in the parts it is drawn in: what went wrong
// as the title, why, and how to fix it. text is all of it in one line, for a
// place with room for one. The account stands in brackets in every language, so
// an account nobody has a name for leaves them out instead of standing there
// empty.
function keyFreeWords(note, t, account) {
  const key = keyLabel(note.slot, t);
  const why = t('keyNote.keyAccountFree', { account: String(note.account || account || '').trim() })
    .replace(/\s*[(（]\s*[)）]/, '');
  const fixLabel = t('keyNote.keyFreeFixLabel');
  const fix = t('keyNote.keyFreeFix');
  return { key, title: t('keyNote.keyFreeTitle', { key }), why, fixLabel, fix, text: `${why} ${fixLabel} ${fix}` };
}

// refusedKeyOwnWords is what a refused press says when the key's own mark
// tells a different story (ctx.block, spotifykeyblock.js keyBlock): a key
// whose account's login Spotify rejected played with another account, and
// that one was refused. The cure is signing the key's account in again,
// exactly what the key's "Sign in again" mark says, never Spotify support
// (#1587). A key saved without an account is saved again from the (STR)
// entry (#2318). null when the refusal's own words stand.
export function refusedKeyOwnWords(note, t, block) {
  if (!note || note.code !== 'spotify-refused' || !block) return null;
  if (block.kind === 'login') return `${t('preset.spotifyBlocked.login')} ${t('spotify.blocked.loginStep')}`;
  if (block.kind === 'noAccount') return `${t('preset.spotifyNoAccount.why')} ${t('preset.spotifyNoAccount.step')}`;
  return null;
}

// keyNoteForPress finds, in one /api/status body, the note that says a press
// of key slot made at pressedAt (ms, this app's clock) did not play: a note
// of a failing code, no older than the press. ageSec counts on the speaker,
// so only the time since the press is compared, with a second or two of
// slack for the rounding. null when there is none (yet).
//
// Recently played asks it while it waits for a replayed Spotify card to
// start, so a refused start says so instead of "Sent to Kitchen. It has not
// started yet." standing on the card for good (discussion #2464).
export function keyNoteForPress(xml, slot, pressedAt, nowMs) {
  if (!(slot >= 1) || !(pressedAt > 0)) return null;
  const sinceSec = Math.max(0, (nowMs - pressedAt) / 1000);
  return keyNotesFromStatus(xml)
    .find((n) => n.slot === slot && PRESS_FAILED.has(n.code) && n.ageSec <= sinceSec + 2) || null;
}
