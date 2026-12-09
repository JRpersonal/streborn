import { describe, it, expect } from 'vitest';
import { appMustReapplyWakeVolume, scheduleWakeVolumeRereads, WAKE_VOLUME_REREAD_MS } from './wakevolume.js';

// A fake clock: schedule records the timers, run fires them in order.
function fakeTimers() {
  const timers = [];
  return {
    schedule: (fn, ms) => { timers.push({ fn, ms }); },
    run: () => timers.sort((a, b) => a.ms - b.ms).forEach(t => t.fn()),
    delays: () => timers.map(t => t.ms),
  };
}

describe('scheduleWakeVolumeRereads', () => {
  // #2181: after a preset switched an ST20 on, the slider showed the level
  // from before standby for 5 to 10 s although the speaker already played at
  // its start volume.
  it('reads the level about 3 s and 6 s after the play', () => {
    const clock = fakeTimers();
    let reads = 0;
    scheduleWakeVolumeRereads({
      stillCurrent: () => true, touchedSince: () => false, read: () => { reads++; },
      schedule: clock.schedule, now: () => 1000,
    });
    expect(clock.delays()).toEqual(WAKE_VOLUME_REREAD_MS);
    expect(WAKE_VOLUME_REREAD_MS).toEqual([3000, 6000]);
    clock.run();
    expect(reads).toBe(2);
  });

  it('leaves a level the user set after the play alone', () => {
    const clock = fakeTimers();
    let reads = 0;
    let touchedAt = 0;
    scheduleWakeVolumeRereads({
      stillCurrent: () => true,
      touchedSince: (since) => touchedAt >= since,
      read: () => { reads++; },
      schedule: clock.schedule, now: () => 1000,
    });
    touchedAt = 2500; // the user moved the slider after the play returned
    clock.run();
    expect(reads).toBe(0);
  });

  it('does not read once another speaker is selected', () => {
    const clock = fakeTimers();
    let reads = 0;
    scheduleWakeVolumeRereads({
      stillCurrent: () => false, touchedSince: () => false, read: () => { reads++; },
      schedule: clock.schedule, now: () => 1000,
    });
    clock.run();
    expect(reads).toBe(0);
  });
});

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
