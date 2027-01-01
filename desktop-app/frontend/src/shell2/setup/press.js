// press.js: one press, one step. The wizard's buttons change what they do at
// the same spot: "Next" becomes "Install STR on X", and that becomes the button
// that installs. The second click of a double-click lands on the new button,
// and would start an install whose form nobody has seen.
//
// So a click is dropped when it belongs to the press that changed the screen:
// at the same spot, and close behind it. A click anywhere else counts at once.
// The buttons stay as they are for a screen reader; nothing is hidden or locked.

// Longer than the slowest double-click (Windows allows 900 ms).
export const SETTLE_MS = 950;
// How far the second click of a shaky hand or a finger may be off.
export const SAME_SPOT_PX = 48;

// sameBurst: does this click belong to the last press, although the screen has
// changed its meaning since? last: { at, x, y, key, meaning, changedAt },
// cur: { at, x, y, key, meaning, count }. key: no pointer (Enter, Space).
export function sameBurst(last, cur) {
  if (!last || last.meaning === cur.meaning) return false;
  if (!last.key && !cur.key && Math.hypot(cur.x - last.x, cur.y - last.y) > SAME_SPOT_PX) return false;
  // The system counts it to the same double-click, however slow that is set.
  if (cur.count > 1) return true;
  return cur.at - Math.max(last.at, last.changedAt || 0) < SETTLE_MS;
}

// The clock of event.timeStamp. A click that waited behind a slow redraw still
// carries the time it was made.
const now = () => new Event('now').timeStamp;

// guardPresses watches the areas (the wizard, and the dialog it asks with).
// meaning() names what their buttons do now. Returns changed(), to be called
// after a redraw. While a second click is dropped the first area carries
// data-settling.
export function guardPresses(areas, meaning) {
  const root = areas[0];
  let last = null;
  let downAt = 0;
  let timer = 0;
  let seen = meaning();

  const listen = (type, fn) => { for (const a of areas) a.addEventListener(type, fn, true); };
  listen('pointerdown', (e) => { downAt = e.timeStamp; });
  // A held Enter presses the button again and again.
  listen('keydown', (e) => {
    if (e.repeat && e.key === 'Enter' && e.target.closest && e.target.closest('button')) e.preventDefault();
  });
  listen('click', (e) => {
    if (!e.isTrusted) return; // the app's own click()
    const key = e.detail === 0;
    const cur = { at: (!key && downAt) || e.timeStamp, x: e.clientX, y: e.clientY, key, meaning: meaning(), count: e.detail };
    const drop = sameBurst(last, cur);
    downAt = 0;
    last = {
      at: e.timeStamp, x: cur.x, y: cur.y, key,
      // A dropped click keeps the burst going: a third one is dropped too.
      meaning: drop ? last.meaning : cur.meaning,
      changedAt: drop ? last.changedAt : 0,
    };
    if (!drop) return;
    settle();
    e.preventDefault();
    e.stopImmediatePropagation();
  });

  function settle() {
    root.dataset.settling = '';
    clearTimeout(timer);
    timer = setTimeout(() => { delete root.dataset.settling; }, SETTLE_MS);
  }

  return function changed() {
    const m = meaning();
    if (m === seen) return;
    seen = m;
    if (!last || last.meaning === m) return;
    last.changedAt = now();
    settle();
  };
}
