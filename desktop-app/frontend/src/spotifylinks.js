// spotifylinks.js: the pages on open.spotify.com that the app links to.
//
// A link opens a page in the browser (or the Spotify app that claims it), so
// it is only built from a URI the app is sure about: one of the six kinds of
// thing that have a page, with a plain id behind it. A station wrapper
// (spotify:station:playlist:…), somebody's collection
// (spotify:user:…:collection) and Liked Songs, which every account plays under
// the same URI, open nothing useful and get no link.

import { accountBoundSpotifyContext } from './spotifynowplaying.js';

const LINKABLE = /^spotify:(album|playlist|track|artist|show|episode):([A-Za-z0-9]{1,32})$/;

function parse(uri) {
  const u = String(uri || '').trim();
  const m = LINKABLE.exec(u);
  return m && !accountBoundSpotifyContext(u) ? { kind: m[1], id: m[2] } : null;
}

// spotifyWebURL is the page of a spotify: URI, '' when it has none.
export function spotifyWebURL(uri) {
  const p = parse(uri);
  return p ? `https://open.spotify.com/${p.kind}/${p.id}` : '';
}

// spotifyContextURL is the page of the playlist, album, artist or podcast that
// plays. The engine never clears its context, so after a single song was
// started it can still name what played before: an album context that is not
// the running song's own album is such a leftover and gets no link. A leftover
// playlist cannot be told apart.
export function spotifyContextURL(context, albumURI = '') {
  const p = parse(context);
  if (!p || p.kind === 'track' || p.kind === 'episode') return '';
  if (p.kind === 'album' && parse(albumURI) && String(albumURI).trim() !== String(context).trim()) return '';
  return spotifyWebURL(context);
}

const COVER_LABEL = {
  album: 'status.openAlbum', show: 'status.openPodcast', episode: 'status.openPodcast', track: 'status.openSong',
};

// spotifyCoverLink is where a press on the running song's cover leads: its
// album (a podcast's show), as the speaker names it; without that, which is an
// older speaker or engine, the context when it is an album, else the song's
// own page. {url, labelKey}, or null when none of them is known.
export function spotifyCoverLink({ albumUri, context, trackUri } = {}) {
  const album = parse(albumUri);
  const ctx = parse(context);
  const pick = album ? albumUri : (ctx && ctx.kind === 'album' ? context : trackUri);
  const p = parse(pick);
  return p && COVER_LABEL[p.kind] ? { url: spotifyWebURL(pick), labelKey: COVER_LABEL[p.kind] } : null;
}
