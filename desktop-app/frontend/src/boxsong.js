// boxsong.js: the song a music service of the speaker's own names in the
// speaker's now-playing answer (discussion #2374).
//
// On radio the speaker's <track> merely repeats the station, which is why a
// station's song comes from STR's stream proxy instead (#593). The speaker's
// own Pandora client is different: it fills <track>, <artist> and <album> for
// every song while <stationName> keeps the station ("Shuffle"), seen on a
// SoundTouch 10 on firmware 27.0.6 with the cloud gone. The app showed only
// "Shuffle" all the while. The speaker's own Spotify receiver already has its
// song read from the same answer (status.js nowBoxSpotify).
//
// Pure: plain strings in, plain data out, so vitest reads it without a DOM.

import { decodeXmlEntities } from './utils.js';

// The speaker's own services whose <track> is the song, not the station.
// Spotify is read on its own path (status.js), with the engine checks it needs.
// iHeartRadio is left out until a speaker shows what it reports there.
export const BOX_SONG_SOURCES = new Set(['PANDORA']);

const tag = (xml, name) => decodeXmlEntities((String(xml).match(new RegExp(`<${name}>([^<]*)</${name}>`)) || [])[1] || '').trim();

// boxSongFromStatus is { track, artist, album, shuffle } for a now-playing
// answer of one of BOX_SONG_SOURCES that names a song, or null: another
// source, no <track>, or a <track> that only repeats the station.
export function boxSongFromStatus(xml, source) {
  if (!xml || !BOX_SONG_SOURCES.has(String(source || '').toUpperCase())) return null;
  const track = tag(xml, 'track');
  if (!track) return null;
  const station = tag(xml, 'stationName') || tag(xml, 'itemName');
  if (station && station.toLowerCase() === track.toLowerCase()) return null;
  return { track, artist: tag(xml, 'artist'), album: tag(xml, 'album'), shuffle: isPandoraShuffle(xml) };
}

// isPandoraShuffle reports whether the answer is Pandora's Shuffle, the play
// mode across all of the listener's stations: it is listed among the
// stations, but it is no station of its own, so the line names no station for
// it (discussion #2374). Pandora gives Shuffle its own cover
// (".../shuffle_art_500W_500H.png"); the name "Shuffle" is the fallback for
// an answer without that cover.
export function isPandoraShuffle(xml) {
  if (!xml) return false;
  if (/shuffle_art/i.test(tag(xml, 'containerArt'))) return true;
  return tag(xml, 'itemName').toLowerCase() === 'shuffle';
}

// boxSongText is the song as the now-playing line prints it: "Artist - Title",
// the way a station's song and a Spotify song read there, and the album after
// it where the speaker names one, as the Bose app shows it (#2374).
export function boxSongText(song) {
  if (!song || !song.track) return '';
  const text = song.artist ? `${song.artist} - ${song.track}` : song.track;
  return song.album ? `${text} · ${song.album}` : text;
}
