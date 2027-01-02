// Discussion #2374: a Pandora "Shuffle" key on a SoundTouch 10 showed only
// "Shuffle" in both layouts, while the speaker's own Pandora client names the
// song, the artist and the album in its now-playing answer (and the phone
// remote showed them).
import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { BOX_SONG_SOURCES, boxSongFromStatus, boxSongParts, isPandoraShuffle } from './boxsong.js';
import { beginLibraryNowPlaying, decodeXmlEntities } from './utils.js';
import { srcOf } from './test/source.js';

// shorty310's capture from the bundle on #2374, ids replaced.
const PANDORA = '<?xml version="1.0" encoding="UTF-8" ?>'
  + '<nowPlaying deviceID="device-id-here" source="PANDORA" sourceAccount="account-id-here">'
  + '<ContentItem source="PANDORA" location="station-id-here" sourceAccount="account-id-here" isPresetable="true">'
  + '<itemName>Shuffle</itemName><containerArt>https://www.pandora.com/img/shuffle_art_500W_500H.png</containerArt></ContentItem>'
  + '<track>I Have A Savior (Live)</track><artist>CeCe Winans</artist><album>Believe For It (Deluxe Edition)</album>'
  + '<stationName>Shuffle</stationName><time total="558">214</time><rating>NONE</rating>'
  + '<skipEnabled /><rateEnabled /><playStatus>PLAY_STATE</playStatus></nowPlaying>';

// A station the speaker plays itself: <track> repeats the station (#593).
const RADIO = '<nowPlaying source="LOCAL_INTERNET_RADIO"><ContentItem source="LOCAL_INTERNET_RADIO" location="http://192.0.2.10:8888/stream/3">'
  + '<itemName>1LIVE</itemName></ContentItem><track>1LIVE</track><artist></artist><stationName>1LIVE</stationName>'
  + '<playStatus>PLAY_STATE</playStatus></nowPlaying>';

describe('boxSongFromStatus', () => {
  it('reads the song the speaker\'s own Pandora client names', () => {
    expect(boxSongFromStatus(PANDORA, 'PANDORA')).toEqual({
      track: 'I Have A Savior (Live)', artist: 'CeCe Winans', album: 'Believe For It (Deluxe Edition)', shuffle: true,
    });
    expect(boxSongFromStatus(PANDORA, 'pandora')).not.toBe(null);
  });

  it('decodes the entities the speaker writes', () => {
    const xml = PANDORA.replace('<artist>CeCe Winans</artist>', '<artist>Simon &amp; Garfunkel</artist>');
    expect(boxSongFromStatus(xml, 'PANDORA').artist).toBe('Simon & Garfunkel');
  });

  it('reads nothing for radio, whose <track> is the station', () => {
    expect(boxSongFromStatus(RADIO, 'LOCAL_INTERNET_RADIO')).toBe(null);
    expect(boxSongFromStatus(RADIO.replace(/LOCAL_INTERNET_RADIO/g, 'TUNEIN'), 'TUNEIN')).toBe(null);
  });

  it('reads nothing for a Pandora <track> that repeats the station, or none', () => {
    expect(boxSongFromStatus(PANDORA.replace('<track>I Have A Savior (Live)</track>', '<track>Shuffle</track>'), 'PANDORA')).toBe(null);
    expect(boxSongFromStatus(PANDORA.replace('<track>I Have A Savior (Live)</track>', '<track></track>'), 'PANDORA')).toBe(null);
    expect(boxSongFromStatus(PANDORA.replace('<track>I Have A Savior (Live)</track>', ''), 'PANDORA')).toBe(null);
  });

  it('leaves Spotify and every other source to their own paths', () => {
    expect([...BOX_SONG_SOURCES]).toEqual(['PANDORA']);
    for (const src of ['SPOTIFY', 'UPNP', 'IHEART', 'AUX', 'BLUETOOTH', '']) {
      expect(boxSongFromStatus(PANDORA, src), src).toBe(null);
    }
    expect(boxSongFromStatus('', 'PANDORA')).toBe(null);
    expect(boxSongFromStatus(null, 'PANDORA')).toBe(null);
  });
});

// A Pandora station of the listener's own, not Shuffle.
const STATION = PANDORA
  .replace('<itemName>Shuffle</itemName>', '<itemName>Lang Lang Radio</itemName>')
  .replace('https://www.pandora.com/img/shuffle_art_500W_500H.png', 'https://content-images.p-cdn.com/images/art-here_500W_500H.jpg')
  .replace('<stationName>Shuffle</stationName>', '<stationName>Lang Lang Radio</stationName>');

describe('isPandoraShuffle', () => {
  it('knows Shuffle by its own cover, or by its name without one', () => {
    expect(isPandoraShuffle(PANDORA)).toBe(true);
    const noArt = PANDORA.replace(/<containerArt>[^<]*<\/containerArt>/, '');
    expect(isPandoraShuffle(noArt)).toBe(true);
    const renamed = PANDORA.replace('<itemName>Shuffle</itemName>', '<itemName>Mix</itemName>');
    expect(isPandoraShuffle(renamed)).toBe(true);
  });

  it('takes a real station for a station', () => {
    expect(isPandoraShuffle(STATION)).toBe(false);
    expect(boxSongFromStatus(STATION, 'PANDORA').shuffle).toBe(false);
    expect(isPandoraShuffle('')).toBe(false);
    expect(isPandoraShuffle(null)).toBe(false);
  });
});

describe('boxSongParts', () => {
  it('puts the track first, artist and album together, then the station (#3067)', () => {
    expect(boxSongParts(boxSongFromStatus(STATION, 'PANDORA'), 'Lang Lang Radio')).toEqual({
      track: 'I Have A Savior (Live)', by: 'CeCe Winans · Believe For It (Deluxe Edition)', station: 'Lang Lang Radio',
    });
  });

  it('names no station for Shuffle, which is a play mode (#2374)', () => {
    expect(boxSongParts(boxSongFromStatus(PANDORA, 'PANDORA'), 'Shuffle').station).toBe('');
  });

  it('leaves out what the speaker does not name', () => {
    expect(boxSongParts({ track: 'Untitled', artist: '', album: 'B-Sides' }, '')).toEqual({ track: 'Untitled', by: 'B-Sides', station: '' });
    expect(boxSongParts({ track: 'Untitled', artist: 'A', album: '' })).toEqual({ track: 'Untitled', by: 'A', station: '' });
    expect(boxSongParts(null, 'A Station')).toBe(null);
    expect(boxSongParts({ track: '' }, 'A Station')).toBe(null);
  });
});

// The phone page cannot import this module; its copy must say the same.
describe("the phone page's pandoraSong", () => {
  const page = readFileSync(new URL('../../../internal/webui/assets/index.html', import.meta.url), 'utf8').replace(/\r\n/g, '\n');
  const at = page.indexOf('function pandoraSong(');
  const pandoraSong = new Function('decodeEntities', `${page.slice(at, page.indexOf('\n}\n', at) + 2)}; return pandoraSong;`)(decodeXmlEntities);

  it('reads every answer as the app does', () => {
    const noCover = PANDORA.replace(/<containerArt>[^<]*<\/containerArt>/, '');
    for (const [xml, station] of [
      [PANDORA, 'Shuffle'], [noCover, 'Shuffle'], [STATION, 'Lang Lang Radio'],
      [STATION.replace('CeCe Winans', 'Simon &amp; Garfunkel'), 'Lang Lang Radio'],
      [STATION.replace(/<album>.*<\/album>/, ''), 'Lang Lang Radio'],
      [STATION.replace(/<track>.*<\/track>/, ''), 'Lang Lang Radio'],
      [STATION.replace(/<track>.*<\/track>/, '<track>lang lang radio</track>'), 'Lang Lang Radio'],
    ]) expect(pandoraSong(xml, station), xml).toEqual(boxSongParts(boxSongFromStatus(xml, 'PANDORA'), station));
    expect(pandoraSong(PANDORA, 'Shuffle').track).toBe('I Have A Savior (Live)');
  });
});

describe('the now-playing line', () => {
  it('is fed from every status poll, in both layouts', () => {
    expect(srcOf('refreshStatus')).toContain('state.nowBoxSong = boxSongFromStatus(xml, src);');
  });

  it('names the station and the song, not during the app\'s own unconfirmed play', () => {
    const bar = srcOf('renderNowPlayingBar');
    expect(bar).toContain('} else if (state.nowBoxSong && !optimistic) {');
    const branch = bar.slice(bar.indexOf('state.nowBoxSong && !optimistic'), bar.indexOf('proxiedRadioPlaying(loc) && state.nowTitle'));
    expect(branch).toContain('boxSongParts(state.nowBoxSong, name)');
    expect(branch).toContain("t('status.viaService'");
  });

  it('starts the track clock over on a new song of the same station', () => {
    expect(srcOf('refreshStatus')).toContain("'|' + state.nowBoxSong.track");
  });

  it('forgets the song on a speaker switch and on a library play', () => {
    expect(srcOf('resetNowPlaying')).toContain('state.nowBoxSong = null;');
    const st = { nowBoxSong: { track: 'x' } };
    beginLibraryNowPlaying(st, { url: 'http://192.0.2.10:8200/MediaItems/1.flac', name: 'A' }, 1000);
    expect(st.nowBoxSong).toBe(null);
  });
});
