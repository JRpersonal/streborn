// update/allbutton.js: the "Update all" button on the update card in Speaker
// Settings (views/settings/status.js) is greyed out while any update runs.
//
// The single-speaker update greyed out only its own two buttons, so "Update
// all" stayed live next to a running update and a press on it got nothing but
// an "already running" toast (discussion #1587). The batch run left it live
// through its own pre-flight as well. Both runs now grey it out the moment
// their latch is set and give it back when the run is over; the card draws it
// greyed out when it is drawn in the middle of a run.
//
// No DOM at import: the document is looked up at call time, so vitest
// (environment: node) can import this.

import { t } from '../i18n/index.js';
import { state } from '../state.js';
import { escapeAttr } from '../utils.js';
import { ustate } from './state.js';

export const UPDATE_ALL_BTN_ID = 'settingsUpdateAllBtn';

// updateRunsAnywhere reports whether an update from this app is on its way:
// a single-speaker update or Update all, from the first click (the latches,
// set before the first await) to the end of the run (the OTA gate).
export function updateRunsAnywhere() {
  return !!(ustate.boxUpdateBusy || ustate.updateAllBusy || state.otaInProgress);
}

// updateAllBtnAttrs are the attributes the card draws the button with:
// disabled, with the reason as tooltip, while an update runs; '' otherwise.
export function updateAllBtnAttrs() {
  if (!updateRunsAnywhere()) return '';
  return ` disabled title="${escapeAttr(t('ui2.speakers.list.updateRunning'))}"`;
}

// syncUpdateAllButton greys the drawn button out, or gives it back, to match
// updateRunsAnywhere. Touches the DOM only when a value changes. doc is for
// tests; the app passes nothing.
export function syncUpdateAllButton(doc) {
  const d = doc || (typeof document !== 'undefined' ? document : null);
  const btn = d && d.getElementById(UPDATE_ALL_BTN_ID);
  if (!btn) return;
  const busy = updateRunsAnywhere();
  if (btn.disabled !== busy) btn.disabled = busy;
  const tip = busy ? t('ui2.speakers.list.updateRunning') : '';
  if (btn.title !== tip) btn.title = tip;
}
