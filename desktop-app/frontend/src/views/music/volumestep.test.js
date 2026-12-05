import { describe, expect, it } from 'vitest';
import { STEP_FRESH_MS, stepNeedsFreshRead } from './volumestep.js';

describe('stepNeedsFreshRead', () => {
  it('reads first when the slider was never synced', () => {
    expect(stepNeedsFreshRead(10_000, 0)).toBe(true);
  });
  it('steps at once right after a read or an own write', () => {
    expect(stepNeedsFreshRead(10_000, 10_000 - STEP_FRESH_MS + 1)).toBe(false);
  });
  it('reads first once the number is older than the window (#2181)', () => {
    expect(stepNeedsFreshRead(20_000, 20_000 - STEP_FRESH_MS - 1)).toBe(true);
  });
});
