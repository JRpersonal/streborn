// utils.js — small, view-independent helper functions.
//
// Everything here is either pure (formatNumber, escapeHtml, debounce)
// or depends only on the DOM skeleton that main.js renders on boot
// (showError, showToast, confirmWarn). No coupling to the state
// object on purpose, so utils can be imported anywhere without
// circular-import risk.

import { getLocale, t } from './i18n/index.js';
import { formatClock } from './format.js';
import { labelOf as getBoxLabel, needsPowerCycle } from './boxes.js';
import { keyNumText } from './presetrows.js';
import { libraryFileGoneName, libraryFileGoneNotice, libraryServerOffName, libraryServerOffNotice } from './libraryserveroff.js';

export const $ = (id) => document.getElementById(id);

export function escapeHtml(s) {
  return String(s ?? '').replace(/[&<>"']/g, c => (
    { '&':'&amp;', '<':'&lt;', '>':'&gt;', '"':'&quot;', "'":'&#39;' }[c]
  ));
}

export function escapeAttr(s) { return escapeHtml(s); }

// Group marks shared by the Multi-Room view and the music-tab group frames, so
// both screens label a stereo pair the same way. #775 (shorty310): the
// Multi-Room frame used to prepend the word "Stereo" to a user's pair name
// ("Stereo Grace Left + Grace Right"), while the music tab already showed just
// the two-speaker mark and the name. STEREO_ICON marks a firmware stereo pair
// (two channel boxes), GROUP_ICON a multiroom zone (people listening together).
export const STEREO_ICON = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" width="12" height="12" aria-hidden="true"><rect x="3" y="3" width="7" height="18" rx="1"></rect><rect x="14" y="3" width="7" height="18" rx="1"></rect></svg>';
export const GROUP_ICON = '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" width="12" height="12" aria-hidden="true"><path d="M17 21v-2a4 4 0 0 0-4-4H5a4 4 0 0 0-4 4v2"></path><circle cx="9" cy="7" r="4"></circle><path d="M23 21v-2a4 4 0 0 0-3-3.87"></path><path d="M16 3.13a4 4 0 0 1 0 7.75"></path></svg>';

// getBoxLabel returns a speaker's display name: its friendly name, else the agent
// name (the backend always fills this with a "str-<ip>" fallback), else the host.
// One place for the label that several views repeated inline.
// The rule itself is boxes.js labelOf; this name is the one the views import.
export { getBoxLabel };

// nameFitHTML is a speaker's name inside a line of other things: it wraps only
// between its words, a word too wide for its place ends in "…", and the title
// holds the full name (style.css .name-fit).
export function nameFitHTML(name) {
  return `<span class="name-fit name-fit--in" title="${escapeAttr(name)}">${escapeHtml(name)}</span>`;
}

// compareVerBuild compares two (version, build) pairs and returns -1 if A<B,
// 1 if A>B, 0 if equal. version is "vMAJOR.MINOR.PATCH" (a leading "v" and any
// "-N-gHASH" dev suffix are ignored); build is a sortable "YYYY-MM-DD-HHMM"
// stamp used as the tie-breaker. This tells whether the desktop app can upgrade
// a speaker agent (app newer -> offer the OTA) or whether the app itself is
// behind the speaker (app older -> an OTA would DOWNGRADE the box, so offer an
// app update instead). The old logic only checked "differs" and so offered a
// downgrade when the speaker was newer than the app (#105 update-banner UX).
export function compareVerBuild(aVer, aBuild, bVer, bBuild) {
  const parse = (v) => String(v || '').replace(/^v/, '').split('-')[0].split('.').map(n => parseInt(n, 10) || 0);
  const pa = parse(aVer), pb = parse(bVer);
  for (let i = 0; i < Math.max(pa.length, pb.length); i++) {
    const da = pa[i] || 0, db = pb[i] || 0;
    if (da !== db) return da < db ? -1 : 1;
  }
  const sa = String(aBuild || ''), sb = String(bBuild || '');
  if (sa === sb) return 0;
  return sa < sb ? -1 : 1;
}

// boxModelSupport classifies a Bose /info <type> model string for STR, along
// the status table in docs/MODELS.md. Every SoundTouch-speaking device STR can
// reach on the LAN is an install candidate: a box reachable by IP installs over
// the network (stick-free via the :17000 unlock + RepairInstallViaSSH), so no
// model is blocked. The classification only frames the install, so the owner
// knows what to expect BEFORE pressing Install (about two dozen mails asked
// whether a given model works at all):
//   'supported'     - a standalone SoundTouch speaker with the hardware preset
//                     buttons 1-6 STR was built around (10, 20, 30, Portable,
//                     Wave): Verified or Working in MODELS.md.
//   'limited'       - a SoundTouch-speaking device MODELS.md lists as Working
//                     that has no hardware preset buttons 1-6: SoundTouch 120,
//                     130, 220 and 520 (the home cinema systems also sold as
//                     CineMate 120, 130, 220 and 520), SoundTouch 300,
//                     CineMate, Lifestyle consoles, the SA-4 and SA-5
//                     amplifiers, the Wireless (Link) Adapter. Callers add a
//                     short note that those buttons will not work.
//   'unverified'    - a model string MODELS.md has no row for (its "other
//                     (Soundbar, ...)" row is Unknown): installable, but callers
//                     say nobody has confirmed it yet and that it is the owner's
//                     own risk.
//   'notSoundTouch' - a Bose Music or Bluetooth product name (Home Speaker,
//                     Smart Speaker, Smart Soundbar, Soundbar 500/700/900,
//                     SoundLink, ...). Those are a different system; STR cannot
//                     work with them. They do not answer the SoundTouch /info, so
//                     this only fires on a name that reached the app some other
//                     way; checked first because "Portable Smart Speaker" would
//                     otherwise pass as a SoundTouch Portable.
//   'unknown'       - type absent (or the bare word "SoundTouch"): treat like
//                     'supported' (compatibility-first). A speaker whose /info
//                     has not been read yet must not carry a warning.
// Underscores count as spaces: a stock speaker found over mDNS can carry the raw
// Bose TXT product code ("soundtouch_300", "wave_soundtouch") when
// discovery.stockModelLabel has no label for it, and "_" is a word character, so
// without this "soundtouch_300" would match no token below and draw the
// own-risk note on a working box.
// Nothing here blocks an install; the old 'unsupported' verdict (which
// dead-ended installs before the stick-free :17000 network path existed) is gone.
export function boxModelSupport(model) {
  const m = String(model || '').toLowerCase().replace(/_/g, ' ').replace(/\s+/g, ' ').trim();
  if (!m || m === 'soundtouch') return 'unknown';
  if (/\bhome\s*speaker\b/.test(m) || /\bsmart\s*(speaker|soundbar|ultra)\b/.test(m)
      || /\bsoundbar\s*(500|550|600|700|900)\b/.test(m) || /\bbose\s*music\b/.test(m)
      || /\bsoundlink\b/.test(m) || /\btv\s*speaker\b/.test(m)) {
    return 'notSoundTouch';
  }
  // Working models without the hardware preset buttons. These can themselves
  // contain the word "soundtouch", so they take precedence over the speaker
  // list below. Model numbers match as a whole token so "SoundTouch 30" never
  // catches the "SoundTouch 300".
  if (/\blifestyle\b/.test(m) || /\bcinemate\b/.test(m)
      || /soundtouch\s*(120|130|220|300|520)\b/.test(m) || /\bsa-?[45]\b/.test(m)
      || /wireless\s*(link\s*)?adapter/.test(m)) {
    return 'limited';
  }
  // Standalone speakers with hardware preset buttons.
  if (/soundtouch\s*(10|20|30)\b/.test(m) || /\bportable\b/.test(m) || /\bwave\b/.test(m)) {
    return 'supported';
  }
  return 'unverified';
}

// modelNoteKey is the i18n key of the note the setup picker shows under a
// speaker's card for its model (see boxModelSupport), or '' for none. Both
// layouts draw it: the classic picker (views/setup.js) and UI 2.0's Find
// (shell2/setup/find.js).
export function modelNoteKey(model) {
  switch (boxModelSupport(model)) {
    case 'limited': return 'setup.limitedNote';
    case 'unverified': return 'setup.unverifiedNote';
    case 'notSoundTouch': return 'setup.notSoundTouchNote';
    default: return '';
  }
}

// isSoundTouch300 reports whether a box record is a SoundTouch 300 soundbar.
// It exists because that one model behaves differently from every other speaker
// after an install or an agent update: it drops into the alternating-yellow
// blink state with every port dead and does NOT come back until it is unplugged
// once (confirmed repeatedly since 2026-07). Any screen that tells such an owner
// to check the Wi-Fi or to wait is sending them down a road with no end.
//
// Both fields are read: a stock speaker discovered before the install often
// carries only `type` (the Bose /info field), and keying on `model` alone
// silently fell through to the generic advice for exactly those owners. The
// model number is matched as a whole token so "SoundTouch 30" is never caught.
export function isSoundTouch300(box) {
  const m = String((box && (box.model || box.type)) || '').toLowerCase();
  return /soundtouch\s*300\b/.test(m) || /\bsoundbar\s*300\b/.test(m);
}

// neverReadsStick reports whether a speaker is one of the models that never
// read a USB stick at boot (docs/MODELS.md): SoundTouch 300 (ginger), Wave,
// SA-4, CineMate and SoundTouch 520 (lisa), SA-5 (burns), Lifestyle consoles
// (bardeen or lisa) and the Wireless Link Adapter (binky). Mirrors
// neverReadsStickAtBoot in install_str.go. Any number of records can be passed
// (the discovered box, the install result); one match is enough, because an
// old firmware may report no variant at all (a Wave on 2.1.51, 2026-10-22).
export function neverReadsStick(...recs) {
  return recs.some((r) => {
    if (!r) return false;
    const v = String(r.variant || '').toLowerCase().trim();
    if (['lisa', 'ginger', 'burns', 'bardeen', 'binky'].indexOf(v) >= 0) return true;
    const m = String(r.model || r.type || '').toLowerCase();
    return ['wave', '300', 'sa-4', 'sa-5', 'sa4', 'sa5', 'cinemate', 'lifestyle', 'adapter', '520']
      .some((k) => m.includes(k));
  });
}

// decodeXmlEntities decodes the five named XML entity sequences plus
// numeric character references that the Bose /now_playing XML
// occasionally emits. Without this, "Bryan Adams &amp; Tina Turner"
// would be stored verbatim as a preset name and double-escaped at
// the next render.
export function decodeXmlEntities(s) {
  if (!s) return s;
  return String(s)
    .replace(/&amp;/g, '&')
    .replace(/&lt;/g, '<')
    .replace(/&gt;/g, '>')
    .replace(/&quot;/g, '"')
    .replace(/&apos;/g, "'")
    .replace(/&#(\d+);/g, (_, n) => charFromCodePoint(parseInt(n, 10)))
    .replace(/&#x([0-9a-f]+);/gi, (_, h) => charFromCodePoint(parseInt(h, 16)));
}

// charFromCodePoint is the character a numeric character reference names.
// String.fromCharCode keeps only the low 16 bits, so "&#128250;" (the TV
// emoji) came out as an unrelated private-use character, and a reference to a
// lone surrogate made a string that encodeURIComponent refuses (#2640). A code
// point XML does not allow becomes U+FFFD, the replacement character.
function charFromCodePoint(n) {
  if (!(n > 0 && n <= 0x10ffff) || (n >= 0xd800 && n <= 0xdfff)) return '\ufffd';
  return String.fromCodePoint(n);
}

// wellFormed returns s with every lone UTF-16 surrogate replaced by U+FFFD, so
// the string survives encodeURIComponent, TextEncoder and JSON round trips.
// A surrogate pair (an emoji such as the one in "\u{1F4FA} RFI Monde") is kept whole.
// A half pair appears when a string is cut per UTF-16 code unit (charAt,
// slice, substring); encodeURIComponent then throws a URIError, which WebKit
// words as "String contained an illegal UTF-16 sequence" (#2640).
export function wellFormed(s) {
  const str = String(s == null ? '' : s);
  if (typeof str.toWellFormed === 'function') return str.toWellFormed();
  let out = '';
  for (let i = 0; i < str.length; i++) {
    const c = str.charCodeAt(i);
    if (c >= 0xd800 && c <= 0xdbff) {
      const d = str.charCodeAt(i + 1);
      if (d >= 0xdc00 && d <= 0xdfff) { out += str[i] + str[i + 1]; i++; continue; }
      out += '\ufffd';
      continue;
    }
    out += (c >= 0xdc00 && c <= 0xdfff) ? '\ufffd' : str[i];
  }
  return out;
}

// rowsHTML renders one HTML string per entry of a result list and joins them.
// An entry whose rendering throws costs only its own row, never the whole list
// (#2640: one station name broke every result of a search). Indices stay those
// of the list, so data-i on the rows that are drawn still points at the right
// entry.
export function rowsHTML(list, render) {
  let out = '';
  (list || []).forEach((s, i) => {
    try {
      out += render(s, i);
    } catch (err) {
      console.warn('result row skipped', i, err);
    }
  });
  return out;
}

// formatNumber groups the digits the way the app's language does (1,234 /
// 1.234 / 1 234). Always the digits 0 to 9: every other number in the app is
// written with them, in Arabic too.
export function formatNumber(n, locale = getLocale()) {
  if (!n || isNaN(n)) return '0';
  return Number(n).toLocaleString(locale || 'en', { numberingSystem: 'latn' });
}

export function debounce(fn, ms) {
  let h = null;
  return (...args) => {
    if (h) clearTimeout(h);
    h = setTimeout(() => { h = null; fn(...args); }, ms);
  };
}

export function sleep(ms) {
  return new Promise(r => setTimeout(r, ms));
}

// savePresetCase is the pure decision behind saveCurrentToSlot: which save
// path applies to the currently playing location.
//   'spotify'   playing via the Spotify engine — save a real Spotify preset.
//   'app-play'  the app itself started a station within freshMs — trust the
//               app's own record of WHICH station that was.
//   'queue'     a music-library folder plays as the speaker's queue — save the
//               whole folder, the preset the Library star button stores (#1030).
//   'copy-slot' a proxy slot is playing (hardware key / other soft slot) with
//               no fresh app record — copy that source preset one to one.
//   'direct'    a non-proxy stream with no fresh app record — save the
//               box-reported now-playing.
//   'library'   a single music-library track the app started from the Library
//               is still playing — save it with its media server, the preset
//               the Library star button stores (#1065).
// sourceSlot is activeSlotFromLocation(nowLocation), passed in so the caller
// computes it once; null means "not a proxy location". queue is the agent's
// GET /api/queue snapshot (state.queue), null when unknown. libraryMatch is
// libraryPlayMatches(state.lastLibraryPlay, ...): true when the speaker plays
// the library track the app last started.
//
// A fresh app play wins outright, for EVERY location shape. The app knows
// exactly which station the user just picked, and the box's now-playing cannot
// be trusted to agree at save time: a native preset switch (#530) reports the
// PREVIOUS station for a moment, and a wake-resume can race the play (#252).
// The old rule only trusted the app record when the box already echoed the same
// URL, so on that lag it fell to 'direct'/'copy-slot' and saved the previously
// playing station instead. That station was usually already on another key, the
// agent dedup then removed it from there, and the user's presets vanished one
// after another (#836). The trade-off Jens chose: if you app-play a station and
// manually switch to a different one within freshMs before hold-saving, the
// save takes the app's station, not the manual one.
//
// An active queue comes after a fresh app play: a folder play clears the app
// record, so a fresh one means a station was started after the folder. It comes
// before 'copy-slot' and 'direct', because while a folder plays the speaker
// reports only the current TRACK, and saving that lost the folder and its
// "from <server>" line (#1030).
//
// A single library track comes after the queue: a folder play clears the
// library record, so both can only be set when the queue snapshot is stale, and
// then the agent answers the folder save with no-queue and the caller asks again
// with queue null, which lands here. It comes before 'direct', which saved the
// track as a plain stream without its media server (#1065).
export function savePresetCase(nowLocation, sourceSlot, lastAppPlay, nowMs, freshMs, queue, libraryMatch) {
  if (/\/spotify\/stream|\/playback\/container/.test(nowLocation || '')) return 'spotify';
  const fresh = !!(lastAppPlay && lastAppPlay.url && nowMs - lastAppPlay.at < freshMs);
  if (fresh) return 'app-play';
  if (queue && queue.active && Array.isArray(queue.items) && queue.items.length > 0) return 'queue';
  if (libraryMatch) return 'library';
  if (sourceSlot !== null && sourceSlot !== undefined) return 'copy-slot';
  return 'direct';
}

// spotifyURIFromContainer recovers the spotify: context URI from a box
// now-playing location of the form "/playback/container/<base64 spotify:...>"
// (STR writes this when it plays a Spotify selection; the agent encodes it
// URL-safe, see internal/webui legacySpotifyURI). Used as a save-time fallback
// when go-librespot's /spotify/info reports no context even though a real
// playlist is playing (#45). Returns "" when the location is not a container or
// does not decode to a spotify: URI.
export function spotifyURIFromContainer(loc) {
  const marker = '/playback/container/';
  const i = (loc || '').indexOf(marker);
  if (i < 0) return '';
  let enc = loc.slice(i + marker.length);
  const j = enc.search(/[/?#]/);
  if (j >= 0) enc = enc.slice(0, j);
  try {
    const uri = atob(enc.replace(/-/g, '+').replace(/_/g, '/'));
    return uri.startsWith('spotify:') ? uri : '';
  } catch { return ''; }
}

// spotifySaveContextURI picks the spotify: URI a long-press save writes onto a
// key while Spotify plays. Two very different things share the 'spotify' save
// case:
//
//   - STR's own engine stream (source UPNP, location .../spotify/stream*.ogg):
//     the engine knows the playlist/album, so its context wins, and the
//     box location (which carries no URI) is only a fallback.
//   - The speaker's NATIVE Spotify Connect entry (source SPOTIFY, location
//     /playback/container/<base64 spotify:...>): the speaker's own client plays
//     it, and STR's engine may still hold an older, paused context. The box's
//     location is the truth here, and the engine context must never be used:
//     it saved the wrong album under the playing song's name, the duplicate
//     guard refused it as "already on key N", and "Move" would have taken that
//     album off its key (#1077 issue 15).
//
// A native entry whose location does not decode yields '' (the caller then
// says it cannot tell what plays) rather than a guess from the engine.
export function spotifySaveContextURI(nowSource, nowLocation, engineCtx) {
  const boxURI = spotifyURIFromContainer(nowLocation || '');
  if (spotifyPlaysOnOwnEntry(nowSource, nowLocation)) return boxURI;
  return engineCtx || boxURI || '';
}

// spotifyPlaysOnOwnEntry reports whether Spotify plays through the speaker's
// OWN Spotify entry (the one without "(STR)" in its name) rather than STR's
// engine stream, by the same rule spotifySaveContextURI picks the URI with.
// The speaker never says which account plays there: its now-playing names
// only the placeholder "SpotifyConnectUserName" (#2676).
export function spotifyPlaysOnOwnEntry(nowSource, nowLocation) {
  const loc = nowLocation || '';
  if (/\/spotify\/stream/.test(loc)) return false;
  return nowSource === 'SPOTIFY' || spotifyURIFromContainer(loc) !== '';
}

// libraryPlayMatches reports whether the speaker is playing the single library
// track the app last started from the Library (state.lastLibraryPlay). The
// record alone is not enough: the user may have moved on with a hardware key,
// the phone page or another app since, so the speaker's own location has to
// name the same URL. decodedLocation is that location with an agent relay
// wrapper (/stream/raw) taken off, for a speaker that plays it through one.
export function libraryPlayMatches(rec, nowLocation, decodedLocation) {
  if (!rec || !rec.url) return false;
  return rec.url === nowLocation || rec.url === decodedLocation;
}

// libraryTrackMeta returns "artist — album" of the single library track the app
// last started, in the shape queueTrackMeta gives a folder's running song, and
// only while the speaker still plays that track (the same match a hold-save
// uses). A folder play showed artist and album on its queue line while a
// single track from the same Library row showed the bare title (#1394): the
// speaker reports neither for a direct file, so the app has to remember what
// its own Library row said.
export function libraryTrackMeta(rec, nowLocation, decodedLocation) {
  if (!libraryPlayMatches(rec, nowLocation, decodedLocation)) return '';
  return [rec.artist, rec.album].filter(Boolean).join(' — ');
}

// agentLoneFile returns the single library track the speaker's agent says it
// is playing (the "file" object of GET /api/queue: url, title, artist, album),
// or null. It has the fields libraryTrackMeta reads, so it stands in for
// state.lastLibraryPlay when this app did not start the play itself: the phone
// page did, or the app was restarted since (#1839). An agent older than the
// field, or a running queue, gives null.
export function agentLoneFile(queue) {
  const f = queue && !queue.active ? queue.file : null;
  return f && typeof f === 'object' && typeof f.url === 'string' && f.url ? f : null;
}

// beginLibraryNowPlaying moves the cached now-playing state onto a library
// track or folder the app just sent to the speaker, the way a station play
// does for a station. The caller repaints the bar and asks the speaker again
// shortly after.
//
// Without this the bar kept the previous radio station's song for 5 to 15 s
// after a single track was clicked (#1394): the line prints the song only while
// the location is a proxied stream, and the location only moved on the next
// status poll. Clearing the title and the measured rate here, and pointing the
// location at the track, makes the line change with the click.
//
// The optimistic window (the same six seconds a preset recall uses) is opened
// only for a known URL: a shuffled folder does not know which track the speaker
// starts with, and guarding an empty location would hide the real one until
// the window ran out.
export function beginLibraryNowPlaying(st, play, now) {
  const url = (play && play.url) || '';
  st.nowPlayState = 'BUFFERING_STATE';
  st.nowLocation = url;
  st.nowName = (play && play.name) || '';
  st.nowIcon = (play && play.art) || '';
  st.nowBitrate = 0;
  st.nowTitle = '';
  st.nowUUID = '';
  // A Spotify song still cached from the previous play must not be printed
  // over the library track; the status poll fills these again if the speaker
  // really still plays Spotify.
  st.spotifyNow = null;
  st.spotifyRecall = null;
  st.spotifyNowGen = (st.spotifyNowGen || 0) + 1;
  st.nowBoxSpotify = null;
  st.nowBoxSong = null;
  st.nowServiceArt = [];
  // The queue reply on hand describes what this play replaces (a single track
  // ends a running folder, a folder starts a new one), and the line names a
  // running folder's track from it: dropped here so a shuffled folder, which
  // opens no optimistic window, does not show the old folder's track until
  // the next GET /api/queue (#1874).
  st.queue = null;
  st.optimisticUntil = url ? now + 6000 : 0;
}

// presetAddress is the station address a radio key plays, shown when the
// pointer rests on the key's bitrate line (discussion #2103: one station often
// has several addresses, some with ads, and the tile only named the station).
// A key saved through STR's stream proxy stores the proxy form, so decode
// (decodeProxyUrl from presets.js) turns it back into the station's own URL.
// Spotify, library and queue keys have no station address: ''.
export function presetAddress(p, decode) {
  if (!p || p.type === 'spotify' || p.type === 'queue' || p.source || (p.items && p.items.length)) return '';
  const raw = p.stream_url || '';
  const real = typeof decode === 'function' ? decode(raw) : raw;
  return /^https?:\/\//i.test(real || '') ? real : '';
}

// presetBitrateLine is the bitrate line of a preset key: "<n> kbit/s", or ''
// for no line at all. Only a known rate gets a line. A radio key whose rate is
// not known (radio-browser lists none for the station, and it has not played
// long enough on this speaker to be measured) used to show a "- kbit/s"
// placeholder, which read as a unit with its number missing (discussion
// #1587). A key that plays from a media server (a single library track, a
// saved folder, the speaker's queue) carries no measured rate either: since
// v1.0.6 such a track goes straight from the server to the speaker (#1065),
// and a Spotify key has no stored rate (discussion #1077). A rate that IS
// stored on any key is shown. p stays in the signature for the callers.
export function presetBitrateLine(p, tileBitrate) {
  const n = Number(tileBitrate);
  return Number.isFinite(n) && n > 0 ? `${Math.round(n)} kbit/s` : '';
}

// keyBitrate is the rate a key tile shows: the one saved on the key, 0 for
// none. Never the live measurement of the running stream (state.nowBitrate):
// that one is shown in the player bar, and on a key it came and went with
// the measurement, so the playing key changed its height mid-stream
// (discussion #2513). A radio key gets the measured rate saved onto it
// (presettiles.js, live.js), and shows it from then on.
export function keyBitrate(p) {
  const n = Number(p && p.bitrate);
  return Number.isFinite(n) && n > 0 ? n : 0;
}

// presetNameTitle is the hover title of a preset key's name on the Radio
// screen: the name, then one line per detail the key no longer prints
// (presetdetails.js: where it plays from, its bitrate, its Spotify account,
// discussion #1587), then the station address. The address rode on the
// bitrate line's title (#2103) until that line left the key.
export function presetNameTitle(name, details, address) {
  return [name, ...(Array.isArray(details) ? details : []), address].filter(Boolean).join('\n');
}

// queueSaveFallsThrough reports whether a failed folder save (SaveQueuePreset)
// should fall back to the other save paths instead of reporting an error: the
// agent found no folder playing after all (409 "no-queue", the queue ended a
// moment ago), the agent is too old to know the call (404), or this app build
// has no such binding.
export function queueSaveFallsThrough(err) {
  if (err && err.code === 'STR_MISSING_BINDING') return true;
  return /no-queue|status 404|not available in this build/i.test(String(err || ''));
}

// savePlayingFallsThrough reports whether a failed save through the speaker
// agent (SavePlayingPreset) should fall back to the app's own save from the
// now-playing instead of reporting an error: the agent is too old to know the
// call (404, or 405 from a route it does not have; the binding also reports an
// agent that answers with its phone page as a 404), this app build has no such
// binding, or the agent could not read the speaker's now-playing for a moment
// (502 nowplaying-unreadable), where the app saves from the now-playing it has
// just refreshed, as it did before the agent decided. A real refusal (409
// already-on-slot, 422 nothing to save) is the answer and is shown as such.
export function savePlayingFallsThrough(err) {
  if (err && err.code === 'STR_MISSING_BINDING') return true;
  return /status 40[45]\b|status 502\b|nowplaying-unreadable|not available in this build/i.test(String(err || ''));
}

// groupFollowerNames names the speakers that follow a group's main speaker,
// for the main speaker's card ("Haupt, mit Küche und Bad"). It used to say
// "Haupt von 1", which counted the followers but read like a group number.
// members: the main speaker's zone members [{deviceID, ip}]; the main speaker
// itself is skipped in case the speaker lists it. A follower STR has not
// discovered is shown by its address. More than three are cut to two names
// and a count, so the card line stays short.
export function groupFollowerNames(members, boxes, masterID, locale) {
  const master = String(masterID || '').toUpperCase();
  const names = [];
  for (const m of members || []) {
    const id = String((m && m.deviceID) || '').toUpperCase();
    if (id && id === master) continue;
    const box = (boxes || []).find(b => b && id && String(b.deviceID || '').toUpperCase() === id);
    const name = box ? getBoxLabel(box) : ((m && m.ip) || id);
    if (name) names.push(name);
  }
  if (names.length > 3) return `${names[0]}, ${names[1]} +${names.length - 2}`;
  try {
    return new Intl.ListFormat(locale || undefined, { style: 'long', type: 'conjunction' }).format(names);
  } catch {
    return names.join(', ');
  }
}

// encodeURIStrict is encodeURIComponent plus the six characters JS deliberately
// leaves alone: ! ' ( ) * ~
//
// Wails' own URL validator rejects a URL containing any of ; | ` $ \ < > * { }
// [ ] ( ) ~ ! space tab CR LF before it ever reaches the OS handler, and it
// runs on BrowserOpenURL. So the "Email support" button, whose body says
// "(Please describe the problem here.)", was refused on every Windows machine
// with "Invalid URL shell metacharacters not allowed": one plain parenthesis.
// The mail window never opened and the user had to write it by hand, which is
// visible in a field log from 2026-08-22, on the line right after the bundle
// was written.
//
// Percent-encoding those six is valid everywhere a percent-encoded octet is,
// so mail clients receive the same text.
export function encodeURIStrict(s) {
  return encodeURIComponent(wellFormed(s)).replace(/[!'()*~]/g,
    (c) => '%' + c.charCodeAt(0).toString(16).toUpperCase());
}

// formatRemaining renders a countdown from milliseconds as m:ss, rounded up so
// it reads 0:01 until the time is really over.
export function formatRemaining(ms) {
  return formatClock(Math.ceil(ms / 1000));
}

// ---------- Modals ----------
//
// The three modals (warn, error, toast) live in the DOM skeleton in
// main.js. These helpers bind to the well-known IDs the first time
// they are used so the wiring lives alongside the helpers that use
// it — no need for main.js to remember to wire anything.

let warnResolve = null;
let warnWired = false;
// Default label/class of the confirm button, captured from the static
// modal HTML the first time we wire it. The modal is reused across very
// different prompts (destructive warnings AND happy-path invitations),
// so every confirmWarn call resets the button to these defaults unless
// the caller overrides them, otherwise a positive prompt's styling would
// leak into the next destructive one.
let warnConfirmDefaults = null;
let warnCancelDefault = null;
function wireWarn() {
  if (warnWired) return;
  warnWired = true;
  const cancel = $('warnCancel');
  const confirm = $('warnConfirm');
  if (confirm) warnConfirmDefaults = { label: confirm.textContent, cls: confirm.className };
  if (cancel) warnCancelDefault = cancel.textContent;
  // Clear the resolver as it fires: a stray second click on the same button
  // must not resolve an already-settled promise, and the displacement path
  // above relies on warnResolve being null once a prompt has been answered.
  const settle = (v) => { const r = warnResolve; warnResolve = null; closeWarn(); if (r) r(v); };
  if (cancel)  cancel.onclick  = () => settle(false);
  if (confirm) confirm.onclick = () => settle(true);
}

// confirmWarn(title, bodyHtml, opts?)
//   opts.icon         HTML for the title icon; pass null for no icon (use
//                     for happy-path prompts so there is no warning
//                     triangle). Defaults to the warning triangle.
//   opts.confirmLabel text for the confirm button (default: the static
//                     localized "Proceed anyway").
//   opts.confirmClass class for the confirm button (default: btn-danger).
//                     Pass 'btn btn-primary' for an encouraging CTA.
//   opts.cancelLabel  text for the cancel button (default: the static
//                     localized "Cancel"). A prompt that only reports
//                     something says "Close" there.
//   opts.calm         true drops the red alarm colour from the title. The modal
//                     doubles as the confirmation for ROUTINE actions (updating
//                     the speakers), and a red-on-triangle "warning" for the
//                     normal, recommended thing to do reads as "something is
//                     wrong here" and stops users from doing it.
export function confirmWarn(title, bodyHtml, opts) {
  opts = opts || {};
  wireWarn();
  const m = $('warnModal');
  if (!m) return Promise.resolve(false);
  const t = m.querySelector('.warn-title');
  if (t) {
    const icon = (opts.icon === null) ? ''
      : '<span class="warn-icon">' + (opts.icon || '&#9888;') + '</span> ';
    t.innerHTML = icon + escapeHtml(title);
    // Reset on every call: the modal is shared, so a calm prompt must not
    // leave the next destructive one without its alarm colour.
    t.classList.toggle('warn-title-calm', !!opts.calm);
  }
  const body = $('warnBody');
  if (body) body.classList.toggle('warn-body-rich', !!opts.rich);
  const confirm = $('warnConfirm');
  if (confirm && warnConfirmDefaults) {
    confirm.textContent = opts.confirmLabel || warnConfirmDefaults.label;
    confirm.className = opts.confirmClass || warnConfirmDefaults.cls;
  }
  const cancel = $('warnCancel');
  if (cancel && warnCancelDefault !== null) cancel.textContent = opts.cancelLabel || warnCancelDefault;
  $('warnBody').innerHTML = bodyHtml;
  m.classList.remove('hidden');
  // One modal, one resolver. A second prompt raised while the first is still
  // open used to overwrite the resolver, so the first promise never settled and
  // its caller waited forever with a lock held. Settle the displaced one as
  // "cancelled": its prompt is off screen, so the user never answered it.
  const displaced = warnResolve;
  warnResolve = null;
  if (displaced) { try { displaced(false); } catch { /* caller's problem */ } }
  return new Promise(res => { warnResolve = res; });
}

export function closeWarn() {
  const m = $('warnModal');
  if (m) m.classList.add('hidden');
}

let errorWired = false;
function wireError() {
  if (errorWired) return;
  errorWired = true;
  const close = $('errorClose');
  const copy  = $('errorCopy');
  if (close) close.onclick = () => $('errorModal').classList.add('hidden');
  if (copy)  copy.onclick  = async () => {
    const txt = $('errorText').value;
    try {
      await navigator.clipboard.writeText(txt);
      copy.textContent = t('modal.copied');
      setTimeout(() => { copy.textContent = t('modal.copy'); }, 1500);
    } catch {
      $('errorText').select();
      document.execCommand('copy');
    }
  };
}

// friendlyErrorText maps a backend error message to what the user should see.
// The radio-directory outage error carries a stable marker followed by raw
// mirror detail (which can include the bare last-resort IP mirror, e.g.
// https://91.98.4.78 - alarming-looking to users, field 2026-07-26). Show the
// friendly localized message instead; the raw detail stays in app.log. Shared
// by the error modal and the inline search error, which used to print the raw
// text (#1065).
//
// The agent's refusal of a music-library play whose server is off, or no
// longer has the music, arrives as its raw JSON body (friendlyError on the Go
// side passes it through so the server's name survives). The preset keys
// already turn it into a sentence; a Recently-played card and a Library row
// sent it to the error dialog as it came, braces and all (#1871). Here it
// becomes the same localized sentence for every caller.
//
// Anything else passes through unchanged.
export function friendlyErrorText(msg) {
  const text = String(msg == null ? '' : msg);
  if (text.includes('radio directory unreachable')) {
    return t('radio.mirrorsDown');
  }
  // A folder card or favourite that names a preset key, played on a speaker
  // whose key holds something else (the agent's replaySlotFolderCard). The
  // raw sentence did not say what to do (discussion #2332).
  if (text.includes('no longer holds this folder')) return t('library.folderKeyGone');
  // A Spotify card on a speaker without its engine (#2694).
  if (text.includes('spotify-engine-missing')) return t('keyNote.engineMissing');
  // A file on the speaker's USB stick above 48 kHz (#1136): the agent's code
  // comes first in the reduced "code: message" form, its English sentence after.
  if (text.includes('library-file-hires')) return t('library.usbHiRes');
  // File-gone first: its check is exact on the body's code, the server-off
  // one also answers for a bare code without a body.
  const goneServer = libraryFileGoneName(text);
  if (goneServer !== null) return libraryFileGoneNotice(goneServer, t);
  const offServer = libraryServerOffName(text);
  if (offServer !== null) return libraryServerOffNotice(offServer, t);
  return text;
}

// searchErrorText is the line the station search shows in place of results
// when the directory request fails. A directory outage gets the friendly
// sentence on its own (prefixing it with "Error:" reads as if the app broke);
// any other failure keeps the "Error: <detail>" shape.
export function searchErrorText(err) {
  const raw = String((err && err.message) || err || '');
  const friendly = friendlyErrorText(raw);
  if (friendly !== raw) return friendly;
  return `${t('common.error')}: ${raw}`;
}

// stormBannerBoxes picks the speakers the soft-restart notice (Bose 1036 storm
// or silent recall refusal) is about. A speaker whose health check says it
// needs a power cycle already gets the "unplug it" banner; a restart notice
// next to it gave two contradicting pieces of advice for the same speaker
// (#1065), and such a box cannot run the soft restart anyway. So it is left
// out here.
export function stormBannerBoxes(boxes) {
  return (boxes || []).filter(b => b && (b.storm1036 || b.recallRefusal) && !needsPowerCycle(b));
}

// holdRefusedBannerKey picks the text for a long press STR could not keep.
// The advice to save a Spotify playlist from the app only fits when the
// speaker was playing Spotify; for any other source it read as a wrong
// diagnosis (#1217), so those get the plain statement.
export function holdRefusedBannerKey(source) {
  return String(source || '').toUpperCase() === 'SPOTIFY'
    ? 'speaker.holdRefusedBanner'
    : 'speaker.holdRefusedBannerGeneric';
}

// holdRefusedText is the whole sentence for a long press STR could not keep.
// Where the speaker says the station already sits on another key, that is the
// reason and stands behind it (#1587); an older agent does not say. A folder
// (UPNP) is refused the same way, but is no station.
export function holdRefusedText({ name, source, slot, onKey }) {
  const on = String(source || '').toUpperCase() === 'UPNP' ? '' : keyNumText(onKey);
  const text = t(on ? 'speaker.holdRefusedBannerGeneric' : holdRefusedBannerKey(source), { name, slot: keyNumText(slot, '?') });
  return on ? `${text} ${t('preset.alreadyOnKey', { n: on })}` : text;
}

// holdRefusedLines: one sentence per key and reason, each with the speakers it
// is true for.
export function holdRefusedLines(boxes, label) {
  const lines = new Map();
  for (const b of boxes) {
    const of = { source: b.holdRefusedSource, slot: b.holdRefusedSlot, onKey: b.holdRefusedOnKey };
    const same = holdRefusedText({ ...of, name: '' });
    lines.set(same, { ...of, names: [...(lines.get(same)?.names || []), label(b)] });
  }
  return [...lines.values()].map((l) => holdRefusedText({ ...l, name: l.names.join(', ') }));
}

// holdDismissType names one refused long press for its dismissal
// (banners/dismiss.js): the same key refused for the same source again is the
// message already read, another key or source is a new one.
export function holdDismissType(slot, source) {
  return `hold-${slot || '?'}-${String(source || '').toUpperCase()}`;
}

// opts.title replaces the dialog's "Error" heading for this one message (a
// copy that partly worked is not an error); every other call gets the default
// heading back, since the modal is shared.
let errorTitleDefault = null;
export function showError(msg, opts) {
  wireError();
  const m = $('errorModal');
  if (!m) return;
  const h = m.querySelector('.warn-title');
  if (h) {
    if (errorTitleDefault === null) errorTitleDefault = h.innerHTML;
    h.innerHTML = opts && opts.title
      ? '<span class="warn-icon">&#9888;</span> ' + escapeHtml(opts.title)
      : errorTitleDefault;
  }
  $('errorText').value = friendlyErrorText(String(msg || t('modal.unknownError')));
  m.classList.remove('hidden');
}

let toastTimer = null;
// showToast displays msg for ms milliseconds. ms <= 0 keeps it up until the
// next showToast call replaces it - used for "in progress" states so a slow
// background action (e.g. a preset+login transfer over the LAN) does not look
// idle and invite a second button press.
export function showToast(msg, ms = -1) {
  const t = $('toast');
  if (!t) return;
  t.textContent = msg;
  t.classList.add('show');
  if (toastTimer) { clearTimeout(toastTimer); toastTimer = null; }
  // ms 0 = sticky (the caller hides it later, e.g. the copy-presets progress).
  if (ms === 0) return;
  // Default: scale the display time with the amount of text. The old fixed
  // 2.2 s was too short to read a two-line message (discussion #406); bounded
  // so short toasts stay snappy and long ones do not linger forever. An
  // explicit positive ms still wins.
  if (ms < 0) {
    const words = String(msg).trim().split(/\s+/).length;
    ms = Math.min(8000, Math.max(2600, 1200 + words * 320));
  }
  toastTimer = setTimeout(() => t.classList.remove('show'), ms);
}

// hideToast takes a sticky toast (showToast(msg, 0)) back down. Used by the
// long pre-flight checks that keep a "working on it" line up while they run.
export function hideToast() {
  const t = $('toast');
  if (toastTimer) { clearTimeout(toastTimer); toastTimer = null; }
  if (t) t.classList.remove('show');
}

// ---- Dismissible notices ----
//
// A dismissal covers EXACTLY the version it was made for. Clicking "version X
// is out" away means "not this one, not now"; the next version is a new piece
// of news and gets to say so, and the user clicks that one away in turn or
// installs it.
//
// This used to swallow the next version too, so a user who dismissed once
// stopped hearing about the release after it as well and only saw the notice
// again two versions later. That reads as "the update notice never comes back"
// (Jens, 2026-08-12), which is exactly what a release notice must not do.
//
// The comparison is a plain string equality on the version, never arithmetic,
// so 0.9.34 -> 0.10.0 needs no special case: it is simply a different version.

function dismissKey(kind) { return 'str.dismissed.' + kind; }

// localStorage is not always there (private mode, and the test runner has no
// DOM on purpose). Fall back to memory: dismissals then last for the session
// rather than across restarts, which is far better than throwing.
const dismissMem = new Map();
function storeGet(k) {
  try {
    if (typeof localStorage !== 'undefined') return localStorage.getItem(k);
  } catch { /* fall through to memory */ }
  return dismissMem.has(k) ? dismissMem.get(k) : null;
}
function storeSet(k, v) {
  try {
    if (typeof localStorage !== 'undefined') { localStorage.setItem(k, v); return; }
  } catch { /* fall through to memory */ }
  dismissMem.set(k, v);
}
function storeDel(k) {
  try {
    if (typeof localStorage !== 'undefined') { localStorage.removeItem(k); return; }
  } catch { /* fall through to memory */ }
  dismissMem.delete(k);
}

function readDismissal(kind) {
  try {
    const raw = storeGet(dismissKey(kind));
    if (!raw) return null;
    const d = JSON.parse(raw);
    if (!d || typeof d.version !== 'string' || !d.version) return null;
    return { version: d.version };
  } catch { return null; }
}

// dismissNotice records that the user clicked this notice away at `version`.
export function dismissNotice(kind, version) {
  if (!version) return;
  storeSet(dismissKey(kind), JSON.stringify({ version: String(version) }));
}

// noticeDismissed reports whether the notice for `version` is currently
// dismissed, which is true only for the exact version that was clicked away.
// Any other version clears the record on the way past, so nothing stale is left
// behind for a version that will never be offered again.
export function noticeDismissed(kind, version) {
  const d = readDismissal(kind);
  if (!d || !version) return false;
  if (String(version) === d.version) return true;
  storeDel(dismissKey(kind));
  return false;
}

// clearNoticeDismissal forgets a dismissal, e.g. once the user acts on the
// notice anyway.
export function clearNoticeDismissal(kind) {
  storeDel(dismissKey(kind));
}

// "Remind me in 7 days" on the app update notice puts EVERY update notice off
// for a week: the app's, whatever version, and the speaker update card. Unlike
// the close cross, which answers for one version only, this is about the
// user's week, so a newer release in between stays quiet too. Kept as the
// moment it runs out, in the same store as the dismissals, so it survives a
// restart; once that moment has passed the notice shows again at the next
// check if an update is still waiting. A manual check (the quiet link, Help
// and info, the sidebar line) ends it early: whoever asks wants the answer.
export const UPDATE_SNOOZE_DAYS = 7;
const UPDATE_SNOOZE_KEY = 'str.updateNoticesSnoozedUntil';
const DAY_MS = 24 * 3600 * 1000;

export function snoozeUpdateNotices(now = Date.now()) {
  storeSet(UPDATE_SNOOZE_KEY, String(now + UPDATE_SNOOZE_DAYS * DAY_MS));
}

// updateNoticesSnoozed reports whether the update notices are put off at
// `now`. A stored end further away than one full snooze can only come from a
// clock that was set back; it is dropped rather than silencing the notices for
// longer than the user asked.
export function updateNoticesSnoozed(now = Date.now()) {
  const until = Number(storeGet(UPDATE_SNOOZE_KEY));
  if (!until || !Number.isFinite(until)) return false;
  if (now < until && until - now <= UPDATE_SNOOZE_DAYS * DAY_MS) return true;
  storeDel(UPDATE_SNOOZE_KEY);
  return false;
}

export function clearUpdateSnooze() {
  storeDel(UPDATE_SNOOZE_KEY);
}

// proxiedRadioPlaying reports whether what the speaker is playing right now is
// radio coming THROUGH STR's stream proxy, which is the only case where the
// agent has a live ICY title to hand out.
//
// It exists because the two places that ask used activeSlotFromLocation() for
// it, and a slot number is a narrower question than the one they were asking.
// A station started from Find stations is pushed as /stream/raw?u=<base64> and
// belongs to no preset, so it has no slot, so the app never asked for its title
// and the Play tab showed no artist or track (#922, reported on v0.9.79). The
// speaker's own page kept showing it, because the agent had the title all along.
//
// Three shapes count, and the fourth deliberately does not:
//   /stream/<n>          a preset recall through the proxy
//   /stream/raw?u=<b64>  an ad-hoc station from Find stations or the library
//   /station?data=<b64>  the ORION descriptor, when its streamUrl is one of those
//   a bare CDN address   NATIVE playback, where the proxy is not in the path and
//                        has no title to offer
// Spotify is excluded here as well; it has its own now-playing fields.
export function proxiedRadioPlaying(loc) {
  if (!loc || /\/spotify\//.test(loc)) return false;
  if (proxiedRadioURL(loc)) return true;
  const payload = orionStationPayload(loc);
  return !!(payload && payload.streamUrl && proxiedRadioURL(String(payload.streamUrl)));
}

// proxiedRadioURL matches the two proxy paths the agent serves radio on.
function proxiedRadioURL(u) {
  return /\/stream\/\d+(?:[/?#]|$)/.test(u) || /\/stream\/raw(?:[/?#]|$)/.test(u);
}

// queueSlotCard returns the "queue:slot:<n>" card of the agent's queue while it
// is active, '' otherwise. GET /api/queue names the Recently-played card the
// queue plays; a preset key holding a music-library album or folder starts it
// with the card "queue:slot:<n>" (#1190).
export function queueSlotCard(queue) {
  if (!queue || !queue.active || typeof queue.card !== 'string') return '';
  return /^queue:slot:\d+$/.test(queue.card) ? queue.card : '';
}

// queueTrackMeta returns "artist — album" of the song the agent's queue is on,
// in the same shape the Library row it came from shows it, or '' when the queue
// is not running or the media server named neither. A folder played as a queue
// used to show the bare title only (#1033).
export function queueTrackMeta(queue) {
  if (!queue || !queue.active || !Array.isArray(queue.items)) return '';
  const it = (typeof queue.pos === 'number' && queue.pos >= 0) ? queue.items[queue.pos] : null;
  if (!it) return '';
  return [it.artist, it.album].filter(Boolean).join(' — ');
}

// queueSlotActive reports whether preset p is the library album or folder the
// box is playing right now. Such a key stores no stream URL (each track is its
// own URL on the media server), so the location-based matches never fire and
// the key was never shown as selected while it played (#1190).
//
// nowLocation is what the speaker reports it plays. While that is STR's Spotify
// stream the queue card is stale by definition: an agent up to v1.0.12 kept the
// queue running when the Spotify app took the speaker over, so the folder key
// lit up next to the Spotify track and adopted its cover as its own (#1301).
//
// A folder started with "Play folder" carries its folder card, not a key's, and
// keeps it when it is then saved on a key, because Library and Recently-played
// match on that card. The agent names the key it was saved on as queue.slot,
// and only while the key still holds the tracks that play (#1217).
//
// The card of a queue a key started keeps naming that key after the key was
// given another folder, so a key lit on the card alone stayed lit for the old
// one (#1525). An agent that checks the key sends slot_checked, and names the
// card's key as card_slot only while it still holds the tracks that play; the
// card string is then not consulted. An older agent sends neither.
export function queueSlotActive(p, queue, nowLocation) {
  if (!p || p.type !== 'queue') return false;
  if (nowLocation && /\/spotify\/stream/.test(nowLocation)) return false;
  if (queue && queue.active && typeof queue.slot === 'number' && queue.slot === p.slot) return true;
  if (queue && queue.slot_checked === true) {
    return !!queue.active && typeof queue.card_slot === 'number' && queue.card_slot === p.slot;
  }
  const card = queueSlotCard(queue);
  return card !== '' && card === 'queue:slot:' + p.slot;
}

// queueKeyOwningLight returns the key that started the playing queue (or the
// one it was saved on) while that queue is what the speaker plays, null when
// no such key is known. While it returns a key, that key alone is lit: the
// folder of key 2 reaching a song that key 3 holds on its own lit key 3 next
// to key 2, because key 3's address matched what played (#2446). Without a
// known key (a folder started from the Library, an older agent) the address
// match decides as before.
//
// Only while the location can be a queue track (queueTrackLocation), or is
// still empty in a folder key's optimistic window: a station from another key
// is never hidden behind the folder. otherKeyPressed is true during the
// optimistic window of a press on a key that is not a folder key: the queue
// reply still says active until the agent stopped it, and the pressed key must
// light at once.
export function queueKeyOwningLight(presets, queue, nowLocation, otherKeyPressed = false) {
  if (otherKeyPressed || (nowLocation && !queueTrackLocation(nowLocation))) return null;
  const list = Array.isArray(presets) ? presets : [];
  const p = list.find((x) => queueSlotActive(x, queue, nowLocation));
  return p ? p.slot : null;
}

// presetRevChanged reports whether the agent's preset store was written since
// the last GET /api/queue reply, so the app re-reads the presets at once
// instead of waiting out its slow recheck timer (#1217). prev is the revision
// seen last (undefined before the first reply); an agent that reports none
// (older than this) never triggers a re-read.
export function presetRevChanged(prev, next) {
  if (typeof next !== 'number') return false;
  if (typeof prev !== 'number') return false; // the first reading only sets the baseline
  return next !== prev;
}

// isLibraryPreset reports whether a key plays from a music library: a saved
// album or folder (type queue), or a single track that names its media server
// (source) or carries a track list. The radio-directory logo heal must skip
// these: a folder named "Jazz" would otherwise be looked up as a station and
// painted with some radio's logo while its own cover sits on the server (#1366).
export function isLibraryPreset(p) {
  if (!p) return false;
  if (p.type === 'queue') return true;
  if (p.source) return true;
  return !!(p.items && p.items.length);
}

// presetOwnArt is the artwork a key carries itself: its stored art, or for a
// music-library album or folder key, which stores none at preset level, the
// cover of the first track that has one (the media server's upnp:albumArtURI,
// saved with every track). Empty when the key has none (#1301).
export function presetOwnArt(p) {
  if (!p) return '';
  if (p.art) return p.art;
  if (p.type === 'queue' && Array.isArray(p.items)) {
    const it = p.items.find((x) => x && typeof x.art === 'string' && x.art.trim());
    if (it) return it.art.trim();
  }
  return '';
}

// presetSignature reduces the preset list to what a tile actually draws, so a
// re-read that returns the same thing costs one comparison and no redraw.
//
// The art in it is the art the tile DRAWS (presetOwnArt), plus the first track
// a folder key plays. It used to be the preset-level art only, which a saved
// album or playlist does not carry when its tracks have covers. When the
// speaker moved such a key to its music server's new address (tracks and
// covers, #1366), the signature did not change, nothing redrew, and the key
// kept the letter placeholder of the dead cover address until the app was
// restarted, although the speaker had fixed it a second after the press.
//
// The separators are the ASCII unit and record separators, bytes that cannot
// occur inside a field. Spelled as escapes: a literal control byte in source
// is what sourcehygiene_test.go hunts for, since one is usually an accident.
export function presetSignature(list) {
  return (list || [])
    .map((p) => {
      const first = p && Array.isArray(p.items) && p.items[0] && typeof p.items[0].url === 'string'
        ? p.items[0].url
        : '';
      return [p.slot, p.type || '', p.name || '', p.stream_url || '', presetOwnArt(p), first].join('\u001f');
    })
    .join('\u001e');
}

// folderFallbackArt is the preset-level art a music-library album or folder
// key is saved with: the folder's own cover (the container's upnp:albumArtURI),
// but only when none of its tracks carries a cover. When a track has one the
// key stores no preset-level art, so presetOwnArt keeps taking the first
// track's cover exactly as before (#1301).
export function folderFallbackArt(items, folderArt) {
  const own = typeof folderArt === 'string' ? folderArt.trim() : '';
  if (!own) return '';
  const trackArt = Array.isArray(items)
    && items.some((x) => x && typeof x.art === 'string' && x.art.trim());
  return trackArt ? '' : own;
}

// optimisticQueue is the queue state the app assumes right after a click on
// library album or folder key `slot`, before the agent reports it: active, with
// that key's card, and no track yet (so no old song's artist/album shows). The
// key stores no stream URL, so without it nothing named the key and it lit
// about ten seconds after the click (#978).
//
// The keys the previous agent reply named (slot, card_slot) belong to the
// folder that played before the click: they name the clicked key instead, or
// the old key stayed lit next to it until the agent's next reply (#1525).
export function optimisticQueue(queue, slot) {
  return {
    ...(queue || {}), active: true, card: 'queue:slot:' + slot, slot, card_slot: slot, items: [], pos: -1,
  };
}

// queueRecallConfirmed reports whether the speaker confirmed a click on library
// key pendingSlot: the queue names that key and the speaker reports a location
// other than the one it had before the click (prevLoc). The new location alone
// is not enough, nor is the card alone (it is the app's own optimistic one).
//
// A new location is not proof either (#1767). A key pressed on a sleeping
// speaker found prevLoc empty, and the firmware's own resume of the station it
// played last (about 3.6 s while it wakes, before the agent's queue takes over)
// was a new location, so the app released its optimistic card and showed that
// station buffering. It counts now only when:
//   - the press has returned (opts.inFlight false): the agent answers once the
//     queue's first track was handed to the speaker, so nothing the speaker
//     reports before that can be the queue's;
//   - the speaker plays source UPNP, the source the queue pushes on;
//   - the location is one a queue track can have (queueTrackLocation), never a
//     radio key's proxy slot, a native station or Spotify;
//   - the queue is the agent's real one, with tracks, not the optimistic card.
export function queueRecallConfirmed(pendingSlot, queue, loc, prevLoc, opts = {}) {
  if (pendingSlot == null || opts.inFlight || !loc || loc === (prevLoc || '')) return false;
  if (opts.source !== 'UPNP' || !queueTrackLocation(loc)) return false;
  if (!queue || !Array.isArray(queue.items) || queue.items.length === 0) return false;
  return queueSlotCard(queue) === 'queue:slot:' + pendingSlot;
}

// queueTrackLocation reports whether loc can be a music-library queue track as
// the speaker reports it: the music server's own file address, or the agent's
// /stream/raw wrapper for a file it cannot hand over directly. A preset key's
// proxy slot (/stream/<n>), an ORION station descriptor and Spotify's streams
// are what the firmware resumes on its own while it wakes, never a queue track.
export function queueTrackLocation(loc) {
  if (!loc) return false;
  if (/\/stream\/\d+(?:[/?#]|$)/.test(loc)) return false;
  if (/\/spotify\/|\/playback\/container/.test(loc)) return false;
  if (orionStationPayload(loc)) return false;
  return true;
}

// QUEUE_PRESS_HOLD_MS bounds the optimistic card of a library key while its
// press is in flight. The app's play call gives up after 20 s (playCallTimeout
// in app_playback.go); a little more, so the card never outlives it by much.
export const QUEUE_PRESS_HOLD_MS = 22000;

// QUEUE_PRESS_REARM_MS is how long the optimistic card stays after the press
// returned, for the status poll to see the queue's first track (#1767). The
// 6 s window every key uses ran out on a sleeping speaker while the press was
// still waking it (about 8 s), which showed the firmware's resumed station.
export const QUEUE_PRESS_REARM_MS = 2000;

// KEY_PRESS_WINDOW_MS is the optimistic window of any other key: from the click
// it lights the key and shows "starting" before the speaker reports it.
export const KEY_PRESS_WINDOW_MS = 6000;

// KEY_PRESS_REARM_MS is how long that window stays after a press on a
// sleeping speaker came back (#2722): the press returns as the speaker
// attaches, the first audio follows about a second later, and the status poll
// right after the return plus the one 1.5 s later must see it play.
export const KEY_PRESS_REARM_MS = 4000;

// queueReplyMerge folds an agent queue reply into the current queue state.
// While a click on library key pendingSlot is still unconfirmed, a reply that
// does not name that key yet (it left before the agent started the queue)
// keeps the current, optimistic state instead of wiping its card (#978).
//
// The card alone is not enough from an agent that checks it (slot_checked):
// a click on key N while the old folder of key N still plays gets a reply with
// the stale card "queue:slot:N" but neither card_slot nor slot naming N, and
// taking it darkened the clicked key until the new queue started (#1525).
export function queueReplyMerge(cur, reply, pendingSlot) {
  if (pendingSlot != null) {
    if (queueSlotCard(reply) !== 'queue:slot:' + pendingSlot) return cur || null;
    if (reply.slot_checked === true && reply.card_slot !== pendingSlot && reply.slot !== pendingSlot) {
      return cur || null;
    }
  }
  return reply || null;
}

// isKeyChrome reports whether an event landed on one of the small icons in a
// preset key's header (clear, rename) rather than on the key itself. The icons
// are inline SVGs, so the event target is usually the <svg> or a <path> inside
// the button, not the button: ask for the nearest ancestor, or a click on the
// tag glyph played the key instead of opening rename (#1190). The "Blocked"
// badge of a Spotify key is chrome too: a press on it opens its tooltip
// (keyblocktip.js) and never plays a key that stays silent (#2353). Since
// #1587 the head holds one "more" button whose menu (keymenu.js) sits outside
// the key; both are chrome. So is the error line of a Spotify press that
// carries a tooltip (presets.js presetStateLabel, .key-err-tip): a press on
// it opens the tooltip with what to do, and never retries a key that cannot
// play yet.
export function isKeyChrome(target) {
  return !!(target && typeof target.closest === 'function' && target.closest('.key-more, .key-menu, .ren, .del, .share, .key-blocked, .key-err-tip'));
}

// activeSlotFromLocation extracts the slot number from a stream proxy
// URL like http://127.0.0.1:8888/stream/3. Since build 2335 the
// speaker's content items always run through the proxy, so the older
// direct-URL comparison no longer matches. The slot match keeps the
// green "playing" highlight stable even when the real CDN URL
// rotates its tokens.
export function activeSlotFromLocation(loc) {
  if (!loc) return null;
  // Spotify presets point the box at the per-slot /spotify/stream-<slot>.ogg
  // (both the hardware and the soft recall), so the slot is in the URL: prefer
  // it so the right Spotify tile lights up even when several presets share the
  // generic "Spotify" now-playing name.
  const sp = loc.match(/\/spotify\/stream-(\d+)\.ogg/);
  if (sp) return parseInt(sp[1], 10);
  const m = loc.match(/\/stream\/(\d+)(?:[/?#]|$)/);
  if (m) return parseInt(m[1], 10);
  // A NATIVE radio preset does not carry the proxy URL in its location at all:
  // the speaker plays it itself and the content item is the ORION descriptor
  // /station?data=<base64url JSON>, with the proxy URL inside the payload. The
  // plain match above therefore stopped finding anything the moment presets
  // migrated to the native form, so no tile lit up and the app looked like it
  // had lost track of what was playing (reported in discussion #555:
  // "die Sender werden nicht mehr als abgespielt angezeigt", with the speaker
  // reporting source=LOCAL_INTERNET_RADIO, PLAY_STATE and the station name).
  return slotFromOrionStation(loc);
}

// slotFromOrionStation digs the slot out of an ORION station descriptor, or
// returns null when the location is not one. Failure is silent on purpose: this
// runs on every status poll and a malformed payload must cost a highlight, not
// throw inside the render.
export function slotFromOrionStation(loc) {
  const payload = orionStationPayload(loc);
  const url = payload && payload.streamUrl;
  if (!url) return null;
  const m = String(url).match(/\/stream\/(\d+)(?:[/?#]|$)/);
  return m ? parseInt(m[1], 10) : null;
}

// orionStationPayload decodes the ORION station descriptor the speaker reports
// while it plays a native radio preset, or returns null for any other location.
//
// The descriptor is the ONLY record of what is playing in that case: the
// speaker fetches the stream itself, so its now-playing location is the
// envelope rather than a URL anything can play. Everything needed to save the
// station again is inside it, which is what makes saving from a native preset
// possible at all: the display name, the logo, and the stream URL (itself one
// of STR's proxy forms, which decodeProxyUrl unwraps).
//
// Failure is silent on purpose: this runs on every status poll, and a
// malformed payload must cost a highlight, not throw inside the render.
export function orionStationPayload(loc) {
  const d = (loc || '').match(/[?&]data=([A-Za-z0-9\-_=+/]+)/);
  if (!d) return null;
  try {
    // The agent writes unpadded base64url; older builds wrote the standard
    // alphabet. Accept both, like the agent's own decoder does.
    let b64 = d[1].replace(/-/g, '+').replace(/_/g, '/');
    while (b64.length % 4) b64 += '=';
    const payload = JSON.parse(atob(b64));
    return (payload && typeof payload === 'object') ? payload : null;
  } catch {
    return null;
  }
}

// isStrOriginLocation reports whether a speaker-side preset location is one
// STR itself wrote: the per-key stream proxy in its absolute UPnP form, or a
// native station descriptor whose stream points at that proxy. Such a slot on
// a speaker whose STR store has nothing on it is a DEAD key, not a
// speaker-side preset the app may offer to play: the firmware keeps its keys
// across a removal and reinstall of STR, the stream behind them is gone with
// the store, and the app drew six playable stations on exactly such a
// speaker (#882). Newer agents flag this as strOrigin on /api/box/presets;
// this covers the v0.9.75 agent, which does not.
export function isStrOriginLocation(loc) {
  const s = String(loc || '');
  // Keys 1 to 12: a speaker with the second row of keys (#1110) has slots
  // 7 to 12 in the same proxy forms.
  if (/^http:\/\/127\.0\.0\.1:\d+\/(?:stream\/(?:1[0-2]|[1-9])|spotify\/stream(?:-(?:1[0-2]|[1-9]))?\.ogg)$/.test(s)) return true;
  const payload = orionStationPayload(s);
  const url = payload && typeof payload.streamUrl === 'string' ? payload.streamUrl : '';
  return /^http:\/\/127\.0\.0\.1:\d+\/stream\/(?:1[0-2]|[1-9])$/.test(url);
}

// WEBHOOK_PLACEHOLDER_NAME is what the agent writes into a "webhook only" key
// (#536): the firmware refuses an empty key and never reports its press, so
// the key holds a placeholder in STR's own /stream/N form and stays out of
// the store on purpose. Mirrors webhookPlaceholderName in cmd/agent.
export const WEBHOOK_PLACEHOLDER_NAME = 'Webhook';

// isLostStrKey reports whether a speaker-side preset is a DEAD key: one STR
// itself wrote whose store slot is empty, left behind by a removal and
// reinstall (#882). Called only for slots the store has nothing on.
//
// An agent from v0.9.76 on says it outright (strOrigin plus lost): it sees
// the store and the webhook config, and a webhook-only key, STR-origin and
// store-less BY DESIGN, is exactly the case a location check cannot tell from
// a dead key. Trusting the flag keeps that key what it is: a hardware press
// that fires the webhook from the app. An older agent sends neither flag;
// then the location decides and the webhook placeholder is known by its name.
export function isLostStrKey(bp) {
  if (!bp) return false;
  if (bp.strOrigin === true) return bp.lost === true;
  return bp.name !== WEBHOOK_PLACEHOLDER_NAME && isStrOriginLocation(bp.location);
}

// isRow2Placeholder reports whether a speaker-side preset is the placeholder
// the agent keeps on a key with nothing on its single press but a station on
// its double press (#1910). The firmware refuses an empty key and never
// reports its press, so the agent parks STR's own /stream/N form there, and a
// single press plays the key's second row. It is not a station on the speaker,
// so the key's single-press tile stays empty. Only the agent can tell (it sees
// the store's second row), so only its row2Key mark counts; an agent from
// before #1910 never writes such a placeholder.
export function isRow2Placeholder(bp) {
  return !!bp && bp.strOrigin === true && bp.row2Key === true;
}

// shownBoxPreset picks the speaker-side preset a key's single-press tile
// draws: the box's own entry for slot, unless it is the agent's row-2
// placeholder, which leaves the tile empty.
export function shownBoxPreset(boxPresets, slot) {
  const bp = (boxPresets || []).find((x) => x.slot === slot);
  return bp && !isRow2Placeholder(bp) ? bp : null;
}

// nativeSlotStale decides whether a preset tile the active-slot number points
// at should still light up while the speaker plays a NATIVE radio descriptor.
// The speaker keeps playing the station it recalled even after the box's own
// preset list is re-synced (edited from the Bose remote / ST Remote), so a slot
// can come to hold a DIFFERENT station than the one still coming out of the
// speaker. Matching by slot number alone then lights the freshly-changed tile
// even though the audio is another station (#758: "preset key should not stay
// selected ... when the key's new station no longer matches what is playing").
//
// It suppresses ONLY when the playing station's identity is positively known
// (its name or its stream URL) AND that identity does not match the preset's
// current content. When the descriptor yields no usable identity we cannot
// judge and keep the historical behavior (leave the tile lit), so a valid
// native play never goes dark.
export function nativeSlotStale({ presetName, presetUrl, playingName, playingUrl }) {
  const haveIdentity = !!playingUrl || !!playingName;
  if (!haveIdentity) return false;
  if (playingUrl && presetUrl && presetUrl === playingUrl) return false;
  if (playingName && presetName && presetName === playingName) return false;
  return true;
}

// balanceLabel renders a stereo-balance reading (-7..+7, 0 = centred) as the
// localized label the three balance displays share.
export function balanceLabel(v) {
  return v === 0
    ? t('controls.balanceCentre')
    : (v < 0 ? t('controls.balanceLeft', { n: Math.abs(v) })
             : t('controls.balanceRight', { n: v }));
}

// balanceStateLabel is the same reading WITHOUT the word Balance in front of it,
// for the place that already carries a Balance heading above the slider. The
// speaker settings used to show "Balance: centred" under a "Volume" heading with
// no heading of its own, which is what #709 reported.
export function balanceStateLabel(v) {
  return v === 0
    ? t('controls.balanceCentreShort')
    : (v < 0 ? t('controls.balanceLeftShort', { n: Math.abs(v) })
             : t('controls.balanceRightShort', { n: v }));
}

// bassControlsDisabled is the ONE gate every bass control in the settings view
// reads: the slider, the "default" reset button next to it, and the reset
// handler itself.
//
// bass.available is boxapi's reading of the speaker's own /bassCapabilities
// (bassAvailable), and it is false BOTH when the speaker says it has no
// adjustable bass and when that capabilities read did not come back at all.
// The two are indistinguishable from here, which is why nothing downstream may
// claim more than "not reported". Either way there is no bass level for STR to
// set: the range collapses to 0..0 and a POST of the default can only be a
// no-op. The slider has always been greyed out on that reading; the reset
// button was not, so it stayed clickable next to a dead slider. A Lifestyle 650
// owner is looking at exactly that pair (mail with photo, 2026-08-22: slider
// greyed at 0..0, "Standard" button live), on a system whose bass sits in the
// separate bass module.
//
// What the mail does NOT establish is what the speaker answers to that POST,
// so do not write "it returns 502" into this file: the agent maps every
// SetBass failure to 502, but nobody has seen this speaker's reply. The gate
// stands on the capability reading alone.
//
// Keeping the decision here rather than inline in the template is what makes it
// testable: the settings view renders through innerHTML and the vitest
// environment is deliberately DOM-free, so a shared helper is the only place
// the gate can be pinned down.
export function bassControlsDisabled(bass) {
  return !(bass && bass.available);
}

// bassSliderProps is the ONE mapping between the speaker's bass reading and
// the settings slider. The slider is RELATIVE to the speaker's default
// (0 = default), which is why min/max/value all subtract it; the change
// handlers add it back before posting.
//
// step exists because of the capability-gated tone-controls bass route
// (home-theater systems; the greyed-slider Lifestyle 650 mail of 2026-08-22
// is the field case): that route imposes a write granularity that can exceed
// 1, and a slider stepping by 1 would post values the firmware is free to
// refuse. The agent maps that route's default to 0, so relative equals
// absolute there. Classic boxes report no step and keep the historic step
// of 1.
//
// Shared helper rather than inline template math for the same reason as
// bassControlsDisabled above: the settings view renders through innerHTML
// and the vitest environment is deliberately DOM-free, so this is the only
// place the mapping can be pinned by a test.
export function bassSliderProps(bass) {
  const b = bass || {};
  const def = b.default || 0;
  return {
    min: (b.min || 0) - def,
    max: (b.max || 0) - def,
    step: b.step > 1 ? b.step : 1,
    value: (b.actual || 0) - def,
  };
}

// bassLabelKeys picks the heading and the usage help of the bass row from the
// range the speaker itself reports. Every SoundTouch measured so far (ST10,
// Portable, ST30) answers /bassCapabilities with -9..0 and a default of 0, so
// the slider can only take bass away and "Bass" read like a boost control
// (discussion #1339). Such a speaker gets "Bass reduction". The plain "Bass"
// heading stays for a speaker whose range reaches above its default (the
// tone-controls route of the home-theater systems, or a classic box that
// reports a positive bassMax) and for a row that is switched off: there the
// reason line already says the speaker reports no adjustable bass, so the
// heading must not claim to know which way it would go.
//
// The decision reads the RELATIVE range from bassSliderProps, so it matches
// what the slider shows: a default below the maximum leaves room to add bass
// even when the absolute maximum is 0 or below.
export function bassLabelKeys(bass) {
  if (!bassControlsDisabled(bass) && bassSliderProps(bass).max <= 0) {
    return { heading: 'settingsView.bassReductionHeading', help: 'settingsView.bassReductionHelp' };
  }
  return { heading: 'settingsView.bassHeading', help: 'settingsView.bassHelp' };
}

// shouldAdoptPresetArt answers one question the preset grid and the status poll
// have to agree on: may the logo of the station playing right now be written
// onto the key it was recalled from? Yes only while that key has no logo of its
// own, so the tile takes the speaker's <art> once and then keeps the value it
// saved, and never for a Spotify key (those draw the Spotify logo on purpose,
// and SetPreset is radio-only, so writing art there would clobber the URI).
// Never for a music-library album or folder key either: it is lit from the
// agent's queue card, which can lag behind what really plays, and the one time
// it did the key took the Spotify cover of another key as its own (#1301). Its
// own art comes from its tracks (presetOwnArt).
//
// It matters that this is a shared gate: the grid uses it to decide what to
// draw, and refreshStatus uses it to decide whether a redraw is worth it at
// all. Until 2026-08-23 the grid was rebuilt every 12 s by the live-title
// poller and a late <art> tag was picked up by accident; the key stopped
// showing the running title that day (duplicate ticker, user report), the
// rebuild went with it, and a logo arriving one poll after the location had
// nothing left to trigger it.
//
// Never for a music-service key the speaker plays by itself (Deezer, Pandora,
// iHeartRadio; type "native") either. Its <art> is the RUNNING track's cover,
// which changes with every song, so it is no picture of what the key holds.
// And it can never be saved: SetPreset is radio-only, so setPresetIfUnchanged
// refuses a native key and re-reads the store, which hands the key back
// without art, and the next draw adopted the cover again. That round never
// ended, and each one rebuilt the tile's <img> from the letter tile, so a
// playing Deezer key flickered between the letter and the track cover for as
// long as it played (user mail 2026-12-22). A native key shows the picture
// stored on it at save time (the speaker's containerArt), like a Spotify key.
//
// Extracted rather than written inline for the same reason as
// bassControlsDisabled: renderPresets builds its markup through innerHTML and
// the vitest environment is deliberately DOM-free, so a helper is the only
// place this rule can be pinned down by a test.
export function shouldAdoptPresetArt(icon, preset) {
  return !!icon && !!preset && !preset.art && preset.type !== 'spotify'
    && preset.type !== 'queue' && preset.type !== 'native';
}

// appArtFromBoxArt turns art the way the BOX carries it into art the app may
// persist or draw. It is the artwork mirror of decodeProxyUrl (main.js): the
// preset store must hold the station's real image URL, never one of the
// agent's own wrappers.
//
// Two box-only shapes exist, both built for the SPEAKER's display by
// internal/webui/lir.go (the speaker fetches its artwork itself and cannot do
// https, so the agent wraps the image in its loopback art proxy):
//   http://127.0.0.1:8888/art?u=<base64url real URL>   the wrapped station art
//   http://127.0.0.1:8888/icon.png                     STR's stand-in logo
// Both reach the app through the ORION descriptor's imageUrl and through the
// box's now-playing <art> tag. Persisted app-side they are poison: 127.0.0.1
// is not the agent on the user's machine, so the tile's <img> errors over to
// the DuckDuckGo stream-host icon, whose 404 answer is a grey-chevron image
// body the webview renders without firing onerror (see app_library.go). That
// is exactly how six hold-saved keys on an ST10 lost their artwork while the
// one station whose stream host has a real DDG icon, WDCB 90.9, kept it
// (#696).
//
// So, per candidate of the pipe-separated chain: an /art?u= wrapper (any
// host: the LAN form dies with the next DHCP lease, and the store rule is the
// origin URL, same as for streams) is unwrapped back to the real image URL; a
// box-loopback URL that is not a wrapper (above all the /icon.png stand-in,
// which is STR's logo, not the station's) is dropped; everything else,
// including data: URIs and unparsable values, passes through untouched.
// boxArtKind classifies one parsed art candidate: 'wrapper' for the agent's
// /art?u= form, 'local' for any other box-loopback URL (above all the
// /icon.png stand-in), null for everything else, non-URLs included, which are
// not the box's shapes. Shared by appArtFromBoxArt (which rewrites) and
// artCarriesBoxForm (which only detects), so the two can never disagree on
// what counts as box-form.
function boxArtKind(u) {
  if (!u || (u.protocol !== 'http:' && u.protocol !== 'https:')) return null;
  if (u.pathname === '/art' && u.searchParams.has('u')) return 'wrapper';
  if (u.hostname === '127.0.0.1' || u.hostname === 'localhost' || u.hostname === '[::1]' || u.hostname === '::1') {
    return 'local';
  }
  return null;
}

export function appArtFromBoxArt(art) {
  const out = [];
  for (const c of String(art || '').split('|')) {
    const cand = c.trim();
    if (!cand) continue;
    let u = null;
    try { u = new URL(cand); } catch { /* not a URL: keep as-is below */ }
    const kind = boxArtKind(u);
    if (kind === 'wrapper') {
      try {
        // Unpadded base64url, like the agent writes it; pad and swap the
        // alphabet the same way orionStationPayload does.
        let b64 = u.searchParams.get('u').replace(/-/g, '+').replace(/_/g, '/');
        while (b64.length % 4) b64 += '=';
        const real = atob(b64);
        if (/^https?:\/\//i.test(real)) { if (!out.includes(real)) out.push(real); }
      } catch { /* undecodable wrapper: certainly not station art, drop */ }
      continue;
    }
    if (kind === 'local') {
      continue; // box-local, unreachable from the app and not the station's art
    }
    if (!out.includes(cand)) out.push(cand);
  }
  return out.join('|');
}

// artCarriesBoxForm reports whether a stored art chain holds ANY box-form
// candidate (the agent's /art?u= wrapper or a box-loopback URL). A key saved
// that way needs a real logo re-lookup, not only the render-time unwrap:
// unwrapping gives back the ONE URL the agent had picked as box-drawable, and
// for the #696 reporter's playing key that is a DuckDuckGo icon URL which
// answers 404 (probed 2026-08-24), whose body is the grey-chevron image the
// webview draws without firing onerror, so the tile's fallback cascade ends
// right there. Only healPresetLogos can put a full working chain back.
export function artCarriesBoxForm(art) {
  for (const c of String(art || '').split('|')) {
    const cand = c.trim();
    if (!cand) continue;
    let u = null;
    try { u = new URL(cand); } catch { continue; }
    if (boxArtKind(u) !== null) return true;
  }
  return false;
}

// optimisticSpotifyLocation is the location the app shows right after a click
// on Spotify preset key `slot`, before the speaker confirms: the per-slot
// /spotify/stream-<slot>.ogg URL the speaker will report. The generic
// stream.ogg carried no slot, so the key that played before stayed lit as
// "stream starting" and the clicked key only lit about six seconds later, when
// the optimistic window ran out (#1077). A slot that is not a key number keeps
// the generic URL.
export function optimisticSpotifyLocation(loopback, slot) {
  const n = Number(slot);
  if (Number.isInteger(n) && n >= 1 && n <= 12) return `${loopback}/spotify/stream-${n}.ogg`;
  return `${loopback}/spotify/stream.ogg`;
}
