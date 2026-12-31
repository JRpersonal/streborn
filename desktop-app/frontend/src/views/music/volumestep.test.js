import { describe, expect, it } from 'vitest';
import { markStepsBusy } from './volumestep.js';

describe('markStepsBusy', () => {
  it('marks the buttons that are there, and takes the mark off again', () => {
    const attrs = new Map();
    const el = { setAttribute: (k, v) => attrs.set(k, v), removeAttribute: (k) => attrs.delete(k) };
    markStepsBusy([el, null], true);
    expect([...attrs]).toEqual([['aria-busy', 'true']]);
    markStepsBusy([el, null], false);
    expect(attrs.size).toBe(0);
  });
});
