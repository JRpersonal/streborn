// playmodeinuse.js: the shuffle and repeat that are in use on the speaker, as
// its agent's GET /api/queue answer tells them, for the controls that show
// them: the player's queue row (More in the UI 2.0 preview) and the Library's
// folder bar.
//
// Two reports on one speaker (discussions #2269 and #2376):
//   - A single library track played on its own loops on Repeat-one, but More
//     showed no repeat control for it at all: the row was drawn only while a
//     folder queue ran.
//   - The Library's buttons showed the mode read when the Library opened, so
//     after a key started a folder (which drops a sticky Repeat-one for a
//     folder of many tracks, #2269) or a track, they said something other
//     than what played.
//   - After that, a lone track looping on a sticky Repeat-all showed
//     Repeat-one in More and Repeat-all in the Library (follow-up): both now
//     draw through shownRepeat below.
//
// A lone track is a list of one: "one" and "all" both play it again at its
// end (internal/webui/singletrackend.go). So its control offers just off and
// Repeat-one, and shows a sticky "all" as Repeat-one, which is what it does to
// that track.

import { agentLoneFile } from './utils.js';

const repeatWord = (r) => (r === 'all' || r === 'one' ? r : 'off');

// playModeInUse is { shuffle, repeat } as the speaker uses it now: the running
// folder queue's own while one runs, otherwise the sticky mode (the one the
// next start takes and a lone track obeys), which an agent marks with
// mode_sticky. An older agent's idle answer carries the idle queue's leftovers
// instead, which can differ from the sticky mode: null then, as for no answer.
export function playModeInUse(queue) {
  if (!queue || typeof queue !== 'object') return null;
  if (!queue.active && queue.mode_sticky !== true) return null;
  return { shuffle: !!queue.shuffle, repeat: repeatWord(queue.repeat) };
}

// loneRepeatShown says whether the player offers repeat for a lone library
// track: the agent says a file plays on its own, that its end watch follows it
// (watched: the watch is what plays it again), and the speaker's own location
// is that file. decodedLocation is the location with an agent relay wrapper
// taken off.
export function loneRepeatShown(queue, location, decodedLocation) {
  const f = agentLoneFile(queue);
  if (!f || f.watched !== true || queue.mode_sticky !== true) return false;
  return !!location && (f.url === location || f.url === decodedLocation);
}

// loneRepeatMode is what repeat does to a lone track: 'one' for "one" and
// "all", 'off' otherwise.
export function loneRepeatMode(repeat) {
  return repeatWord(repeat) === 'off' ? 'off' : 'one';
}

// nextLoneRepeat is the mode a press on a lone track's repeat sends: off and
// Repeat-one, never Repeat-all.
export function nextLoneRepeat(repeat) {
  return loneRepeatMode(repeat) === 'off' ? 'one' : 'off';
}

// shownRepeat is the repeat a control draws: what it does to what plays. A
// lone track shows loneRepeatMode, anything else the mode itself. The player's
// queue row (More) and the Library's folder bar both draw through it, so they
// never show two different modes for one stream: a sticky Repeat-all looped a
// lone track as Repeat-one in More while the Library still said Repeat-all
// (#2376 follow-up).
export function shownRepeat(repeat, lone) {
  return lone ? loneRepeatMode(repeat) : repeatWord(repeat);
}

// nextRepeat is the mode a press on a repeat control sends: off, Repeat-all,
// Repeat-one in turn, and for a lone track off and Repeat-one only, so every
// press changes what the control shows.
export function nextRepeat(repeat, lone) {
  if (lone) return nextLoneRepeat(repeat);
  const r = repeatWord(repeat);
  return r === 'off' ? 'all' : r === 'all' ? 'one' : 'off';
}
