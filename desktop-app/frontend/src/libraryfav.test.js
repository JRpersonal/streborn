// A music-library album, playlist or track starred from Recently played was
// saved as a radio station: played back from Favourites it was filed under
// Radio with no cover, a folder played its first track only and a file could
// loop in the stream proxy (#1605). These pin that the favourite keeps its
// library identity and that the Favourites play button replays it the way its
// Recently-played card does.
import { describe, it, expect } from 'vitest';
import {
  folderKeyFromPresets, formatLength, isFolderKey, isFolderKeyRefusal, isLibraryFav, libraryFavFields,
  libraryFavCard, libraryFormat, slotFolderSlot,
} from './libraryfav.js';
import { srcOf } from './test/source.js';

// Discussion #2332: in the UI 2.0 preview a playlist starred from Recently
// played played its first track only, as Radio, and its details read "NOT
// reachable". The preview's Favorites row now plays it the library way; a
// favourite that names another speaker's key finds the folder that key holds.
describe('UI 2.0 favourites of a library folder (discussion #2332)', () => {
  const RUSH = { stationuuid: 'queue:slot:2:9c1e22aa', name: 'Rush favorites', source: 'upnp',
    url: 'http://192.0.2.92:9790/minimserver/*/Music/Rush/03*20Manhattan*20Project.m4a' };
  const keyList = (slot, name, folder) => [{ slot, type: 'queue', name, items: [{ url: 'x' }], folder }];

  it('reads the key number of a folder card started from a key', () => {
    expect(slotFolderSlot('queue:slot:2:9c1e22aa')).toBe(2);
    expect(slotFolderSlot('queue:slot:12')).toBe(12);
    expect(slotFolderSlot('queue:uuid:AAAA:64$0')).toBe(0);
    expect(slotFolderSlot('queue:slot:0:x')).toBe(0);
    expect(slotFolderSlot('')).toBe(0);
  });

  it('finds the folder a speaker key of the same name was saved from', () => {
    const lists = [
      keyList(7, 'Favourite Chopin', { server_udn: 'uuid:other', container_id: '1' }),
      keyList(2, 'Rush Favorites ', { server_udn: 'uuid:minim', container_id: '0$=Playlist$12' }),
    ];
    expect(folderKeyFromPresets(RUSH.stationuuid, RUSH.name, lists)).toBe('queue:uuid:minim:0$=Playlist$12');
  });

  it('does not guess: another name, another key, no folder or no name finds nothing', () => {
    const f = { server_udn: 'uuid:minim', container_id: '9' };
    expect(folderKeyFromPresets(RUSH.stationuuid, RUSH.name, [keyList(2, 'Something else', f)])).toBe('');
    expect(folderKeyFromPresets(RUSH.stationuuid, RUSH.name, [keyList(3, 'Rush favorites', f)])).toBe('');
    expect(folderKeyFromPresets(RUSH.stationuuid, RUSH.name, [keyList(2, 'Rush favorites', undefined)])).toBe('');
    expect(folderKeyFromPresets(RUSH.stationuuid, '', [keyList(2, '', f)])).toBe('');
    expect(folderKeyFromPresets('queue:uuid:minim:9', RUSH.name, [keyList(2, 'Rush favorites', f)])).toBe('');
  });

  it('recognises the refusal of a key that holds something else', () => {
    expect(isFolderKeyRefusal(new Error('the key no longer holds this folder'))).toBe(true);
    expect(isFolderKeyRefusal('not a registered music source')).toBe(false);
  });

  it('names the format and the length of a library file', () => {
    expect(libraryFormat(RUSH)).toBe('M4A');
    expect(libraryFormat({ url: 'http://nas/stream?id=4', mime: 'audio/x-flac' })).toBe('FLAC');
    expect(libraryFormat({ url: 'http://nas/stream' })).toBe('');
    expect(formatLength(272)).toBe('4:32');
    expect(formatLength(3725)).toBe('1:02:05');
    expect(formatLength(0)).toBe('');
  });

  it('plays a library favourite from the preview row the library way, not as a station', () => {
    const play = srcOf('playRow');
    expect(play).toContain('if (isLibraryFav(s)) { playLibraryFavRow(s, key, box, speaker); return; }');
    expect(play.indexOf('playLibraryFavRow')).toBeLessThan(play.indexOf('playStation('));
    const lib = srcOf('playLibraryFavRow');
    expect(lib).toContain('replayLibraryCard(quiet, box)');
    expect(lib).toContain('folderKeyFromPresets(card.cardKey, s.name, await speakerKeyLists(box))');
  });
});

const folderCard = {
  source: 'upnp', cardKey: 'queue:uuid:AAAA-BBBB:64$0', name: 'Jazz',
  art: 'http://192.0.2.10:9790/cover.jpg', url: 'http://192.0.2.10:9790/1.flac', mime: 'audio/flac', durationSec: 0,
};
const trackCard = {
  source: 'upnp', cardKey: 'http://192.0.2.10:9790/2.mp3', name: 'Song',
  art: 'http://192.0.2.10:9790/c.jpg', url: 'http://192.0.2.10:9790/2.mp3', mime: 'audio/mpeg', durationSec: 187.4,
};

describe('library favourites (#1605)', () => {
  it('marks a library card, and only a library card', () => {
    expect(libraryFavFields(trackCard)).toEqual({ source: 'upnp', mime: 'audio/mpeg', durationSec: 187 });
    expect(libraryFavFields(folderCard)).toEqual({ source: 'upnp', mime: 'audio/flac' });
    expect(libraryFavFields({ source: 'radio', cardKey: 'http://s/x', mime: '' })).toEqual({});
    expect(libraryFavFields(null)).toEqual({});
  });

  it('recognises a library favourite, and a folder starred before the mark', () => {
    expect(isLibraryFav({ stationuuid: trackCard.cardKey, source: 'upnp' })).toBe(true);
    expect(isLibraryFav({ stationuuid: 'queue:uuid:AAAA:64$0', name: 'Old album' })).toBe(true);
    expect(isLibraryFav({ stationuuid: 'folder:srv/64$0' })).toBe(true);
    // A radio station, and an old single-track favourite nothing marks.
    expect(isLibraryFav({ stationuuid: '9617a958-0601-11e8-ae97-52543be04c81', url: 'http://s/x' })).toBe(false);
    expect(isLibraryFav({ stationuuid: 'http://192.0.2.10:9790/2.mp3' })).toBe(false);
    expect(isFolderKey('http://example/queue:x')).toBe(false);
  });

  it('turns the favourite back into the card the replay plays', () => {
    const fav = { stationuuid: folderCard.cardKey, name: 'Jazz', url: folderCard.url, url_resolved: folderCard.url,
      favicon: folderCard.art, source: 'upnp', mime: 'audio/flac' };
    expect(libraryFavCard(fav)).toEqual({
      source: 'upnp', cardKey: folderCard.cardKey, name: 'Jazz', art: folderCard.art,
      url: folderCard.url, mime: 'audio/flac', durationSec: 0,
    });
  });

  it('keeps the mark through the favourite store', () => {
    const fm = srcOf('favMinimal');
    expect(fm).toContain("source: s.source === 'upnp'");
    expect(fm).toContain('mime: s.mime');
    expect(fm).toContain('durationSec:');
  });

  it('stars a Recently-played card with its library identity', () => {
    expect(srcOf('wireCard')).toContain('deps.toggleFav({ ...cardStation(c), ...libraryFavFields(c) })');
  });

  it('plays a library favourite through the library replay, not as a station', () => {
    const rs = srcOf('renderSearchResults');
    const lib = rs.indexOf('isLibraryFav(s)) {');
    const station = rs.indexOf('await playStation(s)');
    expect(lib).toBeGreaterThan(-1);
    expect(rs).toContain('replayLibraryCard(libraryFavCard(s), effectivePlayTarget())');
    expect(lib).toBeLessThan(station);
  });

  it('replays a folder as a whole queue before the single track', () => {
    const r = srcOf('replayLibraryCard');
    expect(r.indexOf('replayFolderCard(c, box)')).toBeGreaterThan(-1);
    expect(r.indexOf('replayFolderCard(c, box)')).toBeLessThan(r.indexOf('replayLibraryTrack(c, box, art)'));
  });
});

// #1839: a starred library track keeps its artist and album, so playing the
// favourite names them next to the running song like a Library play does.
describe('a library favourite keeps the artist and album of its track (#1839)', () => {
  const labelled = { ...trackCard, artist: 'Boston', album: 'Third Stage' };

  it('from the card it is starred from', () => {
    expect(libraryFavFields(labelled)).toEqual({
      source: 'upnp', mime: 'audio/mpeg', durationSec: 187, artist: 'Boston', album: 'Third Stage',
    });
    // A card without them (a folder, a row from before) adds no empty keys.
    expect(Object.keys(libraryFavFields({ ...trackCard, artist: '', album: '' }))).toEqual(['source', 'mime', 'durationSec']);
  });

  it('through the favourite store, for a library item only', () => {
    const fm = srcOf('favMinimal');
    expect(fm).toContain("artist: s.source === 'upnp' && s.artist ? s.artist : undefined,");
    expect(fm).toContain("album: s.source === 'upnp' && s.album ? s.album : undefined,");
  });

  it('back onto the card the replay plays', () => {
    const card = libraryFavCard({ stationuuid: trackCard.cardKey, name: 'Song', url: trackCard.url, source: 'upnp',
      mime: 'audio/mpeg', artist: 'Boston', album: 'Third Stage' });
    expect([card.artist, card.album]).toEqual(['Boston', 'Third Stage']);
    expect(srcOf('replayLibraryTrack')).toContain("dur, c.artist || '', c.album || '');");
  });
});
