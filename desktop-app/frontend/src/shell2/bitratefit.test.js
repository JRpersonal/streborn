// The bitrate on the UI 2.0 player's second line is whole or not there at
// all (#2513): "156 kbit/…" showed between the smallest window and about
// 1160px on a Mac. fitBitrate measures it and hides it while it would be cut;
// the layout itself is covered by e2e/specs/desktop-player-bitrate.spec.mjs.
import { describe, it, expect } from 'vitest';
import { BITRATE_SEL, CUT_CLASS, MEASURE_CLASS, fitBitrate, ownToggle, watchBitrateFit } from './bitratefit.js';

function classes(initial = []) {
  const set = new Set(initial);
  return {
    add: (c) => set.add(c),
    remove: (c) => set.delete(c),
    contains: (c) => set.has(c),
  };
}

// A bitrate whose width depends on its state: hidden it has none, measured
// it is as wide as its words, shown it gets the room the line leaves it, at
// most its words. Like the browser's, the widths are fractions of a pixel.
function zoneWith(room, words = 70, initial = []) {
  const br = {
    classList: classes(['now-bitrate', ...initial]),
    getBoundingClientRect() {
      if (this.classList.contains(CUT_CLASS)) return { width: 0 };
      if (this.classList.contains(MEASURE_CLASS)) return { width: words };
      return { width: Math.min(room, words) };
    },
  };
  return { br, zone: { querySelector: (sel) => (sel === BITRATE_SEL ? br : null) } };
}

describe('fitBitrate', () => {
  it('leaves a bitrate that fits whole on screen', () => {
    const { br, zone } = zoneWith(90);
    expect(fitBitrate(zone)).toBe(false);
    expect(br.classList.contains(CUT_CLASS)).toBe(false);
  });

  it('hides a bitrate that would end in an ellipsis', () => {
    const { br, zone } = zoneWith(40);
    expect(fitBitrate(zone)).toBe(true);
    expect(br.classList.contains(CUT_CLASS)).toBe(true);
  });

  // "320 kbit/s" needed 52.45px where its column gave 52.16px: as whole
  // pixels both read 52, and the browser drew "320 kbi…" (#2513, v1.20.4).
  it('hides a bitrate short of its words by a fraction of a pixel', () => {
    const { br, zone } = zoneWith(52.15625, 52.453125);
    expect(fitBitrate(zone)).toBe(true);
    expect(br.classList.contains(CUT_CLASS)).toBe(true);
  });

  it('keeps a bitrate whose column is exactly as wide as its words', () => {
    const { br, zone } = zoneWith(52.453125, 52.453125);
    expect(fitBitrate(zone)).toBe(false);
    expect(br.classList.contains(CUT_CLASS)).toBe(false);
  });

  it('leaves no measuring state behind', () => {
    const { br, zone } = zoneWith(40);
    fitBitrate(zone);
    expect(br.classList.contains(MEASURE_CLASS)).toBe(false);
  });

  it('brings a hidden bitrate back once the line has room for it', () => {
    const { br, zone } = zoneWith(120, 70, [CUT_CLASS]);
    expect(fitBitrate(zone)).toBe(false);
    expect(br.classList.contains(CUT_CLASS)).toBe(false);
  });

  it('does nothing on a line without a bitrate, or without a zone', () => {
    expect(fitBitrate({ querySelector: () => null })).toBe(false);
    expect(fitBitrate(null)).toBe(false);
  });
});

describe('ownToggle', () => {
  const brNode = { classList: classes(['now-bitrate']) };
  const other = { classList: classes(['track-bar']) };
  it('ignores the fit\'s own class change on the bitrate, so it cannot loop', () => {
    expect(ownToggle([{ type: 'attributes', target: brNode }])).toBe(true);
  });
  it('fits again for anything else on the line', () => {
    expect(ownToggle([{ type: 'childList', target: other }])).toBe(false);
    expect(ownToggle([{ type: 'attributes', target: other }])).toBe(false);
    expect(ownToggle([{ type: 'attributes', target: brNode }, { type: 'childList', target: other }])).toBe(false);
    expect(ownToggle([])).toBe(false);
  });
});

describe('watchBitrateFit', () => {
  it('fits at once, on a change of the line, and in the frame after a resize', () => {
    const { br, zone } = zoneWith(40);
    let mo = null;
    let ro = null;
    const frames = [];
    const win = {
      MutationObserver: class { constructor(cb) { mo = cb; } observe() {} },
      ResizeObserver: class { constructor(cb) { ro = cb; } observe() {} },
      requestAnimationFrame: (fn) => frames.push(fn),
    };
    watchBitrateFit(zone, win);
    expect(br.classList.contains(CUT_CLASS)).toBe(true);

    // A new line was written, now with room: fitted before it is painted.
    const roomy = zoneWith(200);
    zone.querySelector = roomy.zone.querySelector;
    mo([{ type: 'childList', target: {} }]);
    expect(roomy.br.classList.contains(CUT_CLASS)).toBe(false);

    // The window shrank: one fit in the next frame, however many reports.
    const tight = zoneWith(30);
    zone.querySelector = tight.zone.querySelector;
    ro([]);
    ro([]);
    expect(frames.length).toBe(1);
    expect(tight.br.classList.contains(CUT_CLASS)).toBe(false);
    frames.shift()();
    expect(tight.br.classList.contains(CUT_CLASS)).toBe(true);
  });

  it('runs without the observers an old engine may lack', () => {
    const { br, zone } = zoneWith(40);
    expect(() => watchBitrateFit(zone, {})).not.toThrow();
    expect(br.classList.contains(CUT_CLASS)).toBe(true);
    expect(() => watchBitrateFit(null, {})).not.toThrow();
  });
});
