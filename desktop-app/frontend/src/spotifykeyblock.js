// spotifykeyblock.js: the muted red badge on a Spotify key whose account
// Spotify blocks on that speaker (#2353).
//
// More and more accounts are refused by Spotify on STR speakers, and a key
// saved under such an account plays nothing when pressed. The key cards say so
// before the press: a short "Blocked" badge in the key's head, and a tooltip
// with why and what to do (the reason distinctions of the Spotify page,
// spotifyrefused.js).
//
// Two looks, because the two cases last differently (#2318): a refused
// account (Spotify will not play it on (STR), only Spotify can lift that) is
// the red "Blocked"; a rejected login, which one tap in the Spotify app (or
// an engine update) usually clears, is the amber "Sign in again".
//
// Which account a key plays with is the speaker's decision, not the app's
// (internal/spotify/keyaccount.go):
//
//   - a key keeps the account it was saved under (preset.account) and a
//     recall switches to it;
//   - a key whose account is known not to work plays with another account the
//     speaker knows to work, unless the key holds the account's own list
//     (Liked Songs), which under another account would be another list;
//   - a key saved without an account plays with the account logged in now.
//
// So the badge reads only what the speaker said in /spotify/info:
// blockedAccounts names each blocked account and whether its keys play anyway
// (keysPlay, the speaker's own fallback choice), and account is the one
// logged in now. A key is badged when its account is blocked and nothing
// plays it in its place:
//
//   key with an account   its account is listed, and keysPlay is false or
//                         the key holds that account's own list;
//   key without one       the account logged in now is listed (the speaker
//                         plays such a key with it and with nothing else).
//                         Its badge is its own, amber "No account": the key
//                         has no account of its own (saved while the phone
//                         played to the speaker's native entry, not the
//                         "(STR)" one), and the cure is saving it again from
//                         the (STR) entry, never Spotify support (#2318).
//                         Nobody logged in: no badge by this rule, the
//                         speaker cannot tell which account would play it.
//
// A speaker without any Spotify login it could use (canRecall false, nobody
// logged in) refuses every Spotify key, so every one of them is badged, amber
// "Not logged in", before the first press (#2722). A key whose own account is
// blocked keeps that badge, it says more.
//
// A key whose own account has no login on the speaker (the agent's noLogin) is
// amber "Not logged in" when nothing plays it instead: it holds that account's
// own list, or the logins the speaker does have cannot play either, the one
// signed in or, with nobody signed in, the ones it keeps (savedLoginBlocked,
// #2737). While the one signed in is a free account it says "Needs Premium".
//
// No answer from the speaker (an older agent without blockedAccounts, an
// offline speaker, the info not fetched yet) is no badge: never a guess.
//
// A refused account whose stored plan reads Premium (premium) gets one more
// sentence in the tooltip: the speaker learns an account's plan only while
// that account is logged in on it, so a Premium that ran out while another
// account was logged in still reads Premium, and looks exactly like Spotify's
// block (#2318).
//
// The phone remote (internal/webui/assets/index.html) carries copies of
// accountBoundURI, blockInfoFromReply and keyBlock for its own key marker;
// spotifykeyblock.test.js runs them against these.

import { escapeAttr, escapeHtml } from './utils.js';

// LIKED_SONGS is the playlist id Spotify Connect announces for Liked Songs, the
// same for every account (keyaccount.go likedSongsAlias).
const LIKED_SONGS = '37i9dQZF1F5p3rmiWPIYgZ';

// accountBoundURI mirrors the agent's accountBoundKeyURI: a list that is a
// different one for every account, which a key never plays with another
// account.
export function accountBoundURI(uri) {
  const raw = String(uri || '').trim();
  const u = raw.toLowerCase();
  return raw.includes(LIKED_SONGS) || u.includes(':collection') || u.includes('/collection');
}

// blockInfoFromReply keeps what the badge needs from one /spotify/info reply:
// the account logged in now and the blocked accounts by id. null for no reply;
// an empty list for an agent that sends none (older than the Spotify page's
// list), so the keys of such a speaker stay as they were.
export function blockInfoFromReply(np) {
  if (!np) return null;
  const list = Array.isArray(np.blockedAccounts) ? np.blockedAccounts : [];
  const blocked = [];
  const noLogin = [];
  for (const b of list) {
    const id = String((b && b.account) || '').trim();
    if (id && b.kind === 'noLogin') { noLogin.push({ account: id, keysPlay: !!b.keysPlay }); continue; }
    const kind = b && b.kind === 'loginRejected' ? 'login' : (b && b.kind === 'refused' ? 'refused' : '');
    if (!id || !kind) continue;
    const free = kind === 'refused' && !!b.free;
    const entry = { account: id, kind, free, keysPlay: !!b.keysPlay };
    if (kind === 'refused' && !free && b.premium) entry.premium = true;
    blocked.push(entry);
  }
  const out = { account: String(np.account || '').trim(), blocked };
  // The key accounts without a login here (kind noLogin), only when there
  // are any: keyBlock reads them for a key no login here can play.
  if (noLogin.length) out.noLogin = noLogin;
  // Nobody signed in, and no login the speaker keeps can play (#2737).
  if (np.savedLoginBlocked && !out.account) out.savedBlocked = true;
  // No login on the speaker at all: it refuses every Spotify key.
  if (np.canRecall === false && !out.account) out.nobody = true;
  return out;
}

// keyBlock answers for one key: null when it plays (or nobody can tell), else
// { kind: 'refused' | 'free' | 'login' | 'noAccount' | 'needsPremium' | 'noLogin' | 'nobody' }, plus premium: true for a refused
// account whose stored plan reads Premium. info is blockInfoFromReply's
// answer for the key's speaker.
export function keyBlock(preset, info) {
  if (!preset || preset.type !== 'spotify' || !info) return null;
  return accountBlock(preset, info) || (info.nobody ? { kind: 'nobody' } : null);
}

// accountBlock is keyBlock's answer from the blocked accounts alone.
function accountBlock(preset, info) {
  const own = String(preset.account || '').trim();
  // A key without an account plays with whoever is signed in: nobody is, and
  // no login kept here can (#2737).
  if (!own && info.savedBlocked) return { kind: 'nobody' };
  if (!info.blocked || !(info.blocked.length || info.noLogin)) return null;
  const account = own || info.account;
  if (!account) return null;
  const entry = info.blocked.find((b) => b.account === account);
  if (!entry) {
    // A key whose own account has no login here plays with the account
    // logged in now (the agent's noLogin). When that one is a free account
    // the speaker lists, the key stays silent until a Premium account is
    // signed in: "Needs Premium", on the app and the phone alike (#1587).
    // When Spotify refuses it, or nobody is signed in and no login kept here
    // can play, the key waits for its own account (#2737). So does a key
    // holding that account's own list, whoever is signed in: the speaker
    // never plays it with another account. An account nothing is known
    // against is not listed, and its key gets no badge.
    const nl = own && own !== info.account ? (info.noLogin || []).find((b) => b.account === own) : null;
    if (!nl) return null;
    if (accountBoundURI(preset.uri)) return { kind: 'noLogin' };
    if (nl.keysPlay) return null;
    if (!info.account) return info.savedBlocked ? { kind: 'noLogin' } : null;
    const cur = info.blocked.find((b) => b.account === info.account);
    if (!cur) return null;
    return cur.kind === 'refused' && cur.free ? { kind: 'needsPremium' } : { kind: 'noLogin' };
  }
  // The speaker's fallback holds for a key that names its account; a key
  // without one already plays with the logged-in account and nothing else.
  if (own && entry.keysPlay && !accountBoundURI(preset.uri)) return null;
  if (entry.kind === 'login') return { kind: 'login' };
  // A key without an account is silent because of the account that happens
  // to be logged in, not its own: saving it again from the (STR) entry gives
  // it one. Never "ask Spotify support" for it (#2318).
  if (!own) return { kind: 'noAccount' };
  if (entry.free) return { kind: 'free' };
  return entry.premium ? { kind: 'refused', premium: true } : { kind: 'refused' };
}

// loginWaits reports whether a key waits for a tap in the Spotify app that is
// likely to come soon: one of its login marks (#2722). "Not logged in" on a
// key whose account is missing here counts only while nobody is signed in or
// the account signed in is blocked: next to a playing account, a key of
// somebody else's Liked Songs may keep it for good, and must not keep the
// speaker on the short re-read.
export function loginWaits(presets, info) {
  if (!info) return false;
  const plays = !!info.account && !info.blocked.some((b) => b.account === info.account);
  const kinds = plays ? ['login', 'nobody'] : ['login', 'nobody', 'noLogin'];
  return (presets || []).some((p) => kinds.includes((keyBlock(p, info) || {}).kind));
}

// The notices a Spotify save adds after "saved" (keySaveNotice), and the
// message each one shows.
export const KEY_SAVE_NOTICE_TEXT = {
  'needs-login': 'preset.spotifyKeyNeedsLogin',
  'no-login': 'preset.spotifyKeyNoLogin',
  'cannot-play': 'preset.spotifyKeyNoPlayableAccount',
  'needs-premium': 'preset.spotifyKeyNeedsPremium',
  'plan-unknown': 'preset.spotifyKeyPlanUnknown',
};

// ownEntrySaveNote is what a Spotify save says when the playlist came from the
// speaker's OWN Spotify entry (the one without "(STR)"): the key plays it later
// with the login the (STR) entry holds, which may be another account than the
// one playing now, and the speaker cannot tell which account plays on its own
// entry (#2676). The save is not blocked: for an account Spotify refuses on the
// (STR) entry this is the only way to get a playlist onto a key.
//
// f: ownEntry (spotifyPlaysOnOwnEntry, read before the save), account (the
// login the key was stored with), label (that account as the app labels it,
// '' when none can be shown) and notice (keySaveNotice). A warning of its own
// wins; the plan hint gives way, since it comes again later in the run.
// Returns { key, params } or null.
export function ownEntrySaveNote(f) {
  if (!f || !f.ownEntry || !String(f.account || '').trim()) return null;
  if (f.notice && f.notice !== 'none' && f.notice !== 'plan-unknown') return null;
  const label = String(f.label || '').trim();
  return label
    ? { key: 'preset.spotifyKeyOwnEntryNamed', params: { account: label } }
    : { key: 'preset.spotifyKeyOwnEntry', params: {} };
}

// keySaveNotice decides what a Spotify save says after the speaker STORED the
// key: 'none', or one of KEY_SAVE_NOTICE_TEXT. Never a guess: a fact the
// speaker could not give ("cannot tell") never becomes a warning.
//
// f holds what the save read from /spotify/info (the later read when the save
// asked twice): canRecall, premiumRequired and planKnown (undefined when the
// speaker did not say), gate (keySaveGate), info (blockInfoFromReply of that
// reply), and the key as stored, account and uri. planHintShown is whether
// the plan hint was already given in this app run.
//
//   - An agent with the save gate (#2434) has already judged the key with
//     everything it knows (the key's account, the refusals, the plans, its
//     own fallback) and refuses one that could not play before anything is
//     written. A save that went through there plays, so the app adds no
//     warning of its own; only the plan hint stays, since an unknown plan is
//     the one thing the agent lets through.
//   - An older agent stores every key. Then the app judges the key the way
//     the badge does: no login at all (canRecall false), else the key's badge
//     (keyBlock: its own account, or the logged-in one for a key without
//     one, and the speaker's fallback through keysPlay). premiumRequired is
//     the plan of the account logged in NOW, so it speaks for the key only
//     when that is the key's account (or the key has none) and the speaker
//     has not listed that account with a fallback: before this, a key that
//     another household account plays was told it needed Premium.
export function keySaveNotice(f) {
  const planHint = f.canRecall === true && f.premiumRequired === false && f.planKnown === false && !f.planHintShown;
  if (f.gate === true) return planHint ? 'plan-unknown' : 'none';
  if (f.canRecall === false) return 'needs-login';
  const account = String(f.account || '').trim();
  const block = keyBlock({ type: 'spotify', account, uri: f.uri || '' }, f.info);
  if (block) {
    if (block.kind === 'needsPremium') return 'needs-premium';
    if (block.kind === 'nobody') return 'needs-login';
    return ['login', 'noLogin', 'noAccount'].includes(block.kind) ? 'no-login' : 'cannot-play';
  }
  if (f.premiumRequired === true) {
    const active = String((f.info && f.info.account) || '').trim();
    const plays = account || active;
    const anotherAccount = !!account && !!active && account !== active;
    const listed = !!plays && !!f.info && Array.isArray(f.info.blocked) && f.info.blocked.some((b) => b.account === plays);
    if (!anotherAccount && !listed) return 'needs-premium';
    return 'none';
  }
  return planHint ? 'plan-unknown' : 'none';
}

// presetErrorTip is the tooltip of a key's error line (views/music/presets.js
// presetStateLabel): what to do, for the two Spotify press errors whose cure is
// a step in the Spotify app; the message itself when it is too long for the two
// lines a key shows of it (#2694); '' for every other error, whose line says
// enough.
export function presetErrorTip(msg, tr) {
  if (!msg) return '';
  if (msg === tr('play.errSpotifyPremium')) return tr('preset.spotifyNeedsPremium.tip');
  if (msg === tr('play.errSpotifyLogin')) return tr('play.errSpotifyLoginHelp');
  // Chinese and Japanese characters are about twice as wide.
  const wide = /[\u3040-\u30ff\u4e00-\u9fff]/.test(msg);
  return msg.length > (wide ? 18 : 36) ? msg : '';
}

// keyBlockSignature is a short string of every badge on a key list, so a
// fresh reply repaints the keys only when a badge comes or goes.
export function keyBlockSignature(presets, info) {
  return (presets || []).map((p) => {
    const b = p ? keyBlock(p, info) : null;
    return b ? `${p.slot}:${b.kind}${b.premium ? '+premium' : ''}` : '';
  }).filter(Boolean).join(',');
}

// keyBlockTip is the tooltip: why the key stays silent, what helps, and that
// the key can hold something else.
export function keyBlockTip(block, t) {
  if (!block) return '';
  const parts = [];
  if (block.kind === 'login') {
    parts.push(t('preset.spotifyBlocked.login'), t('spotify.blocked.loginStep'));
  } else if (block.kind === 'noAccount') {
    parts.push(t('preset.spotifyNoAccount.why'), t('preset.spotifyNoAccount.step'));
  } else if (block.kind === 'free') {
    parts.push(t('preset.spotifyBlocked.free'));
  } else if (block.kind === 'needsPremium') {
    parts.push(t('preset.spotifyNeedsPremium.tip'));
  } else if (block.kind === 'noLogin') {
    // Signing its account in brings the key back: nothing to reassign.
    return `${t('play.errSpotifyKeyAccountNoLogin')}\n${t('spotify.blocked.loginFix')}`;
  } else if (block.kind === 'nobody') {
    // The key is fine once somebody signs in: nothing to reassign.
    return t('play.errSpotifyLoginHelp');
  } else {
    // The button and the page are named with their own words, so the
    // tooltip says exactly what the app shows.
    parts.push(t('preset.spotifyBlocked.refused'), t('preset.spotifyBlocked.refusedStep', {
      services: t('nav.spotify'),
      copy: t('spotify.refusedSupportCopy'),
    }));
    if (block.premium) parts.push(t('spotify.blocked.premiumLapsed'));
  }
  parts.push(t('preset.spotifyBlocked.reassign'));
  return parts.join(' ');
}

// BLOCKED_ICON is a small "no entry" circle beside the word, drawn in the
// badge's own colour, so the badge reads the same in every theme.
const BLOCKED_ICON = '<svg class="key-blocked-icon" viewBox="0 0 16 16" width="11" height="11" aria-hidden="true" focusable="false">'
  + '<circle cx="8" cy="8" r="6.25" fill="none" stroke="currentColor" stroke-width="1.5"/>'
  + '<line x1="3.6" y1="12.4" x2="12.4" y2="3.6" stroke="currentColor" stroke-width="1.5"/></svg>';

// keyBlockWord is the badge's word: "Sign in again" for a rejected login, the
// step that usually clears it, "No account" for a key saved without one,
// "Not logged in" when its account or any at all is missing on the speaker,
// "Blocked" for an account Spotify refuses.
export function keyBlockWord(block, t) {
  if (!block) return '';
  if (block.kind === 'login') return t('musicServices.tab.signInAgain');
  if (block.kind === 'noAccount') return t('preset.spotifyNoAccount.badge');
  if (block.kind === 'needsPremium') return t('musicServices.tab.needsPremium');
  if (block.kind === 'nobody' || block.kind === 'noLogin') return t('ui2.spotify.acct.pillNone');
  return t('preset.spotifyBlocked.badge');
}

// keyBlockBadgeHTML is the badge in a key tile's head: the word "Blocked" on
// screen, the whole tooltip for a screen reader in the same element, so the
// badge never speaks by its colour alone. A focusable button (Enter or Space
// toggle the tooltip, keyblocktip.js), so the tooltip opens from the keyboard
// too; a press on it is not a press on the key (utils.js isKeyChrome). '' for
// a key that plays.
//
// opts.slot and opts.scope name the badge, so its open tooltip follows a
// redraw of the keys (keyblocktip.js syncKeyBlockTip). opts.inButton is for a
// badge inside a key that is itself a button (the UI 2.0 key editor): no
// focus stop of its own there, the key's name carries the word, and the
// editor's hint line under the keys says the rest for the chosen key.
export function keyBlockBadgeHTML(block, t, opts = {}) {
  if (!block) return '';
  const tip = keyBlockTip(block, t);
  const word = keyBlockWord(block, t);
  const name = opts.slot ? ` data-slot="${escapeAttr(opts.slot)}" data-scope="${escapeAttr(opts.scope || 'keys')}"` : '';
  if (opts.inButton) {
    return `<span class="key-blocked key-blocked--in-button" data-kind="${block.kind}"${name} data-key-tip="${escapeAttr(tip)}">`
      + BLOCKED_ICON + `<span class="key-blocked-word">${escapeHtml(word)}</span></span>`;
  }
  return `<span class="key-blocked" role="button" data-kind="${block.kind}" tabindex="0"${name}`
    + ` aria-label="${escapeAttr(`${word}: ${tip}`)}" data-key-tip="${escapeAttr(tip)}">`
    + BLOCKED_ICON
    + `<span class="key-blocked-word">${escapeHtml(word)}</span></span>`;
}
