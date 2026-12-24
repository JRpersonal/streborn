// A SoundTouch 300 the update confirmed as back is not told to be unplugged
// (#1784); one that did not come back still is.
import { describe, expect, it } from 'vitest';
import { st300NeedsPowerCycle } from './update/failreport.js';

describe('the SoundTouch 300 power notice after an update', () => {
  const bar = { model: 'SoundTouch 300' };
  it('stays away when the soundbar came back', () => {
    for (const o of ['done', 'partial', 'failed']) expect(st300NeedsPowerCycle(bar, o)).toBe(false);
  });
  it('shows when it did not', () => {
    for (const o of ['timeout', 'agentGone', '', undefined]) expect(st300NeedsPowerCycle(bar, o)).toBe(true);
  });
  it('is only for the SoundTouch 300', () => {
    expect(st300NeedsPowerCycle({ model: 'SoundTouch 30' }, 'timeout')).toBe(false);
    expect(st300NeedsPowerCycle(null, 'timeout')).toBe(false);
  });
});
