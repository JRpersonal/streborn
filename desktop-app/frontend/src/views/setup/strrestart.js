// views/setup/strrestart.js: a stick prepared for a NEW speaker that went into
// a speaker which already runs STR (#2096).
//
// The stick wait (await.js) looks for a stock speaker when no target is picked,
// and an STR speaker is ignored on purpose. An owner who put the install stick
// into a speaker that already ran STR and restarted it watched the wait run out
// into "the stick wasn't read at start-up" in red, while the speaker was
// running STR again. This module tells that case apart from the discovery
// lists the wait polls anyway, so the wait can say what happened. Whether the
// speaker actually READ the stick is the agent's to say (stickRead on
// /api/agent/version, #2597): a stick in the speaker plus a fresh boot is not
// proof, a GPT stick with STR's files behind an EFI partition went unread.
//
// Pure logic, no DOM and no bindings, so vitest covers it (vitest.config.js).

// How long a speaker that went silent mid-wait is waited for beyond the usual
// six minutes. A speaker restarting with an install stick in it took about
// three and a half (field bundle #2096, from power cut to answering again).
export const STR_RESTART_BUDGET_MS = 5 * 60 * 1000;

// How much longer the speaker may have been up than the app has seen it gone.
// Discovery notices a silent speaker a poll or two late, and the power cut
// comes before that. A speaker that never restarted has been up for hours.
const UPTIME_SLACK_SEC = 180;

// strAnswering: the list says the STR agent answered on this pass.
export function strAnswering(b) {
  return !!(b && b.kind === 'str' && !b.offline && !b.unreachable && !b.strSilent);
}

// newStrRestartTracker is the per-wait memory: every speaker seen running STR,
// with the version it ran, and since when it is gone (null while it answers).
export function newStrRestartTracker() {
  return { boxes: {} };
}

// trackStrRestarts folds one discovery pass into the tracker and returns the
// speakers that came back: seen running STR, then gone or silent, and now
// answering as STR again. Each comes with the version it ran before.
//
// A speaker that is already silent the first time it is seen (degraded to
// "STR not running" before the wait began) is tracked as well: if the stick
// brings it back, that is the same story.
export function trackStrRestarts(tracker, list, now) {
  const back = [];
  const present = new Set();
  for (const b of list || []) {
    if (!b || !b.host) continue;
    present.add(b.host);
    const rec = tracker.boxes[b.host];
    if (strAnswering(b)) {
      if (rec && rec.downAt != null) {
        back.push({ box: b, before: rec.version || '', downAt: rec.downAt });
      } else {
        tracker.boxes[b.host] = { version: b.version || (rec && rec.version) || '', downAt: null, upSeen: true };
      }
      continue;
    }
    if (rec) {
      if (rec.downAt == null) rec.downAt = now;
      continue;
    }
    if (b.strNotRunning || (b.kind === 'str' && (b.offline || b.unreachable || b.strSilent))) {
      tracker.boxes[b.host] = { version: b.version || '', downAt: now, upSeen: false };
    }
  }
  // A speaker that dropped off the list altogether is gone as well.
  for (const [host, rec] of Object.entries(tracker.boxes)) {
    if (!present.has(host) && rec.downAt == null) rec.downAt = now;
  }
  return back;
}

// markStrBackSettled ends a comeback that was looked at and is not ours, so it
// is not asked about again: the speaker counts as answering from here on.
export function markStrBackSettled(tracker, host, version) {
  const rec = tracker.boxes[host];
  if (!rec) return;
  rec.downAt = null;
  rec.upSeen = true;
  if (version) rec.version = version;
}

// strRestartDeadline is the wait's deadline, moved out while a speaker that was
// seen answering STR during THIS wait has gone silent: it is most likely the
// speaker the stick went into, restarting, and it needs longer than the
// remaining minutes (field bundle #2096: the wait ran out half a minute before
// the speaker answered again). wantedHost limits it to the picked speaker.
export function strRestartDeadline(tracker, deadline, wantedHost) {
  let out = deadline;
  for (const [host, rec] of Object.entries(tracker.boxes)) {
    if (!rec.upSeen || rec.downAt == null) continue;
    if (wantedHost && host !== wantedHost) continue;
    out = Math.max(out, rec.downAt + STR_RESTART_BUDGET_MS);
  }
  return out;
}

// stickOnStrVerdict decides about one comeback once the speaker's own
// /api/agent/version answered (agent; null when the call failed):
//   'retry'  the speaker did not answer yet, ask again on the next pass,
//   'ignore' not the stick's speaker: it reports no stick, or it has been up
//            far longer than it was gone (a discovery hiccup, no restart),
//   'show'   it restarted with a stick in it and runs STR.
export function stickOnStrVerdict({ agent, downAt, now }) {
  if (!agent || typeof agent !== 'object') return 'retry';
  if (String(agent.usbStick || '').trim() === 'absent') return 'ignore';
  const up = parseInt(agent.uptimeSec, 10);
  if (Number.isFinite(up) && up >= 0 && downAt != null) {
    const goneSec = Math.max(0, (now - downAt) / 1000);
    if (up > goneSec + UPTIME_SLACK_SEC) return 'ignore';
  }
  return 'show';
}

// stickOnStrMessage picks the text keys and values for the message. before is
// the version seen before the restart, now the one running now, stickRead the
// agent's own stickRead field. Only "true" lets the text say the speaker read
// the stick (#2597); "false", or an agent too old to report it, gets the text
// that says what was seen: a restart with the stick in, and the versions.
export function stickOnStrMessage({ name, before, now, stickRead }) {
  const b = String(before || '').trim();
  const n = String(now || '').trim();
  const vars = { name: name || 'SoundTouch', before: b || '?', now: n || '?' };
  const same = !b || !n || b === n;
  const read = String(stickRead || '').trim() === 'true';
  const key = same
    ? (read ? 'setup.awaitStickOnStrSame' : 'setup.awaitStickOnStrSameRestart')
    : (read ? 'setup.awaitStickOnStrChanged' : 'setup.awaitStickOnStrChangedRestart');
  return { key, vars: same ? { ...vars, now: n || b || '?' } : vars };
}
