// wakevolume.js: whether the app still has to send its own volume after a
// play woke a speaker from standby (play.js reapplyDesiredVolume).
//
// Older agents put back the level from before standby after such a wake and
// lost a level set in the app while the speaker slept, so the app sent the
// slider's last level again right after the play. From v1.13.0 the agent does
// all of it itself in the wake's one restore write: a level set while the
// speaker slept, the level from before standby, or the start volume when one
// is configured (newplaywake.go, wakelevel.go). The app's own write then only
// gets in the way: it lands before that restore, with whatever the slider
// last sent (possibly minutes and several other volume changes ago), and the
// agent has to take it for a level somebody chose. An ST20 with a start
// volume of 30 kept the 19 the slider had sent two minutes earlier (#2181,
// bundle of 2026-12-09 09:48).

// AGENT_RESTORES_WAKE_LEVEL is the first agent version whose wake restore
// covers a level set in the app while the speaker slept.
const AGENT_RESTORES_WAKE_LEVEL = [1, 13, 0];

// versionParts reads "v1.13.0", "1.13.0" or "1.13.0-4-gabc" as [1, 13, 0], or
// null when it is no version.
function versionParts(v) {
  const m = /^v?(\d+)\.(\d+)\.(\d+)/.exec(String(v || '').trim());
  return m ? [Number(m[1]), Number(m[2]), Number(m[3])] : null;
}

// appMustReapplyWakeVolume reports whether the app sends its own level after a
// play woke the speaker. Only an agent known to be older than v1.13.0 needs
// it. An unknown version is a current agent (a play reaches only an STR
// speaker), and 1.0.0 is an unstamped development build of the current code.
export function appMustReapplyWakeVolume(version) {
  const have = versionParts(version);
  if (!have || (have[0] === 1 && have[1] === 0 && have[2] === 0)) return false;
  for (let i = 0; i < 3; i++) {
    if (have[i] !== AGENT_RESTORES_WAKE_LEVEL[i]) return have[i] < AGENT_RESTORES_WAKE_LEVEL[i];
  }
  return false;
}

// WAKE_VOLUME_REREAD_MS is when, after a play that switched a speaker on
// returned, the slider reads the speaker's level again. The agent puts the
// level back about two seconds after the play (the start volume, or the level
// from before standby), and a speaker that brings its own level back over that
// is set again within a few seconds more (newplaywake.go). Without these
// reads the slider kept the level from before standby until the next volume
// read came round, 5 to 10 s later (#2181).
export const WAKE_VOLUME_REREAD_MS = [3000, 6000];

// scheduleWakeVolumeRereads arms the reads of WAKE_VOLUME_REREAD_MS. Each one
// is skipped when another speaker was selected meanwhile (stillCurrent) or the
// user moved the slider since the play returned (touchedSince gets that
// moment): their level is the one to show then.
export function scheduleWakeVolumeRereads({ stillCurrent, touchedSince, read, schedule = setTimeout, now = Date.now }) {
  const since = now();
  for (const ms of WAKE_VOLUME_REREAD_MS) {
    schedule(() => {
      if (!stillCurrent() || touchedSince(since)) return;
      read();
    }, ms);
  }
}
