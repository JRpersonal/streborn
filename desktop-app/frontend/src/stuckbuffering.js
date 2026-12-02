// A preset key whose stream never starts (#1077).
//
// A stereo pair whose follower could not decode the first frame left the lead
// speaker in BUFFERING_STATE for good, and the active tile said
// "stream starting ..." forever. This decides when that label turns into an
// error: the same key has been BUFFERING continuously for STUCK_BUFFERING_MS
// and never reached PLAY in that stretch. Pure, so the timing is testable.
// A Spotify key gets a grace for the agent's own retry first (#2228, below).

export const STUCK_BUFFERING_MS = 30000;

// nextStuckBuffering takes the previous tracker (or null), the active key
// (any string naming speaker + slot, or null when no tile is active), the
// speaker's playStatus and the current time. It returns the new tracker and
// whether the key has JUST become stuck (true once per episode, so the caller
// sets its error once instead of on every poll).
export function nextStuckBuffering(prev, key, playState, now) {
  if (!key || playState !== 'BUFFERING_STATE') {
    // Playing, paused, stopped, standby, or no active tile: the episode ends.
    return { tracker: null, stuck: false };
  }
  if (!prev || prev.key !== key) {
    return { tracker: { key, since: now, reported: false }, stuck: false };
  }
  if (!prev.reported && now - prev.since >= STUCK_BUFFERING_MS) {
    return { tracker: { ...prev, reported: true }, stuck: true };
  }
  return { tracker: prev, stuck: false };
}

// The 30 s mark on a Spotify key is not the end of the story (#2228). The
// speaker itself gives up on a start that never got its first frame about a
// minute after the press (a stereo pair whose second speaker could not decode
// it: ERROR_SLAVE_PLAYBACK_FAILURE), and the agent then recalls the key on its
// own (maybeRePush, or the stuck-buffering rescue when the speaker stays in
// BUFFERING). Field trace, ST10 pair, v1.11.0: press 08:13:40, red "press the
// key again" from about 08:14:11, speaker gave up 08:14:44, agent recalled
// 08:14:46, music from 08:14:50. The red line told the owner to do what STR
// was about to do anyway, and read as a failure of a press that ended up
// playing. So a Spotify key first shows that STR is trying again, and only a
// retry that has not got it playing within SPOTIFY_RETRY_GRACE_MS turns red.
//
// The grace covers the slowest recovery: the speaker's own timeout (about 30 s
// after the mark), the rescue's 12 s re-check, and the recall it then runs.
export const SPOTIFY_RETRY_GRACE_MS = 90000;

// agentRetriesKey says whether the agent brings this key back by itself when
// the speaker drops its start: only a Spotify key is recalled cleanly
// (resume_standby.go, spotify_stuck_buffer.go). A radio key's stuck start has
// no such rescue and keeps the error at once.
export function agentRetriesKey(preset) {
  return !!preset && preset.type === 'spotify';
}

// retryPending says whether a key's retry mark (the time its grace ends, or
// undefined) is still running at now.
export function retryPending(until, now) {
  return typeof until === 'number' && now < until;
}

// anyRetryPending says whether any key of the map (slot -> grace end) still
// waits for the agent's retry. The status poll stays on its fast cadence while
// one does, so the key turns green within one poll of the music starting
// instead of up to the idle cadence later.
export function anyRetryPending(retrying, now) {
  if (!retrying) return false;
  return Object.values(retrying).some((until) => retryPending(until, now));
}

// retriesRunOut lists the slots whose grace ended without the key playing.
// Those turn into the plain "did not start" error.
export function retriesRunOut(retrying, now) {
  if (!retrying) return [];
  return Object.keys(retrying)
    .filter((slot) => !retryPending(retrying[slot], now))
    .map((slot) => Number(slot));
}
