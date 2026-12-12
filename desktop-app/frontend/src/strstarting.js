// strstarting.js: a speaker that runs STR and is still starting up (#2096).
//
// While a speaker that already runs STR restarts (power cut, a stick left in
// it, an agent restart), its Bose firmware answers a minute or two before the
// STR agent does. Discovery then hands in a record whose agent is silent: an
// STR record marked strSilent, or, once the silence has lasted its full window
// (or the speaker was off long enough before), a stock record marked
// strNotRunning. The sidebar said "STR not running" in amber for that whole
// minute, while the setup panel next to it rightly said the speaker was still
// starting. A tester read that as a fault.
//
// This module remembers, per speaker, since when its agent has been silent
// while the speaker itself answers, and only when that silence began at a
// moment the app saw: the speaker came back (it was offline or not reachable)
// or its agent stopped answering. Inside the startup window such a speaker is
// "starting"; past it, "STR not running" stands as before. A speaker already silent when the app first sees it is not called
// starting when discovery has already degraded it (strNotRunning: silent for
// at least two minutes); one still counted as STR (strSilent) is, as the UI 2.0
// speaker list has always said.
//
// main.js folds every discovery pass in (noteStrStarting); speakertile.js asks
// isStrStarting for the flag every speaker list reads.

// How long after its silence began a speaker counts as starting. An ordinary
// restart brings the agent back within two minutes; one that reads an install
// stick at start-up takes about three and a half (field bundle #2096).
export const STR_STARTING_WINDOW_MS = 4 * 60 * 1000;

// phaseOf reads one discovery record: 'down' (not answering at all),
// 'silent' (the speaker answers, the STR agent STR once ran on does not),
// 'answering' (the agent answers) or '' (a plain Bose original, nothing to
// remember).
export function phaseOf(b) {
  if (!b || !b.host) return '';
  if (b.offline || b.unreachable) return 'down';
  // Every record that is not stock counts as STR, as everywhere else in the
  // app (speakertile.js, speaker.js): the kind's spelling is not relied on.
  if (b.kind === 'stock') return b.strNotRunning ? 'silent' : '';
  return b.strSilent ? 'silent' : 'answering';
}

export function newStrStartingTracker() {
  return { boxes: {} };
}

// trackStrStarting folds one discovery pass (list) seen at now into tracker.
// A speaker missing from a pass keeps what it had: discovery serves a speaker
// that stopped answering as not reachable for a while, and a quick refresh of
// the known speakers may leave one out without it having gone anywhere.
export function trackStrStarting(tracker, list, now) {
  for (const b of list || []) {
    const phase = phaseOf(b);
    if (!b || !b.host) continue;
    const prev = tracker.boxes[b.host];
    if (!phase) { delete tracker.boxes[b.host]; continue; }
    if (phase !== 'silent') { tracker.boxes[b.host] = { phase, since: null }; continue; }
    let since;
    if (prev && prev.phase === 'silent') since = prev.since;
    else if (prev) since = now;
    else since = b.kind !== 'stock' ? now : null;
    tracker.boxes[b.host] = { phase, since };
  }
  return tracker;
}

// strStartingIn says whether the speaker of record b is starting up, by
// tracker, at now.
export function strStartingIn(tracker, b, now) {
  if (phaseOf(b) !== 'silent') return false;
  const rec = tracker && tracker.boxes[b.host];
  if (!rec || rec.phase !== 'silent' || typeof rec.since !== 'number') return false;
  return now - rec.since < STR_STARTING_WINDOW_MS;
}

// The app's own tracker, fed by main.js on every discovery pass.
const shared = newStrStartingTracker();

export function noteStrStarting(list, now = Date.now()) {
  trackStrStarting(shared, list, now);
}

export function isStrStarting(b, now = Date.now()) {
  return strStartingIn(shared, b, now);
}
