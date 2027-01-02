// views/setup/strstick.js: a stick in a speaker that runs STR and has not
// restarted with it (#2734).
//
// The stick wait (await.js) looks for a speaker WITHOUT STR. An owner whose
// speakers all ran STR put the stick into one of them and read "still looking
// for your speaker" for five minutes, then a red text, although the app saw the
// speaker from the first search on and its agent reported the stick all along.
// This module keeps what the speakers' agents say about a stick, so the wait
// can name that speaker at once.
//
// The version ON the stick is not known here: an agent reports the stick's
// version only for a start that read it (run.sh's mark), never for a stick that
// was plugged in since.
//
// Pure logic, no DOM and no bindings, so vitest covers it (vitest.config.js).

import { boxIsPi } from '../../boxstate.js';
import { neverReadsStick } from '../../utils.js';
import { STR_RESTART_BUDGET_MS, strAnswering } from './strrestart.js';

// How often one speaker is asked at most, however fast the searches are.
export const STICK_ASK_MS = 10 * 1000;

export function newStickWatch() {
  return { asked: {}, told: {} };
}

// strToAsk returns the STR speakers whose agent is to be asked on this pass. A
// speaker that stopped answering loses its last answer: after a restart only a
// new one counts. A Raspberry Pi speaker has no setup stick.
export function strToAsk(watch, list, now) {
  const due = [];
  for (const b of list || []) {
    if (!b || !b.host) continue;
    if (!strAnswering(b) || boxIsPi(b)) { delete watch.asked[b.host]; continue; }
    const rec = watch.asked[b.host];
    if (!rec || now - rec.at >= STICK_ASK_MS) due.push(b);
  }
  return due;
}

const uptime = (agent) => {
  const n = parseInt(agent && agent.uptimeSec, 10);
  return Number.isFinite(n) && n >= 0 ? n : null;
};

// noteAgent keeps an answer of /api/agent/version (null: no answer, the last
// one stands). When the speaker restarted with a stick in it between two
// answers, and no search saw it gone, it returns the version it ran before.
export function noteAgent(watch, host, agent, now) {
  const prev = watch.asked[host];
  if (!agent || typeof agent !== 'object') {
    watch.asked[host] = { at: now, agent: prev ? prev.agent : null };
    return null;
  }
  watch.asked[host] = { at: now, agent };
  const was = uptime(prev && prev.agent);
  const is = uptime(agent);
  if (was == null || is == null || is >= was || agent.usbStick !== 'present') return null;
  return { before: String(prev.agent.version || '') };
}

// stickHolders lists the STR speakers in this search that have a stick in
// them: { box, version, read }. read: their last start read STR's files from
// it. A model that never reads a stick is left out, a restart would not help.
export function stickHolders(watch, list) {
  const out = [];
  for (const b of list || []) {
    if (!b || !b.host || !strAnswering(b) || boxIsPi(b)) continue;
    const agent = (watch.asked[b.host] || {}).agent;
    if (!agent || agent.usbStick !== 'present' || neverReadsStick(b, agent)) continue;
    out.push({ box: b, version: String(agent.version || b.version || ''), read: String(agent.stickRead) === 'true' });
  }
  return out;
}

// noStickAnywhere: every STR speaker in this search said that no stick is in
// it. One that did not answer, or is too old to say, makes this false.
export function noStickAnywhere(watch, list) {
  const str = (list || []).filter((b) => b && b.host && b.kind === 'str' && !boxIsPi(b));
  return str.length > 0 && str.every((b) => ((watch.asked[b.host] || {}).agent || {}).usbStick === 'absent');
}

// markTold remembers the speakers the wait has named, with the name it used.
export function markTold(watch, holders, nameOf) {
  for (const h of holders) watch.told[h.box.host] = nameOf(h.box);
}

// toldRestarting is the named speaker that has gone quiet since: most likely
// its owner unplugged it, as the text says. Null when there is none, or once
// the time a restart may take is used up.
export function toldRestarting(watch, tracker, now) {
  for (const [host, name] of Object.entries(watch.told)) {
    const rec = tracker.boxes[host];
    if (rec && rec.downAt != null && now - rec.downAt < STR_RESTART_BUDGET_MS) return { host, name, downAt: rec.downAt };
  }
  return null;
}
