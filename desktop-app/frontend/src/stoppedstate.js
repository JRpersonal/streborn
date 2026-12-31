// stoppedstate.js: how the desktop draws a speaker that is awake, has a source
// selected and reports STOP_STATE (discussion #1526).
//
// Forming a pair or group out of standby wakes the master, the firmware
// resumes its last station and the quiet wake stops it again. The master is
// then on, on that station, and stopped: nothing plays. The app had no picture
// for that state. It drew the pause bars in the green "now playing" colour, no
// state word, the song title from the brief resume and a lit preset key, so a
// stopped speaker read as "paused on key 1". It is "stopped", the word the
// phone remote already uses, never "standby": a group master really is on and
// cannot be put to standby without dissolving the group.

import { PAUSE_ICON, PLAY_ICON, STOP_ICON } from './glyphs.js';
import { escapeHtml } from './utils.js';

// nowStateLabel picks the state word (an i18n key, '' for none) and the bar's
// class for a play state and an upper-cased source. An explicit STOP_STATE on a
// real source is "stopped"; with no source (standby, nothing selected) the
// older branches stand. Bluetooth and AirPlay are digital streams the firmware
// does see end, so their STOP_STATE is "stopped" too.
export function nowStateLabel(ps, srcU) {
  if (ps === 'PLAY_STATE') return { key: 'status.playing', cls: 'play' };
  if (ps === 'BUFFERING_STATE') return { key: 'status.buffering', cls: 'buf' };
  if (ps === 'PAUSE_STATE') return { key: 'status.paused', cls: 'idle' };
  if (ps === 'STOP_STATE' && srcU && srcU !== 'STANDBY' && srcU !== 'INVALID_SOURCE' && !isAnalogueInput(srcU)) {
    return { key: 'status.stopped', cls: 'idle' };
  }
  if (srcU === 'STANDBY') return { key: 'status.standby', cls: 'idle' };
  return { key: '', cls: 'idle' };
}

// stateLineHTML draws the bar's line when it has only a state word to say, no
// title. data-state names a standby line, so UI 2.0 can leave the word out of
// sight while the speaker's row says it already (shell2.css, #2896).
export function stateLineHTML(words, key) {
  return `<span class="muted"${key === 'status.standby' ? ' data-state="standby"' : ''}>${escapeHtml(words)}</span>`;
}

// isAnalogueInput says whether an upper-cased source is an analogue input:
// AUX, or LOCAL (a Cinemate's AUX socket, a Wave's own CD, radio or Aux). The
// firmware cannot tell whether sound flows through one, so its STOP_STATE says
// nothing about the audio. The bar keeps the "active" line it always drew for
// them rather than calling a playing record player "stopped".
const ANALOGUE_INPUTS = new Set(['AUX', 'LOCAL']);

export function isAnalogueInput(srcU) {
  return ANALOGUE_INPUTS.has(srcU);
}

// nowStateGlyph is the transport glyph in front of the now-playing line, so the
// state is not told by colour alone: a stop square for STOP_STATE, pause bars
// for PAUSE_STATE only, the play arrow otherwise. An analogue input in
// STOP_STATE keeps the play arrow that matches its "active" word.
export function nowStateGlyph(ps, srcU) {
  if (ps === 'STOP_STATE') return isAnalogueInput(srcU) ? PLAY_ICON : STOP_ICON;
  if (ps === 'PAUSE_STATE') return PAUSE_ICON;
  return PLAY_ICON;
}

// keepsLiveTitle says whether a play state may keep the cached live ICY title.
// Playing, starting and paused keep it. Any other REPORTED state (stopped,
// nothing selected) drops it: the agent already wipes its own copy a few
// seconds after the stream ends, and the app must not keep printing a song from
// a resume that lasted two seconds. An empty state is "not reported" and
// changes nothing.
export function keepsLiveTitle(ps) {
  if (!ps) return true;
  return ps === 'PLAY_STATE' || ps === 'BUFFERING_STATE' || ps === 'PAUSE_STATE';
}

// presetMayLight says whether the preset grid may light the key whose station
// is selected. A stopped speaker still reports the station's location, but the
// key is not playing. A key click's optimistic window still lights it at once,
// before the speaker has left STOP_STATE.
//
// An allow-list, not "anything but STOP_STATE" (#1763): after a Pandora key the
// speaker could not start, the firmware keeps now_playing on the Pandora item
// with no playStatus at all, and the key stayed lit with its station name as
// if it played. Only playing, starting and paused light a key; a missing state
// counts as stopped.
const LIT_STATES = new Set(['PLAY_STATE', 'BUFFERING_STATE', 'PAUSE_STATE']);

export function presetMayLight(ps, optimisticUntil, now) {
  return LIT_STATES.has(ps) || now < (optimisticUntil || 0);
}

// pressConfirmed says whether the status poll may end a key click's optimistic
// window: the speaker reports the clicked key's location AND plays it (#2722).
// A woken speaker reports the location a moment before it starts, and ending
// the window on the location alone turned the key dark just then.
export function pressConfirmed(loc, pressedLocation, ps) {
  return !!loc && loc === pressedLocation && LIT_STATES.has(ps);
}
