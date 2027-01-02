import { describe, it, expect } from 'vitest';
import {
  applyPositionReading, hasClock, holdClock, releaseClock, resetProgress, shownSec, stopClock, wantsFastPoll, FAST_POLL_WINDOW_MS,
} from './trackprogress.js';
import { srcOf } from './test/source.js';

function fresh(key = 'loc|song', now = 1000) {
  const tp = { sec: 0, dur: 0, at: 0, key: '', resetAt: 0 };
  resetProgress(tp, key, now);
  return tp;
}

describe('applyPositionReading', () => {
  it('takes the length from the first reading after a track change', () => {
    const tp = fresh();
    expect(applyPositionReading(tp, { positionSec: 1, durationSec: 200 }, 'loc|song', 2000)).toBe(true);
    expect(tp).toMatchObject({ sec: 1, dur: 200, at: 2000 });
  });

  it('keeps the last reading when the speaker could not be asked', () => {
    const tp = fresh();
    applyPositionReading(tp, { positionSec: 10, durationSec: 200 }, 'loc|song', 2000);
    expect(applyPositionReading(tp, { positionSec: -1, durationSec: -1 }, 'loc|song', 7000)).toBe(false);
    expect(applyPositionReading(tp, null, 'loc|song', 7000)).toBe(false);
    expect(tp).toMatchObject({ sec: 10, dur: 200, at: 2000 });
  });

  it('keeps a known length through a momentary zero length', () => {
    const tp = fresh();
    applyPositionReading(tp, { positionSec: 10, durationSec: 200 }, 'loc|song', 2000);
    applyPositionReading(tp, { positionSec: 15, durationSec: 0 }, 'loc|song', 7000);
    expect(tp.dur).toBe(200);
    expect(tp.sec).toBe(15);
  });

  it('drops a reading that was taken for the previous track', () => {
    const tp = fresh('old|a');
    applyPositionReading(tp, { positionSec: 180, durationSec: 200 }, 'old|a', 2000);
    const keyAtStart = tp.key;
    resetProgress(tp, 'new|b', 3000);
    expect(applyPositionReading(tp, { positionSec: 181, durationSec: 200 }, keyAtStart, 3100)).toBe(false);
    expect(tp).toMatchObject({ sec: 0, dur: 0, key: 'new|b' });
  });

  it('does not run backwards on its own', () => {
    const tp = fresh();
    applyPositionReading(tp, { positionSec: 60, durationSec: 200 }, 'loc|song', 2000);
    expect(applyPositionReading(tp, { positionSec: 30, durationSec: 200 }, 'loc|song', 7000)).toBe(false);
    expect(applyPositionReading(tp, { positionSec: 30, durationSec: 0 }, 'loc|song', 7000)).toBe(false);
    expect(tp.sec).toBe(60);
  });

  it('leaves radio without a length', () => {
    const tp = fresh();
    applyPositionReading(tp, { positionSec: 5, durationSec: 0 }, 'loc|song', 6000);
    expect(tp.dur).toBe(0);
  });
});

// Issue #2253: the playing time was a clock nobody had read. For a phone over
// Bluetooth it counted up from the moment the app saw the source, and for
// STR's Spotify it showed the time since the speaker attached the stream.
describe('the playing time shows only what was read', () => {
  it('shows nothing between a track change and its first reading', () => {
    const tp = fresh();
    expect(hasClock(tp)).toBe(false);
    applyPositionReading(tp, { positionSec: 3, durationSec: 200, clock: 'speaker' }, 'loc|song', 2000);
    expect(hasClock(tp)).toBe(true);
  });

  it('never shows a time for a source without a position', () => {
    const tp = fresh('|Phone');
    for (const now of [2000, 7000, 12000]) {
      expect(applyPositionReading(tp, { positionSec: -1, durationSec: -1, clock: 'none' }, '|Phone', now)).toBe(false);
    }
    expect(hasClock(tp)).toBe(false);
  });

  it('keeps the clock through a "none" gap inside a track that has one', () => {
    const tp = fresh();
    applyPositionReading(tp, { positionSec: 40, durationSec: 200 }, 'loc|song', 2000);
    expect(applyPositionReading(tp, { positionSec: -1, durationSec: -1, clock: 'none' }, 'loc|song', 7000)).toBe(false);
    expect(hasClock(tp)).toBe(true);
    expect(tp).toMatchObject({ sec: 40, dur: 200, at: 2000 });
  });

  it('takes the first reading even when it is behind the reset', () => {
    // The first poll of a new track can land several seconds after the reset.
    const tp = fresh('loc|song', 1000);
    expect(applyPositionReading(tp, { positionSec: 1, durationSec: 200 }, 'loc|song', 9000)).toBe(true);
    expect(tp).toMatchObject({ sec: 1, at: 9000 });
  });

  it('hides again on the next track until that one is read', () => {
    const tp = fresh();
    applyPositionReading(tp, { positionSec: 40, durationSec: 200 }, 'loc|song', 2000);
    resetProgress(tp, '|Phone', 3000);
    expect(hasClock(tp)).toBe(false);
  });

  it('counts a record without a reset as read, as before', () => {
    expect(hasClock({ sec: 10, dur: 0, at: 5000 })).toBe(true);
    expect(hasClock({ sec: 10, dur: 0, at: 0 })).toBe(false);
  });
});

describe('the Spotify clock', () => {
  it('shows the position in the song and its length', () => {
    const tp = fresh('spotify|Song');
    applyPositionReading(tp, { positionSec: 85, durationSec: 236, seekable: false, clock: 'spotify' }, 'spotify|Song', 2000);
    expect(tp).toMatchObject({ sec: 85, dur: 236, seekable: false });
  });

  it('follows a jump back made in the Spotify app', () => {
    const tp = fresh('spotify|Song');
    applyPositionReading(tp, { positionSec: 120, durationSec: 236, clock: 'spotify' }, 'spotify|Song', 2000);
    expect(applyPositionReading(tp, { positionSec: 30, durationSec: 236, clock: 'spotify' }, 'spotify|Song', 7000)).toBe(true);
    expect(tp.sec).toBe(30);
  });

  it('does not wobble back by a few seconds', () => {
    const tp = fresh('spotify|Song');
    applyPositionReading(tp, { positionSec: 120, durationSec: 236, clock: 'spotify' }, 'spotify|Song', 2000);
    // 125 s would be shown now; a reading of 121 s is the in-flight estimate.
    expect(applyPositionReading(tp, { positionSec: 121, durationSec: 236, clock: 'spotify' }, 'spotify|Song', 7000)).toBe(false);
    expect(tp.sec).toBe(120);
  });

  it('leaves the speaker clock alone: a far step back is not followed there', () => {
    const tp = fresh();
    applyPositionReading(tp, { positionSec: 120, durationSec: 236, clock: 'speaker' }, 'loc|song', 2000);
    expect(applyPositionReading(tp, { positionSec: 30, durationSec: 236, clock: 'speaker' }, 'loc|song', 7000)).toBe(false);
  });
});

// The bar hid for a few seconds mid-song (1:34 to 1:39) while the elapsed clock
// kept counting: the speaker briefly reported a different name for the same
// track, which reset the record, and then answered without a length (#1190).
describe('a briefly different track name mid-song', () => {
  function playing() {
    const tp = fresh('loc|Song');
    applyPositionReading(tp, { positionSec: 90, durationSec: 240 }, 'loc|Song', 10_000);
    return tp;
  }

  it('keeps the length when the position continues the previous clock', () => {
    const tp = playing();
    resetProgress(tp, 'loc|Song (Live)', 14_000);
    expect(applyPositionReading(tp, { positionSec: 94, durationSec: 0 }, 'loc|Song (Live)', 14_000)).toBe(true);
    expect(tp).toMatchObject({ sec: 94, dur: 240 });
  });

  it('survives the name flipping away and straight back', () => {
    const tp = playing();
    resetProgress(tp, 'loc|Song (Live)', 14_000);
    resetProgress(tp, 'loc|Song', 15_000);
    applyPositionReading(tp, { positionSec: 95.5, durationSec: 0 }, 'loc|Song', 15_500);
    expect(tp.dur).toBe(240);
  });

  it('does not carry the length onto a real new track', () => {
    const tp = playing();
    resetProgress(tp, 'loc|Next', 14_000);
    applyPositionReading(tp, { positionSec: 1, durationSec: 0 }, 'loc|Next', 15_000);
    expect(tp.dur).toBe(0);
  });

  it('does not carry the length onto radio that follows a track', () => {
    const tp = playing();
    resetProgress(tp, 'radio|Station', 14_000);
    applyPositionReading(tp, { positionSec: 3, durationSec: 0 }, 'radio|Station', 17_000);
    expect(tp.dur).toBe(0);
  });

  it('takes a length the speaker does report', () => {
    const tp = playing();
    resetProgress(tp, 'loc|Song (Live)', 14_000);
    applyPositionReading(tp, { positionSec: 94, durationSec: 250 }, 'loc|Song (Live)', 14_000);
    expect(tp.dur).toBe(250);
  });
});

// Source-level, because refreshStatus is DOM-bound: a track-name change alone
// must not rebuild the preset grid, whose keys never show the running name.
describe('refreshStatus and the preset grid', () => {
  it('rebuilds the grid on a play state or location change, not on a name change', () => {
    const main = srcOf('refreshStatus');
    expect(main).toContain('const gridChanged = state.nowPlayState !== ps || state.nowLocation !== newLoc;');
    expect(main).toContain('if ((gridChanged || iconAdoptable) && state.presets.length > 0) {');
  });
});

describe('wantsFastPoll', () => {
  it('polls fast right after a track change until the length is known', () => {
    const tp = fresh('loc|song', 1000);
    expect(wantsFastPoll(tp, true, 2000)).toBe(true);
    applyPositionReading(tp, { positionSec: 1, durationSec: 200 }, 'loc|song', 2000);
    expect(wantsFastPoll(tp, true, 3000)).toBe(false);
  });

  it('stops after the window so radio does not poll every second', () => {
    const tp = fresh('loc|song', 1000);
    expect(wantsFastPoll(tp, true, 1000 + FAST_POLL_WINDOW_MS + 1)).toBe(false);
  });

  it('never polls while not playing or before any track was seen', () => {
    expect(wantsFastPoll(fresh(), false, 2000)).toBe(false);
    expect(wantsFastPoll({ sec: 0, dur: 0, at: 0, key: '', resetAt: 0 }, true, 2000)).toBe(false);
  });
});

// A speaker that gives no answer: its clock stands still instead of counting
// the song to its end (#1587).
describe('the clock of a speaker that does not answer', () => {
  const playing = () => {
    const tp = fresh();
    applyPositionReading(tp, { positionSec: 100, durationSec: 232, clock: 'spotify' }, 'loc|song', 10_000);
    return tp;
  };

  it('stands where it was held, and a second hold does not move it on', () => {
    const tp = playing();
    holdClock(tp, 20_000);
    holdClock(tp, 50_000);
    expect(shownSec(tp, true, 20_000)).toBe(110);
    expect(shownSec(tp, true, 300_000)).toBe(110);
  });

  it('runs on from there when the speaker answers, until the next reading', () => {
    const tp = playing();
    holdClock(tp, 20_000);
    releaseClock(tp, 60_000);
    expect(shownSec(tp, true, 60_000)).toBe(110);
    expect(shownSec(tp, true, 63_000)).toBe(113);
  });

  it.each([['on', 150], ['back', 103]])('takes the first reading after the silence as it is, %s', (_, positionSec) => {
    for (const release of [true, false]) {
      const tp = playing();
      holdClock(tp, 20_000);
      if (release) releaseClock(tp, 60_000);
      expect(applyPositionReading(tp, { positionSec, durationSec: 232 }, 'loc|song', 60_000)).toBe(true);
      expect(shownSec(tp, true, 61_000)).toBe(positionSec + 1);
      // From then on the bar does not run backwards again.
      expect(applyPositionReading(tp, { positionSec: positionSec - 5, durationSec: 232 }, 'loc|song', 61_000)).toBe(false);
    }
  });

  it('holds nothing before the first reading, and a new track starts free', () => {
    const tp = fresh();
    holdClock(tp, 2_000);
    applyPositionReading(tp, { positionSec: 1, durationSec: 232 }, 'loc|song', 3_000);
    expect(shownSec(tp, true, 5_000)).toBe(3);
    holdClock(tp, 5_000);
    resetProgress(tp, 'loc|next', 9_000);
    applyPositionReading(tp, { positionSec: 1, durationSec: 200 }, 'loc|next', 10_000);
    expect(shownSec(tp, true, 12_000)).toBe(3);
  });
});

describe('a clock whose reading is dropped while it is held (#1587)', () => {
  const held = () => {
    const tp = fresh();
    applyPositionReading(tp, { positionSec: 100, durationSec: 232 }, 'loc|song', 10_000);
    holdClock(tp, 20_000);
    return tp;
  };

  it('does not come back as a time of day when the speaker answers', () => {
    for (const drop of [stopClock, (tp) => { tp.at = 0; }]) {
      const tp = held();
      drop(tp);
      releaseClock(tp, 1_798_900_000_000);
      expect(hasClock(tp)).toBe(false);
      expect(tp.heldAt).toBe(0);
      applyPositionReading(tp, { positionSec: 130, durationSec: 232 }, 'loc|song', 1_798_900_001_000);
      expect(shownSec(tp, true, 1_798_900_003_000)).toBe(132);
    }
  });

  it('is dropped with the speaker it belongs to', () => {
    expect(srcOf('resetNowPlaying')).toContain('stopClock(trackPos)');
    expect(srcOf('pollTrackPosition')).toContain('stopClock(trackPos)');
  });
});
