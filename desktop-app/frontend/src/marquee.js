// marquee.js: the now-playing line scrolls a too-long title three times, then
// stops.
//
// The line used to scroll forever. That cost 20-23 % of a CPU core for as long
// as a long title played (1.4-1.8 % with the line standing still), because the
// animation moves `left` and the page is laid out on every frame. `transform`
// would be cheaper but leaves the moving text blurry (it is rasterised once on
// a GPU layer), so the animation stays on `left` and simply ends instead.
//
// After MARQUEE_LOOPS loops the line is "parked": it stands at its start and
// cuts the rest with "…"; the full title stays in the line's tooltip. Only a
// NEW title scrolls again. The status poll redraws the line whenever anything
// on it changes (play state, bitrate, the key tag), which replaces the
// element; the same title then carries on where it was instead of starting
// its three loops over, and a parked title stays parked.
//
// Each loop holds still for two seconds, moves at a steady 30 px/s until the
// end of the title shows, holds again and jumps back (marqueeTiming).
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
// length in seconds and the linear() easing that holds still at both ends and
// moves at MARQUEE_PX_PER_S in between (the keyframes are one straight run).
export function marqueeTiming(overflow) {
  const run = overflow / MARQUEE_PX_PER_S;
  const loopSec = MARQUEE_HOLD_START_S + run + MARQUEE_HOLD_END_S;
  const pct = (s) => Math.round((s / loopSec) * 10000) / 100;
  const from = pct(MARQUEE_HOLD_START_S);
  const to = pct(MARQUEE_HOLD_START_S + run);
  return { loopSec: Math.round(loopSec * 100) / 100, ease: `linear(0, 0 ${from}%, 1 ${to}%, 1)` };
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
  inner.style.removeProperty('--track-ease');
  const overflow = inner.scrollWidth - box.clientWidth;
  if (overflow <= 4) {
    // It fits: nothing moves, and a later overflow of the same title (a
    // smaller window) gets its loops.
    lines.delete(key);
    return;
  }
  const { loopSec, ease } = marqueeTiming(overflow);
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
  inner.style.setProperty('--track-scroll', overflow + 'px');
  inner.style.setProperty('--track-dur', loopSec + 's');
  inner.style.setProperty('--track-ease', ease);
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
