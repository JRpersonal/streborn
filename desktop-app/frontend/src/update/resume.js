// update/resume.js: finishing an update the app was stopped in the middle of
// (#2694, updateresume.go).
//
// "Update all" on three speakers with tight storage: each agent went over, the
// Spotify engine was set aside so it fit, and it was to come back after each
// speaker's restart. The app was gone before that step, and the next start did
// nothing about it, so all three speakers stayed without Spotify and every key
// said "press it again in a moment".
//
// Once per session, after the first discovery that found speakers, the app asks
// Go which speakers an interrupted run left behind (PlanUpdateResume). The ones
// that reached the update and only miss the engine get it, as part of that
// same run the owner started (ResumeUpdates), with a line on screen for as long
// as it takes; the ones the update never reached are pointed out. Nothing is
// asked: the owner asked when they pressed the button.
//
// No DOM at import, so vitest can read it.

import { PlanUpdateResume, ResumeUpdates } from '../api.js';
import { t } from '../i18n/index.js';
import { state } from '../state.js';
import { showToast } from '../utils.js';
import { syncUpdateAllButton } from './allbutton.js';
import { deps } from './deps.js';
import { ustate } from './state.js';

let started = false;
let checked = false;

// resumeChecked reports whether the start-up look at interrupted runs is over.
// The per-speaker hint (superviseUpdateIntent) waits for it, so it never tells
// the owner to run an update again that the app is about to finish itself.
export function resumeChecked() {
  return checked;
}

// resetResumeForTests lets each test start a fresh session.
export function resetResumeForTests() {
  started = false;
  checked = false;
}

// resumeText is the line shown while the engines go over.
export function resumeText(engines, tr) {
  const list = engines || [];
  return list.length === 1
    ? tr('update.resumeRunningOne', { name: list[0].name || list[0].host })
    : tr('update.resumeRunningMany', { n: list.length });
}

// resumeResultText is the closing line: the speakers that got their engine,
// one that did not, and the ones the update never reached.
export function resumeResultText(rows, unfinished, tr) {
  const parts = [];
  const done = (rows || []).filter((r) => r && r.outcome === 'done');
  const missed = (rows || []).filter((r) => r && r.outcome !== 'done');
  if (done.length === 1) parts.push(tr('update.resumeDoneOne', { name: done[0].name || done[0].host }));
  else if (done.length > 1) parts.push(tr('update.resumeDoneMany', { n: done.length }));
  if (missed.length) {
    parts.push(tr('update.engineMissing', { name: missed.map((r) => r.name || r.host).join(', ') }));
  }
  if ((unfinished || []).length) {
    parts.push(tr('update.leftUnfinished', { name: unfinished.map((u) => u.name || u.host).join(', ') }));
  }
  return parts.join(' ');
}

// resumeInterruptedUpdates is the once-per-session start-up step.
export async function resumeInterruptedUpdates() {
  if (started) return;
  started = true;
  try {
    // An update that is already running owns the speakers and their records.
    if (ustate.updateAllBusy || ustate.boxUpdateBusy || state.otaInProgress) return;
    let plan = null;
    try { plan = await PlanUpdateResume(); } catch { return; }
    const engines = (plan && plan.engines) || [];
    const unfinished = (plan && plan.unfinished) || [];
    if (!engines.length) {
      if (unfinished.length) showToast(resumeResultText([], unfinished, t));
      return;
    }
    // Something started an update while the plan was read: that run covers it.
    if (ustate.updateAllBusy || ustate.boxUpdateBusy || state.otaInProgress) return;
    // Engine-only: nothing restarts and the speakers stay usable, so the player
    // is not locked. The Update all button is, for as long as it runs.
    ustate.updateAllBusy = true;
    syncUpdateAllButton();
    showToast(resumeText(engines, t), 0);
    let rows = [];
    try {
      const out = await ResumeUpdates(engines);
      rows = (out && out.rows) || [];
    } catch (e) {
      rows = engines.map((g) => ({ host: g.host, name: g.name, outcome: 'failed', err: String(e) }));
    } finally {
      ustate.updateAllBusy = false;
      syncUpdateAllButton();
    }
    showToast(resumeResultText(rows, unfinished, t));
    try { await deps.discoverBoxes(); } catch { /* the next refresh brings it */ }
  } finally {
    checked = true;
    deps.checkBoxUpdate();
  }
}
