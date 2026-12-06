// shell2/sleepmore.js: the sleep timer in the player's More menu, next to
// shuffle, repeat and the inputs: the quick way to it from wherever the app
// is. One press on a time starts it for the speaker the player controls (the
// whole group while it plays in one, when ticked), Cancel stops it, and the
// line says how long it still runs. The full card with Start lives under
// Speakers > the speaker > Keys and alarms (views/settings/sleeptimer.js);
// both read the one record in sleeptimermodel.js.
//
// The markup is markup.js's (sleepMoreHTML, pure like the rest of the
// frame); this file wires and paints it. The speaker is asked when the menu
// opens and after a press, never on a timer (see sleeptimermodel.js).

import { state } from '../state.js';
import { t } from '../i18n/index.js';
import { boxFetch } from '../api.js';
import { inLiveGroup } from '../groups.js';
import {
  leftText, isArmed, sleepEntry, onSleepChange, loadSleep, setSleep,
} from '../views/settings/sleeptimermodel.js';

let root = null;
let status = '';      // '', 'ok', 'unsupported', 'unreachable' for the box below
let statusHost = '';
let busy = false;
let note = '';        // a failed press, said in the block itself

// The speaker the player controls, when it has an agent (a Bose original has
// no timer).
function box() {
  const b = state.currentBox;
  return b && b.host && b.kind !== 'stock' ? b : null;
}

function grouped(b) {
  return !!b && inLiveGroup(b, state.zoneLive);
}

export function wireSleepMore(el) {
  root = el;
  if (!root) return;
  root.querySelectorAll('[data-sleep-min]').forEach((btn) => {
    btn.addEventListener('click', () => press(Number(btn.dataset.sleepMin) || 0));
  });
  const cancel = root.querySelector('#ui2MoreSleepCancel');
  if (cancel) cancel.addEventListener('click', () => press(0));
  onSleepChange(() => paintSleepMore());
  paintSleepMore();
}

// refreshSleepMore: the More menu opened. One read of the timer for the
// speaker the player controls.
export function refreshSleepMore() {
  const b = box();
  note = '';
  if (!b) { paintSleepMore(); return; }
  if (statusHost !== b.host) { status = ''; statusHost = b.host; }
  paintSleepMore();
  loadSleep(b, boxFetch).then((res) => {
    if (statusHost !== b.host) return;
    status = res;
    const e = sleepEntry(b.host);
    const g = root && root.querySelector('#ui2MoreSleepGroup');
    if (g && isArmed(e)) g.checked = !!e.group;
    paintSleepMore();
  });
}

async function press(minutes) {
  const b = box();
  if (!b || busy) return;
  busy = true;
  note = '';
  paintSleepMore();
  const g = root && root.querySelector('#ui2MoreSleepGroup');
  const ok = await setSleep(b, minutes, !!(g && g.checked && grouped(b)), boxFetch);
  busy = false;
  if (ok) { status = 'ok'; statusHost = b.host; } else note = t('sleepTimer.fail');
  paintSleepMore();
}

export function paintSleepMore() {
  if (!root) return;
  const block = root.querySelector('#ui2MoreSleep');
  if (!block) return;
  const b = box();
  // Shown once the speaker answered that it has a timer; an older agent, or
  // one that does not answer, keeps the menu as it was.
  const usable = !!b && statusHost === b.host && status === 'ok';
  block.hidden = !usable;
  if (!usable) return;
  const e = sleepEntry(b.host);
  const armed = isArmed(e);
  block.classList.toggle('is-armed', armed);
  block.querySelectorAll('[data-sleep-min]').forEach((btn) => {
    const on = armed && Number(btn.dataset.sleepMin) === e.minutes;
    btn.setAttribute('aria-pressed', String(on));
    btn.disabled = busy;
  });
  const left = block.querySelector('#ui2MoreSleepLeft');
  if (left) left.textContent = armed ? leftText(e, t) : t('sleepTimer.off');
  const groupRow = block.querySelector('#ui2MoreSleepGroupRow');
  if (groupRow) groupRow.hidden = !grouped(b);
  const cancel = block.querySelector('#ui2MoreSleepCancel');
  if (cancel) {
    cancel.hidden = !armed;
    cancel.disabled = busy;
  }
  const n = block.querySelector('#ui2MoreSleepNote');
  if (n) {
    n.textContent = note;
    n.hidden = !note;
  }
  const foot = block.querySelector('.ui2-more-sleep-foot');
  if (foot) foot.hidden = !!(groupRow && groupRow.hidden) && !!(cancel && cancel.hidden);
}
