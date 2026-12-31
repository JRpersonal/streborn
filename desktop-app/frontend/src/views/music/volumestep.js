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

// createStepper is the way of one press on - or + (and of one wheel notch in
// the classic layout), for the speaker's own volume, the group's and a
// speaker's own row under Levels:
//   target()        what the press acts on, null for nothing
//   needsRead(now)  whether its level has to be read first
//   read(who, now)  that read; a failed one leaves the last known level
//   same(who)       whether who is still what is on screen after the read
//   move(who, by)   the step itself
// Presses that arrive during the read are added up and go out as one move from
// the fresh level.
export function createStepper({ target, needsRead, read, same, move }) {
  let reading = false;
  let pending = 0;
  return async (delta) => {
    const who = target();
    if (!who) return;
    if (reading) {
      pending += delta;
      return;
    }
    const now = Date.now();
    if (needsRead(now)) {
      reading = true;
      pending = delta;
      try {
        await read(who, now);
      } catch {} finally {
        reading = false;
      }
      delta = pending;
      pending = 0;
      if (!delta || !same(who)) return;
    }
    move(who, delta);
  };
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
