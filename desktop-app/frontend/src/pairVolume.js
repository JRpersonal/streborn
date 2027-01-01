// One volume control for a stereo pair (idea #1093).
//
// A live pair is two speakers playing one programme, left and right. The music
// view's slider used to move only the half that happened to be selected, so
// turning the pair down meant selecting each half in turn and matching them by
// ear, and the group panel deliberately leaves pair halves out (a pair is not a
// group the user can add to or take apart there). The phone remote already
// offers a "Pair" scope that moves both; this is the desktop's version of it.
//
// While a pair half is selected the main slider acts on the pair:
//   - it READS the louder half, like the phone's pair scope and the group
//     slider, because that is how loud the room actually is. Halves at 40 and
//     36 read 40, not 38.
//   - it MOVES both halves by the same offset, each from its own level, the way
//     the group slider does (#401, speakerlevels.js). Halves that are
//     deliberately set apart keep that spacing, and a half that does not answer
//     is left where it is.
//
// Stereo balance is NOT touched: it is a read-out (see multiroom.js), and the
// relative levels of the two halves are left exactly as the user set them.
//
// Pure apart from the throttle's call into the supplied function, so the logic
// is covered by pairvolume.test.js without a DOM or bindings.

import { stereoPairsOf, pairMemberBoxes, inStereoPair, stereoPairKey } from './groups.js';

// pairVolumeTarget returns {pair, key, halves} when the selected speaker is half
// of a live stereo pair whose two halves are both discovered, otherwise null.
// halves are in LEFT/RIGHT order. A pair with only one half on the network gets
// no pair control: the slider then moves the one speaker that is there, which
// is what it did before, rather than pretending to move two.
export function pairVolumeTarget(selected, zoneLive, boxes) {
  if (!selected || selected.kind === 'stock') return null;
  const pair = stereoPairsOf(zoneLive || {}).find(p => inStereoPair(selected, p)) || null;
  if (!pair) return null;
  const seen = new Set();
  const halves = [];
  for (const { box } of pairMemberBoxes(pair, boxes)) {
    if (!box || box.kind === 'stock' || !box.host || seen.has(box.host)) continue;
    seen.add(box.host);
    halves.push(box);
  }
  if (halves.length < 2) return null;
  const key = stereoPairKey(pair) || halves.map(b => b.host).sort().join('+');
  return { pair, key, halves };
}

// pairShownLevel is the level the pair slider shows: the louder half. null when
// neither half answered.
export function pairShownLevel(levels) {
  const vals = Object.values(levels || {}).filter(v => typeof v === 'number' && v >= 0);
  return vals.length ? Math.max(...vals) : null;
}

// makePerHostThrottle is the one-in-flight throttle the music slider uses, kept
// per speaker. The shared app-wide throttle holds ONE pending call, so feeding
// it two halves in turn would drop whichever half was queued first and leave it
// behind. Here each host collapses its own burst to its latest level, and the
// two halves never wait for each other.
//
// touchedSince(at) says whether a write is still out or waiting, or was sent or
// answered at or after that time: a level read from a speaker since then may be
// one the user has already moved past. With a host it says so for that speaker
// alone: a level just sent to one says nothing about the others.
//
// mark(host) changes with every level sent to that speaker: a read that had
// another mark when it was asked may be older.
//
// idle(host) resolves once nothing is on its way to that speaker.
//
// open(host) is the level that is on its way to that speaker and since when, or
// null.
//
// note(host, level, port) hears every level as it is asked for, and null when
// the newest one for that speaker was not taken: its level is then unknown.
export function makePerHostThrottle(fn, note = () => {}) {
  const slots = new Map();
  let lastAt = 0;
  const fire = async (host, args) => {
    const slot = slots.get(host);
    slot.inFlight = true;
    slot.open = { at: Date.now(), level: args[2] };
    try {
      await fn(...args);
    } catch (e) {
      console.warn('volume update failed', e);
      if (!slot.pending) note(host, null, args[1]);
    } finally {
      slot.inFlight = false;
      lastAt = Date.now();
      slot.at = lastAt;
      if (slot.pending) {
        const next = slot.pending;
        slot.pending = null;
        fire(host, next);
      } else {
        slot.idle.splice(0).forEach((done) => done());
      }
    }
  };
  const send = (...args) => {
    const host = args[0];
    lastAt = Date.now();
    note(host, args[2], args[1]);
    if (!slots.has(host)) slots.set(host, { inFlight: false, pending: null, at: 0, open: null, mark: 0, idle: [] });
    const slot = slots.get(host);
    slot.at = lastAt;
    slot.mark++;
    if (slot.inFlight) { slot.pending = args; return; }
    fire(host, args);
  };
  send.touchedSince = (at, host) => {
    if (host === undefined) return lastAt >= at || [...slots.values()].some((slot) => slot.inFlight);
    const slot = slots.get(host);
    return !!slot && (slot.at >= at || slot.inFlight);
  };
  send.mark = (host) => (slots.has(host) ? slots.get(host).mark : 0);
  send.idle = (host) => new Promise((done) => {
    const slot = slots.get(host);
    if (slot && slot.inFlight) slot.idle.push(done);
    else done();
  });
  send.open = (host) => (slots.has(host) && slots.get(host).inFlight ? slots.get(host).open : null);
  return send;
}
