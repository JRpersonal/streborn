// views/settings/sleeptimer.js: the sleep timer in Speaker settings, right
// under the alarm clock (Jens, 2026-12-06: "next to the alarm I would expect
// the sleep timer too"). Until now the app could only put the timer on a
// remote key; the phone page set it directly. This is the same timer, against
// the same agent endpoint (GET/POST /api/box/sleep), so the phone page, the
// key, the speaker's display and the app always show the same one.
//
// The logic (presets, the remaining time, the shared record) lives in
// sleeptimermodel.js and is unit-tested; this file only draws and wires.

import { escapeHtml, escapeAttr } from '../../utils.js';
import { t } from '../../i18n/index.js';
import { boxFetch } from '../../api.js';
import { state } from '../../state.js';
import { inLiveGroup } from '../../groups.js';
import { reportDone, reportError } from './shared.js';
import {
  SLEEP_CHOICES, SLEEP_DEFAULT, choiceLabel, leftText, isArmed,
  sleepEntry, onSleepChange, loadSleep, setSleep,
} from './sleeptimermodel.js';
import './sleeptimer.css';

// One speaker at a time, like the rest of Speaker settings.
let cur = { box: null, pick: SLEEP_DEFAULT, status: '', busy: false, off: null };

export function renderSleepTimerSections(ctx) {
  const { box } = ctx;
  // A stock speaker has no agent and so no timer.
  if (!box || box.kind === 'stock') return { group: 'alarms', html: '' };
  const choices = SLEEP_CHOICES.map((n) =>
    `<button class="btn btn-mini toggle-btn" type="button" data-sleep-min="${n}" aria-pressed="false">${escapeHtml(choiceLabel(n, t))}</button>`).join('');
  return {
    group: 'alarms',
    html: `
    <div data-ui2-sec="sleepTimer" class="settings-section" id="sleepTimerSection">
      <h3>${escapeHtml(t('sleepTimer.heading'))}</h3>
      <div class="muted small" id="sleepTimerSum">${escapeHtml(t('common.loading'))}</div>
      <div class="sleep-choices" id="sleepTimerChoices" role="group" aria-label="${escapeAttr(t('sleepTimer.choicesAria'))}">${choices}</div>
      <label class="alarms-check" id="sleepTimerGroupRow" hidden>
        <input type="checkbox" id="sleepTimerGroup">
        <span>${escapeHtml(t('sleepTimer.group'))}</span>
      </label>
      <div class="alarms-buttons">
        <button class="btn btn-mini" type="button" id="sleepTimerStart">${escapeHtml(t('sleepTimer.start'))}</button>
        <button class="btn btn-mini" type="button" id="sleepTimerCancel" hidden>${escapeHtml(t('sleepTimer.cancel'))}</button>
      </div>
      <small class="muted small">${escapeHtml(t('sleepTimer.help'))}</small>
    </div>`,
  };
}

export function wireSleepTimerSections(ctx) {
  const section = document.getElementById('sleepTimerSection');
  if (cur.off) cur.off();
  cur = { box: ctx.box, pick: SLEEP_DEFAULT, status: '', busy: false, off: null };
  if (!section) return;
  const box = ctx.box;
  section.querySelectorAll('[data-sleep-min]').forEach((b) => {
    b.onclick = () => {
      cur.pick = Number(b.dataset.sleepMin) || SLEEP_DEFAULT;
      paint();
    };
  });
  const start = document.getElementById('sleepTimerStart');
  if (start) start.onclick = () => change(start, cur.pick);
  const cancel = document.getElementById('sleepTimerCancel');
  if (cancel) cancel.onclick = () => change(cancel, 0);
  // Repaint when the timer changes elsewhere (More in the player) and once a
  // minute while it runs; a section that left the page stops listening.
  const off = onSleepChange((host) => {
    if (!section.isConnected) { off(); return; }
    if (!host || host === box.host) paint();
  });
  cur.off = off;
  paint();
  loadSleep(box, boxFetch).then((res) => {
    if (cur.box !== box) return;
    cur.status = res;
    const e = sleepEntry(box.host);
    if (isArmed(e) && e.minutes) cur.pick = e.minutes;
    const g = document.getElementById('sleepTimerGroup');
    if (g && isArmed(e)) g.checked = !!e.group;
    paint();
  });
}

function grouped() {
  return !!cur.box && inLiveGroup(cur.box, state.zoneLive);
}

async function change(anchor, minutes) {
  const box = cur.box;
  if (!box || cur.busy) return;
  cur.busy = true;
  paint();
  const g = document.getElementById('sleepTimerGroup');
  const ok = await setSleep(box, minutes, !!(g && g.checked && grouped()), boxFetch);
  cur.busy = false;
  if (cur.box !== box) return;
  if (ok) {
    cur.status = 'ok';
    reportDone(anchor, t(minutes > 0 ? 'sleepTimer.started' : 'sleepTimer.cancelled'));
  } else {
    reportError(anchor, t('sleepTimer.fail'));
  }
  paint();
}

function paint() {
  const section = document.getElementById('sleepTimerSection');
  if (!section || !cur.box) return;
  const sum = document.getElementById('sleepTimerSum');
  const start = document.getElementById('sleepTimerStart');
  const cancel = document.getElementById('sleepTimerCancel');
  const groupRow = document.getElementById('sleepTimerGroupRow');
  const e = sleepEntry(cur.box.host);
  const armed = isArmed(e);
  const usable = cur.status === 'ok';
  section.querySelectorAll('[data-sleep-min]').forEach((b) => {
    const on = Number(b.dataset.sleepMin) === cur.pick;
    b.classList.toggle('active', on);
    b.setAttribute('aria-pressed', String(on));
    b.disabled = !usable || cur.busy;
  });
  if (groupRow) groupRow.hidden = !usable || !grouped();
  if (start) {
    start.hidden = !usable;
    start.disabled = cur.busy;
    // While one runs, Start replaces it with the chosen time.
    start.textContent = t(armed ? 'sleepTimer.restart' : 'sleepTimer.start');
  }
  if (cancel) {
    cancel.hidden = !usable || !armed;
    cancel.disabled = cur.busy;
  }
  if (!sum) return;
  if (cur.status === 'unsupported') sum.textContent = t('sleepTimer.unsupported');
  else if (cur.status === 'unreachable') sum.textContent = t('sleepTimer.unreachable');
  else if (!cur.status) sum.textContent = t('common.loading');
  else sum.textContent = armed ? leftText(e, t) : t('sleepTimer.idle');
  sum.classList.toggle('sleep-armed', armed);
}
