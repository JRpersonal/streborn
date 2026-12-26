// views/spotifyui2model.js: what the UI 2.0 preview's Spotify view shows,
// decided from the shared state without touching the DOM (unit-tested).
//
// Two questions: is the selected speaker playing something from Spotify that
// can go on one of its keys, and which Spotify login does every speaker hold.
// The answers come from the same reads the Music view uses (the speaker's
// now-playing and the agent's /spotify/info), nothing new is asked.

import { labelOf } from '../boxes.js';
import { escapeHtml, isLibraryPreset, spotifySaveContextURI } from '../utils.js';
import { ROW_SIZE, slotRow } from '../presetrows.js';
import { spotifyAccountLabel } from '../spotifyaccountlabel.js';
import { blockedAccountIds, blockedAccountsFromReply, blockedReasonText, refusalFromReply } from '../spotifyrefused.js';
import { spotifyKeyHoldsContext } from '../spotifynowplaying.js';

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
// and says so if it still cannot tell). account is the Spotify account STR's
// engine plays under, and only while the speaker plays the engine's stream:
// the speaker's own Spotify entry names no account, and the engine's login
// says nothing about who plays there ('' then).
export function spotifyPlaying(s) {
  const st = s || {};
  const loc = st.nowLocation || '';
  if (!SPOTIFY_LOCATION.test(loc) || IDLE_STATES.has(st.nowPlayState || '')) {
    return { playing: false, name: '', uri: '', kind: '', account: '' };
  }
  const uri = spotifySaveContextURI(st.nowSource, loc, st.spotifyNow ? st.spotifyNow.context : '');
  const engine = /\/spotify\/stream/.test(loc);
  const account = engine && st.spotifyNow ? String(st.spotifyNow.account || '').trim() : '';
  return { playing: true, name: String(st.nowName || '').trim(), uri, kind: spotifyContextKind(uri), account };
}

// keySlots is the keys of the selected speaker as the view draws them, in
// order, an empty key included: six, or twelve on a speaker that keeps the
// second row (rows 2, #1110: slots 7 to 12 are keys 1 to 6 pressed twice).
// here is true on the key that already holds the playing context, which the
// speaker would refuse to store a second time. account is the account that
// plays ('' when unknown): Liked Songs has one URI for every account, so a key
// holding another member's Liked Songs is not "here" (#2229,
// spotifyKeyHoldsContext).
export function keySlots(presets, uri, rows = 1, account = '') {
  const list = Array.isArray(presets) ? presets : [];
  const out = [];
  const max = (rows >= 2 ? 2 : 1) * ROW_SIZE;
  for (let slot = 1; slot <= max; slot++) {
    const p = list.find((x) => x && x.slot === slot) || null;
    const name = p ? String(p.name || '').trim() : '';
    out.push({
      slot,
      row: slotRow(slot),
      name,
      empty: !p || !name,
      spotify: !!p && p.type === 'spotify',
      // What a filled key plays, so the view names it the way it names
      // Spotify (#1587): a music-library track, album or folder, or a station.
      // A native service key (Pandora and the like) is neither.
      library: !!p && p.type !== 'spotify' && isLibraryPreset(p),
      radio: !!p && (!p.type || p.type === 'radio') && !isLibraryPreset(p),
      here: !!uri && spotifyKeyHoldsContext(p, uri, account),
    });
  }
  return out;
}

// accountText is the line under a row's pill, '' when there is nothing to add
// to it: a speaker logged in under an account whose name is not known says
// "Logged in" in its pill already, and a promise that the name would follow
// held for nobody whose speaker Spotify kept answering with 429 (discussion
// #1077).
export function accountText(r, tr) {
  switch (r.state) {
    case 'in': return r.account ? tr('ui2.spotify.acct.inAs', { account: r.account }) : '';
    case 'saved': return r.account ? tr('ui2.spotify.acct.savedAs', { account: r.account }) : tr('ui2.spotify.acct.saved');
    case 'none': return tr('ui2.spotify.acct.none', { name: r.name });
    case 'offline': return tr('ui2.spotify.acct.offline', { name: r.name });
    // No answer: said plainly, with the speaker's own page as the way on
    // (acctOpenHTML), never a pointer to settings somewhere else.
    default: return tr('ui2.feedback.acctUnknown', { name: r.name });
  }
}

// accountLineHTML is the line under a row's pill: the account text and the
// plan after it, the plan alone when there is no text (no leading dot), and
// nothing at all when both are empty.
export function accountLineHTML(text, plan, free) {
  if (!text && !plan) return '';
  const planHTML = plan ? `<span class="sp2-acct-plan${free ? ' is-free' : ''}">${text ? ' · ' : ''}${escapeHtml(plan)}</span>` : '';
  return `<p class="sp2-acct-line">${escapeHtml(text)}${planHTML}</p>`;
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
// agent. An account listed there is left out of others, so no account is
// named twice.
//
// plan is 'premium', 'free' (a key cannot start a playlist then) or '' when the
// speaker could not find out. others are the other accounts the speaker keeps
// a login for, by name.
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
//
// held is every login the speaker keeps, [{account, active, name}], from an
// agent that can list them (SpotifyStoredLogins' accounts), undefined from an
// older one. With it, others are exactly the stored logins beside the one the
// speaker plays with, by name or the start of the id, instead of the accounts
// the speaker merely learned a name for: after copying two accounts the list
// named only one (Jens, 2026-12-20).
export function accountRow(box, reply, names, stored, presets, held) {
  const row = { host: box.host, port: box.port, name: labelOf(box), state: 'unknown', account: '', plan: '', others: [], othersPlay: false, refused: false, refusal: null, blocked: [] };
  if (box.offline) return { ...row, state: 'offline' };
  const np = reply || null;
  const canRecall = np && np.canRecall !== null && np.canRecall !== undefined ? !!np.canRecall : undefined;
  const id = np ? String(np.account || '').trim() : '';
  const kept = String(stored || '').trim();
  const heldNames = {};
  for (const l of Array.isArray(held) ? held : []) {
    const n = String((l && l.name) || '').trim();
    if (l && l.account && n) heldNames[l.account] = n;
  }
  if (!np || (!id && canRecall === undefined)) {
    if (!kept) return row;
    const known0 = { ...heldNames, ...(names || {}) };
    const saved = { ...row, state: 'saved', account: spotifyAccountLabel(kept, known0), others: heldOthers(held, kept, known0, new Set()) };
    if (Array.isArray(held)) saved.logins = rowLogins(held, kept, saved, null, known0, presets);
    return saved;
  }
  const known = { ...heldNames, ...(names || {}), ...(np.accountNames || {}) };
  if (id) {
    row.state = 'in';
    row.account = spotifyAccountLabel(id, known);
  } else {
    row.state = canRecall || kept ? 'saved' : 'none';
    row.account = spotifyAccountLabel(kept, known);
  }
  row.refusal = refusalFromReply(np);
  row.refused = !!row.refusal;
  row.blocked = blockedAccountsFromReply(np, known, presets);
  const blockedIds = blockedAccountIds(np);
  const product = String(np.product || '').toLowerCase();
  if (product === 'premium') row.plan = 'premium';
  else if (product === 'free' || product === 'open' || np.premiumRequired) row.plan = 'free';
  const others = new Set();
  for (const [k, v] of Object.entries(np.accountNames || {})) {
    const n = String(v || '').trim();
    if (k !== id && n && n !== row.account && !blockedIds.has(k)) others.add(n);
  }
  row.others = [...others].sort((a, b) => a.localeCompare(b));
  if (Array.isArray(held)) row.others = heldOthers(held, id || kept, known, blockedIds);
  row.othersPlay = othersPlay(np.blockedAccounts, held, id || kept, blockedIds, presets);
  if (Array.isArray(held)) row.logins = rowLogins(held, id || kept, row, np, known, presets);
  return row;
}

// rowLogins is every login the speaker keeps as the list draws it, one line
// per account with its x (#2584): the one it is logged in as first, then the
// others by name. id is what the x hands to the speaker and never goes on
// screen. blocked is that account's own entry of the speaker's blocked list;
// the row's list leaves it out then (listed), so no account is named twice.
function rowLogins(held, current, row, np, known, presets) {
  const cur = String(current || '').trim();
  const low = (v) => String(v || '').trim().toLowerCase();
  const seen = new Set();
  const out = [];
  const add = (id, plan) => {
    if (!id || seen.has(low(id))) return;
    seen.add(low(id));
    // The id stays out of anything that lists or prints the row.
    const l = Object.defineProperty({}, 'id', { value: id });
    Object.assign(l, { label: spotifyAccountLabel(id, known), current: low(id) === low(cur), plan: '' });
    if (l.current) l.plan = row.plan;
    if (!l.plan && plan) l.plan = low(plan) === 'premium' ? 'premium' : 'free';
    const entry = !l.current && np && Array.isArray(np.blockedAccounts) ? np.blockedAccounts.find((b) => b && b.account === id) : null;
    if (entry) {
      [l.blocked] = blockedAccountsFromReply({ ...np, blockedAccounts: [entry] }, known, presets);
      const twin = l.blocked && row.blocked.find((b) => JSON.stringify(b) === JSON.stringify(l.blocked));
      if (twin) twin.listed = true;
    }
    out.push(l);
  };
  add(cur, '');
  for (const l of held) add(String((l && l.account) || '').trim(), l && l.plan);
  for (const l of out) {
    const h = held.find((x) => x && low(x.account) === low(l.id));
    if (!l.plan && h && h.plan) l.plan = low(h.plan) === 'premium' ? 'premium' : 'free';
  }
  return out.sort((a, b) => (b.current - a.current) || a.label.localeCompare(b.label));
}

// othersPlay says whether a Spotify key on the speaker still plays while the
// account logged in now cannot (a free one): the speaker says a blocked
// account's keys play with another account it knows to work (keysPlay in its
// own blockedAccounts, read raw: the list drawn leaves it off the logged-in
// account, whose own notice is about what plays now), or
// another login the speaker holds, which Spotify does not block, has a key
// of its own here. held is the speaker's logins (an agent that lists them
// all), presets its keys; without either only the speaker's keysPlay counts. Keys saved with
// a Premium account that is not signed in on the speaker play with the free
// one and stay silent, so "Premium keys still play" was wrong there
// (discussion #2737).
function othersPlay(blocked, held, current, blockedIds, presets) {
  if ((Array.isArray(blocked) ? blocked : []).some((b) => b && b.keysPlay)) return true;
  if (!Array.isArray(held) || !Array.isArray(presets)) return false;
  const cur = String(current || '').trim().toLowerCase();
  const keyed = new Set(presets
    .filter((p) => p && p.type === 'spotify')
    .map((p) => String(p.account || '').trim().toLowerCase())
    .filter(Boolean));
  return held.some((l) => {
    const acct = String((l && l.account) || '').trim();
    return !!acct && acct.toLowerCase() !== cur && !(l && l.active) && !blockedIds.has(acct) && keyed.has(acct.toLowerCase());
  });
}

// freePlanKey is the i18n key of a Free account row's plan line: keys of
// another account signed in here still play (othersPlay), or every Spotify
// key stays silent until a Premium account is signed in on the speaker.
export function freePlanKey(row) {
  return row && row.othersPlay ? 'ui2.spotify.acct.freeOthersPlay' : 'ui2.spotify.acct.freeSilent';
}

// heldOthers are the stored logins of a speaker beside the one it plays with
// (current), as labels, sorted; an account Spotify blocks is listed with its
// badge instead (blocked), so it is left out here.
function heldOthers(held, current, known, blockedIds) {
  const cur = String(current || '').trim().toLowerCase();
  const out = new Set();
  for (const l of Array.isArray(held) ? held : []) {
    const acct = String((l && l.account) || '').trim();
    if (!acct || acct.toLowerCase() === cur || (l && l.active) || blockedIds.has(acct)) continue;
    out.add(spotifyAccountLabel(acct, known));
  }
  return [...out].sort((a, b) => a.localeCompare(b));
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
