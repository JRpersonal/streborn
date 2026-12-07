// groupvolrow.js: the row of the group volume slider (views/music/group.js),
// the one slider that moves every speaker of a group and keeps their levels
// (#401). Pure: it takes t, so the row is testable without a document.
//
// The classic layout shows it under the group chips with its caption after
// the slider. UI 2.0 puts the same row in the player, where it takes the place
// of the speaker's own volume while a group plays. The caption used to be
// hidden there, so the slider looked like the speaker's own volume and an
// owner of a grouped pair went looking for the group volume under Levels,
// which only holds the per-speaker sliders (mail, 2026-12-07). The caption is
// now a real label, which the player shows above the slider the way Levels
// shows its own word above the button next to it, and the slider says what it
// does on hover.

import { escapeAttr, escapeHtml } from './utils.js';

// GROUP_VOLUME_ID is the slider's id; group.js wires it and the player's
// slot is checked for it.
export const GROUP_VOLUME_ID = 'groupVolume';

// groupVolumeTitle is the slider's tooltip: what it does, and in UI 2.0 also
// the wheel hint every other slider there carries (sliderwheel.js), which the
// shell only writes on sliders without a title of their own.
export function groupVolumeTitle(t, ui2) {
  const what = t('group.volumeTitle');
  return ui2 ? `${what}\n${t('ui2.slider.wheelHint')}` : what;
}

// groupVolumeRowHTML is the row: the speaker glyph, the slider and its label.
export function groupVolumeRowHTML(t, ui2) {
  const name = t('group.volumeLabel');
  return `<div class="group-vol-row"><span class="vol-icon" aria-hidden="true">&#128266;</span>`
    + `<input type="range" id="${GROUP_VOLUME_ID}" min="0" max="100" step="1" aria-label="${escapeAttr(name)}" title="${escapeAttr(groupVolumeTitle(t, ui2))}" />`
    + `<label class="group-vol-label muted small" for="${GROUP_VOLUME_ID}">${escapeHtml(name)}</label></div>`;
}
