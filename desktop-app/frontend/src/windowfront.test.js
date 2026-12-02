// windowfront.test.js: <html> carries app-background while the window is in
// the background, so the decorative animations stop there (#2227).

import { describe, expect, it } from 'vitest';
import { readFileSync } from 'node:fs';
import { BACKGROUND_CLASS, inFront, trackWindowFront } from './windowfront.js';

describe('inFront', () => {
  it('is in front while visible and focused', () => {
    expect(inFront({ visibility: 'visible', focused: true })).toBe(true);
  });
  it('is in the background while another window has the focus', () => {
    expect(inFront({ visibility: 'visible', focused: false })).toBe(false);
  });
  it('is in the background while hidden or minimised', () => {
    expect(inFront({ visibility: 'hidden', focused: true })).toBe(false);
  });
});

// A minimal window and document: listeners by event name and a class list.
function fakeWindow() {
  const listeners = { win: {}, doc: {} };
  const classes = new Set();
  const on = (bag) => (name, fn) => { (bag[name] ||= []).push(fn); };
  const doc = {
    visibilityState: 'visible',
    documentElement: { classList: { toggle: (c, force) => { if (force) classes.add(c); else classes.delete(c); } } },
    addEventListener: on(listeners.doc),
  };
  const win = { addEventListener: on(listeners.win) };
  const fire = (where, name) => (listeners[where][name] || []).forEach((fn) => fn({}));
  return { doc, win, fire, background: () => classes.has(BACKGROUND_CLASS) };
}

describe('trackWindowFront', () => {
  it('starts in front, without waiting for a focus event', () => {
    const w = fakeWindow();
    trackWindowFront(w.doc, w.win);
    expect(w.background()).toBe(false);
  });

  it('goes to the background on blur and back on focus', () => {
    const w = fakeWindow();
    trackWindowFront(w.doc, w.win);
    w.fire('win', 'blur');
    expect(w.background()).toBe(true);
    w.fire('win', 'focus');
    expect(w.background()).toBe(false);
  });

  it('follows the page visibility', () => {
    const w = fakeWindow();
    trackWindowFront(w.doc, w.win);
    w.doc.visibilityState = 'hidden';
    w.fire('doc', 'visibilitychange');
    expect(w.background()).toBe(true);
    w.doc.visibilityState = 'visible';
    w.fire('doc', 'visibilitychange');
    expect(w.background()).toBe(false);
  });

  it('stays in the background when shown again while another window has the focus', () => {
    const w = fakeWindow();
    trackWindowFront(w.doc, w.win);
    w.fire('win', 'blur');
    w.doc.visibilityState = 'hidden';
    w.fire('doc', 'visibilitychange');
    w.doc.visibilityState = 'visible';
    w.fire('doc', 'visibilitychange');
    expect(w.background()).toBe(true);
  });

  it('a press in the window brings it to the front even without a focus event', () => {
    const w = fakeWindow();
    trackWindowFront(w.doc, w.win);
    w.fire('win', 'blur');
    w.fire('win', 'pointerdown');
    expect(w.background()).toBe(false);
  });
});

describe('style.css', () => {
  const css = readFileSync(new URL('./style.css', import.meta.url), 'utf8');

  it('stops the decorative loops in the background', () => {
    for (const sel of ['.nav-newdot::after', '.track-inner.scrolling', '.app-update-btn::after', '.wmi-map-badge']) {
      const rule = new RegExp(`html\\.${BACKGROUND_CLASS}[^{]*${sel.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}[^{]*\\{[^}]*animation:\\s*none`);
      expect(css, sel).toMatch(rule);
    }
  });

  it('pulses the new-feature dot with transform and opacity only, never box-shadow', () => {
    const kf = css.match(/@keyframes navDotPulse\s*\{([\s\S]*?)\n\}/);
    expect(kf).not.toBeNull();
    expect(kf[1]).not.toMatch(/box-shadow|left|width|height|margin/);
    expect(kf[1]).toMatch(/transform/);
  });

  it('sweeps the update sheen with transform, not left', () => {
    const kf = css.match(/@keyframes app-update-sheen\s*\{([\s\S]*?)\n\}/);
    expect(kf).not.toBeNull();
    expect(kf[1]).not.toMatch(/\bleft\b/);
    expect(kf[1]).toMatch(/transform/);
  });
});
