import { describe, it, expect } from 'vitest';
import { appMustReapplyWakeVolume } from './wakevolume.js';

describe('appMustReapplyWakeVolume', () => {
  // #2181: a v1.13.0 ST20 with a start volume of 30 kept the 19 the app's
  // slider had sent two minutes before the play, because the app sent it
  // again ahead of the agent's own restore.
  it('leaves the level to an agent that restores it itself', () => {
    for (const v of ['v1.13.0', '1.13.0', 'v1.14.0', '1.13.1-3-gabcdef', 'v2.0.0']) {
      expect(appMustReapplyWakeVolume(v)).toBe(false);
    }
  });

  it('still sends the level to an older agent', () => {
    for (const v of ['v1.12.1', '1.12.0', 'v1.1.2', 'v0.9.40']) {
      expect(appMustReapplyWakeVolume(v)).toBe(true);
    }
  });

  it('treats an unknown version and an unstamped build as current', () => {
    for (const v of ['', null, undefined, 'dev', '1.0.0', 'v1.0.0']) {
      expect(appMustReapplyWakeVolume(v)).toBe(false);
    }
  });
});
