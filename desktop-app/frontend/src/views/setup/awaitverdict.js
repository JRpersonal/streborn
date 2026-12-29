// views/setup/awaitverdict.js: what the stick wait (await.js) says about the
// speaker it found on the home network, once the polls for one pass are in.
//
// Pure logic, no DOM and no bindings, so vitest covers it (vitest.config.js).

import { STR_RESTART_BUDGET_MS } from './strrestart.js';

// How long a speaker that just appeared may stay quiet before the wait stops
// calling it "still booting". A normal start-up takes about a minute.
export const AWAIT_GRACE_MS = 90 * 1000;

// strRestartingSince returns when the candidate went quiet as an STR speaker,
// or null when it is not one. Discovery turns an STR speaker whose agent stayed
// silent for a few minutes into a stock record with strNotRunning set, and the
// restart tracker (strrestart.js) remembers every speaker seen running STR that
// went quiet in this wait. Either one means the speaker on screen is an STR
// speaker restarting, not a stock speaker that skipped the stick (#2096: a
// stick boot of an STR speaker took 226 s, and the red "started without the
// stick" text, which says to switch it off, showed for 80 of them).
export function strRestartingSince({ cand, tracker, firstSeenOnNetwork }) {
  if (!cand || !cand.host) return null;
  const rec = tracker && tracker.boxes ? tracker.boxes[cand.host] : null;
  if (rec && rec.downAt != null) return rec.downAt;
  if (cand.strNotRunning) return firstSeenOnNetwork || 0;
  return null;
}

// timeoutMessageKey picks what the wait says once its time is up. onlyStr: the
// last search that found any speaker found only ones that run STR. Then the
// network is fine and "I couldn't find your speaker, check the Wi-Fi password"
// sent an owner looking in the wrong place: the stick was plugged into a
// running STR speaker, which reads it only when it starts (#2734).
export function timeoutMessageKey({ lastSeenState, onlyStr }) {
  if (['no-stick', 'firmware', 'booting', 'silent', 'str-restarting'].includes(lastSeenState)) {
    return 'setup.awaitTimeoutWasOnNetwork';
  }
  return onlyStr ? 'setup.awaitTimeoutOnlyStr' : 'setup.awaitTimeoutNeverSeen';
}

// onlyStrSpeakers reads one search: true when every speaker in it runs STR,
// false when one does not, null when it found none (nothing learned).
export function onlyStrSpeakers(list) {
  const found = (list || []).filter((b) => b && b.host);
  return found.length ? found.every((b) => b.kind === 'str') : null;
}

// stockCandidateVerdict classifies a speaker the wait found on the network:
//   'ready'          SSH is open, the install can start,
//   'str-restarting' it runs STR and is restarting, likely reading the stick;
//                    neutral until STR_RESTART_BUDGET_MS is used up,
//   'booting'        just appeared, or answered a moment ago and went quiet,
//   'silent'         listed, but its Bose port never answered,
//   'firmware'       its firmware is too old or unreadable,
//   'no-stick'       current firmware, SSH closed: it started without the stick.
// fw is the GetBoxFirmware answer (null when it did not answer), now and the
// two timestamps are milliseconds.
export function stockCandidateVerdict({ cand, fw, sshOk, now, firstSeenOnNetwork, lastAnsweredBosePort, tracker }) {
  if (sshOk) return 'ready';
  const since = strRestartingSince({ cand, tracker, firstSeenOnNetwork });
  if (since != null && (now - since) < STR_RESTART_BUDGET_MS) return 'str-restarting';
  if ((now - firstSeenOnNetwork) < AWAIT_GRACE_MS) return 'booting';
  if (!fw) {
    if (lastAnsweredBosePort && (now - lastAnsweredBosePort) < AWAIT_GRACE_MS) return 'booting';
    return 'silent';
  }
  if (fw.outdated || !fw.short) return 'firmware';
  return 'no-stick';
}
