// press.js: one press, one step. The wizard's buttons change what they do at
// the same spot: "Next" becomes "Install STR on X", and that becomes the button
// that installs. The second click of a double-click lands on the new button,
// and would start an install whose form nobody has seen.
//
// So a click is dropped when it belongs to the press that changed the screen:
// at the same place, and close behind it. A click anywhere else counts at once.
// The buttons stay as they are for a screen reader; nothing is hidden or locked.

// Longer than a slow double-click.
export const SETTLE_MS = 950;
// How far the second click of a shaky hand or a finger may be off.
export const SAME_SPOT_PX = 48;
// Clicks the browser counts to one burst (event.detail 2, 3, ...) are dropped a
// little longer, for someone who clicks away in a row. Nothing beyond this.
export const BURST_MS = 1500;
// Whatever the clocks say, a click this long after the change counts.
export const LIMIT_MS = 2000;

// sameBurst: does this click belong to the last press, although the screen has
// changed its meaning since?
//
//   last: { at, hand, x, y, place, key, meaning, changedAt }
//   cur:  { at, hand, x, y, place, key, meaning, count }
//
// at is event.timeStamp, the time the click was made; hand is performance.now()
// when it was handled, and changedAt is on that clock too. The two are never
// compared: under WebKitGTK event times come from the X server or the Wayland
// compositor and may run on a clock of their own. key: no pointer (Enter,
// Space). place: a named area, such as one end of the footer.
export function sameBurst(last, cur) {
  if (!last || last.meaning === cur.meaning) return false;
  if (!last.key && !cur.key && !samePlace(last, cur)) return false;
  const sinceChange = cur.hand - Math.max(last.hand, last.changedAt || 0);
  if (sinceChange >= LIMIT_MS) return false;
  if (cur.count > 1 && sinceChange < BURST_MS) return true;
  return Math.min(pressGap(last, cur), sinceChange) < SETTLE_MS;
}

function samePlace(last, cur) {
  if (last.place && last.place === cur.place) return true;
  return Math.hypot(cur.x - last.x, cur.y - last.y) <= SAME_SPOT_PX;
}

// pressGap is the time between the two presses. A click that waited behind a
// slow redraw was made earlier than it is handled, so the event times decide,
// unless they make no sense: then the handling times do.
function pressGap(last, cur) {
  const handled = cur.hand - last.hand;
  const made = cur.at - last.at;
  return made >= 0 && Math.abs(made - handled) < LIMIT_MS ? made : handled;
}

// guardPresses watches the areas (the wizard, and the dialog it asks with).
// meaning() names what their buttons do now, placeOf(el) the area a click falls
// in ('' for none), active() says whether the wizard is on screen: the dialog
// belongs to other pages as well. Returns changed(), to be called after a
// redraw. While a second click is dropped the first area carries data-settling.
export function guardPresses(areas, { meaning, placeOf = () => '', active = () => true }) {
  const root = areas[0];
  let last = null;
  let downAt = 0;
  let timer = 0;
  let seen = meaning();

  const listen = (type, fn) => { for (const a of areas) a.addEventListener(type, fn, true); };
  listen('pointerdown', (e) => { downAt = e.timeStamp; });
  // A held Enter presses the button again and again.
  listen('keydown', (e) => {
    if (active() && e.repeat && e.key === 'Enter' && e.target.closest && e.target.closest('button')) e.preventDefault();
  });
  listen('click', (e) => {
    if (!e.isTrusted) return; // the app's own click()
    const made = downAt;
    downAt = 0;
    if (!active()) { last = null; return; }
    const key = e.detail === 0;
    const cur = {
      at: (!key && made) || e.timeStamp, hand: performance.now(), x: e.clientX, y: e.clientY,
      place: placeOf(e.target), key, meaning: meaning(), count: e.detail,
    };
    if (sameBurst(last, cur)) {
      // last stays the press that changed the screen: pressing on and on does
      // not keep the button closed.
      e.preventDefault();
      e.stopImmediatePropagation();
      return;
    }
    last = { ...cur, at: e.timeStamp, changedAt: 0 };
  });

  return function changed() {
    const m = meaning();
    if (m === seen) return;
    seen = m;
    if (!last || last.meaning === m || !active()) return;
    last.changedAt = performance.now();
    root.dataset.settling = '';
    clearTimeout(timer);
    timer = setTimeout(() => { delete root.dataset.settling; }, SETTLE_MS);
  };
}
