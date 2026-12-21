// savedsongs/model.js: the pure part of the saved songs (#2686), without the
// DOM or the bindings, so it can be tested on its own.
//
// The speaker agent keeps the list; a song's identity there is its artist,
// its title and the day it was saved. Here a row of Recently played or the
// song in the player counts as saved when ANY saved entry has the same artist
// and title, folded the way the agent folds them (case, runs of space), so
// the thumbs up button shows it as saved whichever day that was.

// normSong folds a text the way the agent's savedsongs.Norm does.
export function normSong(s) {
  return String(s || '').toLowerCase().split(/\s+/).filter(Boolean).join(' ');
}

// songMatchKey is what "the same song" means for the thumbs up buttons.
export function songMatchKey(artist, title) {
  return normSong(artist) + '\u0000' + normSong(title);
}

// savedIdsFor answers the ids of every saved entry of that song (any day),
// newest first; empty when it is not saved.
export function savedIdsFor(songs, artist, title) {
  const key = songMatchKey(artist, title);
  if (!normSong(title)) return [];
  return (songs || []).filter((s) => s && songMatchKey(s.artist, s.title) === key).map((s) => s.id);
}

// isSongSaved reports whether that song is in the list.
export function isSongSaved(songs, artist, title) {
  return savedIdsFor(songs, artist, title).length > 0;
}

// cleanExportText makes one field fit a playlist import: no line breaks, no
// tabs, single spaces, and no quotes around the WHOLE text (some stations
// send "Artist" in quotes); quotes inside a title stay.
export function cleanExportText(s) {
  let v = String(s || '').replace(/[\r\n\t]+/g, ' ').replace(/\s+/g, ' ').trim();
  const m = v.match(/^["'“„](.*)["'”“]$/);
  if (m && !/["“”„]/.test(m[1])) v = m[1].trim();
  return v;
}

// exportLine is one song as the playlist sites read it best: "Artist - Title"
// (just the title when there is no artist). No station, no time, no numbering.
export function exportLine(song) {
  const artist = cleanExportText(song && song.artist);
  const title = cleanExportText(song && song.title);
  if (!title) return '';
  return artist ? `${artist} - ${title}` : title;
}

// exportText is the list for the clipboard or a .txt file, one song a line,
// each song once even when it was saved on several days, oldest first so the
// playlist runs in the order the songs were found.
export function exportText(songs) {
  const seen = new Set();
  const lines = [];
  for (const s of [...(songs || [])].sort((a, b) => (a.ts || 0) - (b.ts || 0))) {
    const line = exportLine(s);
    const key = songMatchKey(s.artist, s.title);
    if (!line || seen.has(key)) continue;
    seen.add(key);
    lines.push(line);
  }
  return lines.join('\n');
}

// csvField quotes a CSV field when it has to.
function csvField(s) {
  const v = cleanExportText(s);
  return /[",\n]/.test(v) ? `"${v.replace(/"/g, '""')}"` : v;
}

// exportCSV is the list as CSV with the column names Spotlistr's file import
// and similar tools recognise.
export function exportCSV(songs) {
  const seen = new Set();
  const rows = ['Track Name,Artist(s) Name'];
  for (const s of [...(songs || [])].sort((a, b) => (a.ts || 0) - (b.ts || 0))) {
    const key = songMatchKey(s.artist, s.title);
    if (!cleanExportText(s.title) || seen.has(key)) continue;
    seen.add(key);
    rows.push(csvField(s.title) + ',' + csvField(s.artist));
  }
  return rows.join('\r\n') + '\r\n';
}

// spotifySearchURL opens Spotify's own search for the song: no API, no login
// from STR, just the link a person would type.
export function spotifySearchURL(song) {
  const q = [cleanExportText(song && song.artist), cleanExportText(song && song.title)].filter(Boolean).join(' ');
  return 'https://open.spotify.com/search/' + encodeURIComponent(q);
}

// The two playlist sites the playlist buttons open, each button named after its
// site: paste the copied list there and sign in with Spotify. TuneMyMusic first
// (Jens, 2026-12-21), Spotlistr second. STR never talks to Spotify's interface
// for this (Spotify's developer rules since February 2026).
export const PLAYLIST_SITE = 'https://www.tunemymusic.com/transfer/freetext-to-spotify';
export const PLAYLIST_SITE_NAME = 'TuneMyMusic';
export const PLAYLIST_SITE_ALT = 'https://www.spotlistr.com/search/textbox';
export const PLAYLIST_SITE_ALT_NAME = 'Spotlistr';

// fillState says how full the list is: "ok", "nearly" (from warnAt) or "full".
export function fillState(count, warnAt = 900, max = 1000) {
  if (count >= max) return 'full';
  if (count >= warnAt) return 'nearly';
  return 'ok';
}

// rowSong turns a Recently played track row into the song a save sends:
// artist and title split like the row shows them, the station or folder, and
// for a single library track what lets it play again.
export function rowSong(card, trackRaw, split) {
  const { artist, track } = split(trackRaw);
  const library = card && card.source === 'upnp';
  const out = {
    artist: artist || '',
    title: (track || '').trim(),
    raw: String(trackRaw || ''),
    station: (card && card.name) || '',
    cardKey: (card && card.cardKey) || '',
    // radio, library, or the service the row played on (spotify, pandora).
    source: library ? 'library' : ((card && card.source) || 'radio'),
  };
  if (library && card.url && !String(card.cardKey || '').startsWith('queue:')) {
    out.url = card.url;
    out.mime = card.mime || '';
    out.durationSec = card.durationSec || 0;
    out.album = card.album || '';
    if (!out.artist && card.artist) out.artist = card.artist;
  }
  return out;
}

// savableCardSource reports whether a Recently played card's rows can be saved:
// every card with songs, radio, the music library, Spotify and Pandora alike
// (Jens, 2026-12-21: every song with a thumbs up).
export function savableCardSource(source) {
  return !!source;
}
