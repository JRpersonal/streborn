// enginestate.js: whether a speaker reports its Spotify engine missing, as the
// app last read it from the speaker (/api/agent/version goLibrespot).
//
// A key press on a speaker without the engine cannot reach Spotify. A speaker
// on the current agent says so itself (key outcome engine-missing, #2700); one
// still on an older agent answers "not-reachable", which sends the user to
// press again for nothing (discussion #2694). The app knows better whenever it
// has read the speaker's version, so the key note asks here.

import { BoxAgentVersion } from './api.js';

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

// resetEngineStateForTest empties the cache.
export function resetEngineStateForTest() {
  readings.clear();
  pending.clear();
}
