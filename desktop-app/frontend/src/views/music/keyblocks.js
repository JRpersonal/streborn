// views/music/keyblocks.js: what each speaker said about its blocked Spotify
// accounts, for the red badge on its keys (#2353, spotifykeyblock.js).
//
// No polling of its own. The app already reads /spotify/info: every three
// seconds while STR's Spotify plays (status.js), on the Spotify page, on a
// Spotify save. Each of those replies is noted here (noteSpotifyInfo). Only a
// speaker whose keys are drawn, that holds a Spotify key and that has said
// nothing for five minutes is asked once more (askKeyBlocks), so opening the
// keys of an idle speaker costs one read, and a speaker that plays Spotify
// costs nothing extra.
//
// The keys are drawn again only when what a speaker said changed (a key's
// badge may come or go), never on every reply.

import { SpotifyNowPlaying } from '../../api.js';
import { blockInfoFromReply, keyBlock, keyBlockSignature } from '../../spotifykeyblock.js';

// KEY_BLOCK_MAX_AGE_MS is how old a speaker's answer may be before its drawn
// keys ask again. Long on purpose: a refusal is a state that lasts days, and
// the reply that matters most (the one right after a key stayed silent) comes
// from the status poll while the key was being tried.
export const KEY_BLOCK_MAX_AGE_MS = 5 * 60 * 1000;

// KEY_LOGIN_WAIT_MS is how old it may be while a drawn key waits for a tap in
// the Spotify app: the tap happens elsewhere, starts no playback the status
// poll would see, and the mark stayed until the next press (#2722).
export const KEY_LOGIN_WAIT_MS = 10 * 1000;
const LOGIN_KINDS = new Set(['login', 'noLogin', 'nobody']);

const infoByHost = new Map(); // host -> { info, at, sig }
const pending = new Set();
const listeners = new Set();

const sigOf = (info) => (info ? JSON.stringify(info) : '');

// answered reports whether a SpotifyNowPlaying result is a speaker's answer.
// The desktop side hands back an all-empty reply when the speaker could not be
// reached, and canRecall is the one field every agent that knows blocked
// accounts always sends (null there). Taking the empty reply as "nothing is
// blocked" would drop every badge for a poll whenever the Wi-Fi hiccups.
function answered(np) {
  return !!np && np.canRecall !== null && np.canRecall !== undefined;
}

// markAsked records that host was asked, keeping what it said before, so a
// speaker that does not answer is not asked again on every draw of its keys.
function markAsked(host, now) {
  const e = infoByHost.get(host);
  infoByHost.set(host, { info: e ? e.info : null, at: now, sig: e ? e.sig : '' });
}

// noteSpotifyInfo keeps what one /spotify/info reply of host says, and tells
// the listeners when it differs from what the speaker said before.
export function noteSpotifyInfo(host, np, now = Date.now()) {
  if (!host || !answered(np)) return;
  const info = blockInfoFromReply(np);
  const sig = sigOf(info);
  const before = infoByHost.get(host);
  infoByHost.set(host, { info, at: now, sig });
  if (before && before.sig === sig) return;
  if (!before && !(info && (info.blocked.length || info.noLogin || info.nobody))) return;
  for (const fn of listeners) {
    try { fn(host); } catch (_) { /* a listener's failure is its own */ }
  }
}

// keyBlockOn is the badge of preset on the speaker at host: null, or
// { kind } (spotifykeyblock.js keyBlock).
export function keyBlockOn(host, preset) {
  const e = host ? infoByHost.get(host) : null;
  return e ? keyBlock(preset, e.info) : null;
}

// keyBlocksSigOn is every badge on presets of the speaker at host as one short
// string, for a view that redraws its keys only when what they show changed.
export function keyBlocksSigOn(host, presets) {
  const e = host ? infoByHost.get(host) : null;
  return e ? keyBlockSignature(presets, e.info) : '';
}

// askKeyBlocks reads /spotify/info of box once when its keys are drawn, it
// holds a Spotify key, and it has said nothing recently. Never twice at once.
export function askKeyBlocks(box, presets, now = Date.now(), ask = SpotifyNowPlaying) {
  if (!box || !box.host || box.offline) return false;
  if (!(presets || []).some((p) => p && p.type === 'spotify')) return false;
  const e = infoByHost.get(box.host);
  const waits = !!e && presets.some((p) => LOGIN_KINDS.has((keyBlock(p, e.info) || {}).kind));
  if (e && now - e.at < (waits ? KEY_LOGIN_WAIT_MS : KEY_BLOCK_MAX_AGE_MS)) return false;
  if (pending.has(box.host)) return false;
  pending.add(box.host);
  const host = box.host;
  Promise.resolve()
    .then(() => ask(host, box.port))
    .then((np) => {
      if (answered(np)) noteSpotifyInfo(host, np);
      else markAsked(host, Date.now());
    })
    .catch(() => markAsked(host, Date.now()))
    .finally(() => { pending.delete(host); });
  return true;
}

// expireKeyBlocks makes the next askKeyBlocks ask host again: a press just
// ended in "no Spotify login", so what it said before is out of date.
export function expireKeyBlocks(host) {
  const e = infoByHost.get(host);
  if (e) e.at = 0;
}

// speakerHasLogin reports whether host's last answer names a Spotify login it
// can play keys with. False without an answer.
export function speakerHasLogin(host) {
  const e = host ? infoByHost.get(host) : null;
  return !!(e && e.info && !e.info.nobody && !e.info.savedBlocked);
}

// onKeyBlocksChange registers fn(host), called when a speaker's answer
// changes. Returns the way to unregister.
export function onKeyBlocksChange(fn) {
  listeners.add(fn);
  return () => listeners.delete(fn);
}

// resetKeyBlocks forgets everything (tests).
export function resetKeyBlocks() {
  infoByHost.clear();
  pending.clear();
  listeners.clear();
}
