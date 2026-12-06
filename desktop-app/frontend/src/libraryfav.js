// libraryfav.js: music-library favourites (#1605).
//
// The star on a Recently-played card is shown for library cards too (an album,
// a playlist or a track from the media server), but the favourite only ever
// carried the radio-station shape. Played back from Favourites it went the
// radio way: the speaker filed it under Radio with no cover, a folder played
// its first track only (#978) and a single file could loop in the stream
// proxy (#817). These helpers keep the library identity on the favourite and
// turn it back into the card shape the Recently-played replay understands.
// Self-contained (no imports), so the tests load it directly.

// isFolderKey reports whether a card key names a library folder: the app's
// "queue:" key, or the phone page's older "folder:<server>/<container>".
export function isFolderKey(key) {
  return /^(queue:|folder:[^:/]+\/)/.test(String(key || ''));
}

// isLibraryFav reports whether a favourite is a library item. A favourite
// starred before the mark existed is recognised only when it is a folder: its
// key says so. An old single-track favourite cannot be told from a station by
// its URL alone and keeps playing the radio way.
export function isLibraryFav(s) {
  return !!s && (s.source === 'upnp' || isFolderKey(s.stationuuid));
}

// libraryFavFields is what a Recently-played card adds to the favourite it is
// starred as: nothing for radio, the library mark plus MIME and length for a
// library card. The card key already rides along as the station UUID.
export function libraryFavFields(c) {
  if (!c || c.source !== 'upnp') return {};
  const out = { source: 'upnp' };
  if (c.mime) out.mime = c.mime;
  if (c.durationSec > 0) out.durationSec = Math.round(c.durationSec);
  // A single track's artist and album, shown with the running song when the
  // favourite is played (#1839). A folder card has none.
  if (c.artist) out.artist = c.artist;
  if (c.album) out.album = c.album;
  return out;
}

// libraryFavCard turns a library favourite back into the Recently-played card
// shape replayLibraryCard plays.
export function libraryFavCard(s) {
  const card = {
    source: 'upnp',
    cardKey: s.stationuuid || '',
    name: s.name || '',
    art: s.favicon || '',
    url: s.url_resolved || s.url || '',
    mime: s.mime || '',
    durationSec: s.durationSec || 0,
  };
  if (s.artist) card.artist = s.artist;
  if (s.album) card.album = s.album;
  return card;
}

// slotFolderSlot reads the key number out of a folder card that was started
// from a preset key ("queue:slot:N" or "queue:slot:N:<tag>", the agent's
// slotFolderRecentKey). 0 for every other key.
export function slotFolderSlot(key) {
  const m = /^queue:slot:(\d+)(?::|$)/.exec(String(key || ''));
  const n = m ? parseInt(m[1], 10) : 0;
  return n > 0 ? n : 0;
}

// folderKeyFromPresets turns a favourite of a folder that was played from a
// key into the folder's own card key, "queue:<server>:<container>", from the
// key lists of the speakers (discussion #2332).
//
// Such a favourite names the key, not the folder, so only the speaker whose
// key holds the folder could replay it: starred from one speaker's key and
// played on another, it was refused. A key saved from the Library knows its
// folder (preset.folder), so the folder itself can be started anywhere. The
// key must still hold a folder of the favourite's name: the tag in the card
// key is a hash the app cannot check, and a key given something else since is
// not the playlist the user starred. '' when no key qualifies.
export function folderKeyFromPresets(key, name, presetLists) {
  const slot = slotFolderSlot(key);
  if (!slot) return '';
  const want = String(name || '').trim().toLowerCase();
  if (!want) return '';
  for (const list of presetLists || []) {
    for (const p of list || []) {
      if (!p || p.slot !== slot || p.type !== 'queue') continue;
      const f = p.folder || {};
      if (!f.server_udn || !f.container_id) continue;
      if (String(p.name || '').trim().toLowerCase() !== want) continue;
      return `queue:${f.server_udn}:${f.container_id}`;
    }
  }
  return '';
}

// isFolderKeyRefusal reports whether a replay was refused because the key
// the folder card names holds something else on that speaker (the agent's
// replaySlotFolderCard answer).
export function isFolderKeyRefusal(err) {
  const msg = String(err && err.message ? err.message : err || '');
  return msg.includes('no longer holds this folder');
}

// libraryFormat is the short format name of a library file: its extension
// when the address has one, else the MIME subtype. '' when neither says.
export function libraryFormat(s) {
  const url = String((s && (s.url_resolved || s.url)) || '');
  const path = url.split(/[?#]/)[0];
  const ext = /\.([a-z0-9]{2,5})$/i.exec(path);
  if (ext) return ext[1].toUpperCase();
  const mime = String((s && s.mime) || '').split(';')[0].trim();
  const sub = mime.includes('/') ? mime.split('/')[1] : '';
  return sub ? sub.replace(/^x-/, '').toUpperCase() : '';
}

// formatLength is a length in seconds as m:ss, or h:mm:ss from an hour on.
export function formatLength(sec) {
  const n = Math.round(Number(sec) || 0);
  if (n <= 0) return '';
  const h = Math.floor(n / 3600);
  const m = Math.floor((n % 3600) / 60);
  const s = String(n % 60).padStart(2, '0');
  return h ? `${h}:${String(m).padStart(2, '0')}:${s}` : `${m}:${s}`;
}
