// shell2/bitratefit.js: the bitrate on the player's second line is whole or
// not there at all (#2513).
//
// The line under the title holds "playing", the key, the bitrate, the time with
// its bar and the link to the source, in one grid (shell2.css). Where the line
// runs short the words' columns shrink and each word ends in an ellipsis, and
// the bitrate, the longest of them, lost its unit first: "156 kbit/…" from the
// smallest window up to about 1160px on a Mac. A cut number tells nothing, and
// how wide the words are depends on the system's font, so no fixed breakpoint
// in the stylesheet can say when it fits. It is measured instead: shown, and
// hidden again (.is-cut) when it does not fit whole. The state word and the
// key keep their ellipsis as before.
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
export const CUT_CLASS = 'is-cut';
export const MEASURE_CLASS = 'is-measuring';

function width(el) {
  return typeof el.getBoundingClientRect === 'function' ? el.getBoundingClientRect().width : 0;
}

// fitBitrate shows the bitrate in the zone, measures its words and the room
// its column leaves them, and hides it again when the words are wider by any
// fraction of a pixel. Every state is measured in the same task, so neither
// the measuring nor the cut one is ever painted. It reports whether the
// bitrate is hidden.
export function fitBitrate(zone) {
  const br = zone && typeof zone.querySelector === 'function' ? zone.querySelector(BITRATE_SEL) : null;
  if (!br || !br.classList) return false;
  br.classList.remove(CUT_CLASS);
  br.classList.add(MEASURE_CLASS);
  const words = width(br);
  br.classList.remove(MEASURE_CLASS);
  const room = width(br);
  // A layout unit is 1/64px: anything wider than the room by less than that
  // is the same width.
  const cut = words > room + 0.01;
  if (cut) br.classList.add(CUT_CLASS);
  return cut;
}

// ownToggle reports whether a batch of mutations is only fitBitrate's own
// class change on the bitrate, which must not start another fit.
export function ownToggle(records) {
  return records.length > 0 && records.every((r) => r.type === 'attributes'
    && r.target && r.target.classList && r.target.classList.contains('now-bitrate'));
}

// watchBitrateFit fits the bitrate now, again whenever anything on its line
// changes (a new bitrate, the key, the play state, the time's bar coming or
// going, the link's words), still before that change is painted, and again in
// the next animation frame when the zone changes size (the window, the text
// size). The resize fit waits for the frame as tabfit.js does: the zone's own
// size never depends on the bitrate, but a layout change inside a
// ResizeObserver callback is what the browser reports as a loop.
export function watchBitrateFit(zone, win = globalThis) {
  if (!zone) return;
  fitBitrate(zone);
  if (typeof win.MutationObserver === 'function') {
    new win.MutationObserver((records) => { if (!ownToggle(records)) fitBitrate(zone); })
      .observe(zone, { subtree: true, childList: true, characterData: true, attributes: true, attributeFilter: ['class', 'hidden'] });
  }
  if (typeof win.ResizeObserver !== 'function') return;
  let queued = false;
  new win.ResizeObserver(() => {
    if (queued) return;
    queued = true;
    win.requestAnimationFrame(() => { queued = false; fitBitrate(zone); });
  }).observe(zone);
}
