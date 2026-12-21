import { describe, it, expect } from 'vitest';
import {
  normSong, savedIdsFor, isSongSaved, exportLine, exportText, exportCSV, spotifySearchURL, fillState, rowSong, savableCardSource,
  PLAYLIST_SITE, PLAYLIST_SITE_ALT,
} from './model.js';
import { splitStreamTitle } from '../titleswap.js';
import { remoteArtSVG } from './remoteart.js';

const songs = [
  { id: 'a', artist: 'ABBA', title: 'Waterloo', ts: 3 },
  { id: 'b', artist: 'Queen', title: 'Bohemian Rhapsody', ts: 2 },
  { id: 'c', artist: 'abba ', title: 'WATERLOO', ts: 1 },
  { id: 'd', artist: '', title: 'Untitled jingle', ts: 0 },
];

describe('saved songs model (#2686)', () => {
  it('folds case and spaces like the agent', () => {
    expect(normSong('  The   Beatles ')).toBe('the beatles');
  });

  it('finds every saved day of a song, so the 👍 toggle takes them all', () => {
    expect(savedIdsFor(songs, 'Abba', 'waterloo')).toEqual(['a', 'c']);
    expect(isSongSaved(songs, 'Queen', 'Bohemian Rhapsody')).toBe(true);
    expect(isSongSaved(songs, 'Queen', 'Radio Ga Ga')).toBe(false);
    expect(savedIdsFor(songs, 'x', '  ')).toEqual([]);
  });

  it('exports one "Artist - Title" a line, each song once, oldest first', () => {
    expect(exportLine({ artist: ' "ABBA" ', title: 'Water\nloo' })).toBe('ABBA - Water loo');
    expect(exportText(songs)).toBe('Untitled jingle\nabba - WATERLOO\nQueen - Bohemian Rhapsody');
  });

  it('exports CSV with the columns the playlist importers read', () => {
    const csv = exportCSV([{ artist: 'Crosby, Stills & Nash', title: 'Suite "Judy"', ts: 1 }]);
    expect(csv.split('\r\n')[0]).toBe('Track Name,Artist(s) Name');
    expect(csv.split('\r\n')[1]).toBe('"Suite ""Judy""","Crosby, Stills & Nash"');
  });

  it('searches Spotify with a plain search link', () => {
    expect(spotifySearchURL({ artist: 'AC/DC', title: 'T.N.T.' })).toBe('https://open.spotify.com/search/AC%2FDC%20T.N.T.');
    expect(PLAYLIST_SITE).toMatch(/^https:\/\/www\.tunemymusic\.com\//);
    expect(PLAYLIST_SITE_ALT).toMatch(/^https:\/\/www\.spotlistr\.com\//);
  });

  it('says when the list is nearly or completely full', () => {
    expect(fillState(899)).toBe('ok');
    expect(fillState(900)).toBe('nearly');
    expect(fillState(1000)).toBe('full');
  });

  it('turns a Recently played row into the song a save sends', () => {
    const radio = rowSong({ source: 'radio', name: 'NDR 1', cardKey: 'k' }, 'Dire Straits - Sultans of Swing', splitStreamTitle);
    expect(radio).toMatchObject({ artist: 'Dire Straits', title: 'Sultans of Swing', station: 'NDR 1', source: 'radio' });
    expect(radio.url).toBeUndefined();
    const lib = rowSong({ source: 'upnp', name: 'Waterloo', cardKey: 'upnp:x', url: 'http://nas/x.flac', mime: 'audio/flac', durationSec: 165, album: 'Waterloo', artist: 'ABBA' }, 'Waterloo', splitStreamTitle);
    expect(lib).toMatchObject({ source: 'library', url: 'http://nas/x.flac', artist: 'ABBA', album: 'Waterloo' });
    const folder = rowSong({ source: 'upnp', name: 'Album', cardKey: 'queue:s|c', url: 'http://nas/1.flac' }, 'ABBA - SOS', splitStreamTitle);
    expect(folder.url).toBeUndefined();
    expect(savableCardSource('spotify')).toBe(true);
    expect(savableCardSource('pandora')).toBe(true);
    expect(savableCardSource('')).toBe(false);
    const sp = rowSong({ source: 'spotify', name: 'Oldies', cardKey: 'spotify:playlist:x' }, 'ABBA - Waterloo', splitStreamTitle);
    expect(sp).toMatchObject({ artist: 'ABBA', title: 'Waterloo', station: 'Oldies', source: 'spotify' });
    expect(savableCardSource('upnp')).toBe(true);
  });

  it('draws an original remote with a named, highlighted thumbs up key', () => {
    const svg = remoteArtSVG('Remote control with the thumbs up key highlighted', 80);
    expect(svg).toContain('role="img"');
    expect(svg).toContain('aria-label="Remote control with the thumbs up key highlighted"');
    expect(svg).toContain('class="ss-remote-key"');
    expect(svg).toContain('class="ss-remote-ring"');
    expect(svg).not.toMatch(/bose/i);
  });
});
