import { describe, expect, it } from 'vitest';
import { nowCoverCandidates, serviceCovers, zoomBox } from './nowcover.js';

const pic = 'https://example.com/a.jpg';

describe('nowCoverCandidates', () => {
  it('takes the running song\'s cover before the key\'s picture, each once', () => {
    expect(nowCoverCandidates({ source: 'UPNP', playState: 'PLAY_STATE', cover: pic, icon: `https://example.com/k.png|${pic}` }))
      .toEqual([pic, 'https://example.com/k.png']);
  });
  it('shows none for an input or in standby', () => {
    for (const source of ['AUX', 'LOCAL', 'BLUETOOTH', 'STANDBY', '']) {
      expect(nowCoverCandidates({ source, playState: 'PLAY_STATE', icon: pic })).toEqual([]);
    }
  });
  it('skips what is not a web address', () => {
    expect(nowCoverCandidates({ source: 'SPOTIFY', playState: 'PLAY_STATE', icon: 'data:image/png;base64,AA' })).toEqual([]);
  });
});

// The shape a SoundTouch 10 reports while Pandora plays (#2796), with
// placeholder ids and hosts.
const pandora = ({ source = 'PANDORA', art = 'http://covers.example.com/images/song-1/1080W_1080H.jpg', status = 'IMAGE_PRESENT', station = 'https://content.example.com/images/station/_500W_500H.jpg' } = {}) =>
  `<?xml version="1.0" encoding="UTF-8" ?><nowPlaying deviceID="device-id-here" source="${source}" sourceAccount="user@example.com"><ContentItem source="${source}" location="111" sourceAccount="user@example.com" isPresetable="true"><itemName>Demo Radio</itemName><containerArt>${station}</containerArt></ContentItem><track>Morning Light</track><artist>The Demo Band</artist><album>Demo Album</album><stationName>Demo Radio</stationName><art artImageStatus="${status}">${art}</art><time total="195">0</time><playStatus>PLAY_STATE</playStatus></nowPlaying>`;

describe('serviceCovers', () => {
  const station = 'https://content.example.com/images/station/_500W_500H.jpg';
  const song = (n, scheme = 'https') => `${scheme}://covers.example.com/images/song-${n}/1080W_1080H.jpg`;
  it('asks for the song\'s cover over https first, then as named, then the station\'s picture', () => {
    expect(serviceCovers(pandora(), 'PANDORA')).toEqual([song(1), song(1, 'http'), station]);
    expect(serviceCovers(pandora({ art: song(2, 'http') }), 'PANDORA')[0]).toBe(song(2));
  });
  it('puts the station\'s picture first while the speaker has no cover', () => {
    expect(serviceCovers(pandora({ status: 'SHOW_DEFAULT_IMAGE', art: '' }), 'PANDORA')).toEqual([station]);
    expect(serviceCovers(pandora({ status: 'DOWNLOADING' }), 'PANDORA')).toEqual([station, song(1), song(1, 'http')]);
  });
  it('covers the other services and leaves radio, Spotify and the library alone', () => {
    for (const s of ['IHEART', 'SIRIUSXM_EVEREST', 'DEEZER', 'AMAZON']) expect(serviceCovers(pandora({ source: s }), s)[0]).toBe(song(1));
    for (const s of ['SPOTIFY', 'UPNP', 'LOCAL_INTERNET_RADIO', 'STORED_MUSIC', 'AUX', '']) expect(serviceCovers(pandora({ source: s }), s)).toEqual([]);
  });
  it('asks no https of an address at home, and undoes &amp;', () => {
    for (const art of ['http://192.0.2.60:8200/a.jpg', 'http://192.0.2.60/a.jpg', 'http://nas.local/a.jpg']) {
      expect(serviceCovers(pandora({ art, station: '' }), 'PANDORA')).toEqual([art]);
    }
    expect(serviceCovers(pandora({ art: 'https://c.example.com/a?x=1&amp;y=2', station: '' }), 'PANDORA')).toEqual(['https://c.example.com/a?x=1&y=2']);
  });
  it('stands for the icon in the bar, and the icon stays without one', () => {
    const service = serviceCovers(pandora(), 'PANDORA');
    expect(nowCoverCandidates({ source: 'PANDORA', playState: 'PLAY_STATE', icon: song(1, 'http'), service })).toEqual(service);
    expect(nowCoverCandidates({ source: 'PANDORA', playState: 'PLAY_STATE', icon: pic, service: [] })).toEqual([pic]);
  });
});

describe('zoomBox', () => {
  const win = { width: 1000, height: 700 };
  it('opens above the bar at the bottom, below one at the top', () => {
    expect(zoomBox({ left: 100, top: 640, bottom: 684 }, 640, win)).toEqual({ size: 320, left: 100, top: 312 });
    expect(zoomBox({ left: 100, top: 60, bottom: 104 }, 300, win)).toEqual({ size: 300, left: 100, top: 112 });
  });
  it('keeps a small logo readable and stays inside the window', () => {
    expect(zoomBox({ left: 950, top: 640, bottom: 684 }, 48, win)).toEqual({ size: 160, left: 832, top: 472 });
    expect(zoomBox({ left: 4, top: 200, bottom: 244 }, 640, { width: 300, height: 250 })).toEqual({ size: 234, left: 8, top: 8 });
  });
});
