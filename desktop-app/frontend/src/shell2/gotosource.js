// shell2/gotosource.js: where the music in the UI 2.0 player comes from, as
// the tab that holds it.
//
// The player names what plays on every view, but the place it was started
// from (a station in Radio, a folder in the Library, a playlist in Spotify)
// was three or four clicks away. The button next to the player's title opens
// that tab, and for a music-library folder the folder itself. Sources without
// a tab of their own (Bluetooth, AUX, TV, AirPlay, anything STR cannot name)
// get no button rather than a guess.
//
// Pure: plain data in, plain data out, so vitest reads it without a DOM.

import { agentLoneFile, libraryPlayMatches, orionStationPayload, proxiedRadioPlaying } from '../utils.js';
import { queueNowItem } from '../librarynow.js';

// The words of the button for each tab, as its name and its tooltip. The tab's
// own name is the visible text (nav.js), and every translation keeps that name
// whole inside the sentence, so what is seen is part of what is heard.
export const GO_SOURCE_LABEL_KEYS = Object.freeze({
  box: 'ui2.player.goRadio',
  library: 'ui2.player.goLibrary',
  spotify: 'ui2.player.goSpotify',
});

// Inputs and receivers the speaker plays on its own: no tab of the app holds
// them, so a stale location left over from before must not name one.
const NO_TAB = /^(BLUETOOTH|AUX|LOCAL|PRODUCT|HDMI|TV|OPTICAL|AIRPLAY.*|NOTIFICATION|ALEXA)$/;
// A speaker asleep or between sources plays nothing a tab could hold, whatever
// queue the agent still reports.
const NOTHING = new Set(['STANDBY', 'INVALID_SOURCE']);
// The speaker's names for a station.
const RADIO_SOURCES = new Set(['TUNEIN', 'LOCAL_INTERNET_RADIO', 'INTERNET_RADIO', 'RADIOPLAYER']);
// The speaker's own music services that Radio holds a list of: the button
// opens Radio on that list (Pandora's station list, views/music/pandora.js).
// A bare "Radio" on these opened the page the user was already on, and with no
// list open the press did nothing visible (discussion #2374). iHeartRadio has
// no list anywhere in the app, so it gets no button rather than a dead one.
export const RADIO_LISTS = Object.freeze({ PANDORA: 'pandora' });
// The speaker's own music-library sources (a media server it browses itself).
const LIBRARY_SOURCES = new Set(['STORED_MUSIC', 'STORED_MUSIC_MEDIA_SERVER', 'STORED_MUSIC_MEDIA_RENDERER', 'LOCAL_MUSIC']);

// folderFromCard is the folder a running queue was started from, read off the
// agent's card "queue:<server udn>:<container id>" (GET /api/queue card). A
// key's card ("queue:slot:<n>") names a key, not a folder: null.
export function folderFromCard(card) {
  const s = String(card || '');
  if (!s.startsWith('queue:') || s.startsWith('queue:slot:')) return null;
  const rest = s.slice('queue:'.length);
  return rest ? { card: rest } : null;
}

// keyFolder is the folder a queue started from a preset key plays. Its card
// "queue:slot:<n>" names the key, not the folder, so the key's own preset is
// asked: a folder key keeps its media server and container id
// (presets.FolderRef, saved with every folder key since 2026-10-26). The card
// counts only while the key still holds the tracks that play (the agent's
// card_slot, #1525): a key given another folder since is not the folder that
// plays. null when the key, its folder or its server is unknown. The key's
// name stands in as the folder's title until its server names it.
//
// Without this the button opened the Library on whatever folder it showed
// last, with a key-started folder playing (#2299).
export function keyFolder(queue, presets) {
  const m = /^queue:slot:(\d+)$/.exec(String((queue && queue.card) || '').trim());
  if (!m) return null;
  const n = Number(m[1]);
  if (queue.slot_checked === true && Number(queue.card_slot) !== n) return null;
  const p = (Array.isArray(presets) ? presets : []).find((x) => x && Number(x.slot) === n);
  const f = p && p.type === 'queue' ? p.folder : null;
  if (!f || !f.server_udn || !f.container_id) return null;
  return { udn: String(f.server_udn), id: String(f.container_id), title: String(p.name || '').trim() };
}

// splitCardFolder splits the rest of a folder card into its server and its
// container. The server's UDN has colons of its own ("uuid:..."), so a server
// the Library knows is matched whole first (the longest one wins); a server
// not listed (yet) is split after the UDN's usual "uuid:<id>" shape.
export function splitCardFolder(rest, udns = []) {
  const s = String(rest || '');
  const known = (udns || []).filter((u) => u && s.startsWith(u + ':') && s.length > u.length + 1)
    .sort((a, b) => b.length - a.length)[0];
  if (known) return { udn: known, id: s.slice(known.length + 1) };
  const m = s.match(/^(uuid:[^:]+):(.+)$/i) || s.match(/^([^:]+):(.+)$/);
  return m ? { udn: m[1], id: m[2] } : null;
}

// folderStack is the Library trail that leads to folder id: the first of the
// known trails (the open one, the ones walked this session, the remembered
// one) that passes through it, cut after it. A folder no trail passes through
// gets the server root and the folder, so Back still leads somewhere real.
// That last crumb is marked provisional: its title is at best a guess and its
// class and cover are unknown, so the Library asks the server for the folder's
// own metadata before it trusts it (views/library.js fillPlacedCrumb).
export function folderStack(id, known = [], title = '') {
  const want = String(id || '');
  if (!want) return null;
  for (const stack of known || []) {
    if (!Array.isArray(stack)) continue;
    const at = stack.findIndex((s) => s && String(s.id) === want);
    if (at >= 0) return stack.slice(0, at + 1).map((s) => ({ ...s }));
  }
  if (want === '0') return [{ id: '0', title: '' }];
  return [{ id: '0', title: '' }, { id: want, title: title || '', provisional: true }];
}

// sharedAlbum is the album every track of a list names, or '' when they name
// more than one (or none). A folder is titled after its tracks' album only
// then: a genre folder, an "All tracks" container or a playlist holds several
// albums, and naming it after the one that plays now would be wrong.
export function sharedAlbum(items) {
  if (!Array.isArray(items) || items.length === 0) return '';
  let album = '';
  for (const it of items) {
    const a = String((it && it.album) || '').trim();
    if (!a) return '';
    if (album && a !== album) return '';
    album = a;
  }
  return album;
}

// goSourceTarget is where the button leads for what the speaker plays now:
// { view, folder } with view one of 'box' (Radio), 'library', 'spotify', and
// folder the Library folder to open ({ card } or { udn, id }, with a title for
// the trail) when it is known; null when no tab holds the source. A service of
// the speaker's own that Radio lists adds list, the list to open ('pandora').
//
//   source           the speaker's now-playing source (state.nowSource)
//   location         its now-playing location
//   decodedLocation  the location with an agent relay wrapper taken off
//   queue            the agent's GET /api/queue reply (state.queue)
//   lastLibraryPlay  the track this app last started from the Library
//   presets          the speaker's keys (state.presets): a folder started from
//                    a key is found through the key (keyFolder)
//   optimistic       the app has just started something itself: the source
//                    the speaker reports may still be the previous one
export function goSourceTarget({
  source = '', location = '', decodedLocation = '', queue = null, lastLibraryPlay = null, presets = null, optimistic = false,
} = {}) {
  const src = String(source || '').toUpperCase();
  const loc = String(location || '');
  const decoded = String(decodedLocation || '');
  if (NO_TAB.test(src) || NOTHING.has(src)) return null;
  if (src === 'SPOTIFY' || /\/spotify\//.test(loc) || /\/playback\/container\//.test(loc)) {
    return { view: 'spotify', folder: null };
  }
  // A folder that plays as a queue, before the radio tests: a file from an
  // HTTPS media server is relayed through /stream/raw like a station. The
  // queue says which track runs, not that the speaker plays it: a station or
  // the speaker's own library started over a running folder leaves the queue
  // active for a few polls (and for good while paused), and must still lead
  // to its own tab. So the queue counts only while the speaker plays what a
  // queue pushes (UPnP), or a file's address before it names a source.
  const http = /^https?:\/\//i.test(loc);
  if (src === 'UPNP' || (src === '' && http)) {
    const item = queueNowItem(queue, { location: loc, optimistic });
    if (item) {
      const folder = folderFromCard(queue.card);
      if (folder) return { view: 'library', folder: { ...folder, title: sharedAlbum(queue.items) } };
      return { view: 'library', folder: keyFolder(queue, presets) };
    }
  }
  // A single track names its own address, so the speaker playing exactly
  // that address is proof enough, whatever source it still reports right
  // after the start.
  if (libraryPlayMatches(lastLibraryPlay, loc, decoded)) {
    // The track's own album does not name the folder it was listed in (a
    // genre or "All tracks" folder holds many): the Library names it.
    const ref = lastLibraryPlay.ref;
    const folder = ref && ref.parent_id ? { udn: ref.server_udn || '', id: ref.parent_id, title: '' } : null;
    return { view: 'library', folder };
  }
  const lone = agentLoneFile(queue);
  if (lone && loc && (lone.url === loc || lone.url === decoded)) return { view: 'library', folder: null };
  if (proxiedRadioPlaying(loc) || orionStationPayload(loc)) return { view: 'box', folder: null };
  // A station by the speaker's own word. Right after the app started a library
  // file the source still names what played before, while the location is
  // already the file's address: no button until the speaker catches up.
  if (!(optimistic && http)) {
    if (RADIO_SOURCES.has(src)) return { view: 'box', folder: null };
    if (RADIO_LISTS[src]) return { view: 'box', folder: null, list: RADIO_LISTS[src] };
  }
  if (LIBRARY_SOURCES.has(src)) return { view: 'library', folder: null };
  return null;
}

// The button for a list in Radio: the service's own name as its words (a
// brand, the same in every language) and a name that says where it leads.
export const GO_SOURCE_LIST_LABELS = Object.freeze({
  pandora: Object.freeze({ words: 'Pandora', key: 'ui2.player.goPandora' }),
});

// goSourceLabelKey is the i18n key of the button's name for a target view, or
// for the list in it the target opens.
export function goSourceLabelKey(view, list = '') {
  const l = list ? GO_SOURCE_LIST_LABELS[list] : null;
  if (l) return l.key;
  return GO_SOURCE_LABEL_KEYS[view] || '';
}

// goSourceListWords is the button's visible words for a list in Radio, or ''
// when the target is a tab (the tab's own name is shown then).
export function goSourceListWords(list) {
  const l = list ? GO_SOURCE_LIST_LABELS[list] : null;
  return l ? l.words : '';
}
