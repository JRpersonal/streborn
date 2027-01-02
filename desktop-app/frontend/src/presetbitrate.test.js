// A key holding a single music-library track showed "- kbit/s". Since v1.0.6
// such a track plays straight from the media server, so there is no measured
// rate and the placeholder only made the key look broken (#1065). A radio key
// whose rate is not known showed the same bare "- kbit/s" (discussion #1587):
// no rate, no line, on every key.
import { describe, it, expect } from 'vitest';
import { keyBitrate, presetBitrateLine, presetNameTitle } from './utils.js';
import { fileSource } from './test/source.js';

describe('presetBitrateLine', () => {
  it('leaves the line out for a library track with no rate', () => {
    expect(presetBitrateLine({ type: 'radio', source: 'Synology', stream_url: 'http://nas/1.flac' }, 0)).toBe('');
  });

  it('leaves the line out for a saved folder and the queue', () => {
    expect(presetBitrateLine({ type: 'radio', items: [{ url: 'http://nas/1.flac' }] }, 0)).toBe('');
    expect(presetBitrateLine({ type: 'queue' }, 0)).toBe('');
  });

  it('leaves the line out for a Spotify playlist or album key', () => {
    expect(presetBitrateLine({ type: 'spotify', uri: 'spotify:album:abc' }, 0)).toBe('');
    expect(presetBitrateLine({ type: 'spotify', uri: 'spotify:playlist:abc' }, 0)).toBe('');
  });

  it('still shows a rate a library key does carry', () => {
    expect(presetBitrateLine({ source: 'Synology' }, 320)).toBe('320 kbit/s');
  });

  it('leaves the line out on a radio key whose rate is not known (#1587)', () => {
    // A bare "- kbit/s" read as a unit with its number missing.
    for (const rate of [0, undefined, null, '', NaN, -1, 'abc']) {
      expect(presetBitrateLine({ type: 'radio', stream_url: 'http://s/x' }, rate)).toBe('');
    }
    expect(presetBitrateLine(null, 0)).toBe('');
  });

  it('shows a known rate of a radio key', () => {
    expect(presetBitrateLine({ type: 'radio', stream_url: 'http://s/x' }, 128)).toBe('128 kbit/s');
    expect(presetBitrateLine({ type: 'radio', stream_url: 'http://s/x' }, '96')).toBe('96 kbit/s');
  });

  it('never renders a stray kbit/s without a number', () => {
    for (const rate of [0, undefined, null, '', NaN, -5]) {
      expect(presetBitrateLine({ type: 'radio' }, rate)).not.toMatch(/kbit/);
    }
  });
});

// The key prints its name only since discussion #1587. Its details (bitrate,
// where it plays from, the Spotify account) and the station address (#2103)
// are named on the name's hover title, one per line.
describe('presetNameTitle', () => {
  it('names the details and then the address under the name', () => {
    expect(presetNameTitle('NPR Newscast', ['128 kbit/s'], 'https://edge.example.com/npr'))
      .toBe('NPR Newscast\n128 kbit/s\nhttps://edge.example.com/npr');
  });

  it('names the address when there are no details', () => {
    expect(presetNameTitle('NPR Newscast', [], 'https://edge.example.com/npr'))
      .toBe('NPR Newscast\nhttps://edge.example.com/npr');
  });

  it('is just the name when there is nothing else', () => {
    expect(presetNameTitle('My Playlist', [], '')).toBe('My Playlist');
    expect(presetNameTitle('My Playlist', undefined, '')).toBe('My Playlist');
  });

  it('is what the key tile puts on the name, in both layouts', () => {
    const tiles = fileSource('views/music/presettiles.js');
    expect(tiles).toContain('const nameTitle = presetNameTitle(p.name || keyIn(i, t), details, address);');
    expect(tiles).toContain('<div class="name clamp-2" title="$' + '{escapeAttr(nameTitle)}">');
  });
});

// The playing key used to show the live measurement of its stream instead of
// the rate saved on it: a Spotify key, which saves none, grew a "320 kbit/s"
// line once the measurement arrived and lost it when it reset, so the key and
// both rows of keys changed height in the middle of a stream (discussion
// #2513). The live rate is the player bar's; a key shows its saved one.
describe('keyBitrate', () => {
  it('is the rate saved on the key', () => {
    expect(keyBitrate({ type: 'radio', bitrate: 128 })).toBe(128);
    expect(keyBitrate({ type: 'radio', bitrate: '96' })).toBe(96);
  });

  it('is 0 for a key without one, a Spotify key among them', () => {
    for (const p of [{ type: 'spotify', uri: 'spotify:playlist:abc' }, { type: 'radio' }, { bitrate: -1 }, { bitrate: 'x' }, null, undefined]) {
      expect(keyBitrate(p)).toBe(0);
    }
  });

  it('is what the details of a key name, never the live measurement', () => {
    const details = fileSource('presetdetails.js');
    expect(details).toContain('presetBitrateLine(p, keyBitrate(p))');
    expect(details).not.toMatch(/presetBitrateLine\([^)]*nowBitrate/);
    expect(details).not.toContain('nowBitrate');
    expect(fileSource('views/music/presettiles.js')).toContain('presetDetails(p, state.spotifyAccountNames, t, { named: true })');
  });
});
