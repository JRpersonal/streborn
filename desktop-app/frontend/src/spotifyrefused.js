// spotifyrefused.js: the notice that Spotify refuses the speaker's account on
// (STR) (discussion #1671).
//
// Some accounts never play through STR's Spotify engine: free accounts, and
// Premium accounts Spotify moved to its newer DRM. The speaker remembers which
// account it was refused for until that account plays (the agent's
// accountRefused, internal/spotify/accountrefused.go), so the notice stays up
// for as long as it is true instead of flashing past once as a toast while the
// app happened to be open.
//
// An older agent has only audioKeyRefused, its ten-minute flag. That feeds the
// same notice, so there is one message whichever agent answers.
//
// The notice says three things (Jens, 2026-12-06, reversing the 2026-11-23
// "no support step" rule):
//
//   why      Spotify only lets an account play on players like (STR) if it
//            played on such players recently, and enables no account that
//            is new to them (docs/streaming/spotify.md, "Known limitation").
//            No period is named: Spotify's own answers said one year and
//            three months (discussion #2267).
//   now      the speaker's own entry, the one without (STR), still plays the
//            account where the speaker shows it (only speakers that had an
//            account linked before the Bose cloud shut down do, #2119); the
//            Spotify keys go through (STR) and stay silent with it.
//   ask      only Spotify can enable the account: a button to Spotify's
//            contact page and one that copies a short English message for
//            Spotify support, so more people ask and Spotify feels it.
//
// A free account gets its own words instead, because the cure differs:
// Spotify on (STR) needs Premium; upgrading (then a restart) or another
// Premium account is the way on, and no support step is offered.
//
// Where it shows: under the now-playing line while STR's Spotify plays
// (folded, one line until asked), in the UI 2.0 accounts row, and, unfolded,
// in the Spotify section of Music services for the selected speaker whatever
// it plays (refusalPanelHTML). That last place is new: a key press that
// failed leaves the speaker on another source or in standby, where the
// now-playing notice never showed, and the classic layout had no other place.
// Both of those places also name every other account Spotify blocks on the
// speaker (blockedPanelHTML, blockedListHTML, below).

import { escapeHtml } from './utils.js';
import { keyNum } from './presetrows.js';
import { spotifyAccountIdPrefix, spotifyAccountName } from './spotifyaccountlabel.js';
import { blockInfoFromReply, keyBlock } from './spotifykeyblock.js';

// SPOTIFY_SUPPORT_URL is Spotify's contact page. Spotify publishes no support
// mail address; this page leads to the chat and the contact form.
export const SPOTIFY_SUPPORT_URL = 'https://support.spotify.com/contact-spotify-support/';

// SPOTIFY_SUPPORT_MESSAGE is what "Copy a message for Spotify" puts on the
// clipboard. English on purpose, whatever the app's language: it goes to
// Spotify support, not to the user, and English reaches every Spotify agent.
// Polite, factual, no period named and no claim about the account's age.
//
// One line of at most SPOTIFY_SUPPORT_MESSAGE_MAX characters: Spotify's
// support chat cuts a pasted message at 150, and the longer letter this used
// to be arrived as "...Since Bose shut down t" (discussion #2464). It names
// the error code the engine logs for every refused track ("failed retrieving
// aes key with code 1"), because that is what support asks for first. The
// phone remote copies the same text (SP_SUPPORT_MESSAGE in
// internal/webui/assets/index.html).
export const SPOTIFY_SUPPORT_MESSAGE_MAX = 150;
export const SPOTIFY_SUPPORT_MESSAGE = "My account can't play on my Bose speaker's Spotify Connect (go-librespot). It logs in, but audio keys are refused (error code 1). Please enable it.";

// STR_ENTRY_SUFFIX is what the engine adds to the speaker's name in the
// Spotify app's speaker list (internal/spotify/config.go strDeviceNameSuffix).
const STR_ENTRY_SUFFIX = /\s*\(STR\)\s*$/;

// entryNameFromReply is the speaker's name in the Spotify app's speaker list
// without the " (STR)" the engine adds: the speaker's own name, or the pair's
// for a stereo pair (stereo.advertise in /spotify/info). '' when the reply
// does not say (an older agent, a pair's follower, which advertises nothing).
export function entryNameFromReply(np) {
  const adv = np && np.stereo && typeof np.stereo.advertise === 'string' ? np.stereo.advertise : '';
  return adv.replace(STR_ENTRY_SUFFIX, '').trim();
}

// isFreePlan reads the plan from one /spotify/info reply: the explicit
// product when the speaker knows it, otherwise its premiumRequired flag.
function isFreePlan(np) {
  const product = String((np && np.product) || '').toLowerCase();
  if (product === 'premium') return false;
  return product === 'free' || product === 'open' || !!(np && np.premiumRequired);
}

// refusalFromReply turns one /spotify/info reply into what the notice needs,
// or null when there is nothing to say.
export function refusalFromReply(np) {
  if (!np || !(np.accountRefused || np.audioKeyRefused)) return null;
  return {
    name: np.accountRefused ? String(np.accountRefusedName || '').trim() : '',
    free: isFreePlan(np),
    premium: String(np.product || '').toLowerCase() === 'premium',
    sticky: !!np.accountRefused,
    speaker: entryNameFromReply(np),
  };
}

// refusalSupportFor reports whether the notice asks people to write to
// Spotify support: for every refusal that is not a free account's. A free
// account is refused for being free, and Premium is the cure; everything
// else, an unknown plan and an older agent's ten-minute flag included, is
// Spotify's block of the account, which only Spotify can lift (Jens,
// 2026-12-06: a reporter whose ST20 only carried the ten-minute flag got no
// word about it under the old, stricter rule).
export function refusalSupportFor(ref) {
  return !!ref && !ref.free;
}

// refusalText is the notice itself: with the account's name when the speaker
// knows it, otherwise about "this account". With the speaker's name in the
// Spotify app (ref.speaker) it names both entries, so nobody has to guess
// which one is meant (#2464): "Bose (Kitchen) (STR)" is refused, "Bose
// (Kitchen)" without (STR) still plays where the app lists it.
export function refusalText(ref, t) {
  if (!ref) return '';
  if (ref.free) {
    return ref.name ? t('spotify.accountRefusedFreeNamed', { account: ref.name }) : t('spotify.accountRefusedFree');
  }
  const speaker = String(ref.speaker || '').trim();
  if (speaker) {
    return ref.name
      ? t('spotify.accountRefusedNamedAt', { account: ref.name, speaker })
      : t('spotify.accountRefusedAt', { speaker });
  }
  return ref.name ? t('spotify.accountRefusedNamed', { account: ref.name }) : t('spotify.accountRefused');
}

// refusalHelp is the "why" and the "what you can do now" under the notice.
export function refusalHelp(ref, t) {
  if (!ref) return { why: '', tryText: '' };
  return ref.free
    ? { why: t('spotify.refusedFreeWhy'), tryText: t('spotify.refusedFreeTry') }
    : { why: t('spotify.refusedWhy'), tryText: t('spotify.refusedTry') };
}

// refusalBodyHTML is the why, the what-to-do and, for a refusal only Spotify
// can lift, the request to write to Spotify support with its two buttons.
// opts.tryText false leaves the what-to-do out (blockedHelpHTML: its "keys
// stay silent" would contradict a list whose keys all play).
function refusalBodyHTML(ref, t, opts = {}) {
  const help = refusalHelp(ref, t);
  return `<p class="spotify-refused-why">${escapeHtml(help.why)}</p>`
    + (opts.tryText === false ? '' : `<p class="spotify-refused-try">${escapeHtml(help.tryText)}</p>`)
    + refusalSupportHTML(ref, t);
}

// refusalHTML is the notice with its why, what-to-do and support step folded
// away under a short toggle, so the now-playing area stays one line until
// someone asks. opts.lead overrides the first line (the UI 2.0 accounts row
// names the account itself, so it uses the unnamed form), opts.head the whole markup
// above the toggle (a key's note, views/music/keynote.js); opts.fold false
// draws the first line alone, for a row whose speaker's full notice is drawn
// elsewhere on the page.
export function refusalHTML(ref, t, opts = {}) {
  if (!ref) return '';
  const lead = opts.lead !== undefined ? opts.lead : refusalText(ref, t);
  const head = opts.head || `<span class="spotify-refused-lead">${escapeHtml(lead)}</span>`;
  if (opts.fold === false) return head;
  return head + refusalMoreHTML(ref, t);
}

// refusalMoreHTML is the fold alone, for a key's note that leads with its own
// words (views/music/keynote.js).
export function refusalMoreHTML(ref, t) {
  return `<details class="spotify-refused-more"><summary>${escapeHtml(t('spotify.refusedMore'))}</summary>`
    + refusalBodyHTML(ref, t)
    + '</details>';
}

// refusalPanelHTML is the same notice unfolded, for the Spotify section of
// Music services: the lead in bold, then the why, what to do now and the
// support step as plain lines. '' when Spotify refuses nothing.
export function refusalPanelHTML(ref, t) {
  if (!ref) return '';
  return `<p class="spotify-refused-lead"><strong>${escapeHtml(refusalText(ref, t))}</strong></p>`
    + refusalBodyHTML(ref, t);
}

// Which of the speaker's accounts Spotify blocks (Jens, 2026-12-07). The
// notice above is about the account the speaker is logged in as now; a
// household's other account that Spotify blocks went unmentioned while
// another one was logged in, and nobody could tell which account the silent
// keys belonged to. A newer agent lists every blocked account it knows in
// /spotify/info blockedAccounts (internal/spotify/blockedaccounts.go), by
// id. The id never goes on screen (#2318): each entry is drawn with the
// account's display name, or by the keys that play with it (blockedName).
//
//   refused  Spotify refuses the account's audio on (STR): the same why,
//            what works now and support step as the notice. A free account
//            gets the Premium words instead, and no support step.
//   login    Spotify rejected the account's saved login: one tap on the
//            speaker's (STR) entry in the Spotify app with that account
//            logs it in again.
//   nologin  a key here is saved under the account, and the speaker holds
//            no login of it (agent kind noLogin): the key plays with the
//            account logged in, which cannot open that account's private
//            lists. The same tap signs it in (discussion #1077).
//
// A refused account whose stored plan reads Premium (premium) also gets the
// sentence that a Premium that ran out looks the same: the speaker reads an
// account's plan only while that account is logged in on it (#2318).
//
// An older agent sends no list: nothing is drawn, as before.

// blockedAccountsFromReply reads the list from one /spotify/info reply:
// [{ name, short?, kind: 'refused'|'login', free, current, keysPlay?, silentKeys? }], [] for none. name is
// what goes on screen, '' when the speaker knows none; the id stays behind.
// short is then the start of the id ("316r7m…", spotifyAccountIdPrefix), so
// the line can still tell the account apart (blockedName).
// current marks the account logged in now. names are the account names the
// app already knows, merged under the reply's own.
//
// presets are the speaker's keys when the app has them (keysKnownFor in
// views/spotifykeysknown.js): each entry then also carries keys, the numbers of the Spotify
// keys that play with the account (accountKeys), so an account without a
// known name is told apart by its keys instead of reading like any other
// (#2318). Without presets there is no keys field at all.
//
// A refused account whose keys the speaker plays anyway, with another account
// it knows to work (keysPlay), stays listed and carries keysPlay: true, and
// its line says that its keys play with another account (blockedListHTML).
// #2516 left it out, because the list called an account blocked and asked its
// owner to write to Spotify while every key of it played. That made the
// notice come and go with the account that happened to be logged in
// (discussion #1077, issue 31): while the refused account was logged in the
// panel asked its owner to write to Spotify, and one press of its key, which
// played with another account, took the whole notice away although Spotify
// still refused the account. Spotify's refusal is about the account, so the
// notice stays for as long as the speaker knows it, and the keys line keeps
// it from reading as if the keys were silent. Not marked: the account logged
// in now (its own notice is about what plays now) and an account all of
// whose keys still get the badge here (keyBlock, the badge's own rule: a
// key holding the account's own Liked Songs never plays with another
// account). When only some of them do, silentKeys names those, and the list
// says of each key what it does (discussion #1077). Without the speaker's
// keys at hand keysPlay alone decides, as it does for the badge of a key that
// holds any other list.
export function blockedAccountsFromReply(np, names, presets) {
  const list = np && Array.isArray(np.blockedAccounts) ? np.blockedAccounts : [];
  if (!list.length) return [];
  const known = { ...(names || {}), ...((np && np.accountNames) || {}) };
  const current = String((np && np.account) || '').trim();
  const info = blockInfoFromReply(np);
  const seen = new Set();
  const out = [];
  for (const b of list) {
    const id = String((b && b.account) || '').trim();
    const kind = listKind(b);
    if (!id || !kind || seen.has(id)) continue;
    seen.add(id);
    const entry = { name: spotifyAccountName(id, known), kind, free: kind === 'refused' && !!b.free, current: !!current && id === current };
    const short = entry.name ? '' : spotifyAccountIdPrefix(id);
    if (short) entry.short = short;
    if (kind === 'refused' && !entry.free && b.premium) entry.premium = true;
    if (Array.isArray(presets)) entry.keys = accountKeys(presets, id, current);
    // Said only where there is a key to say it about: an account no key
    // here uses gets no "its keys play anyway".
    if (keysPlayAnyway(b, current)) {
      const silent = entry.keys ? silentKeysOf(presets, id, info) : [];
      if (!entry.keys || entry.keys.length > silent.length) {
        entry.keysPlay = true;
        if (silent.length) entry.silentKeys = silent;
      }
    }
    out.push(entry);
  }
  return out;
}

// listKind is the kind one entry of a reply's blockedAccounts is drawn as:
// 'refused', 'login' (Spotify rejected the saved login) or 'nologin' (a key
// here is saved under the account and the speaker holds no login of it,
// discussion #1077); '' for a kind this app does not know.
function listKind(b) {
  switch (b && b.kind) {
    case 'refused': return 'refused';
    case 'loginRejected': return 'login';
    case 'noLogin': return 'nologin';
    default: return '';
  }
}

// keysPlayAnyway reports whether b, one entry of a reply's blockedAccounts,
// is a refused account other than the one logged in now (current) whose keys
// the speaker plays with another account (keysPlay). That holds for every key
// but the ones of silentKeysOf.
function keysPlayAnyway(b, current) {
  const id = String((b && b.account) || '').trim();
  return !!id && b.kind === 'refused' && id !== current && !!b.keysPlay;
}

// silentKeysOf are the slots of the keys among presets saved under the
// account id that still get the badge (spotifykeyblock.js keyBlock), so this
// list and the key cards always name the same ones. For an account whose keys
// play anyway that is a key with its own Liked Songs, as in the agent's
// chooseKeyAccount (keyAcctOwnList). info is blockInfoFromReply of the reply.
function silentKeysOf(presets, id, info) {
  return accountKeys(presets.filter((p) => keyBlock(p, info)), id, '');
}

// accountKeys are the slots of the Spotify keys among presets that play
// with the account id, in order: a key saved under it, and a key saved
// without an account while id is the one logged in now (the speaker plays
// such a key with that one, spotifykeyblock.js keyBlock).
export function accountKeys(presets, id, current) {
  const out = [];
  for (const p of presets || []) {
    if (!p || p.type !== 'spotify') continue;
    const slot = Number(p.slot);
    if (!Number.isFinite(slot)) continue;
    const own = String(p.account || '').trim();
    if (own === id || (!own && !!current && id === current)) out.push(slot);
  }
  return out.sort((a, b) => a - b);
}

// keyNames lists slots as the user knows the keys: "2, 3 (twice), 4".
function keyNames(slots, t) {
  return slots.map((s) => keyNum(s, t)).join(', ');
}

// blockedName is what an entry of the list is called on screen: the
// account's name; for one without a known name, the keys that play with it
// on this speaker, or that no key here uses it (so a household does not take
// it for one of the accounts its keys play with); without the speaker's keys
// at hand, "an account without a known name". An account whose id start is
// known (short) is named by it, with its keys after it: "Account 316r7m…
// (keys 2, 5)" (Jens, 2026-12-16).
export function blockedName(b, t) {
  if (b && b.name) return b.name;
  const keys = b && Array.isArray(b.keys) ? b.keys : null;
  if (b && b.short) return blockedShortName(b, keys, t);
  if (!keys) return t('spotify.blocked.nameless');
  // A set-aside login no key uses is simply another account: "an account
  // that no key uses" under "Signed in as ..." read like a block of the
  // account that plays (Jens, 2026-12-09).
  if (!keys.length && blockedReason(b) === 'login') return t('spotify.blocked.otherAccount');
  if (!keys.length) return t('spotify.blocked.namelessNoKey');
  if (keys.length === 1) return t('spotify.blocked.namelessKey', { key: keyNum(keys[0], t) });
  return t('spotify.blocked.namelessKeys', { keys: keyNames(keys, t) });
}

// blockedShortName is blockedName for an account known only by the start of
// its id (b.short): the id start alone without the speaker's keys at hand and
// for a set-aside login no key uses, otherwise with the keys that play with it
// or that no key here uses it.
function blockedShortName(b, keys, t) {
  const id = b.short;
  if (!keys || (!keys.length && blockedReason(b) === 'login')) return t('spotify.accountIdPrefix', { id });
  if (!keys.length) return t('spotify.blocked.idNoKey', { id });
  if (keys.length === 1) return t('spotify.blocked.idKey', { id, key: keyNum(keys[0], t) });
  return t('spotify.blocked.idKeys', { id, keys: keyNames(keys, t) });
}

// blockedReason is why one entry of a reply's blockedAccounts is blocked, in
// one word: 'refused' (Spotify refuses its audio on (STR)), 'free' (refused
// for being a free account), 'login' (Spotify rejected its saved login) or
// 'nologin' (a key is saved under it and the speaker holds no login of it);
// '' for an entry it cannot read.
export function blockedReason(b) {
  if (!b) return '';
  if (b.kind === 'loginRejected' || b.kind === 'login') return 'login';
  if (b.kind === 'noLogin' || b.kind === 'nologin') return 'nologin';
  if (b.kind === 'refused') return b.free ? 'free' : 'refused';
  return '';
}

// blockedReasonsFromReply maps the id of every account a /spotify/info reply
// lists as blocked to its blockedReason, {} for none. For matching an account
// the app already holds by id (the login the copy button spreads, the account
// a key plays under); the ids are never drawn.
export function blockedReasonsFromReply(np) {
  const list = np && Array.isArray(np.blockedAccounts) ? np.blockedAccounts : [];
  const out = {};
  for (const b of list) {
    const id = String((b && b.account) || '').trim();
    const why = blockedReason(b);
    if (id && why && !out[id]) out[id] = why;
  }
  return out;
}

// blockedReasonText is the short line naming a blockedReason, the same words
// as the badge on the Spotify page; '' for none.
export function blockedReasonText(why, t) {
  switch (why) {
    case 'login': return t('spotify.blocked.login');
    case 'nologin': return t('spotify.blocked.noLogin');
    case 'free': return t('spotify.blocked.free');
    case 'refused': return t('spotify.blocked.refused');
    default: return '';
  }
}

// blockedBadge is what an entry says about its account.
function blockedBadge(b, t) {
  const why = blockedReason(b);
  // In the list a rejected login is an older sign-in the speaker set aside,
  // not a block: the account itself may play fine anywhere else. Unless a
  // key here is saved under it: then that key has lost its account's login,
  // and the list says so plainly (discussion #1077).
  if (why === 'login') return loginFixInline(b) ? t('spotify.blocked.loginEnded') : t('spotify.blocked.loginOld');
  return blockedReasonText(why, t);
}

// loginFixInline reports whether a listed account's line carries the step
// that signs it in (spotify.blocked.loginFix) right under its name: an
// account a key here is saved under, whose login Spotify ended ('login' with
// keys) or which has no login on the speaker at all ('nologin', listed only
// for a key's account). The step is what makes that key play again, so it is
// not folded away with the rest of the help.
function loginFixInline(b) {
  const why = blockedReason(b);
  if (why === 'nologin') return true;
  return why === 'login' && Array.isArray(b.keys) && b.keys.length > 0;
}

// keysPlayText is the line of an account whose keys play anyway (keysPlay),
// naming the ones that do when the speaker's keys are at hand: "Key 1 plays
// anyway, with another Spotify account this speaker holds."
export function keysPlayText(b, t) {
  const silent = (b && b.silentKeys) || [];
  const keys = (b && Array.isArray(b.keys) ? b.keys : []).filter((k) => !silent.includes(k));
  if (keys.length === 1) return t('spotify.blocked.keysPlayKey', { key: keyNum(keys[0], t) });
  if (keys.length > 1) return t('spotify.blocked.keysPlayKeys', { keys: keyNames(keys, t) });
  return t('spotify.blocked.keysPlay');
}

// keysSilentText is the line after it, for the keys of such an account that
// hold its own Liked Songs and stay silent (silentKeys); '' for none.
export function keysSilentText(b, t) {
  const keys = (b && b.silentKeys) || [];
  if (!keys.length) return '';
  return keys.length === 1 ? t('spotify.blocked.keysSilentKey', { key: keyNum(keys[0], t) }) : t('spotify.blocked.keysSilentKeys', { keys: keyNames(keys, t) });
}

// blockedListHTML is one line per blocked account: its name and a badge
// saying what Spotify does to it. An account whose keys play anyway with
// another account (keysPlay) leads with a line saying so, in the theme's
// "fine" green (discussion #1077: the small grey line under the warning badge
// read as if the keys stayed silent while they played), followed by one for
// those of its keys that do stay silent. '' for an empty list.
export function blockedListHTML(list, t) {
  if (!list || !list.length) return '';
  return '<ul class="spotify-blocked-list">' + list.map((b) => `<li class="spotify-blocked-item" data-kind="${b.kind}${b.free ? '-free' : ''}">`
    + (b.keysPlay ? `<span class="spotify-blocked-plays">${escapeHtml(keysPlayText(b, t))}</span>` : '')
    + (b.silentKeys ? `<span class="spotify-blocked-silent">${escapeHtml(keysSilentText(b, t))}</span>` : '')
    + `<span class="spotify-blocked-name">${escapeHtml(blockedName(b, t))}</span> `
    + `<span class="spotify-blocked-badge">${escapeHtml(blockedBadge(b, t))}</span>`
    + (loginFixInline(b) ? `<span class="spotify-blocked-fix">${escapeHtml(t('spotify.blocked.loginFix'))}</span>` : '')
    + '</li>').join('') + '</ul>';
}

// keysMayStaySilent reports whether a listed account is refused for its own
// sake (not a free one) and may have a key here that stays silent without its
// line saying so: its keys do not play anyway (keysPlay, whose line names the
// ones that do not), and it is not known to have no key here.
function keysMayStaySilent(b) {
  if (!b || b.kind !== 'refused' || b.free || b.keysPlay) return false;
  return !(Array.isArray(b.keys) && !b.keys.length);
}

// blockedHelpHTML is what the accounts in list need said once each: the login
// step, the why, what works now (only while a key may stay silent) and the
// support step for a refused account,
// the Premium words for a free one. covered is a refusal notice already on
// show (refusalFromReply), whose own why and support step are not repeated.
export function blockedHelpHTML(list, t, covered = null) {
  if (!list || !list.length) return '';
  let html = '';
  // A login whose line already carries its step (loginFixInline) needs it
  // said only there.
  if (list.some((b) => b.kind === 'login' && !loginFixInline(b))) html += `<p class="spotify-blocked-step">${escapeHtml(t('spotify.blocked.loginStep'))}</p>`;
  // The what-to-do ends in "so they stay silent with this account": left out
  // when no listed account has a key that stays silent (#2516, #1077).
  if (list.some((b) => b.kind === 'refused' && !b.free) && !(covered && !covered.free)) {
    html += refusalBodyHTML({ free: false }, t, { tryText: list.some(keysMayStaySilent) });
  }
  if (list.some((b) => b.kind === 'refused' && b.free) && !(covered && covered.free)) html += refusalBodyHTML({ free: true }, t);
  // Said for the listed accounts even when the notice above covers the why.
  if (list.some((b) => b.kind === 'refused' && !b.free && b.premium)) html += `<p class="spotify-blocked-step">${escapeHtml(t('spotify.blocked.premiumLapsed'))}</p>`;
  return html;
}

// blockedOthers is the list without the account a refusal notice already
// names (the one logged in now), so no account is listed twice.
export function blockedOthers(list, ref) {
  return (list || []).filter((b) => !(ref && b.current));
}

// blockedTitleKey heads the list: "Blocked by Spotify" while any account in
// it is really refused, "Signed out on this speaker" when the list only holds
// set-aside logins and key accounts without a login, which one tap in the
// Spotify app brings back.
export function blockedTitleKey(ref, others) {
  if (!ref && (others || []).every((b) => blockedReason(b) === 'login' || blockedReason(b) === 'nologin')) return 'spotify.blocked.titleLogin';
  return ref ? 'spotify.blocked.titleAlso' : 'spotify.blocked.title';
}

// blockedPanelHTML is the Spotify section's panel for the selected speaker:
// the notice about the account logged in now when there is one
// (refusalPanelHTML), then every other account Spotify blocks there, named,
// with what they need said. '' when nothing is blocked.
export function blockedPanelHTML(ref, list, t) {
  const others = blockedOthers(list, ref);
  let html = refusalPanelHTML(ref, t);
  if (!others.length) return html;
  html += '<div class="spotify-blocked">'
    + `<p class="spotify-blocked-title"><strong>${escapeHtml(t(blockedTitleKey(ref, others)))}</strong></p>`
    + blockedListHTML(others, t)
    + blockedHelpHTML(others, t, ref)
    + '</div>';
  return html;
}

// refusalSupportHTML is the request to write to Spotify support and its two
// buttons, '' unless refusalSupportFor holds. Deterministic on purpose: the
// now-playing row is rebuilt only when this HTML changes, and the click
// feedback ("Copied") is set on the live button, never in here, so a poll
// does not snap an opened toggle shut. Clicks are wired once, by delegation
// on the data-str-refusal attribute (spotifyrefusedsupport.js).
export function refusalSupportHTML(ref, t) {
  if (!refusalSupportFor(ref)) return '';
  return `<p class="spotify-refused-support">${escapeHtml(t('spotify.refusedSupport'))}</p>`
    + '<p class="spotify-refused-actions">'
    + `<button type="button" class="btn btn-mini" data-str-refusal="open">${escapeHtml(t('spotify.refusedSupportOpen'))}</button>`
    + `<button type="button" class="btn btn-mini" data-str-refusal="copy">${escapeHtml(t('spotify.refusedSupportCopy'))}</button>`
    + '</p>';
}

// strSpotifyLocation reports whether the speaker plays from STR's own Spotify
// engine: the engine's stream, or a container location that is not the
// speaker's own Spotify receiver. Same predicate the status poll asks the
// engine under, so the notice shows exactly where its answer comes from.
export function strSpotifyLocation(loc, boxSpotify) {
  return /\/spotify\/stream|\/playback\/container/.test(loc || '') && !boxSpotify;
}

// refusalFor is the refusal the now-playing area shows, null for none: only
// while the selected speaker plays from STR's Spotify, and only from an answer
// that speaker gave since it last played something else (over, status.js).
export function refusalFor(st) {
  const ref = st && st.spotifyRefusal;
  const box = st && st.currentBox;
  if (!ref || ref.over || !box || ref.host !== box.host || ref.port !== box.port) return null;
  if (!strSpotifyLocation(st.nowLocation, st.nowBoxSpotify)) return null;
  return ref;
}

// refusalNoticeFor is the text the now-playing area leads with, '' for none.
export function refusalNoticeFor(st, t) {
  return refusalText(refusalFor(st), t);
}
