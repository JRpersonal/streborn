// banners/dismiss.js: the per-speaker, per-warning dismissal the banners keep
// in localStorage ("warnDismiss:<speaker>:<type>"). Shared by the SSH reminder,
// the speaker issue banner and the UI 2.0 attention notes. Extracted from the
// main.js monolith.

import { holdDismissType } from '../utils.js';

const keyOf = (id, type) => 'warnDismiss:' + id + ':' + type;

// warnDismissKey: by device, so a new address does not bring a message back.
export function warnDismissKey(box, type) {
  return keyOf(box.deviceID || box.deviceId || box.host, type);
}

// warnDismissedAt is when it was dismissed (ms), 0 for never. Until 1.28 the
// key held the address instead of the device: such an entry goes over to the
// speaker that has the address now, and is not left for the next one there.
export function warnDismissedAt(box, type) {
  try {
    const key = warnDismissKey(box, type);
    const old = box.host ? keyOf(box.host, type) : key;
    if (old !== key) {
      const was = localStorage.getItem(old);
      if (was) {
        if (!localStorage.getItem(key)) localStorage.setItem(key, was);
        localStorage.removeItem(old);
      }
    }
    return Number(localStorage.getItem(key)) || 0;
  } catch { return 0; }
}

export function warnDismissed(box, type) {
  return warnDismissedAt(box, type) > 0;
}

export function dismissWarn(box, type, at = Date.now()) {
  try { localStorage.setItem(warnDismissKey(box, type), String(at)); } catch {}
}

// HOLD_DISMISS_MS is how long a dismissed refused long press stays away: as
// long as the speaker reports one (internal/webui heldRefusalWindow).
const HOLD_DISMISS_MS = 60 * 60 * 1000;

// holdDismissed: this speaker's refused long press was dismissed and is still
// the one the speaker reports.
export function holdDismissed(box, now = Date.now()) {
  const at = warnDismissedAt(box, holdDismissType(box.holdRefusedSlot, box.holdRefusedSource));
  return at > 0 && now - at < HOLD_DISMISS_MS;
}
