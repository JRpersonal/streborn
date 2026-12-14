import { describe, expect, it } from 'vitest';
import { isOffSquareLogo, LOGO_FIT_RATIO } from './logos.js';

// A wide wordmark is drawn whole instead of cropped to the square tile
// (WDR's station logos read "DR" when cropped, 2026-12-14).
describe('isOffSquareLogo', () => {
  it('square icons keep the cropping tile', () => {
    expect(isOffSquareLogo(180, 180)).toBe(false);
    expect(isOffSquareLogo(800, 800)).toBe(false);
    expect(isOffSquareLogo(120, 110)).toBe(false);
  });
  it('wide wordmarks are drawn whole', () => {
    expect(isOffSquareLogo(170, 75)).toBe(true); // WDR 2 svg
    expect(isOffSquareLogo(256, 144)).toBe(true); // WDR 4 jpg
  });
  it('tall logos are drawn whole', () => {
    expect(isOffSquareLogo(75, 170)).toBe(true);
  });
  it('the bound itself still crops', () => {
    expect(isOffSquareLogo(120, 100)).toBe(false);
    expect(LOGO_FIT_RATIO).toBe(1.2);
  });
  it('an unknown size counts as square', () => {
    expect(isOffSquareLogo(0, 0)).toBe(false);
    expect(isOffSquareLogo(undefined, 50)).toBe(false);
  });
});
