// nowcover.js: the picture beside what plays in the now-playing bar (Jens,
// 2026-12-26): the album cover of a Spotify or library song, a station's logo.

import { BrowserOpenURL } from './api.js';
import { appArtFromBoxArt, decodeXmlEntities } from './utils.js';

// An input has no picture of its own; what the speaker still reports there is
// the one of the music before it.
const NO_COVER = /^(AUX|LOCAL|PRODUCT|BLUETOOTH|STANDBY|INVALID_SOURCE)?$/;

// The speaker's own service clients: they name each song's cover in <art> and
// the station's picture in <containerArt>. Same list as the phone page's
// SERVICE_ART.
const SERVICE_ART = new Set(['PANDORA', 'IHEART', 'SIRIUSXM', 'SIRIUSXM_EVEREST', 'DEEZER', 'AMAZON']);

// serviceCovers are the pictures for a song of one of these services, best
// first: its cover, then the station's picture, which goes first while the
// speaker says it has no cover (artImageStatus). Pandora names its covers with
// http://, which macOS does not let the app load, so nothing was shown (#2796):
// a picture on the internet is asked for over https first, and as named after.
export function serviceCovers(xml, source) {
  if (!SERVICE_ART.has(String(source || '').toUpperCase())) return [];
  const pick = (re) => decodeXmlEntities((String(xml || '').match(re) || [])[1] || '').trim();
  const status = pick(/<art\b[^>]*\bartImageStatus="([^"]*)"/);
  const urls = [pick(/<art\b[^>]*>([^<]*)<\/art>/), pick(/<containerArt>([^<]*)<\/containerArt>/)];
  if (status && status !== 'IMAGE_PRESENT') urls.reverse();
  return [...new Set(urls.filter(Boolean).flatMap((u) => (httpOnInternet(u) ? [u.replace(/^http:/i, 'https:'), u] : [u])))];
}

// httpOnInternet: a plain http address by name on the usual port. A media
// server or speaker at home has no https to ask.
function httpOnInternet(url) {
  let u;
  try { u = new URL(url); } catch { return false; }
  return u.protocol === 'http:' && !u.port && /\.[a-z][a-z0-9-]*$/i.test(u.hostname)
    && !/\.(local|lan|home|internal|localdomain|home\.arpa|fritz\.box)$/i.test(u.hostname);
}

// nowCoverCandidates are the pictures to try, best first. cover is the running
// song's own (STR's Spotify, from the same answer as its title), icon what the
// speaker or the key says, service what serviceCovers found, which stands for
// the icon then.
export function nowCoverCandidates({ source, playState, icon, cover, service }) {
  if (NO_COVER.test(String(source || '').toUpperCase()) || playState === 'STANDBY') return [];
  const own = appArtFromBoxArt((service || []).join('|')) || appArtFromBoxArt(icon);
  const list = [cover, ...own.split('|')].map((u) => String(u || '').trim());
  return [...new Set(list.filter((u) => /^https?:\/\//i.test(u)))];
}

// linkNowCover makes the picture a link to url (a Spotify page), named by
// label, or an ordinary picture again when url is ''. Only a linked cover has
// the link cursor, a name and a stop on the keyboard's way.
export function linkNowCover(img, url, label) {
  if (!img) return;
  wireLink();
  const sig = url ? `${url} ${label}` : '';
  if ((img.dataset.linkSig || '') === sig) return;
  img.dataset.linkSig = sig;
  img.dataset.url = url || '';
  img.classList.toggle('is-link', !!url);
  img.alt = url ? label : '';
  if (url) {
    img.title = label;
    img.setAttribute('role', 'link');
    img.tabIndex = 0;
  } else {
    for (const a of ['title', 'role', 'tabindex']) img.removeAttribute(a);
  }
}

let linkWired = false;

// wireLink opens what the pressed cover or the pressed name in the line beside
// it stands for (data-url). On the document, like the enlargement: the line is
// drawn anew with every song.
function wireLink() {
  if (linkWired) return;
  linkWired = true;
  const open = (e) => {
    const el = e.target?.closest?.('#nowCover.is-link, .now-link');
    if (!el) return;
    e.preventDefault();
    try { BrowserOpenURL(el.dataset.url); } catch { /* no browser to open it in */ }
  };
  document.addEventListener('click', open);
  // A link of its own (<a>) turns Enter into a click by itself.
  document.addEventListener('keydown', (e) => { if (e.key === 'Enter' && e.target?.id === 'nowCover') open(e); });
}

// paintNowCover shows the first candidate that loads and hides the picture
// when none does. The same candidates again change nothing, so a status poll
// never makes it flicker, and a picture stays until the next one has loaded.
export function paintNowCover(img, list) {
  if (!img) return;
  wireZoom();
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
      if (zoom && !zoom.hidden) showZoom(img);
    };
    probe.onerror = () => next(i + 1);
    probe.src = list[i];
  };
  next(0);
}

// zoomBox is where the enlarged picture goes: above the small one, or under it
// where the bar sits at the top, and always whole inside the window. A small
// logo is shown at 160 px, a cover at up to 320.
export function zoomBox(rect, natural, win) {
  const size = Math.round(Math.min(Math.max(natural || 0, 160), 320, win.width - 16, win.height - 16));
  const above = rect.top - 8 - size;
  const top = above >= 8 ? above : rect.bottom + 8;
  const fit = (v, room) => Math.round(Math.max(8, Math.min(v, room - size - 8)));
  return { size, left: fit(rect.left, win.width), top: fit(top, win.height) };
}

let zoom = null;

function showZoom(img) {
  if (!img.getAttribute('src')) return;
  const box = zoomBox(img.getBoundingClientRect(), Math.max(img.naturalWidth, img.naturalHeight), { width: window.innerWidth, height: window.innerHeight });
  zoom.src = img.src;
  zoom.style.width = zoom.style.height = `${box.size}px`;
  zoom.style.left = `${box.left}px`;
  zoom.style.top = `${box.top}px`;
  zoom.hidden = false;
}

// wireZoom shows the picture larger while the pointer rests on it. It listens
// on the document, so a bar that is drawn anew needs no wiring and a picture
// that goes away under the pointer takes the large one with it. The large one
// hangs on <html>, outside the body the text size zooms.
function wireZoom() {
  if (zoom) return;
  zoom = document.createElement('img');
  zoom.id = 'nowCoverZoom';
  zoom.className = 'now-cover-zoom';
  zoom.alt = '';
  zoom.hidden = true;
  document.documentElement.appendChild(zoom);
  const hide = () => { zoom.hidden = true; };
  document.addEventListener('mouseover', (e) => {
    if (e.target?.id === 'nowCover') showZoom(e.target);
    else hide();
  });
  document.documentElement.addEventListener('mouseleave', hide);
  window.addEventListener('blur', hide);
  window.addEventListener('resize', hide);
}
