// groupmute.js: mute for a whole group, and for one speaker inside it
// (#2113). Pure: it takes t and the flags, so the decisions are testable
// without a document.
//
// The rule (Jens, 2026-12-09): the mute next to the GROUP volume mutes every
// speaker of the group and brings every one back. One speaker inside a group
// is muted only with the mute next to its OWN level in the per-speaker list,
// never with the group's. The group's button shows "muted" only when every
// speaker is muted, so a group where somebody muted the kitchen alone still
// reads as playing, and a press then mutes the rest.

import { muteView } from './mutebutton.js';
import { escapeAttr } from './utils.js';

// GROUP_MUTE_ID is the group mute button's id in the group volume row.
export const GROUP_MUTE_ID = 'groupMute';

// groupAllMuted reports whether every speaker whose flag is known is muted.
// flags holds true, false, or anything else for a speaker that did not
// answer; no known flag at all is not a muted group.
export function groupAllMuted(flags) {
  const known = (flags || []).filter((f) => typeof f === 'boolean');
  return known.length > 0 && known.every((f) => f);
}

// groupMuteView is what the group's button shows for the group's state.
export function groupMuteView(t, muted) {
  const v = muteView(muted);
  const label = t(v.pressed ? 'group.unmuteAll' : 'group.muteAll');
  return { glyph: v.glyph, pressed: v.pressed, label };
}

// memberMuteView is what one speaker's button in the per-speaker list shows.
export function memberMuteView(t, name, muted) {
  const v = muteView(muted);
  const label = t(v.pressed ? 'group.memberUnmute' : 'group.memberMute', { name });
  return { glyph: v.glyph, pressed: v.pressed, label };
}

// muteButtonHTML is one mute button: the speaker glyph, its pressed state and
// its name. cls and attrs say which button it is.
export function muteButtonHTML(view, cls, attrs = '') {
  return `<button type="button" class="vol-icon vol-mute ${cls}${view.pressed ? ' is-muted' : ''}" ${attrs}`
    + ` aria-pressed="${view.pressed ? 'true' : 'false'}" aria-label="${escapeAttr(view.label)}" title="${escapeAttr(view.label)}">${view.glyph}</button>`;
}

// groupMuteAfterPress turns the answer to a group mute into each speaker's
// flag, keyed by host. hosts are the speakers that were asked; selfHost is
// the speaker the request went to, which the agent names by its loopback
// address (isSelf). A speaker the answer does not cover, or one that did not
// answer, keeps the state it came FROM: claiming a mute that did not land
// would tell the user a playing speaker is silent.
//
// res is the agent's answer to POST /api/box/zone/mute. before is host ->
// flag as known before the press.
export function groupMuteAfterPress(res, hosts, selfHost, before = {}) {
  const rows = res && Array.isArray(res.members) ? res.members : [];
  const out = {};
  for (const h of hosts) {
    const row = rows.find((m) => m && (m.ip === h || (m.isSelf && h === selfHost)));
    out[h] = (row && row.answered !== false && typeof row.muted === 'boolean') ? row.muted : before[h];
  }
  return out;
}

// zoneMuteAnswered reports whether an answer to POST /api/box/zone/mute came
// from an agent that has it. An older agent answers 404, which reaches here as
// null, and then every speaker is muted through its own agent instead.
export function zoneMuteAnswered(res) {
  return !!(res && Array.isArray(res.members));
}
