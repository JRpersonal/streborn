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
import { GROUP_MUTE_ID, groupMuteView, muteButtonHTML } from './groupmute.js';

// GROUP_VOLUME_ID is the slider's id; group.js wires it and the player's
// slot is checked for it.
export const GROUP_VOLUME_ID = 'groupVolume';

// GROUP_VOLUME_VALUE_ID is the number beside the name: the slider's level, the
// way the speaker's own volume shows its number. group.js keeps it in step.
export const GROUP_VOLUME_VALUE_ID = 'groupVolumeVal';

// groupVolumeTitle is the slider's tooltip: what it does, and in UI 2.0 also
// the wheel hint every other slider there carries (sliderwheel.js), which the
// shell only writes on sliders without a title of their own.
export function groupVolumeTitle(t, ui2) {
  const what = t('group.volumeTitle');
  return ui2 ? `${what}\n${t('ui2.slider.wheelHint')}` : what;
}

// volStepHTML is a - (by -1) or + (by 1) button beside a slider of the group.
// name says whose level it moves: several of them can be on screen at once.
export function volStepHTML(t, by, name, attrs) {
  const label = `${t(by < 0 ? 'controls.volumeDown' : 'controls.volumeUp')}: ${name}`;
  return `<button type="button" class="btn btn-mini vol-step" data-by="${by}" ${attrs} aria-label="${escapeAttr(label)}" title="${escapeAttr(label)}">${by < 0 ? '&#8722;' : '+'}</button>`;
}

// groupVolumeRowHTML is the row: the group's mute, the slider between its -
// and + buttons, and its label.
// The speaker glyph in front of the slider used to be a picture only; it is
// the group's mute now (#2113), drawn as not muted until group.js has read
// the speakers (paintGroupMute). UI 2.0 hides it in the player, where the
// player's own mute button beside the slot is the group's mute instead.
export function groupVolumeRowHTML(t, ui2) {
  const name = t('group.volumeLabel');
  return `<div class="group-vol-row">${muteButtonHTML(groupMuteView(t, false), 'group-mute', `id="${GROUP_MUTE_ID}"`)}`
    + volStepHTML(t, -1, name, 'id="groupVolDown"')
    + `<input type="range" id="${GROUP_VOLUME_ID}" min="0" max="100" step="1" aria-label="${escapeAttr(name)}" title="${escapeAttr(groupVolumeTitle(t, ui2))}" />`
    + volStepHTML(t, 1, name, 'id="groupVolUp"')
    + `<label class="group-vol-label muted small" for="${GROUP_VOLUME_ID}">${escapeHtml(name)}</label>`
    + `<span class="group-vol-val muted small" id="${GROUP_VOLUME_VALUE_ID}" aria-hidden="true"></span></div>`;
}
