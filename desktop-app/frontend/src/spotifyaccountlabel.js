// What a preset tile may show about the Spotify account it was saved under.
//
// The tile has carried the account since the Spotify-logo change, to tell apart
// presets belonging to different accounts. That is genuinely useful when the
// account is an old-style Spotify username, which is a name a person chose and
// recognises.
//
// Modern Spotify accounts do not have one. What arrives is the canonical user
// id, an opaque 22-to-28 character run of lowercase letters and digits. Printed
// on the tile it tells the owner nothing they can use, and it is a personal
// identifier that resolves to a public profile page: it went into a support mail
// on 2026-09-30, and on 2026-10-02 it reached a public issue after all, both in
// a screenshot of this line and in clear inside an attached diagnostic.
//
// It also misled a reporter about what STR was doing. Two presets carried two
// different ids and they read the pair as evidence that the speaker was reusing
// a cached credential from another account. The ids were simply the two accounts
// they had actually used.
//
// The first attempt kept the line and cut an opaque id to a four-character tail.
// The reporter's answer to that was the right one: four characters of an opaque
// id are not a name either, and the line still serves no purpose to an owner.
//
// So the id does not go on screen at all now, in any length. What goes on screen
// is the account's DISPLAY NAME, which the speaker remembers the first time
// Spotify answers for that account and then keeps, so it survives the engine
// being logged in as somebody else, Spotify being unreachable, and a reboot.
//
// Since 2026-12-16 an account the speaker knows no name for is no longer left
// blank where an account is labelled (spotifyAccountLabel). Spotify answers the
// name lookup with HTTP 429 "API rate limit exceeded" for long stretches, so
// many accounts never get a name, and a household could not tell its accounts
// apart. Such an account now reads "Account 316r7m…": the first six characters
// of the id. Six characters of a 22-to-28 character id do not lead to a profile
// page, and the full id still never goes on screen. A known name always wins.

import { t } from './i18n/index.js';

// OPAQUE_MIN_LEN is where "this is a machine-generated id, not a name" starts.
// Spotify's canonical ids are 22 characters or more; the longest human usernames
// that show up in the field are well under this.
const OPAQUE_MIN_LEN = 16;

// ID_PREFIX_LEN is how much of an opaque id may go on screen for an account
// without a known name: enough to tell a household's accounts apart, far too
// little to find the profile it belongs to (Jens, 2026-12-16).
export const ID_PREFIX_LEN = 6;

// Accounts made around the same time can start with the same six characters,
// and a household often makes its accounts on one day. Two of them read
// "Account 316r7m…" both, one playing and one blocked, as if one account
// were listed twice (discussion #1587). Such an account also gets the last
// characters of its id, as few as tell it apart: "Account 316r7m…k2".
const ID_TAIL_MIN = 2;
const ID_TAIL_MAX = 4;

// household holds the opaque ids the speakers have named so far, only to see
// whether two of them share their start.
const household = new Set();

// noteSpotifyAccounts takes the account ids the speakers named
// (views/spotifyaccountsmodel.js), so every place that labels an account
// afterwards tells two with the same start apart the same way.
export function noteSpotifyAccounts(ids) {
  for (const v of ids || []) {
    const id = String(v || '').trim();
    if (looksOpaque(id)) household.add(id);
  }
}

// looksOpaque reports whether an account string is a machine id rather than a
// name somebody chose: long, and nothing but lowercase letters and digits. A
// username with capitals, a dot, a dash, an underscore or an at-sign is a name.
export function looksOpaque(account) {
  const s = String(account || '').trim();
  return s.length >= OPAQUE_MIN_LEN && /^[a-z0-9]+$/.test(s);
}

// spotifyAccountName is the account's name, or an empty string when none is
// known.
//
// names maps account id to the display name the speaker remembered. An old-style
// username is already a name and stands on its own when nothing was remembered.
//
// The id is never a fallback here: an unknown account gives ''. Where an
// account is labelled on screen, spotifyAccountLabel adds the short id prefix
// for that case.
export function spotifyAccountName(account, names) {
  const id = String(account || '').trim();
  if (!id) return '';
  if (names && typeof names === 'object') {
    const remembered = String(names[id] || '').trim();
    if (remembered) return remembered;
  }
  if (!looksOpaque(id)) return id;
  return '';
}

// spotifyAccountIdPrefix is the start of an opaque account id that may go on
// screen, ID_PREFIX_LEN characters and an ellipsis ("316r7m…"), or '' for an
// account that is not an opaque id (a username is a name and shows as such).
// When another account of the household starts the same, the end of the id
// follows ("316r7m…k2", noteSpotifyAccounts).
export function spotifyAccountIdPrefix(account) {
  const id = String(account || '').trim();
  if (!looksOpaque(id)) return '';
  const start = id.slice(0, ID_PREFIX_LEN);
  const alike = [...household].filter((o) => o !== id && o.startsWith(start));
  if (!alike.length) return `${start}\u2026`;
  let n = ID_TAIL_MIN;
  while (n < ID_TAIL_MAX && alike.some((o) => o.endsWith(id.slice(-n)))) n++;
  return `${start}\u2026${id.slice(-n)}`;
}

// spotifyAccountLabel is what a place that labels a Spotify account prints:
// the account's name (spotifyAccountName), otherwise "Account 316r7m…" for an
// opaque id, '' for no account at all. tr is the translator (the app's t by
// default). named says "Account: Alex" for a name too, for a place where
// nothing else says that it is an account.
export function spotifyAccountLabel(account, names, tr = t, { named = false } = {}) {
  const name = spotifyAccountName(account, names);
  if (name) return named ? tr('spotify.accountNamed', { name }) : name;
  const id = spotifyAccountIdPrefix(account);
  return id ? tr('spotify.accountIdPrefix', { id }) : '';
}
