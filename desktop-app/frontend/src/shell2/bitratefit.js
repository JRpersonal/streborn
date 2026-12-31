// shell2/bitratefit.js: the bitrate and the state word on the player's second
// line are whole or not there at all (#2513, #1587).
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
// (.is-spare, nowplaying.js). A word that is news ("stream starting", "Music
// server not responding") stays: the key makes room for it, and only a line too
// short even for the word alone still ends it in an ellipsis.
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
export const SPARE_CLASS = 'is-spare';
export const CUT_CLASS = 'is-cut';
export const MEASURE_CLASS = 'is-measuring';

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

// fitLine shows the bitrate and the state word in the zone and hides what does
// not fit whole: the bitrate as soon as either of them is cut, then, if the word
// is still cut without it, a spare word itself or the key beside any other. Every state is measured in the same task, so
// neither the measuring nor the cut one is ever painted.
export function fitLine(zone) {
  if (!zone || typeof zone.querySelector !== 'function') return;
  const [br, word, key] = [BITRATE_SEL, STATE_SEL, KEY_SEL].map((sel) => zone.querySelector(sel));
  for (const el of [br, word, key]) if (el) el.classList.remove(CUT_CLASS);
  if (br && [br, word].some((el) => el && isCut(el))) br.classList.add(CUT_CLASS);
  if (!word || !isCut(word)) return;
  const gives = word.classList.contains(SPARE_CLASS) ? word : key;
  if (gives) gives.classList.add(CUT_CLASS);
}

// ownToggle reports whether a batch of mutations is only fitLine's own
// class change on its pieces, which must not start another fit.
export function ownToggle(records) {
  return records.length > 0 && records.every((r) => r.type === 'attributes'
    && r.target && r.target.classList && ['now-bitrate', 'now-state', 'now-key'].some((c) => r.target.classList.contains(c)));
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
  new win.ResizeObserver(() => {
    if (queued) return;
    queued = true;
    win.requestAnimationFrame(() => { queued = false; fitLine(zone); });
  }).observe(zone);
}
