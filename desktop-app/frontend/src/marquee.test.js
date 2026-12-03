// marquee.test.js: a too-long now-playing title scrolls three loops at a calm,
// constant pace and then parks; only a new title scrolls again.

import { afterEach, describe, expect, it } from 'vitest';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import {
  MARQUEE_ANIMATION,
  MARQUEE_HOLD_END_S,
  MARQUEE_HOLD_START_S,
  MARQUEE_LOOPS,
  MARQUEE_PX_PER_S,
  forgetMarquees,
  marqueePlan,
  marqueeTiming,
  runMarquee,
} from './marquee.js';

const here = dirname(fileURLToPath(import.meta.url));
const styleCSS = readFileSync(join(here, 'style.css'), 'utf-8').replace(/\r\n/g, '\n');

describe('marqueePlan', () => {
  const loop = 10_000;
  it('starts a new title', () => {
    expect(marqueePlan(undefined, 'A', 0, loop)).toEqual({ action: 'start' });
    expect(marqueePlan({ text: 'A', startedAt: 0, parked: true }, 'B', 5, loop)).toEqual({ action: 'start' });
  });
  it('carries the same title on where it was', () => {
    expect(marqueePlan({ text: 'A', startedAt: 1000, parked: false }, 'A', 13_000, loop))
      .toEqual({ action: 'resume', delayMs: -12_000 });
  });
  it('parks the same title once its loops are done', () => {
    expect(marqueePlan({ text: 'A', startedAt: 0, parked: false }, 'A', MARQUEE_LOOPS * loop, loop))
      .toEqual({ action: 'park' });
    expect(marqueePlan({ text: 'A', startedAt: 0, parked: true }, 'A', 1, loop)).toEqual({ action: 'park' });
  });
});

describe('marqueeTiming', () => {
  it('scrolls at the same pace whatever the length, with fixed holds', () => {
    for (const overflow of [60, 300, 1200]) {
      const { loopSec, ease } = marqueeTiming(overflow);
      expect(loopSec).toBeCloseTo(MARQUEE_HOLD_START_S + overflow / MARQUEE_PX_PER_S + MARQUEE_HOLD_END_S, 1);
      const [, from, to] = ease.match(/^linear\(0, 0 ([\d.]+)%, 1 ([\d.]+)%, 1\)$/).map(Number);
      // Start hold and run, read back out of the easing.
      expect((from / 100) * loopSec).toBeCloseTo(MARQUEE_HOLD_START_S, 1);
      expect(overflow / (((to - from) / 100) * loopSec)).toBeCloseTo(MARQUEE_PX_PER_S, 0);
    }
  });
  it('is about 30 px/s and holds about 2 s at the start', () => {
    expect(MARQUEE_PX_PER_S).toBe(30);
    expect(MARQUEE_HOLD_START_S).toBe(2);
  });
});

// A minimal .now with a .track-inner: classes, inline custom properties,
// listeners, and a fixed overflow.
function fakeLine(title, { scrollWidth = 900, clientWidth = 400 } = {}) {
  const listeners = {};
  const classes = new Set();
  const props = {};
  const inner = {
    scrollWidth,
    textContent: '▶ ' + title,
    classList: {
      add: (...c) => c.forEach((x) => classes.add(x)),
      remove: (...c) => c.forEach((x) => classes.delete(x)),
      contains: (c) => classes.has(c),
    },
    style: { setProperty: (k, v) => { props[k] = v; }, removeProperty: (k) => { delete props[k]; } },
    addEventListener: (name, fn) => { (listeners[name] ||= []).push(fn); },
  };
  const box = {
    clientWidth,
    getAttribute: (a) => (a === 'title' ? title : null),
    querySelector: (sel) => (sel === '.track-inner' ? inner : null),
  };
  const fire = (name, ev = {}) => (listeners[name] || []).forEach((fn) => fn({ animationName: MARQUEE_ANIMATION, ...ev }));
  return { box, inner, classes, props, fire };
}

const KEY = '.status-bar .now';

describe('runMarquee', () => {
  afterEach(() => forgetMarquees());

  it('scrolls a title that does not fit, for three loops', () => {
    const l = fakeLine('A long title');
    runMarquee(KEY, l.box, 0);
    expect(l.classes.has('scrolling')).toBe(true);
    expect(l.props['--track-scroll']).toBe('500px');
    expect(l.props['--track-delay']).toBeUndefined();
    expect(l.props['--track-ease']).toMatch(/^linear\(/);
  });

  it('leaves a title that fits alone', () => {
    const l = fakeLine('Short', { scrollWidth: 300 });
    runMarquee(KEY, l.box, 0);
    expect(l.classes.size).toBe(0);
  });

  it('parks the line when the loops end', () => {
    const l = fakeLine('A long title');
    runMarquee(KEY, l.box, 0);
    l.fire('animationend');
    expect(l.classes.has('scrolling')).toBe(false);
    expect(l.classes.has('parked')).toBe(true);
  });

  it('ignores the end of some other animation', () => {
    const l = fakeLine('A long title');
    runMarquee(KEY, l.box, 0);
    l.fire('animationend', { animationName: 'navDotPulse' });
    expect(l.classes.has('scrolling')).toBe(true);
  });

  it('keeps a parked title parked when the poll redraws the same title', () => {
    const first = fakeLine('A long title');
    runMarquee(KEY, first.box, 0);
    first.fire('animationend');
    // The status line was rewritten (say the bitrate arrived): a new element.
    const again = fakeLine('A long title');
    runMarquee(KEY, again.box, 5000);
    expect(again.classes.has('scrolling')).toBe(false);
    expect(again.classes.has('parked')).toBe(true);
  });

  it('carries on mid-loop when the same title is redrawn, instead of starting over', () => {
    const first = fakeLine('A long title');
    runMarquee(KEY, first.box, 1000);
    const again = fakeLine('A long title');
    runMarquee(KEY, again.box, 4000);
    expect(again.classes.has('scrolling')).toBe(true);
    expect(again.props['--track-delay']).toBe('-3000ms');
  });

  it('parks a redraw of the same title that comes after its loops would have ended', () => {
    const first = fakeLine('A long title');
    runMarquee(KEY, first.box, 0);
    const { loopSec } = marqueeTiming(500);
    const again = fakeLine('A long title');
    runMarquee(KEY, again.box, MARQUEE_LOOPS * loopSec * 1000 + 1);
    expect(again.classes.has('parked')).toBe(true);
  });

  it('does not count pausing as a new title (the glyph in front changes, the title does not)', () => {
    const first = fakeLine('A long title');
    runMarquee(KEY, first.box, 0);
    first.fire('animationend');
    const paused = fakeLine('A long title');
    paused.inner.textContent = '⏸ A long title';
    runMarquee(KEY, paused.box, 100);
    expect(paused.classes.has('parked')).toBe(true);
  });

  it('starts three fresh loops for a new title, also after a parked one', () => {
    const first = fakeLine('A long title');
    runMarquee(KEY, first.box, 0);
    first.fire('animationend');
    const next = fakeLine('The next long title');
    runMarquee(KEY, next.box, 100);
    expect(next.classes.has('scrolling')).toBe(true);
    expect(next.classes.has('parked')).toBe(false);
    expect(next.props['--track-delay']).toBeUndefined();
  });

  it('lets the end of an old title not park the new one', () => {
    const old = fakeLine('A long title');
    runMarquee(KEY, old.box, 0);
    const next = fakeLine('The next long title');
    runMarquee(KEY, next.box, 100);
    old.fire('animationend');
    const again = fakeLine('The next long title');
    runMarquee(KEY, again.box, 200);
    expect(again.classes.has('scrolling')).toBe(true);
  });
});

describe('style.css', () => {
  it('runs the marquee a fixed number of loops, not forever', () => {
    const rule = styleCSS.match(/\.track-inner\.scrolling \{([^}]*)\}/)[1];
    expect(rule).not.toContain('infinite');
    expect(rule).toMatch(new RegExp(`\\b${MARQUEE_LOOPS};`));
  });
  it('animates left, not transform (a transform blurs the moving text)', () => {
    const kf = styleCSS.slice(styleCSS.indexOf('@keyframes track-marquee'));
    const body = kf.slice(0, kf.indexOf('\n}\n'));
    expect(body).toContain('left:');
    expect(body).not.toContain('transform');
  });
  it('cuts a parked title with an ellipsis', () => {
    const rule = styleCSS.match(/\.track-inner\.parked \{([^}]*)\}/)[1];
    expect(rule).toContain('text-overflow: ellipsis');
    expect(rule).toContain('overflow: hidden');
  });
  it('still stops the scroll while the window is in the background', () => {
    expect(styleCSS).toMatch(/html\.app-background \.track-inner\.scrolling[^{]*\{ animation: none; \}/);
  });
});
