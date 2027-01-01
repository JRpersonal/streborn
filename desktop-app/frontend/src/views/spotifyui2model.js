// views/spotifyui2model.js: what the UI 2.0 preview's Spotify view shows,
// decided from the shared state without touching the DOM (unit-tested).
//
// Two questions: is the selected speaker playing something from Spotify that
// can go on one of its keys, and which Spotify login does every speaker hold.
// The answers come from the same reads the Music view uses (the speaker's
// now-playing and the agent's /spotify/info), nothing new is asked.

import { labelOf } from '../boxes.js';
import { spotifySaveContextURI } from '../utils.js';
import { spotifyAccountLabel } from '../spotifyaccountlabel.js';
import { blockedAccountsFromReply, blockedReasonText, blockedReasonsFromReply, refusalFromReply } from '../spotifyrefused.js';
import { spotifyContextURL } from '../spotifylinks.js';

// A location of this shape is Spotify on the speaker: STR's own engine stream
// or the speaker's native Spotify entry. The same test savePresetCase makes
// before it takes the Spotify save path.
const SPOTIFY_LOCATION = /\/spotify\/stream|\/playback\/container/;

// Play states in which nothing is on: the key would be saved from whatever the
// speaker last reported, which is not what the user hears.
const IDLE_STATES = new Set(['', 'STANDBY', 'STOP_STATE', 'INVALID_PLAY_STATE']);

// spotifyContextKind names what a spotify: URI points at: playlist, album,
// artist, track, show or episode, or '' for anything else. The old
// spotify:user:<id>:playlist:<id> form is a playlist too.
export function spotifyContextKind(uri) {
  const parts = String(uri || '').split(':');
  if (parts[0] !== 'spotify' || parts.length < 3) return '';
  const kind = parts[parts.length - 2];
  return ['playlist', 'album', 'artist', 'track', 'show', 'episode'].includes(kind) ? kind : '';
}

// spotifyPlaying reads the selected speaker's now-playing. playing is true
// while Spotify plays (or is paused) on it; uri is the context a key would get,
// '' when the speaker has not told it yet (the save path asks the speaker again
// and says so if it still cannot tell). url is its page on
// open.spotify.com, '' when it has none the app is sure of (spotifylinks.js).
export function spotifyPlaying(s) {
  const st = s || {};
  const loc = st.nowLocation || '';
  if (!SPOTIFY_LOCATION.test(loc) || IDLE_STATES.has(st.nowPlayState || '')) {
    return { playing: false, name: '', uri: '', kind: '', url: '' };
  }
  const uri = spotifySaveContextURI(st.nowSource, loc, st.spotifyNow ? st.spotifyNow.context : '');
  const album = /\/spotify\/stream/.test(loc) && st.spotifyNow ? st.spotifyNow.albumUri : '';
  return { playing: true, name: String(st.nowName || '').trim(), uri, kind: spotifyContextKind(uri), url: spotifyContextURL(uri, album) };
}

// accountRow turns one speaker's /spotify/info answer into its row in the
// accounts list.
//
//   offline  the speaker is offline, it was not asked
//   unknown  no answer: unreachable, or an agent older than the login fields
//   in       logged in; account is the display name, "Account 316r7m…" when
//            the speaker has not learned the name yet (spotifyaccountlabel.js
//            spotifyAccountLabel: the full id never goes on screen)
//   saved    no live session, but a stored login the speaker signs in with
//   none     never picked in the Spotify app, nothing stored
//
// refused is true while the speaker says Spotify refuses the account it is
// logged in as on (STR) (spotifyrefused.js): the row then carries the same
// short notice as the now-playing area, and refusal carries what its why and
// what-to-try need (free account or not).
//
// blocked is every account the speaker knows Spotify blocks, the one logged in
// now or not (spotifyrefused.js blockedAccountsFromReply), [] on an older
// agent.
//
// plan is 'premium', 'free' (a key cannot start a playlist then) or '' when the
// speaker could not find out.
//
// savedBlocked is why a saved login cannot play while nobody is signed in,
// 'free' or 'refused', as the speaker says (savedLoginBlocked, #2737); ''
// otherwise. It is about the stored account when the speaker lists that one
// as blocked, else about the logins it keeps.
//
// stored is the id of the account the speaker's stored login belongs to, as
// the app read it from the speaker (SpotifyStoredLogins), '' when it holds
// none or did not say. It is what puts a name on a saved login: a speaker
// that is not signed in right now reports no account of its own, and the row
// said "a login is saved" without whose (Jens, 2026-11-29). A stored login
// is a saved one whatever else the speaker answered.
//
// presets are the speaker's keys when the app has them (spotifykeysknown.js
// keysKnownFor), undefined otherwise: with them, each blocked
// account also says which keys play with it (blockedAccountsFromReply), so
// one without a known name is named by its keys.
export function accountRow(box, reply, names, stored, presets) {
  const row = { host: box.host, port: box.port, name: labelOf(box), state: 'unknown', account: '', plan: '', refused: false, refusal: null, savedBlocked: '', blocked: [] };
  if (box.offline) return { ...row, state: 'offline' };
  const np = reply || null;
  const canRecall = np && np.canRecall !== null && np.canRecall !== undefined ? !!np.canRecall : undefined;
  const id = np ? String(np.account || '').trim() : '';
  const kept = String(stored || '').trim();
  if (!np || (!id && canRecall === undefined)) {
    if (!kept) return row;
    return { ...row, state: 'saved', account: spotifyAccountLabel(kept, names || {}) };
  }
  const known = { ...(names || {}), ...(np.accountNames || {}) };
  if (id) {
    row.state = 'in';
    row.account = spotifyAccountLabel(id, known);
  } else {
    row.state = canRecall || kept ? 'saved' : 'none';
    row.account = spotifyAccountLabel(kept, known);
    if (np.savedLoginBlocked) row.savedBlocked = blockedReasonsFromReply(np)[kept] || np.savedLoginBlocked;
  }
  row.refusal = refusalFromReply(np);
  row.refused = !!row.refusal;
  row.blocked = blockedAccountsFromReply(np, known, presets);
  const product = String(np.product || '').toLowerCase();
  if (product === 'premium') row.plan = 'premium';
  else if (product === 'free' || product === 'open' || np.premiumRequired || row.savedBlocked === 'free') row.plan = 'free';
  return row;
}

// syncAllSummary is the line under the copy button after every login was
// copied (SyncAllSpotifyLogins): how many logins reached how many speakers,
// then one sentence for each login Spotify refused on a speaker, each speaker
// too old to keep more than one login, and each speaker that did not answer.
// tone is 'ok' when nothing went wrong, 'warn' otherwise.
export function syncAllSummary(res, names, t) {
  const r = res || {};
  const label = (id, name) => (name ? name : spotifyAccountLabel(id, names || {}));
  const notes = [];
  for (const tg of Array.isArray(r.targets) ? r.targets : []) {
    const results = Array.isArray(tg.results) ? tg.results : [];
    if (tg.tooOld) {
      const got = results.find((x) => x.result === 'copied');
      notes.push(got
        ? t('spotify.syncAllTooOld', { speaker: tg.speaker, account: label(got.account, got.name) })
        : t('spotify.syncAllTooOldNone', { speaker: tg.speaker }));
    }
    for (const x of results) {
      if (x.result === 'refused') notes.push(t('spotify.syncAllRefused', { speaker: tg.speaker, account: label(x.account, x.name) }));
    }
  }
  for (const speaker of Object.keys(r.failed || {})) notes.push(t('spotify.syncAllFailed', { speaker }));
  const copies = Number(r.copies) || 0;
  const n = Array.isArray(r.synced) ? r.synced.length : 0;
  const head = copies > 0 ? t('spotify.syncAllDone', { copies, n }) : (notes.length ? '' : t('spotify.syncAllAlready'));
  return { text: [head, ...notes].filter(Boolean).join(' '), tone: notes.length ? 'warn' : 'ok' };
}

// syncSources are the logins the copy button can spread: one per account, on
// the first speaker that holds it, so a household with two accounts gets two
// choices and one with a single account gets one. ids maps a speaker's host
// to the id of the account its stored login belongs to; the id only tells
// accounts apart here and is not handed on. account is the display name of
// THAT login's account (names, what the speakers learned, id to name), the
// start of its id ("Account 316r7m…", spotifyAccountLabel) when nobody
// learned it yet. It used to be the row's account, which is the
// one the speaker plays under right now: a speaker logged in as one account
// while its stored login belongs to another named the wrong one, and two
// entries could read the same.
//
// blocked maps a speaker's host to what it reports Spotify blocks, account id
// to 'refused', 'free' or 'login' (spotifyrefused.js
// blockedReasonsFromReply); kept beside the rows like ids, so no id ever sits
// in a row. An entry whose account Spotify blocks carries why (syncBlocked),
// so the selector can mark it and say that copying it does not help; an
// entry nothing is known against carries no blocked at all.
export function syncSources(rows, ids, names, blocked) {
  const seen = new Set();
  const out = [];
  for (const r of rows || []) {
    if (r.state !== 'in' && r.state !== 'saved') continue;
    const id = String((ids || {})[r.host] || '').trim();
    if (!id || seen.has(id)) continue;
    seen.add(id);
    const why = syncBlocked(r.host, id, blocked);
    out.push({ host: r.host, speaker: r.name, account: spotifyAccountLabel(id, names), ...(why ? { blocked: why } : {}) });
  }
  return out;
}

// syncBlocked is why copying the login of account id from the speaker at host
// would not make it play elsewhere: 'refused' or 'free' when any speaker says
// Spotify refuses that account on (STR) (Spotify refuses the account, not
// one speaker), 'login' only when that speaker itself says Spotify rejected
// that very login. Another speaker's rejected login for the same account says
// nothing about this one; copying this one is the cure there. '' for none.
function syncBlocked(host, id, blocked) {
  const all = blocked || {};
  const own = (all[host] || {})[id] || '';
  if (own) return own;
  for (const reasons of Object.values(all)) {
    const why = (reasons || {})[id];
    if (why === 'refused' || why === 'free') return why;
  }
  return '';
}

// syncOptionLabel is one entry of the "Account to copy" selector: the
// account's name and the speaker it is copied from. A login whose account
// has no known name reads "Account 316r7m…" (syncSources); one with no label
// at all says so in words. The name comes only from Spotify's
// /v1/me answer, which a speaker remembers once it got one
// (internal/spotify/accountnames.go); while Spotify answers that call with
// 429, as it does for whole households for days (#1077), a modern account
// (an opaque id, which never goes on screen) has no name anywhere in the
// house. "Login on Living Room" read as if the entry had lost its account
// (Jens, 2026-12-06).
//
// An account Spotify blocks stays selectable but says why at the end, in a
// few words (Jens, 2026-12-07): someone may still want to copy it, but must
// not believe it will play.
const SYNC_MARK = { refused: 'ui2.spotify.sync.markRefused', free: 'ui2.spotify.sync.markFree', login: 'ui2.spotify.sync.markLogin' };

export function syncOptionLabel(s, t) {
  const base = s.account
    ? t('ui2.spotify.sync.option', { account: s.account, speaker: s.speaker })
    : t('ui2.spotify.sync.optionNameless', { speaker: s.speaker });
  const mark = SYNC_MARK[s.blocked];
  return mark ? `${base} ${t(mark)}` : base;
}

// syncWarning is the line by the copy button while a blocked account is
// chosen: the same words as its badge on the Spotify page, that copying it
// will not make it play on the other speakers, and for a rejected login the
// step that logs it in again. '' for an account nothing is known against.
export function syncWarning(s, t) {
  const why = blockedReasonText(s && s.blocked, t);
  if (!why) return '';
  const text = t('ui2.spotify.sync.warn', { why });
  return s.blocked === 'login' ? `${text} ${t('spotify.blocked.loginStep')}` : text;
}
