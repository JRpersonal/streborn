// banners/dismiss.js: the per-speaker, per-warning dismissal the banners keep
// in localStorage ("warnDismiss:<speaker>:<type>"). Shared by the SSH reminder,
// the speaker issue banner and the UI 2.0 attention notes. Extracted from the
// main.js monolith.

import { holdDismissType } from '../utils.js';

export function warnDismissKey(box, type) {
  return 'warnDismiss:' + (box.deviceId || box.host) + ':' + type;
}

export function warnDismissed(box, type) {
  try { return !!localStorage.getItem(warnDismissKey(box, type)); } catch { return false; }
}

// HOLD_DISMISS_MS is how long a dismissed refused long press stays away: as
// long as the speaker reports one (internal/webui heldRefusalWindow).
const HOLD_DISMISS_MS = 60 * 60 * 1000;

// holdDismissed: this speaker's refused long press was dismissed and is still
// the one the speaker reports.
export function holdDismissed(box, now = Date.now()) {
  try {
    const at = Number(localStorage.getItem(warnDismissKey(box, holdDismissType(box.holdRefusedSlot, box.holdRefusedSource)))) || 0;
    return at > 0 && now - at < HOLD_DISMISS_MS;
  } catch { return false; }
}
