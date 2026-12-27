import { describe, expect, it } from 'vitest';
import { spotifyContextURL, spotifyCoverLink, spotifyWebURL } from './spotifylinks.js';

const A = 'spotify:album:1DFixLWuPkv3KT3TnV35m3';
const B = 'spotify:album:6dVIqQ8qmQ5GBnJ9shOYGE';
const P = 'spotify:playlist:37i9dQZF1DXcBWIGoYBM5M';
const T = 'spotify:track:11dFghVXANMlKmJXsNCbNl';

describe('spotifyWebURL', () => {
  it('links the six kinds that have a page', () => {
    for (const kind of ['album', 'playlist', 'track', 'artist', 'show', 'episode']) {
      expect(spotifyWebURL(`spotify:${kind}:abc123`)).toBe(`https://open.spotify.com/${kind}/abc123`);
    }
  });
  it('links nothing else', () => {
    for (const uri of [
      '', null, undefined, 'spotify:', 'spotify:album:', 'spotify:station:playlist:abc', 'spotify:user:someone:playlist:abc',
      'spotify:user:someone:collection', 'spotify:collection', 'spotify:playlist:37i9dQZF1F5p3rmiWPIYgZ',
      'spotify:album:abc/../x', 'spotify:album:abc?x=1', 'spotify:album:abc:def', 'spotify:local:abc',
      'https://open.spotify.com/album/abc', `spotify:album:${'a'.repeat(33)}`, 'javascript:alert(1)',
    ]) expect(spotifyWebURL(uri), String(uri)).toBe('');
  });
});

describe('spotifyContextURL', () => {
  it('links the playlist, album, artist or podcast that plays', () => {
    expect(spotifyContextURL(P, A)).toContain('/playlist/');
    expect(spotifyContextURL(A, A)).toContain('/album/');
    expect(spotifyContextURL(A, '')).toContain('/album/');
    expect(spotifyContextURL('spotify:artist:abc', A)).toContain('/artist/');
    expect(spotifyContextURL('spotify:show:abc', 'spotify:show:abc')).toContain('/show/');
  });
  it('gives no link for a single song or an album left over from before', () => {
    expect(spotifyContextURL(T, A)).toBe('');
    expect(spotifyContextURL(A, B)).toBe('');
  });
});

describe('spotifyCoverLink', () => {
  it('opens the album the speaker names, whatever the context', () => {
    expect(spotifyCoverLink({ albumUri: A, context: P, trackUri: T })).toEqual({ url: spotifyWebURL(A), labelKey: 'status.openAlbum' });
    expect(spotifyCoverLink({ albumUri: A, context: B, trackUri: T }).url).toBe(spotifyWebURL(A));
  });
  it('falls back to an album context, then the song, for an older speaker', () => {
    expect(spotifyCoverLink({ context: B, trackUri: T }).url).toBe(spotifyWebURL(B));
    expect(spotifyCoverLink({ context: P, trackUri: T })).toEqual({ url: spotifyWebURL(T), labelKey: 'status.openSong' });
  });
  it('calls a podcast a podcast', () => {
    expect(spotifyCoverLink({ albumUri: 'spotify:show:abc', trackUri: 'spotify:episode:def' }).labelKey).toBe('status.openPodcast');
    expect(spotifyCoverLink({ trackUri: 'spotify:episode:def' }).labelKey).toBe('status.openPodcast');
  });
  it('is null when nothing is known', () => {
    expect(spotifyCoverLink()).toBeNull();
    expect(spotifyCoverLink({ context: P })).toBeNull();
    expect(spotifyCoverLink({ albumUri: 'spotify:station:album:x', trackUri: 'x' })).toBeNull();
  });
});
