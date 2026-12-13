// shell2/updateall.js: "Update all speakers" in the UI 2.0 frame.
//
// The action is offered in two places of the UI 2.0 frame, both calling the
// classic update-all path (update/all.js updateAllBoxes, with its pre-scan,
// its notes and its one confirmation): the foot of Speakers > All speakers
// (speakers/list.js) and the head of the Speakers area next to "All speakers"
// (Jens, 2026-12-06: since the Speakers entry opens one speaker's settings,
// the action behind "All speakers" was out of sight). Next to them stand the
// speaker update card at the top (banners/speakerupdate.js, once per app
// start, "Later" puts it away until the next start), the count on the
// Speakers tab and the Update badge on every speaker row.
//
// A third copy under the sidebar's speaker list is gone: it repeated all of
// the above and its big blue button dominated the sidebar (discussion #1587,
// 2026-12-13).
//
// Both count the same speakers and say it with the same words: the
// button is "Update all speakers", the count beside it "7 need an update".
// The button is the blue one (u-btn--primary), like "Update now".

import { t } from '../i18n/index.js';

// updateAllCount is how many speakers the update-all path would update:
// reachable STR speakers with an update ready (runUpdateAllBoxes leaves the
// offline ones and the Bose originals out). 0 without the check.
export function updateAllCount(boxes, needsUpdate) {
  if (typeof needsUpdate !== 'function') return 0;
  return (boxes || []).filter((b) => b && b.kind !== 'stock' && !b.offline && needsUpdate(b)).length;
}

// updateAllTexts are the words for n speakers: act on the button, due the
// count, label the button's accessible name (act and due, so the name holds
// every word on screen).
export function updateAllTexts(n) {
  const k = Math.max(0, Number(n) || 0);
  const one = k === 1;
  return {
    act: t('updateAll.title'),
    due: one ? t('ui2.updateAll.due.one') : t('ui2.updateAll.due.many', { n: k }),
    label: one ? t('ui2.updateAll.label.one') : t('ui2.updateAll.label.many', { n: k }),
  };
}

// paintUpdateAll shows or hides one painted copy of the action (the area
// head's): wrap is hidden at 0; btn gets the name and, while
// an update runs, says so and is not pressable (the list does the same).
//   els      { wrap, btn, act, due }   act and due are the spans with words
//   n        speakers due an update
//   running  an update (single or all) is running
export function paintUpdateAll(els, n, running) {
  const { wrap, btn, act, due } = els || {};
  if (!wrap || !btn) return;
  const k = Math.max(0, Number(n) || 0);
  wrap.hidden = k === 0;
  if (!k) return;
  const w = updateAllTexts(k);
  const actText = running ? t('ui2.speakers.list.updateRunning') : w.act;
  if (act && act.textContent !== actText) act.textContent = actText;
  if (due && due.textContent !== w.due) due.textContent = w.due;
  const name = running ? `${actText} ${w.due}` : w.label;
  if (btn.getAttribute('aria-label') !== name) btn.setAttribute('aria-label', name);
  if (running) btn.setAttribute('aria-disabled', 'true');
  else btn.removeAttribute('aria-disabled');
}
