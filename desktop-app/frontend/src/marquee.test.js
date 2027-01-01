// marquee.test.js: a too-long now-playing title scrolls three loops at a calm,
// constant pace and then parks; only a new title scrolls again, and only
// while the speaker plays (#2227).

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
  PLATFORM_MAC_CLASS,
  SHARP_SCREEN_DPR,
  forgetMarquees,
  marqueeKeyframes,
  marqueePlan,
  marqueeMayRun,
  marqueeTiming,
  marqueeUsesTransform,
  runMarquee,
} from './marquee.js';

const here = dirname(fileURLToPath(import.meta.url));
const styleCSS = readFileSync(join(here, 'style.css'), 'utf-8').replace(/\r\n/g, '\n');
const nowPlayingJS = readFileSync(join(here, 'views', 'music', 'nowplaying.js'), 'utf-8').replace(/\r\n/g, '\n');

describe('marqueeMayRun', () => {
  it('lets the line scroll while the speaker plays', () => {
    expect(marqueeMayRun('PLAY_STATE', 'INTERNET_RADIO')).toBe(true);
    expect(marqueeMayRun('PLAY_STATE', 'SPOTIFY')).toBe(true);
  });
  it('counts a live source without a play state as playing (Bluetooth, AirPlay, an input)', () => {
    expect(marqueeMayRun('', 'BLUETOOTH')).toBe(true);
    expect(marqueeMayRun('', 'AIRPLAY')).toBe(true);
    expect(marqueeMayRun(undefined, 'AUX')).toBe(true);
  });
  it('keeps it still while paused, stopped, buffering or in standby', () => {
    for (const ps of ['PAUSE_STATE', 'STOP_STATE', 'BUFFERING_STATE', 'STANDBY_STATE', 'INVALID_PLAY_STATE']) {
      expect(marqueeMayRun(ps, 'INTERNET_RADIO')).toBe(false);
    }
    expect(marqueeMayRun('', 'STANDBY')).toBe(false);
    expect(marqueeMayRun('', 'INVALID_SOURCE')).toBe(false);
    expect(marqueeMayRun('', '')).toBe(false);
  });
});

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
  it('lets a new title wait while nothing plays, and start once it plays', () => {
    expect(marqueePlan(undefined, 'A', 0, loop, false)).toEqual({ action: 'wait' });
    expect(marqueePlan({ text: 'A', startedAt: 0, parked: true }, 'B', 5, loop, false)).toEqual({ action: 'wait' });
    const waiting = { text: 'A', startedAt: 0, parked: false, waiting: true };
    expect(marqueePlan(waiting, 'A', 50_000, loop, false)).toEqual({ action: 'wait' });
    expect(marqueePlan(waiting, 'A', 50_000, loop, true)).toEqual({ action: 'start' });
  });
  it('parks a title that had begun its loops when the speaker stops playing', () => {
    expect(marqueePlan({ text: 'A', startedAt: 0, parked: false }, 'A', 1000, loop, false)).toEqual({ action: 'park' });
    expect(marqueePlan({ text: 'A', startedAt: 0, parked: true }, 'A', 1000, loop, false)).toEqual({ action: 'park' });
  });
});

describe('marqueeTiming', () => {
  it('scrolls at the same pace whatever the length, with fixed holds', () => {
    for (const overflow of [60, 300, 1200]) {
      const { loopSec, from, to } = marqueeTiming(overflow);
      expect(loopSec).toBeCloseTo(MARQUEE_HOLD_START_S + overflow / MARQUEE_PX_PER_S + MARQUEE_HOLD_END_S, 2);
      // Start hold, run and end hold, read back out of the keyframe offsets.
      expect((from / 100) * loopSec).toBeCloseTo(MARQUEE_HOLD_START_S, 2);
      expect(((100 - to) / 100) * loopSec).toBeCloseTo(MARQUEE_HOLD_END_S, 2);
      expect(overflow / (((to - from) / 100) * loopSec)).toBeCloseTo(MARQUEE_PX_PER_S, 1);
    }
  });
  it('is about 30 px/s and holds 2 s at the start, 1.5 s at the end', () => {
    expect(MARQUEE_PX_PER_S).toBe(30);
    expect(MARQUEE_HOLD_START_S).toBe(2);
    expect(MARQUEE_HOLD_END_S).toBe(1.5);
  });
  it('moves in whole pixels: one step per pixel of the overflow, rounded', () => {
    expect(marqueeTiming(500).steps).toBe(500);
    expect(marqueeTiming(123.4).steps).toBe(123);
    expect(marqueeTiming(123.6).steps).toBe(124);
    // Each step lasts 1/30 s, so the pace stays 30 px/s.
    const { steps, loopSec, from, to } = marqueeTiming(347);
    expect((((to - from) / 100) * loopSec) / steps).toBeCloseTo(1 / MARQUEE_PX_PER_S, 4);
  });
});

describe('marqueeKeyframes', () => {
  const timing = marqueeTiming(347);
  const css = marqueeKeyframes(timing);
  const lines = css.split('\n');
  const frame = (offset) => {
    const line = lines.find((l) => l.startsWith(`  ${offset}% {`));
    return line.slice(line.indexOf('{') + 1, line.lastIndexOf('}'));
  };

  it('is the track-marquee animation', () => {
    expect(lines[0]).toBe(`@keyframes ${MARQUEE_ANIMATION} {`);
    expect(lines.at(-1)).toBe('}');
    expect(lines).toHaveLength(6);
  });
  it('holds at the start, steps whole pixels to the end, holds again', () => {
    expect(frame(0)).toBe(' left: 0; animation-timing-function: linear; ');
    expect(frame(timing.from)).toBe(' left: 0; animation-timing-function: steps(347); ');
    expect(frame(timing.to)).toBe(' left: -347px; animation-timing-function: linear; ');
    expect(frame(100)).toBe(' left: -347px; ');
  });
  it('moves the other way where the line reads right to left', () => {
    expect(marqueeKeyframes(timing, { rtl: true })).toContain('left: 347px;');
    expect(marqueeKeyframes(timing, { rtl: true })).not.toContain('-347px');
    expect(marqueeKeyframes(timing, { rtl: true, transform: true })).toContain('translateX(347px)');
  });
  it('animates left, never transform, and needs no linear() easing', () => {
    expect(css).not.toContain('transform');
    expect(css).not.toContain('linear(');
  });
  it('is the same off a Mac as before the Mac path existed, byte for byte', () => {
    const expected = [
      '@keyframes track-marquee {',
      '  0% { left: 0; animation-timing-function: linear; }',
      `  ${timing.from}% { left: 0; animation-timing-function: steps(347); }`,
      `  ${timing.to}% { left: -347px; animation-timing-function: linear; }`,
      '  100% { left: -347px; }',
      '}',
    ].join('\n');
    expect(css).toBe(expected);
    expect(marqueeKeyframes(timing, { transform: false })).toBe(expected);
    expect(marqueeKeyframes(timing, {})).toBe(expected);
  });
});

describe('marqueeKeyframes on a Mac (transform)', () => {
  const timing = marqueeTiming(347);
  const css = marqueeKeyframes(timing, { transform: true });
  const lines = css.split('\n');
  const frame = (offset) => {
    const line = lines.find((l) => l.startsWith(`  ${offset}% {`));
    return line.slice(line.indexOf('{') + 1, line.lastIndexOf('}'));
  };

  it('is the track-marquee animation', () => {
    expect(lines[0]).toBe(`@keyframes ${MARQUEE_ANIMATION} {`);
    expect(lines.at(-1)).toBe('}');
    expect(lines).toHaveLength(6);
  });
  it('holds at the start, runs smoothly to the end with translateX, holds again', () => {
    // The same offsets as the left run, so the holds and the pace are the same.
    expect(frame(0)).toBe(' transform: translateX(0); ');
    expect(frame(timing.from)).toBe(' transform: translateX(0); ');
    expect(frame(timing.to)).toBe(' transform: translateX(-347px); ');
    expect(frame(100)).toBe(' transform: translateX(-347px); ');
  });
  it('moves nothing with left, takes no steps and leaves no will-change behind', () => {
    expect(css).not.toContain('left');
    expect(css).not.toContain('steps(');
    expect(css).not.toContain('will-change');
    expect(css).not.toContain('linear(');
  });
});

describe('marqueeUsesTransform', () => {
  const doc = (...classes) => ({ documentElement: { classList: { contains: (c) => classes.includes(c) } } });
  it('is on for a sharp screen on any system, where the lost ClearType does not show', () => {
    expect(marqueeUsesTransform(doc(), 3)).toBe(true);
    expect(marqueeUsesTransform(doc(), SHARP_SCREEN_DPR)).toBe(true);
    expect(marqueeUsesTransform(doc(), 1.5)).toBe(false);
    expect(marqueeUsesTransform(doc(), 1)).toBe(false);
    expect(marqueeUsesTransform(doc(PLATFORM_MAC_CLASS), 1)).toBe(true);
  });
  it('is on for a window marked as a Mac and off for any other', () => {
    expect(marqueeUsesTransform(doc(PLATFORM_MAC_CLASS))).toBe(true);
    expect(marqueeUsesTransform(doc('app-background'))).toBe(false);
    expect(marqueeUsesTransform(doc())).toBe(false);
    expect(marqueeUsesTransform({})).toBe(false);
    expect(marqueeUsesTransform(undefined)).toBe(false);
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
    expect(l.props['--track-dur']).toBe(marqueeTiming(500).loopSec + 's');
  });

  it('scrolls a whole number of pixels for a fractional overflow', () => {
    const l = fakeLine('A long title', { scrollWidth: 900.6, clientWidth: 400 });
    runMarquee(KEY, l.box, 0);
    expect(l.props['--track-scroll']).toBe('501px');
  });

  it('writes the keyframes for the title into one <style> of their own', () => {
    const els = {};
    const head = { children: [], appendChild: (el) => { head.children.push(el); els[el.id] = el; } };
    globalThis.document = {
      head,
      getElementById: (id) => els[id] || null,
      createElement: (tag) => ({ tagName: tag, id: '', textContent: '' }),
    };
    try {
      const l = fakeLine('A long title');
      runMarquee(KEY, l.box, 0);
      expect(head.children).toHaveLength(1);
      expect(head.children[0].tagName).toBe('style');
      expect(head.children[0].textContent).toBe(marqueeKeyframes(marqueeTiming(500)));
      // A longer title rewrites the same <style>.
      const next = fakeLine('The next long title', { scrollWidth: 1000 });
      runMarquee(KEY, next.box, 100);
      expect(head.children).toHaveLength(1);
      expect(head.children[0].textContent).toContain('steps(600)');
      // Right to left the line moves to the right.
      globalThis.getComputedStyle = () => ({ direction: 'rtl' });
      runMarquee(KEY, fakeLine('Another long title').box, 200);
      expect(head.children[0].textContent).toBe(marqueeKeyframes(marqueeTiming(500), { rtl: true }));
    } finally {
      delete globalThis.document;
      delete globalThis.getComputedStyle;
    }
  });

  it('writes transform keyframes on a Mac and left ones anywhere else', () => {
    for (const mac of [true, false]) {
      const els = {};
      const head = { children: [], appendChild: (el) => { head.children.push(el); els[el.id] = el; } };
      globalThis.document = {
        head,
        documentElement: { classList: { contains: (c) => mac && c === PLATFORM_MAC_CLASS } },
        getElementById: (id) => els[id] || null,
        createElement: (tag) => ({ tagName: tag, id: '', textContent: '' }),
      };
      try {
        const l = fakeLine('A long title');
        runMarquee(KEY, l.box, 0);
        expect(l.classes.has('scrolling')).toBe(true);
        expect(head.children[0].textContent).toBe(marqueeKeyframes(marqueeTiming(500), { transform: mac }));
        expect(head.children[0].textContent.includes('translateX')).toBe(mac);
        expect(head.children[0].textContent.includes('left:')).toBe(!mac);
      } finally {
        delete globalThis.document;
        forgetMarquees();
      }
    }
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

  it('parks a scrolling title at once when the speaker pauses, and keeps it parked on resume', () => {
    const playing = fakeLine('A long title');
    runMarquee(KEY, playing.box, 0, true);
    expect(playing.classes.has('scrolling')).toBe(true);
    const paused = fakeLine('A long title');
    paused.inner.textContent = '⏸ A long title';
    runMarquee(KEY, paused.box, 3000, false);
    expect(paused.classes.has('scrolling')).toBe(false);
    expect(paused.classes.has('parked')).toBe(true);
    const resumed = fakeLine('A long title');
    runMarquee(KEY, resumed.box, 6000, true);
    expect(resumed.classes.has('scrolling')).toBe(false);
    expect(resumed.classes.has('parked')).toBe(true);
  });

  it('parks the same element when only the play state changes', () => {
    const l = fakeLine('A long title');
    runMarquee(KEY, l.box, 0, true);
    runMarquee(KEY, l.box, 2000, false);
    expect(l.classes.has('scrolling')).toBe(false);
    expect(l.classes.has('parked')).toBe(true);
    expect(l.props['--track-scroll']).toBeUndefined();
  });

  it('keeps a new title that arrives while paused parked, and scrolls it three loops once it plays', () => {
    const first = fakeLine('A long title');
    runMarquee(KEY, first.box, 0, true);
    first.fire('animationend');
    const next = fakeLine('The next long title');
    runMarquee(KEY, next.box, 1000, false);
    expect(next.classes.has('scrolling')).toBe(false);
    expect(next.classes.has('parked')).toBe(true);
    // Another redraw while still paused changes nothing.
    const still = fakeLine('The next long title');
    runMarquee(KEY, still.box, 20_000, false);
    expect(still.classes.has('parked')).toBe(true);
    const plays = fakeLine('The next long title');
    runMarquee(KEY, plays.box, 90_000, true);
    expect(plays.classes.has('scrolling')).toBe(true);
    expect(plays.classes.has('parked')).toBe(false);
    expect(plays.props['--track-delay']).toBeUndefined();
    // Its loops end and it parks for good.
    plays.fire('animationend');
    const later = fakeLine('The next long title');
    runMarquee(KEY, later.box, 95_000, true);
    expect(later.classes.has('parked')).toBe(true);
  });

  it('gives a new title that arrives while playing its three loops, as before', () => {
    const l = fakeLine('A long title');
    runMarquee(KEY, l.box, 0, true);
    expect(l.classes.has('scrolling')).toBe(true);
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

describe('nowplaying.js', () => {
  it('runs the marquee with the play state, also when only the state changed', () => {
    expect(nowPlayingJS).toContain('const marqueePlays = marqueeMayRun(ps, srcU);');
    expect(nowPlayingJS).toContain("applyTrackScroll('.status-bar .now', marqueePlays)");
    expect(nowPlayingJS).toContain('if (lineChanged || marqueePlays !== lastMarqueePlays) {');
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
