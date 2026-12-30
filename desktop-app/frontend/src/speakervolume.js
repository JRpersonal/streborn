// speakervolume.js: the one write path of every volume slider in the app.
//
// The music slider, a stereo pair's, the group's, a speaker's own under Levels
// and the one in the speaker settings can all move the same speaker. Each used
// to have a throttle of its own, so a level waiting in one could land after a
// newer one from another and turn the speaker back up (#2929).

import { SetBoxVolume } from './api.js';
import { makePerHostThrottle } from './pairVolume.js';

let watcher = null;
export const setSpeakerVolume = makePerHostThrottle(
  (...args) => SetBoxVolume(...args),
  (host, level) => { if (watcher) watcher(host, level); },
);

// watchSpeakerVolume names the one listener for every level sent from any
// slider (host, level), with level null when the speaker did not take it.
export function watchSpeakerVolume(fn) { watcher = fn; }
