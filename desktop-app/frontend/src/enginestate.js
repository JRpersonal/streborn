// enginestate.js: whether a speaker reports its Spotify engine missing, as the
// app last read it from the speaker (/api/agent/version goLibrespot).
//
// A key press on a speaker without the engine cannot reach Spotify. A speaker
// on the current agent says so itself (key outcome engine-missing, #2700); one
// still on an older agent answers "not-reachable", which sends the user to
// press again for nothing (discussion #2694). The app knows better whenever it
// has read the speaker's version, so the key note asks here.

import { BoxAgentVersion } from './api.js';
import { compareVerBuild } from './utils.js';

// ENGINE_STATE_TTL_MS is how long a reading counts. An update brings the
// engine back within minutes, so an old "missing" must not outlive it.
export const ENGINE_STATE_TTL_MS = 60 * 1000;

const readings = new Map(); // host -> { missing: bool, at: ms }
const pending = new Map(); // host -> Promise

// noteEngineState records what a version reading said about the engine.
export function noteEngineState(host, version, now = Date.now()) {
  if (!host || !version || typeof version !== 'object') return;
  const e = version.goLibrespot;
  if (e !== 'missing' && e !== 'present') return;
  readings.set(host, { missing: e === 'missing', at: now });
}

// engineMissingFor is true or false from a fresh reading, undefined without
// one.
export function engineMissingFor(host, now = Date.now()) {
  const r = readings.get(host);
  if (!r || now - r.at > ENGINE_STATE_TTL_MS) return undefined;
  return r.missing;
}

// refreshEngineState reads the speaker's version once (one request per
// speaker at a time) and resolves to engineMissingFor afterwards.
export function refreshEngineState(box) {
  if (!box || !box.host) return Promise.resolve(undefined);
  if (pending.has(box.host)) return pending.get(box.host);
  const p = Promise.resolve()
    .then(() => BoxAgentVersion(box.host, box.port || 0))
    .then((v) => { noteEngineState(box.host, v); })
    .catch(() => {})
    .then(() => {
      pending.delete(box.host);
      return engineMissingFor(box.host);
    });
  pending.set(box.host, p);
  return p;
}

// ENGINE_REFUSES_SINCE is the first agent that refuses a Spotify key at once
// when its engine is missing. An older one works through its retries first: a
// v1.22.2 speaker answered after 63 s, and the app heard of it at its next
// status poll (discussion #2694).
const ENGINE_REFUSES_SINCE = 'v1.22.3';

// ENGINE_CHECK_MAX_MS is how long a press waits for the speaker's version.
export const ENGINE_CHECK_MAX_MS = 2000;

// refuseKeyWithoutEngine throws what a current speaker answers when box runs
// an agent that cannot say it and reports its engine missing, so a Spotify key
// that cannot play is never sent. No answer in time leaves it to the last
// reading, and without one the press goes out as it always did.
export async function refuseKeyWithoutEngine(box, waitMs = ENGINE_CHECK_MAX_MS) {
  if (!box || !box.host) return;
  if (box.version && compareVerBuild(box.version, '', ENGINE_REFUSES_SINCE, '') >= 0) return;
  let timer;
  const late = new Promise((resolve) => { timer = setTimeout(resolve, waitMs); });
  await Promise.race([refreshEngineState(box), late]);
  clearTimeout(timer);
  if (engineMissingFor(box.host) === true) throw new Error('spotify-engine-missing');
}

// resetEngineStateForTest empties the cache.
export function resetEngineStateForTest() {
  readings.clear();
  pending.clear();
}
