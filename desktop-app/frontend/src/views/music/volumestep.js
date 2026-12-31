// views/music/volumestep.js: what the +/- buttons and the number beside a volume
// slider show (volume.js, group.js). How a step is worked out: speakerlevels.js.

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
