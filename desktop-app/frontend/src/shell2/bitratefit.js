// shell2/bitratefit.js: everything on the player's second line is whole or not
// there at all, and the player makes room where it would not fit (#2513, #1587).
//
// The line under the title holds "playing", the key, the bitrate, the time with
// its bar and the link to the source, in one grid (shell2.css). Where the line
// runs short the words' columns shrink and each word ends in an ellipsis, and
// the bitrate, the longest of them, lost its unit first: "156 kbit/…" from the
// smallest window up to about 1160px on a Mac. A cut number tells nothing, and
// how wide the words are depends on the system's font, so no fixed breakpoint
// in the stylesheet can say when it fits. It is measured instead: shown, and
// hidden again (.is-cut) when it does not fit whole. The state word is measured
// the same way: "pla…" says no more than a cut number does, and other languages
// have longer words (#1587). The bitrate goes first, so the word stays where it
// fits without it. Then "playing" goes, which the glyph and the edge say too
// (.is-spare, nowplaying.js). For a word that is news ("stream starting", "Music
// server not responding") the key makes room. "Stream starting" lasts seconds
// (.is-brief): where it does not fit even so, it goes and the key stays.
//
// The key, the time and the link to the source never give way. Where they do
// not fit whole (a large text size in a small window, long words, a wide font),
// the link showed as "Music servi…" and the transport buttons lay on it (#1587).
// Then the line gets the player's whole width, above the buttons
// (.is-stacked on the player, shell2.css). It stays there until the window, the
// text size or the link changes, so pausing does not move the pause button.
// Nor does it move there on a press: whether the line fits is asked for the
// line as it is while the music plays, the widest it gets, also while it is
// paused or starting and has no time yet (.is-fitting, shell2.css). "Paused"
// and "stopped" give way like "playing", the title's glyph says them too. Asked
// of the line on screen, a pause at 1000px lifted it for good, and the
// group's mute stood where the pause button had been.
//
// The measure is in fractions of a pixel. scrollWidth and clientWidth are
// whole pixels, and a bitrate 0.3px short of its words ("320 kbit/s" needing
// 52.45px in a 52.16px column) read 52 against 52, so it stayed on screen,
// and the browser still drew the ellipsis, which takes the room of three
// letters: "320 kbi…" on a Mac at some window widths (#2513, v1.20.4). The
// words' own width is taken from the bitrate itself, laid out once at its
// natural width (.is-measuring), and set against the width its column gives
// it.
//
// No DOM is touched at import time, so the module stays import-safe in tests.

export const BITRATE_SEL = '.status-main > small.now-bitrate';
export const STATE_SEL = '.status-main > small.now-state';
export const KEY_SEL = '.status-main > small.now-key';
export const LINK_SEL = '.ui2-go-source-text';
export const SPARE_CLASS = 'is-spare';
export const BRIEF_CLASS = 'is-brief';
export const CUT_CLASS = 'is-cut';
export const MEASURE_CLASS = 'is-measuring';
export const STACKED_CLASS = 'is-stacked';
export const FITTING_CLASS = 'is-fitting';
// Under this many CSS pixels a title is a handful of letters.
export const MIN_ZONE_W = 180;

function width(el) {
  return typeof el.getBoundingClientRect === 'function' ? el.getBoundingClientRect().width : 0;
}

// isCut measures the words of one shown piece of the line and the room its
// column leaves them: cut when the words are wider by any fraction of a pixel.
function isCut(el) {
  el.classList.add(MEASURE_CLASS);
  const words = width(el);
  el.classList.remove(MEASURE_CLASS);
  // A layout unit is 1/64px: anything wider than the room by less than that
  // is the same width.
  return words > width(el) + 0.01;
}

// leavesZone reports whether the link's button reaches past the zone: a line
// whose columns are all at their smallest runs on under the transport buttons.
function leavesZone(zone, link) {
  const btn = link && typeof link.closest === 'function' ? link.closest('button') : null;
  if (!btn || btn.hidden) return false;
  const [b, z] = [btn.getBoundingClientRect(), zone.getBoundingClientRect()];
  return b.right > z.right + 0.5 || b.left < z.left - 0.5;
}

// fitPieces hides what gives way on the line until the rest fits whole, and
// reports whether it does.
function fitPieces(zone) {
  const [br, word, key, link] = [BITRATE_SEL, STATE_SEL, KEY_SEL, LINK_SEL].map((sel) => zone.querySelector(sel));
  const set = (el, cut) => { if (el) el.classList[cut ? 'add' : 'remove'](CUT_CLASS); };
  for (const el of [br, word, key]) set(el, false);
  const fits = () => ![br, word, key, link].some((el) => el && !el.classList.contains(CUT_CLASS) && isCut(el)) && !leavesZone(zone, link);
  if (fits()) return true;
  set(br, true);
  if (!word) return fits();
  if (word.classList.contains(SPARE_CLASS)) {
    if (fits()) return true;
    set(word, true);
    return fits();
  }
  if (fits()) return true;
  set(key, true);
  if (fits() || !word.classList.contains(BRIEF_CLASS)) return fits();
  set(word, true);
  set(key, false);
  return fits();
}

// fitsPlaying reports whether the line fits beside the buttons while the music
// plays. A word that is news stands in place of the time, not beside it.
function fitsPlaying(zone, player) {
  const word = zone.querySelector(STATE_SEL);
  const timed = !word || [SPARE_CLASS, BRIEF_CLASS].some((c) => word.classList.contains(c));
  if (timed) player.classList.add(FITTING_CLASS);
  const fits = fitPieces(zone);
  player.classList.remove(FITTING_CLASS);
  return fits;
}

// What the stacked layout was chosen for, per player.
const stackedFor = new WeakMap();

// fitLine fits the zone's line, and gives it the player's whole width when it
// does not fit beside the buttons. Every state is measured in the same task,
// so neither the measuring nor the cut one is ever painted.
export function fitLine(zone) {
  if (!zone || typeof zone.querySelector !== 'function') return;
  const player = typeof zone.closest === 'function' ? zone.closest('.ui2-player') : null;
  if (!player || zone.hidden) { fitPieces(zone); return; }
  const shell = player.parentElement;
  const link = zone.querySelector(LINK_SEL);
  const btn = link && typeof link.closest === 'function' ? link.closest('button') : null;
  const now = [player.clientWidth, shell ? shell.clientHeight : 0, link && !(btn && btn.hidden) ? link.textContent : '', player.classList.contains('is-grouped')].join('|');
  const stacked = player.classList.contains(STACKED_CLASS);
  if (stacked && stackedFor.get(player) === now) { fitPieces(zone); return; }
  if (stacked) player.classList.remove(STACKED_CLASS);
  // Grouped at a large text size, the slider beside the buttons may be too short
  // for its own name. (At the normal size the speaker list needs the height more,
  // and the slider is longer there instead, shell2.css.)
  const name = typeof player.querySelector === 'function' ? player.querySelector('.group-vol-label') : null;
  if (!fitsPlaying(zone, player) || zone.clientWidth < MIN_ZONE_W || (name && player.clientWidth < 1000 && isCut(name))) {
    stackedFor.set(player, now);
    player.classList.add(STACKED_CLASS);
  }
  fitPieces(zone);
}

// ownToggle reports whether a batch of mutations is only fitLine's own
// class change on its pieces, which must not start another fit.
export function ownToggle(records) {
  return records.length > 0 && records.every((r) => r.type === 'attributes'
    && r.target && r.target.classList && ['now-bitrate', 'now-state', 'now-key', 'ui2-go-source-text'].some((c) => r.target.classList.contains(c)));
}

// clockTick reports whether a batch of mutations is only the playing time
// counting on (1:05 to 1:06). Its digits are all equally wide (tabular-nums), so
// as many of them take as much room and nothing on the line can be cut anew. A
// fit lays the line out several times over, and the clock ticks every second for
// as long as anything plays.
export function clockTick(records) {
  return records.length > 0 && records.every((r) => {
    if (r.type !== 'childList' || !r.target || !r.target.classList || !r.target.classList.contains('track-time')) return false;
    const [was, is] = [r.removedNodes, r.addedNodes].map((n) => (n && n.length === 1 ? String(n[0].textContent || '') : ''));
    return was.length > 0 && was.length === is.length;
  });
}

// watchLineFit fits the line now, again whenever anything on its line
// changes (a new bitrate, the key, the play state, the time's bar coming or
// going, the link's words), still before that change is painted, and again in
// the next animation frame when the zone changes size (the window, the text
// size). The resize fit waits for the frame as tabfit.js does: the zone's own
// size never depends on what is hidden, but a layout change inside a
// ResizeObserver callback is what the browser reports as a loop.
export function watchLineFit(zone, win = globalThis) {
  if (!zone) return;
  fitLine(zone);
  if (typeof win.MutationObserver === 'function') {
    new win.MutationObserver((records) => { if (!ownToggle(records) && !clockTick(records)) fitLine(zone); })
      .observe(zone, { subtree: true, childList: true, characterData: true, attributes: true, attributeFilter: ['class', 'hidden'] });
  }
  if (typeof win.ResizeObserver !== 'function') return;
  let queued = false;
  const ro = new win.ResizeObserver(() => {
    if (queued) return;
    queued = true;
    win.requestAnimationFrame(() => { queued = false; fitLine(zone); });
  });
  ro.observe(zone);
  // Stacked, the zone keeps its width while the window gets higher.
  const shell = typeof zone.closest === 'function' ? zone.closest('.ui2-shell') : null;
  if (shell) ro.observe(shell);
}
