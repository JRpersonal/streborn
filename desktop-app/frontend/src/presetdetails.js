// presetdetails.js: the details of what a preset key holds, besides its name.
//
// Until v1.20.0 a key on the Radio screen printed them as extra lines under
// its name: the radio stream's bitrate, "from <music server>", "from Pandora",
// and in green the Spotify account the key was saved under. A tester found
// the keys busy with them (discussion #1587, 2026-12-17): the Radio screen is
// where a key gets pressed, and what is needed there is the name. The green
// account line in particular drew the eye like a status would.
//
// So the Radio keys show the name (and the state line of a stream starting,
// playing or failing) and keep these details in the name's hover title and in
// a line for screen readers. The key map under Speakers > Keys and alarms,
// where keys get assigned, shows them in full on every key, without the
// "from": "Pandora", "MinimServer[Eileen]", "320 kbit/s", "Account 316r7m…".
//
// No DOM and no api.js, so vitest reads it as it is.

import { isNativeServicePreset, nativeServiceBadge } from './nativeservice.js';
import { spotifyAccountLabel } from './spotifyaccountlabel.js';
import { keyBitrate, presetBitrateLine } from './utils.js';

// DETAIL_SEP joins the details where they share one line.
export const DETAIL_SEP = ' · ';

// presetDetails is the list of details of a key STR keeps (one of the store's
// presets): where it plays from (a media server's name, or for a Pandora or
// iHeartRadio key the service), the bitrate saved on a radio key, and the
// Spotify account of a Spotify key. Empty for a key that has none. names maps
// Spotify account ids to the display names the speaker remembered
// (state.spotifyAccountNames); tr is the translator, for "Account 316r7m…".
// named puts "Account: " before a display name too, where the details stand
// without anything that says what they are (the hover title of a key on the
// Radio screen, which ended in a bare name, discussion #1587).
export function presetDetails(p, names, tr, { named = false } = {}) {
  if (!p) return [];
  const out = [];
  const source = String(p.source || nativeServiceBadge(p) || '').trim();
  if (source) out.push(source);
  // A native Pandora / iHeartRadio key is played by the speaker's own client
  // and STR measures nothing on it; a key whose rate is not known has none
  // (presetBitrateLine, #1065, #1587).
  const rate = isNativeServicePreset(p) ? '' : presetBitrateLine(p, keyBitrate(p));
  if (rate) out.push(rate);
  if (p.type === 'spotify') {
    const account = spotifyAccountLabel(p.account, names, tr, { named });
    if (account) out.push(account);
  }
  return out;
}

// presetDetailsText is the details on one line, '' for none.
export function presetDetailsText(details) {
  return (details || []).filter(Boolean).join(DETAIL_SEP);
}
