// nowcover.js: the picture beside what plays in the now-playing bar (Jens,
// 2026-12-26): the album cover of a Spotify or library song, a station's logo.

import { appArtFromBoxArt } from './utils.js';

// An input has no picture of its own; what the speaker still reports there is
// the one of the music before it.
const NO_COVER = /^(AUX|LOCAL|PRODUCT|BLUETOOTH|STANDBY|INVALID_SOURCE)?$/;

// nowCoverCandidates are the pictures to try, best first. cover is the running
// song's own (STR's Spotify, from the same answer as its title), icon what the
// speaker or the key says.
export function nowCoverCandidates({ source, playState, icon, cover }) {
  if (NO_COVER.test(String(source || '').toUpperCase()) || playState === 'STANDBY') return [];
  const list = [cover, ...appArtFromBoxArt(icon).split('|')].map((u) => String(u || '').trim());
  return [...new Set(list.filter((u) => /^https?:\/\//i.test(u)))];
}

// paintNowCover shows the first candidate that loads and hides the picture
// when none does. The same candidates again change nothing, so a status poll
// never makes it flicker, and a picture stays until the next one has loaded.
export function paintNowCover(img, list) {
  if (!img) return;
  const sig = list.join('|');
  if (img.dataset.sig === sig) return;
  img.dataset.sig = sig;
  const next = (i) => {
    if (img.dataset.sig !== sig) return;
    if (i >= list.length) {
      img.classList.add('hidden');
      img.removeAttribute('src');
      return;
    }
    const probe = new Image();
    probe.onload = () => {
      if (img.dataset.sig !== sig) return;
      // A 1x1 answer is a tracking pixel or an empty placeholder.
      if (probe.naturalWidth === 1) { next(i + 1); return; }
      img.src = list[i];
      img.classList.remove('hidden');
    };
    probe.onerror = () => next(i + 1);
    probe.src = list[i];
  };
  next(0);
}
