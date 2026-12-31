// views/music/volumestep.js: when a +/- step has to read the speaker's level
// before it moves, and the step itself (volume.js, group.js, #2181).

// STEP_FRESH_MS is how long the slider's number counts as the speaker's level
// after the last read or the last level the slider sent. The status poll runs
// every 5 s while the Music tab plays and every 15 s otherwise, and a preset
// started out of standby is exactly the "otherwise": the speaker's level moves
// (the start volume, the speaker's own level coming back) while the slider
// waits up to 15 s for its next read.
export const STEP_FRESH_MS = 3000;

// stepNeedsFreshRead reports whether a step at now must read the level first.
export function stepNeedsFreshRead(now, syncedAt) {
  return !(syncedAt > 0) || now - syncedAt > STEP_FRESH_MS;
}

// STEP_READ_MS is how long a press waits for that read. A speaker that is off
// the network takes 12 s to fail, and presses of 12 s going out at once are the
// jump in volume nobody asked for.
export const STEP_READ_MS = 1000;

// STEP_PILE_UP is how far presses made during the read may turn a speaker up,
// together. Turning down is not limited.
export const STEP_PILE_UP = 3;

// How often a waiting press looks whether it is still wanted.
const LOOK_MS = 50;

// createStepper is the way of one press on - or + (and of one wheel notch in
// the classic layout), for the speaker's own volume, the group's and a
// speaker's own row under Levels:
//   target()             what the press acts on, null for nothing
//   needsRead(who, now)  whether its level has to be read first
//   read(who)            that read; it notes what it hears, also when it answers
//                        after the wait is over
//   same(who)            whether who is still what is on screen
//   touched(who)         changes with every level sent to it from anywhere
//   ready(who)           after the read: puts the slider where the speaker is;
//                        false when its level is not known
//   move(who, by)        the step itself
//   busy(on)             shows that a press is waiting
// Presses that arrive during the read are added up and go out as one move from
// the fresh level. They are dropped when the level did not come, when another
// slider moved the speaker meanwhile, and for good when something else was on
// screen meanwhile, also when the first is back.
export function createStepper({ target, needsRead, read, same, touched = () => 0, ready, move, busy = () => {} }) {
  let run = null;
  return async (delta) => {
    const who = target();
    if (!who) return;
    if (run && same(run.who)) {
      run.sum += delta;
      return;
    }
    run = null;
    const now = Date.now();
    if (needsRead(who, now)) {
      const mine = { who, sum: delta };
      run = mine;
      busy(true);
      const before = touched(who);
      const wanted = () => run === mine && same(who) && touched(who) === before;
      let done = false;
      const reading = (async () => {
        try { await read(who); } catch {}
        done = true;
      })();
      while (!done && wanted() && Date.now() - now < STEP_READ_MS) {
        await Promise.race([reading, new Promise((resolve) => { setTimeout(resolve, LOOK_MS); })]);
      }
      const go = wanted();
      if (run === mine) {
        run = null;
        busy(false);
      }
      if (!go || !ready(who)) return;
      delta = Math.min(mine.sum, STEP_PILE_UP);
      if (!delta) return;
    }
    move(who, delta);
  };
}

// markStepsBusy shows on - and + that their press waits for the speaker.
export function markStepsBusy(els, on) {
  for (const el of els) {
    if (!el) continue;
    if (on) el.setAttribute('aria-busy', 'true');
    else el.removeAttribute('aria-busy');
  }
}

// volumeValTitle is the tooltip of the number beside the volume slider,
// "Volume 32 of 100"; '' while the number is not a level yet ("--").
export function volumeValTitle(v, t) {
  const n = Number.parseInt(String(v), 10);
  if (!Number.isFinite(n)) return '';
  return t('controls.volumeValTitle', { n });
}

// showVolumeValue writes a level into the number beside the slider and keeps
// its tooltip in step with it. The slider itself stays the named control.
export function showVolumeValue(el, v, t) {
  if (!el) return;
  el.textContent = String(v);
  const title = volumeValTitle(v, t);
  if (title) el.setAttribute('title', title);
  else el.removeAttribute('title');
}
