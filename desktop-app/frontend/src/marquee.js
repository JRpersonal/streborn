// marquee.js: the now-playing line scrolls a too-long title three times, then
// stops.
//
// The line used to scroll forever. That cost 20-23 % of a CPU core for as long
// as a long title played (1.4-1.8 % with the line standing still), because the
// animation moves `left` and the page is laid out on every frame. `transform`
// would be cheaper but leaves the moving text blurry on Windows (it is
// rasterised once on a GPU layer, without ClearType), so the animation stays
// on `left` there and simply ends instead (a Mac: see below).
//
// After MARQUEE_LOOPS loops the line is "parked": it stands at its start and
// cuts the rest with "…"; the full title stays in the line's tooltip. Only a
// NEW title scrolls again. The status poll redraws the line whenever anything
// on it changes (play state, bitrate, the key tag), which replaces the
// element; the same title then carries on where it was instead of starting
// its three loops over, and a parked title stays parked.
//
// Each loop holds still for two seconds, moves at a steady 30 px/s until the
// end of the title shows, holds again and jumps back (marqueeTiming). The move
// goes in whole pixels, one every 1/30 s (#2227): a smooth run re-laid the line
// out on every frame, a whole-pixel one only when it moves on, which took the
// CPU while scrolling from about 31 % to 21 % (27 % to 21 % in UI 2.0) and
// keeps the text as crisp as before.
//
// On a Mac the line moves with `transform` instead (#2227). macOS draws text
// without ClearType-style subpixel colour (greyscale since Mojave), so a
// transform costs it no sharpness, and the compositor moves the line without
// laying the page out at all: about 13-14 % of a core while scrolling against
// 21 % for the whole-pixel `left` steps (headless Edge). That run is smooth,
// not stepped. Windows and Linux keep `left`, where a transform loses
// ClearType and the moving text goes soft. main.js marks a Mac with
// PLATFORM_MAC_CLASS on <html>.
//
// A sharp screen (2 or more device pixels per CSS pixel, Windows at 200 % and
// up) takes the transform as well, on every system. Losing ClearType does not
// show at that pixel size, and the `left` run costs the most just there: on a
// 4K notebook at 300 % a long title kept one CPU core busy for its three loops.
// Measured at 3 device pixels per CSS pixel (headless Edge, renderer / GPU
// process): 26 % / 16 % of a core with `left`, 5 % / 7 % with the transform.
//
// The loops are counted by the browser (animation-iteration-count in
// style.css), the end is its animationend. While the window is in the
// background the animation is removed (windowfront.js); back in front it
// starts again, and animationstart keeps the bookkeeping here in step with
// that. With "reduce motion" the global rule in style.css shrinks the
// animation to nothing, so the line parks at once.
//
// The line only scrolls while the speaker plays (#2227): a scrolling title
// was the main CPU cost left, and a paused player kept scrolling it. Paused,
// stopped, in standby or still buffering, the line is parked at once. A title
// that had already begun its loops stays parked when the music comes back; a
// title that first showed up while nothing played still owes its loops and
// gets them as soon as the speaker plays.

// MARQUEE_LOOPS is how often a title scrolls before it parks. style.css carries
// the same number as the animation's iteration count.
export const MARQUEE_LOOPS = 3;
export const MARQUEE_ANIMATION = 'track-marquee';

// marqueeMayRun says whether the line may scroll for a play state and an
// upper-cased source: only while the speaker plays. An empty state on a live
// source (Bluetooth, AirPlay, an input that reports no playStatus and reads
// "active") counts as playing; paused, stopped, buffering, standby and any
// other state do not.
export function marqueeMayRun(ps, srcU) {
  if (ps === 'PLAY_STATE') return true;
  if (ps) return false;
  return !!srcU && srcU !== 'STANDBY' && srcU !== 'INVALID_SOURCE';
}

// marqueePlan decides what a freshly drawn line does, from what this line
// showed before (prev: { text, startedAt, parked, waiting } or undefined), the
// title now on it, the time now, the length of one loop (both in ms) and
// whether the speaker plays (marqueeMayRun):
//   { action: 'start' }                  a new title, or one that waited: three fresh loops;
//   { action: 'resume', delayMs: -n }    the same title, mid-loop: carry on n ms in;
//   { action: 'park' }                   the same title, its loops are done or cut short;
//   { action: 'wait' }                   not playing and the title has not scrolled yet:
//                                        parked for now, its loops come when it plays.
export function marqueePlan(prev, text, now, loopMs, playing = true) {
  const known = !!prev && prev.text === text;
  if (!playing) return (!known || prev.waiting) ? { action: 'wait' } : { action: 'park' };
  if (!known || prev.waiting) return { action: 'start' };
  if (prev.parked) return { action: 'park' };
  const elapsed = Math.max(0, now - prev.startedAt);
  if (elapsed >= MARQUEE_LOOPS * loopMs) return { action: 'park' };
  return { action: 'resume', delayMs: -elapsed };
}

// The pace of the scroll: the same for every title, so a long one does not
// race. It used to be a fixed share of a loop that grew with the title only
// up to a point, which a reporter found too fast next to Spotify's desktop app
// (discussion #1587).
export const MARQUEE_PX_PER_S = 30;
// The line stands still this long at the start of each loop, so the start of
// the title can be read before it moves, and this long at the end before it
// jumps back.
export const MARQUEE_HOLD_START_S = 2;
export const MARQUEE_HOLD_END_S = 1.5;

// marqueeTiming is one loop for a line that overflows by `overflow` px: its
// length in seconds, the whole pixels the line moves (steps, the overflow
// rounded) and where in the loop the move starts and ends (from, to, in %).
// The holds are seconds, not a share of the loop, so these differ per title.
export function marqueeTiming(overflow) {
  const steps = Math.max(1, Math.round(overflow));
  const run = steps / MARQUEE_PX_PER_S;
  const loopSec = MARQUEE_HOLD_START_S + run + MARQUEE_HOLD_END_S;
  const pct = (s) => Math.round((s / loopSec) * 1e6) / 1e4;
  return {
    loopSec: Math.round(loopSec * 1000) / 1000,
    steps,
    from: pct(MARQUEE_HOLD_START_S),
    to: pct(MARQUEE_HOLD_START_S + run),
  };
}

// marqueeKeyframes is the loop as @keyframes: still at the start until
// `from`, then `steps` whole-pixel steps to the end of the title at `to`,
// still again until the loop wraps. The moving segment carries its own
// steps() timing and the holds theirs, so neither needs linear() (which some
// webviews lack) and every engine gets the holds. It animates `left`, not
// `transform` (see the top of this file), except with `transform` set (a
// Mac): then the same holds and the same pace, but a smooth translateX run
// (the animation's own linear timing) on the compositor. No keyframe sets
// will-change, and once the animation is gone (parked, background, reduced
// motion) nothing is left translated: the line stands at its start.
// Right to left (rtl) the rest of the title lies to the left of the line, so
// it moves to the right; to the left it moved out of sight.
export function marqueeKeyframes({ steps, from, to }, { transform = false, rtl = false } = {}) {
  const end = `${rtl ? '' : '-'}${steps}px`;
  if (transform) {
    return [
      `@keyframes ${MARQUEE_ANIMATION} {`,
      '  0% { transform: translateX(0); }',
      `  ${from}% { transform: translateX(0); }`,
      `  ${to}% { transform: translateX(${end}); }`,
      `  100% { transform: translateX(${end}); }`,
      '}',
    ].join('\n');
  }
  return [
    `@keyframes ${MARQUEE_ANIMATION} {`,
    '  0% { left: 0; animation-timing-function: linear; }',
    `  ${from}% { left: 0; animation-timing-function: steps(${steps}); }`,
    `  ${to}% { left: ${end}; animation-timing-function: linear; }`,
    `  100% { left: ${end}; }`,
    '}',
  ].join('\n');
}

// The keyframes depend on the title's length, and a keyframe's offset cannot
// come from a custom property, so they live in a <style> of their own at the
// end of <head>. Being later than style.css, it wins over the plain run
// defined there under the same name (which only shows if this never ran).
// There is one marquee in the app (the now-playing bar), so one rule does.
const KEYFRAMES_ID = 'track-marquee-keyframes';

// PLATFORM_MAC_CLASS on <html> says the app runs on macOS (main.js sets it
// from views/setup/shared.js isMacOS); the marquee then moves with transform.
export const PLATFORM_MAC_CLASS = 'platform-mac';

// SHARP_SCREEN_DPR is how many device pixels a CSS pixel needs for the moving
// text to look the same without ClearType.
export const SHARP_SCREEN_DPR = 2;

// marqueeUsesTransform says whether this window moves the line with
// transform (a Mac, or a sharp screen) rather than left. Asked at every start,
// so a window moved to another screen follows with its next title.
export function marqueeUsesTransform(
  doc = typeof document !== 'undefined' ? document : undefined,
  dpr = globalThis.devicePixelRatio,
) {
  if (dpr >= SHARP_SCREEN_DPR) return true;
  return !!(doc && doc.documentElement && doc.documentElement.classList
    && doc.documentElement.classList.contains(PLATFORM_MAC_CLASS));
}

function installKeyframes(css) {
  if (typeof document === 'undefined' || !document.head) return;
  let el = document.getElementById(KEYFRAMES_ID);
  if (el && el.textContent === css) return;
  if (!el) {
    el = document.createElement('style');
    el.id = KEYFRAMES_ID;
    document.head.appendChild(el);
  }
  el.textContent = css;
}

// What each line (by selector) showed last.
const lines = new Map();

// forgetMarquees drops that memory (tests).
export function forgetMarquees() {
  lines.clear();
}

const clock = () => (typeof performance !== 'undefined' ? performance.now() : Date.now());

// runMarquee measures one line and starts, resumes or parks its scroll. key
// names the line across redraws (the selector), box is the clipping element
// (.now) and holds the .track-inner that moves. The title it compares is the
// box's title attribute (the plain title, without the play/pause glyph in
// front of it, so pausing does not count as a new title). playing is
// marqueeMayRun for the speaker's state; without it the line may scroll.
export function runMarquee(key, box, now = clock(), playing = true) {
  const inner = box.querySelector('.track-inner');
  if (!inner) return;
  const text = box.getAttribute('title') || inner.textContent || '';
  inner.classList.remove('scrolling', 'parked');
  inner.style.removeProperty('--track-scroll');
  inner.style.removeProperty('--track-dur');
  inner.style.removeProperty('--track-delay');
  const overflow = inner.scrollWidth - box.clientWidth;
  if (overflow <= 4) {
    // It fits: nothing moves, and a later overflow of the same title (a
    // smaller window) gets its loops.
    lines.delete(key);
    return;
  }
  const timing = marqueeTiming(overflow);
  const { loopSec } = timing;
  const prev = lines.get(key);
  const plan = marqueePlan(prev, text, now, loopSec * 1000, playing);
  if (plan.action === 'wait') {
    lines.set(key, { text, startedAt: now, parked: false, waiting: true });
    inner.classList.add('parked');
    return;
  }
  if (plan.action === 'park') {
    // Cut short by a pause: the title has been seen, so a resume keeps it
    // parked.
    prev.parked = true;
    inner.classList.add('parked');
    return;
  }
  const rec = plan.action === 'start' ? { text, startedAt: now, parked: false } : lines.get(key);
  lines.set(key, rec);
  const rtl = typeof getComputedStyle === 'function' && getComputedStyle(box).direction === 'rtl';
  installKeyframes(marqueeKeyframes(timing, { transform: marqueeUsesTransform(), rtl }));
  inner.style.setProperty('--track-scroll', timing.steps + 'px');
  inner.style.setProperty('--track-dur', loopSec + 's');
  if (plan.delayMs) inner.style.setProperty('--track-delay', plan.delayMs + 'ms');
  inner.addEventListener('animationstart', (e) => {
    if (e.animationName !== MARQUEE_ANIMATION || lines.get(key) !== rec) return;
    // A start after the background pause begins the loops again (at the
    // delay, if any): count from there.
    rec.startedAt = clock() - (e.elapsedTime || 0) * 1000;
  });
  inner.addEventListener('animationend', (e) => {
    if (e.animationName !== MARQUEE_ANIMATION || lines.get(key) !== rec) return;
    rec.parked = true;
    inner.classList.remove('scrolling');
    inner.classList.add('parked');
  });
  inner.classList.add('scrolling');
}

// applyTrackScroll runs the marquee over the now-playing line. Since
// 2026-08-23 that bar is the only marquee in the app; the preset keys stay
// still (user report, same date), so this measures one element. playing is
// marqueeMayRun for the speaker's state (#2227).
export function applyTrackScroll(selector = '.status-bar .now', playing = true) {
  document.querySelectorAll(selector).forEach((box) => runMarquee(selector, box, clock(), playing));
}
