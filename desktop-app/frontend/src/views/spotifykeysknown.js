// views/spotifykeysknown.js: the keys of each speaker on the Spotify screen,
// for naming a blocked account without a known name by the keys that play
// with it ("Account of keys 2, 5", spotifyrefused.js blockedName).
//
// The selected speaker's keys are at hand (state.presets). Every other
// speaker's were not, so its blocked accounts read "an account without a
// known name" while the selected one's had key numbers (#2318, Q4). The
// accounts list now reads the keys of each other speaker that reports a
// blocked account, once per read of the list (a visit of the screen or
// "Check again"), alongside the /spotify/info read it makes anyway. No
// polling: a speaker nothing is blocked on is not asked, and nothing is asked
// between two reads of the list.
//
// Import-safe without a DOM, so the tests can drive it.

import { state } from '../state.js';

// keysByHost holds the keys last read per speaker (host), for every speaker
// but the selected one, whose keys state.presets keeps current.
const keysByHost = new Map();

function isSelected(box) {
  const cur = state.currentBox;
  return !!box && !!cur && box.host === cur.host && !(box.port && cur.port && box.port !== cur.port);
}

// keysKnownFor is box's keys for naming the accounts Spotify blocks there by
// the keys that play with them: the selected speaker's keys once read, any
// other speaker's once the accounts list read them, undefined before (an
// empty list would read as "no key uses it").
export function keysKnownFor(box) {
  if (!box) return undefined;
  if (isSelected(box) && Array.isArray(state.presets) && state.presets.length) return state.presets;
  const kept = keysByHost.get(box.host);
  return Array.isArray(kept) ? kept : undefined;
}

// speakersNeedingKeys are the speakers among boxes whose keys the accounts
// list reads: online, answered with at least one blocked account, and not the
// selected speaker with its keys already at hand. replies are the settled
// /spotify/info reads in the same order as boxes.
export function speakersNeedingKeys(boxes, replies) {
  return (boxes || []).filter((b, i) => {
    if (!b || !b.host || b.offline) return false;
    const r = replies && replies[i];
    const np = r && r.status === 'fulfilled' ? r.value : null;
    if (!np || !Array.isArray(np.blockedAccounts) || !np.blockedAccounts.length) return false;
    return !(isSelected(b) && Array.isArray(state.presets) && state.presets.length);
  });
}

// readSpeakerKeys reads the keys of boxes, all at once, through read
// (GetPresets), and keeps what came back. A failed read keeps what was known
// before; it never turns into "no keys".
export async function readSpeakerKeys(boxes, read) {
  const list = boxes || [];
  const lists = await Promise.allSettled(list.map((b) => Promise.resolve().then(() => read(b.host, b.port))));
  list.forEach((b, i) => {
    const r = lists[i];
    if (r.status === 'fulfilled' && Array.isArray(r.value)) keysByHost.set(b.host, r.value);
  });
}

// resetSpeakerKeys forgets every speaker's keys (tests).
export function resetSpeakerKeys() {
  keysByHost.clear();
}
