import { describe, expect, it } from 'vitest';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { installLogoFitListener, isOffSquareLogo, logoFitOnLoad, LOGO_FIT_RATIO } from './logos.js';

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

function fakeImg({ w, h, attrs = ['data-fallbacks'], tag = 'IMG', cls = [] }) {
  const set = new Set(cls);
  return {
    tagName: tag,
    naturalWidth: w,
    naturalHeight: h,
    hasAttribute: (a) => attrs.includes(a),
    classList: {
      toggle: (c, on) => (on ? set.add(c) : set.delete(c)),
      contains: (c) => set.has(c),
    },
  };
}

describe('logoFitOnLoad', () => {
  it('a wide logo tile gets the fit class', () => {
    const img = fakeImg({ w: 170, h: 75 });
    logoFitOnLoad({ target: img });
    expect(img.classList.contains('logo-fit')).toBe(true);
  });
  it('the square monogram after a failed logo takes it off again', () => {
    const img = fakeImg({ w: 64, h: 64, attrs: ['data-logo-mono'], cls: ['logo-fit'] });
    logoFitOnLoad({ target: img });
    expect(img.classList.contains('logo-fit')).toBe(false);
  });
  it('an album cover keeps filling its square, whatever its shape (#2229)', () => {
    const img = fakeImg({ w: 900, h: 300, attrs: ['data-logo-mono', 'data-logo-cover'] });
    logoFitOnLoad({ target: img });
    expect(img.classList.contains('logo-fit')).toBe(false);
  });
  it('images that are not station logo tiles are left alone', () => {
    const img = fakeImg({ w: 400, h: 100, attrs: [] });
    logoFitOnLoad({ target: img });
    expect(img.classList.contains('logo-fit')).toBe(false);
    expect(() => logoFitOnLoad({ target: null })).not.toThrow();
    expect(() => logoFitOnLoad({ target: { tagName: 'SCRIPT' } })).not.toThrow();
  });
});

describe('installLogoFitListener', () => {
  it('registers one capture-phase load listener on the root it is given', () => {
    const calls = [];
    installLogoFitListener({ addEventListener: (...a) => calls.push(a) });
    expect(calls).toEqual([['load', logoFitOnLoad, true]]);
  });
  // An image's 'load' never reaches window, so a listener there never fires.
  // The first WDR fix sat on window and changed nothing on screen.
  it('main.js installs it on the document, never on window', () => {
    const src = readFileSync(fileURLToPath(new URL('./main.js', import.meta.url)), 'utf8');
    expect(src).toContain('installLogoFitListener(document)');
    expect(src).not.toMatch(/window\.addEventListener\(\s*['"]load['"]/);
  });
});
