// views/music/ui2stations.js: the station rows of the UI 2.0 preview's Radio
// (#1286, docs/UI-2.0.md), as strings.
//
// A row in the preview carries what you choose a station by (logo, name,
// genre) and its actions, each named with the station and the speaker: play,
// favorite, put on a key, details. The technical data the current list prints
// on every row (country, bitrate, votes, codec, the stream address) moves into
// the details panel the row opens. A station the directory could not reach, or
// one that did not play, says so in its own row.
//
// Pure: strings and plain data, no DOM and no state, so vitest reads it as is.
// ui2radio.js renders and wires it.

import { t } from '../../i18n/index.js';
import { translateCountry, translateTags } from '../../localization.js';
import { logoImgTag } from '../../logos.js';
import { escapeAttr, escapeHtml, formatNumber } from '../../utils.js';
import { keyButtonHTML } from '../../shell2/keybtn.js';
import { isPandoraFav } from '../../pandorafav.js';
import { formatLength, isFolderKey, isLibraryFav, libraryFormat } from '../../libraryfav.js';
import { stationCheckDot } from '../../searchflow.js';
import { INFO_ICON, PLAY_ICON } from '../../glyphs.js';

// stationKey is a station's identity across renders: the directory's uuid, or
// name and address for a station without one (the same identity the
// favourites store uses), so a row's status and open details survive a
// repaint of the list.
export function stationKey(s) {
  if (!s) return '';
  return s.stationuuid || `${s.name || ''}|${s.url || ''}`;
}

// genreLine is the short genre text of a row: the first two translated tags.
// A pasted stream address has none and says what it is instead. withKind is
// set on the Favorites tab, where radio stations, library items and Pandora
// stations stand side by side: there a radio station names its kind too,
// "Radio" before its genres, the way a library item says "Library" and a
// Pandora station "Pandora" (discussion #2478: a station without genres
// had an empty second line, the only entry that did not say what it was).
export function genreLine(s, { withKind = false } = {}) {
  if (!s) return '';
  if (s.synthetic) return t('search.playUrlCard');
  if (isPandoraFav(s)) return 'Pandora';
  // A music-library favourite says where it comes from, in the words of its
  // Recently-played card (discussion #2332).
  if (isLibraryFav(s)) return t('recent.srcLibrary');
  const genres = translateTags(s.tags || '').slice(0, 2).join(', ');
  if (!withKind) return genres;
  const kind = t('recent.srcRadio');
  return genres ? `${kind} · ${genres}` : kind;
}

// stationBroken reports whether the directory's last check could not reach
// the station. A pasted address was never checked and is not broken, nor is a
// Pandora station, which the speaker's own client plays (#1663). It asks the
// same question as the current layout's reachability dot (stationCheckDot):
// only a station the directory actually checked can have failed that check.
// Before, every favourite without a check result read "Not reachable" in the
// UI 2.0 Favorites list, library items and stations starred from Recently
// played included (discussion #1905).
export function stationBroken(s) {
  return !!s && !isPandoraFav(s) && !isLibraryFav(s) && stationCheckDot(s) === 'bad';
}

// libraryDetails is stationDetails for a music-library favourite (discussion
// #2332). The directory never checked it, so the station rows read "Unknown"
// format, "Unknown" bitrate and "NOT reachable at the last check" next to a
// playlist that plays fine. It says what the favourite is and what it plays
// instead: a folder or playlist all its tracks, a track itself.
function libraryDetails(s) {
  const rows = [[t('ui2.radio.libSource'), t('recent.srcLibrary')]];
  const folder = isFolderKey(s.stationuuid);
  rows.push([t('ui2.radio.libPlays'), t(folder ? 'ui2.radio.libPlaysFolder' : 'ui2.radio.libPlaysTrack')]);
  if (!folder) {
    if (s.artist) rows.push([t('library.fieldArtist'), String(s.artist)]);
    if (s.album) rows.push([t('library.fieldAlbum'), String(s.album)]);
    const fmt = libraryFormat(s);
    if (fmt) rows.push([t('ui2.radio.codec'), fmt]);
    const len = formatLength(s.durationSec);
    if (len) rows.push([t('ui2.radio.libLength'), len]);
  }
  return {
    rows,
    stream: String(s.url_resolved || s.url || ''),
    streamLabel: t(folder ? 'ui2.radio.libFirstTrack' : 'ui2.radio.libFile'),
    website: '',
  };
}

// stationDetails lists what the details panel shows, as [label, value] pairs
// in display order; a value the directory does not have reads "Unknown" for
// the format and the bitrate (people ask about those two) and is left out
// otherwise. The stream address and the website are returned apart, since
// they render as code and as a link.
export function stationDetails(s) {
  if (!s) return { rows: [], stream: '', website: '' };
  if (isLibraryFav(s)) return libraryDetails(s);
  const rows = [];
  const unknown = t('ui2.radio.unknown');
  if (!s.synthetic) {
    const country = translateCountry(s.country) || (s.countrycode || '');
    if (country) rows.push([t('ui2.radio.country'), country]);
    if (s.language) rows.push([t('ui2.radio.language'), String(s.language)]);
    const tags = translateTags(s.tags || '');
    if (tags.length) rows.push([t('ui2.radio.genres'), tags.join(', ')]);
  }
  const codec = String(s.codec || '').trim();
  const hls = s.hls === 1 || s.hls === '1';
  rows.push([t('ui2.radio.codec'), (codec && codec.toUpperCase() !== 'UNKNOWN' ? codec : unknown) + (hls ? ' (HLS)' : '')]);
  rows.push([t('ui2.radio.bitrate'), s.bitrate ? `${s.bitrate} kbit/s` : unknown]);
  if (!s.synthetic) {
    if (s.votes) rows.push([t('ui2.radio.votes'), formatNumber(s.votes)]);
    if (s.clicktrend) rows.push([t('ui2.radio.trend'), s.clicktrend > 0 ? `+${s.clicktrend}` : String(s.clicktrend)]);
    rows.push([t('ui2.radio.lastCheck'), s.lastcheckok ? t('search.checkOk') : t('search.checkBad')]);
  }
  const website = typeof s.homepage === 'string' && /^https?:\/\//i.test(s.homepage) ? s.homepage : '';
  return { rows, stream: String(s.url_resolved || s.url || ''), website };
}

// The row's own line under the name: an action in progress, its outcome, or
// an error. kind is busy, ok, warn or error; the words say it, the colour only
// repeats them.
export function rowStatusHTML(status) {
  const kind = status && status.kind ? status.kind : '';
  const text = status && status.text ? status.text : '';
  return `<span class="ui2-st-status${kind ? ` is-${kind}` : ''}" role="status">${escapeHtml(text)}</span>`;
}

// stationRowHTML is one row. ctx: speaker (the name every action carries),
// fav (starred), open (details shown), status ({ kind, text } or null), move
// (truthy on the Favorites tab: the row gets the handle that moves it, #1519,
// discussion #2278), selected (the favourite the arrow keys move: marked as
// the current one with aria-current, and drawn so).
export function stationRowHTML(s, i, ctx = {}) {
  const name = (s && s.name) || t('search.unnamed');
  const speaker = ctx.speaker || '';
  const did = `ui2StDetails${i}`;
  const nid = `ui2StName${i}`;
  const genre = genreLine(s, { withKind: !!ctx.move });
  const broken = stationBroken(s)
    ? `<span class="ui2-st-broken">${escapeHtml(t('ui2.radio.checkBad'))}</span>`
    : '';
  const fav = !!ctx.fav;
  const favLabel = t(fav ? 'ui2.radio.favRemove' : 'ui2.radio.favAdd', { name });
  const d = stationDetails(s);
  const rows = d.rows.map(([k, v]) => `<dt>${escapeHtml(k)}</dt><dd>${escapeHtml(v)}</dd>`).join('');
  const stream = d.stream
    ? `<dt>${escapeHtml(d.streamLabel || t('ui2.radio.stream'))}</dt><dd><code class="ui2-st-url">${escapeHtml(d.stream)}</code></dd>`
    : '';
  const site = d.website
    ? `<dt>${escapeHtml(t('footer.website'))}</dt><dd><a href="#" class="ui2-st-site" data-act="site" data-i="${i}">${escapeHtml(d.website)}</a></dd>`
    : '';
  const logo = logoImgTag(s || {}, 'fav').replace('<img ', '<img alt="" ');
  const selected = !!(ctx.move && ctx.selected);
  return `<li class="ui2-st${broken ? ' is-broken' : ''}${ctx.open ? ' is-open' : ''}${selected ? ' is-selected' : ''}" data-i="${i}" data-key="${escapeAttr(stationKey(s))}"${selected ? ' aria-current="true"' : ''}>`
    + '<div class="ui2-st-main">'
    + (ctx.move ? gripHTML(i, name) : '')
    + `<div class="result-logo ui2-st-logo">${logo}</div>`
    + '<div class="ui2-st-text">'
    // One line with an ellipsis (ui2radio.css, discussion #2478); the title
    // shows the whole name on hover.
    + `<span class="ui2-st-name" id="${nid}" title="${escapeAttr(name)}">${escapeHtml(name)}</span>`
    + (genre ? `<span class="ui2-st-genre">${escapeHtml(genre)}</span>` : '')
    + broken
    + rowStatusHTML(ctx.status)
    + '</div>'
    + '<div class="ui2-st-actions">'
    + `<button type="button" class="u-btn u-btn--icon ui2-st-btn" data-act="play" data-i="${i}" aria-label="${escapeAttr(t('ui2.radio.play', { name, speaker }))}" title="${escapeAttr(t('ui2.radio.play', { name, speaker }))}"><span aria-hidden="true">${PLAY_ICON}</span></button>`
    + `<button type="button" class="u-btn u-btn--icon ui2-st-btn ui2-st-fav${fav ? ' is-fav' : ''}" data-act="fav" data-i="${i}" aria-pressed="${fav ? 'true' : 'false'}" aria-label="${escapeAttr(favLabel)}" title="${escapeAttr(favLabel)}"><span aria-hidden="true">${fav ? '&#9733;' : '&#9734;'}</span></button>`
    + keyButtonHTML({ cls: 'ui2-st-key', attrs: `data-act="key" data-i="${i}"`, name, speaker })
    // A Pandora station has no stream data to show (#1663); an empty slot
    // keeps its other buttons in line with the rows above and below.
    + (isPandoraFav(s) ? '<span class="ui2-st-btn-gap" aria-hidden="true"></span>' : `<button type="button" class="u-btn u-btn--icon ui2-st-btn ui2-st-more" data-act="details" data-i="${i}" aria-expanded="${ctx.open ? 'true' : 'false'}" aria-controls="${did}" aria-label="${escapeAttr(t('ui2.radio.detailsLabel', { name }))}" title="${escapeAttr(t('ui2.radio.details'))}"><span aria-hidden="true">${INFO_ICON}</span></button>`)
    + '</div>'
    + '</div>'
    + `<div class="ui2-st-details" id="${did}" role="region" aria-labelledby="${nid}"${ctx.open ? '' : ' hidden'}>`
    + `<dl>${rows}${stream}${site}</dl>`
    + '</div>'
    + '</li>';
}

// The six dots of a drag handle.
const GRIP_ICON = '<svg viewBox="0 0 12 20" width="12" height="20" aria-hidden="true" focusable="false" fill="currentColor">'
  + '<circle cx="3" cy="4" r="1.6"/><circle cx="9" cy="4" r="1.6"/>'
  + '<circle cx="3" cy="10" r="1.6"/><circle cx="9" cy="10" r="1.6"/>'
  + '<circle cx="3" cy="16" r="1.6"/><circle cx="9" cy="16" r="1.6"/></svg>';

// gripHTML is a favourite's drag handle, left of its logo (discussion #2278,
// in place of the up and down buttons of #1519): dragged with the mouse or a
// finger it moves the row, and focused, the up and down arrow keys move it one
// place, Home and End to the top and the bottom (ui2radio.js). A click on the
// row's body selects the row and puts the keyboard on this handle, so the
// arrows work from there as well. Its tooltip says both ways; its name says
// which station it moves.
function gripHTML(i, name) {
  const label = t('ui2.radio.reorderName', { name });
  const hint = t('ui2.radio.reorderHint');
  return `<button type="button" class="ui2-st-grip" data-act="grip" data-i="${i}" aria-label="${escapeAttr(label)}"`
    + ` title="${escapeAttr(hint)}" aria-keyshortcuts="ArrowUp ArrowDown Home End">${GRIP_ICON}</button>`;
}

// reorderStep is how far an arrow key on a handle moves its row: -1 for up,
// +1 for down, 0 for any other key.
export function reorderStep(key) {
  if (key === 'ArrowUp') return -1;
  if (key === 'ArrowDown') return 1;
  return 0;
}

// reorderTarget is where a key pressed on the handle of the row at index i,
// in a list of n rows, moves that row: one place up or down for the arrow
// keys, the top or the bottom for Home and End. -1 when the key moves
// nothing: any other key, or a row already where the key would take it (Up on
// the first, Down on the last).
export function reorderTarget(key, i, n) {
  if (!Number.isInteger(i) || !Number.isInteger(n) || i < 0 || i >= n) return -1;
  let to = -1;
  const step = reorderStep(key);
  if (step) to = i + step;
  else if (key === 'Home') to = 0;
  else if (key === 'End') to = n - 1;
  return to >= 0 && to < n && to !== i ? to : -1;
}

// isReorderKey reports whether a key on a handle is one of the moving keys,
// so the page does not scroll on it even where the row cannot go further.
export function isReorderKey(key) {
  return !!reorderStep(key) || key === 'Home' || key === 'End';
}

// reorderKeyAction is what a key pressed on a favourite's handle does (e: the
// key and its modifiers; dragging: a row is carried; selected: a row is
// selected): 'move' for a moving key without a modifier, 'drop' for Escape
// during a drag (the row goes back), 'deselect' for Escape on a selected row,
// '' for every other key. Every action but '' takes the key from the page, so
// a moving key never also scrolls the page under the row (discussion #2278:
// in the macOS app the arrows moved the row AND scrolled the whole pane),
// also where the row cannot go further. A key with a modifier keeps its own
// meaning (Shift+Arrow, Cmd+Up).
export function reorderKeyAction(e, dragging, selected) {
  if (!e) return '';
  if (e.key === 'Escape') {
    if (dragging) return 'drop';
    return selected ? 'deselect' : '';
  }
  if (!isReorderKey(e.key) || e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return '';
  return 'move';
}

// revealScroll is how far a scroll box has to scroll so a row stands whole in
// its visible band (row and view: their top and bottom on screen; margin: room
// kept at each edge of the view), and not one pixel more (discussion #2278: a
// favourite moved by the keys stays where the eye is, and the list scrolls
// only when it would leave the view). 0 when it already stands there;
// negative scrolls up, positive down. A row taller than the band shows its
// top.
export function revealScroll(row, view, margin = 0) {
  if (!row || !view) return 0;
  const m = Math.max(0, Number(margin) || 0);
  const top = view.top + m;
  const bottom = view.bottom - m;
  if (![row.top, row.bottom, top, bottom].every(Number.isFinite) || bottom <= top) return 0;
  if (row.top < top) return row.top - top;
  if (row.bottom > bottom) return Math.min(row.bottom - bottom, row.top - top);
  return 0;
}

// gapShift is how far the row at index i slides while the row at index from
// is carried towards index to (discussion #2278): the rows between the two
// places close up the carried row's old place by its height h, which opens a
// gap of that height exactly where it will land. Every other row stays.
export function gapShift(i, from, to, h) {
  if (i === from || !(h > 0)) return 0;
  if (from < to && i > from && i <= to) return -h;
  if (to < from && i >= to && i < from) return h;
  return 0;
}

// dropIndex is where a dragged row lands: the index it takes in the list when
// the pointer is at y, given the vertical middle of every row (mids, in list
// order) and the row that is dragged (from). The dragged row's own middle is
// ignored: it moves with the pointer.
export function dropIndex(mids, y, from) {
  let n = 0;
  (mids || []).forEach((m, i) => {
    if (i !== from && typeof m === 'number' && m < y) n++;
  });
  return n;
}

// clampShift is how far the carried row may move (shift, from its own place)
// so that it stays between lo and hi, both against the list's top: its top no
// higher than lo, its bottom no lower than hi (discussion #2476: the row went
// far past the first and the last entry and over the search row). rowTop and
// rowH are the row's own top and height there. A band too narrow for the row
// clamps nothing. The phone page's favClampShift does the same.
export function clampShift(shift, rowTop, rowH, lo, hi) {
  const min = lo - rowTop;
  const max = hi - rowH - rowTop;
  if (!(max >= min)) return shift;
  return Math.min(max, Math.max(min, shift));
}

// zoomFactor is how many pixels on screen one CSS pixel of a row's own takes,
// given the zoom of the row and of every element above it (zooms, as
// getComputedStyle reads them; anything else counts as 1). The Large and
// Extra large text sizes zoom the body (style.css), which scales the
// positions on screen (the rows, the pointer) and every pixel of a translateY
// set on the row alike. A shift worked out on screen and set as is moved the
// row 15 or 30 percent further, past the list's end (discussion #2476): it is
// divided by this first. Taken from the zoom itself, not from the row's
// height on screen over its offsetHeight: that one is rounded to whole
// pixels, and over a long list the error carried the row a few pixels out.
export function zoomFactor(zooms) {
  let z = 1;
  for (const v of zooms || []) {
    const n = parseFloat(v);
    if (n > 0 && Number.isFinite(n)) z *= n;
  }
  return z;
}

// edgeSpeed is how many pixels a frame the list scrolls while a row is
// carried at y near an edge of the visible band (top, bottom): up (negative)
// within 64px of the top or above it, down within 64px of the bottom or below
// it, faster the closer to (or the further past) the edge, at most 18. 0
// elsewhere. The phone page's favEdgeSpeed does the same.
export function edgeSpeed(y, top, bottom) {
  const max = 18;
  let zone = 64;
  if (!(bottom - top > 2 * zone)) zone = Math.max(16, (bottom - top) / 4);
  if (y < top + zone) return -Math.ceil(max * Math.min(1, (top + zone - y) / zone));
  if (y > bottom - zone) return Math.ceil(max * Math.min(1, (y - (bottom - zone)) / zone));
  return 0;
}

// dragScrollSpeed is how far the list scrolls this frame for a row carried at
// y: edgeSpeed near or beyond an edge of the visible band (view), but nothing
// once the list's first row (listTop, scrolling up) or last row (listBottom,
// scrolling down) is in full view, all on screen. The page above or below the
// list is no place for the row (the phone page's favScrollSpeed).
export function dragScrollSpeed(y, view, listTop, listBottom) {
  const speed = edgeSpeed(y, view.top, view.bottom);
  if (speed < 0 && listTop >= view.top) return 0;
  if (speed > 0 && listBottom <= view.bottom) return 0;
  return speed;
}

// tabFor maps the search box's mode to the preview's tab: Favorites shows the
// stored favourites, every other mode (top list, search, Pandora) is Discover.
export function tabFor(mode) {
  return mode === 'favorites' ? 'favorites' : 'discover';
}

// discoverFiltersApply reports whether the Discover filters (only
// Bose-compatible streams, a minimum bitrate) narrow the list. The preview's
// Favorites tab hides those controls, so there they must not hide a starred
// station either: a filter the user cannot see is one they cannot undo. The
// current layout keeps the filters visible above favourites and applies them.
export function discoverFiltersApply(ui2, mode) {
  return !(ui2 && tabFor(mode) === 'favorites');
}

// keyHoldsStation reports whether a preset list read back from the speaker
// shows the station on the slot: "done" only when the speaker says so.
export function keyHoldsStation(presets, slot, station, url) {
  if (!Array.isArray(presets) || !station) return false;
  const p = presets.find((x) => x && x.slot === slot);
  if (!p) return false;
  return (!!url && p.stream_url === url) || (!!station.name && p.name === station.name);
}
