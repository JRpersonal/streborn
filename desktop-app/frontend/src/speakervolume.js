// speakervolume.js: the one write path of every volume slider in the app, and
// what is known of each speaker's level (speakerlevels.js).
//
// The music slider, a stereo pair's, the group's, a speaker's own under Levels
// and the one in the speaker settings can all move the same speaker. Each used
// to have a throttle of its own, so a level waiting in one could land after a
// newer one from another and turn the speaker back up (#2929).

import { BoxSettings, SetBoxVolume } from './api.js';
import { makePerHostThrottle } from './pairVolume.js';
import { createSpeakerLevels } from './speakerlevels.js';

export const setSpeakerVolume = makePerHostThrottle(
  (...args) => SetBoxVolume(...args),
  (...args) => speakerLevels.heard(...args),
);

export const speakerLevels = createSpeakerLevels({
  read: (...args) => BoxSettings(...args),
  write: setSpeakerVolume,
});
