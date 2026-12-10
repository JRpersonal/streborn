// views/music/mainmute.js: who the player's own mute button speaks for.
//
// In UI 2.0 the group volume takes the place of the speaker's own slider while
// a group plays, and the player's mute button stays beside it (shell2/mount.js
// applyPlayerGroup). There it is the GROUP's mute (#2113): a press mutes every
// speaker, and the glyph shows "muted" only when all of them are. group.js
// knows the group and registers itself as the delegate; volume.js owns the
// button and registers its painter. This module holds the two and imports
// nothing, so neither of them has to import the other.

let delegate = null;
let painter = null;

// setMainMuteDelegate is group.js's: { active(): bool, press(): void }.
export function setMainMuteDelegate(d) { delegate = d || null; }

// mainMuteIsGroups reports whether the button is the group's right now.
export function mainMuteIsGroups() {
  try { return !!(delegate && delegate.active()); } catch { return false; }
}

// pressGroupMute presses the group's mute on the delegate.
export function pressGroupMute() {
  if (delegate) delegate.press();
}

// setMainMutePainter is volume.js's: draws a state on the button, named for
// the group.
export function setMainMutePainter(fn) { painter = typeof fn === 'function' ? fn : null; }

// paintMainMute draws the group's state on the player's button.
export function paintMainMute(muted) {
  if (painter) painter(muted);
}
