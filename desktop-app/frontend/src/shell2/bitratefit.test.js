// The bitrate and the state word on the UI 2.0 player's second line are whole
// or not there at all: "156 kbit/…" (#2513) and "pla…" (#1587) showed on a Mac.
// fitLine measures them and hides what would be cut;
// the layout itself is covered by e2e/specs/desktop-player-bitrate.spec.mjs.
import { describe, it, expect } from 'vitest';
import { BITRATE_SEL, BRIEF_CLASS, CUT_CLASS, FITTING_CLASS, KEY_SEL, LINK_SEL, MEASURE_CLASS, SPARE_CLASS, STACKED_CLASS, STATE_SEL, clockTick, fitLine, ownToggle, watchLineFit } from './bitratefit.js';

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

describe('fitLine', () => {
  it('leaves a bitrate that fits whole on screen', () => {
    const { br, zone } = zoneWith(90);
    fitLine(zone);
    expect(br.classList.contains(CUT_CLASS)).toBe(false);
  });

  it('hides a bitrate that would end in an ellipsis', () => {
    const { br, zone } = zoneWith(40);
    fitLine(zone);
    expect(br.classList.contains(CUT_CLASS)).toBe(true);
  });

  // "320 kbit/s" needed 52.45px where its column gave 52.16px: as whole
  // pixels both read 52, and the browser drew "320 kbi…" (#2513, v1.20.4).
  it('hides a bitrate short of its words by a fraction of a pixel', () => {
    const { br, zone } = zoneWith(52.15625, 52.453125);
    fitLine(zone);
    expect(br.classList.contains(CUT_CLASS)).toBe(true);
  });

  it('keeps a bitrate whose column is exactly as wide as its words', () => {
    const { br, zone } = zoneWith(52.453125, 52.453125);
    fitLine(zone);
    expect(br.classList.contains(CUT_CLASS)).toBe(false);
  });

  it('leaves no measuring state behind', () => {
    const { br, zone } = zoneWith(40);
    fitLine(zone);
    expect(br.classList.contains(MEASURE_CLASS)).toBe(false);
  });

  it('brings a hidden bitrate back once the line has room for it', () => {
    const { br, zone } = zoneWith(120, 70, [CUT_CLASS]);
    fitLine(zone);
    expect(br.classList.contains(CUT_CLASS)).toBe(false);
  });

  it('does nothing on a line without a bitrate, or without a zone', () => {
    expect(() => fitLine({ querySelector: () => null })).not.toThrow();
    expect(() => fitLine(null)).not.toThrow();
  });
});

// A line that shares its room as the grid does: each piece gets at most its
// words, and the pieces that want more than an even share split what is left.
function lineWith(room, words, spare = true) {
  const all = {};
  const shown = () => Object.entries(all).filter(([, el]) => !el.classList.contains(CUT_CLASS));
  const share = (key) => {
    let left = room;
    const want = shown().map(([k]) => k).sort((x, y) => words[x] - words[y]);
    while (want.length) {
      const k = want.shift();
      const got = Math.min(words[k], left / (want.length + 1));
      if (k === key) return got;
      left -= got;
    }
    return 0;
  };
  for (const key of Object.keys(words)) {
    all[key] = {
      classList: classes(),
      getBoundingClientRect() {
        if (this.classList.contains(CUT_CLASS)) return { width: 0 };
        return { width: this.classList.contains(MEASURE_CLASS) ? words[key] : share(key) };
      },
    };
  }
  if (spare) all.word.classList.add(SPARE_CLASS);
  const bySel = { [BITRATE_SEL]: all.rate, [STATE_SEL]: all.word, [KEY_SEL]: all.key };
  const cut = () => Object.keys(all).filter((k) => all[k].classList.contains(CUT_CLASS));
  return { zone: { querySelector: (sel) => bySel[sel] || null }, cut };
}

describe('fitLine with the state word (#1587)', () => {
  const EN = { word: 40, key: 45, rate: 60 };
  it('keeps both where the line has room', () => {
    const { zone, cut } = lineWith(145, EN);
    fitLine(zone);
    expect(cut()).toEqual([]);
  });
  it('hides the bitrate first and keeps the word whole', () => {
    const { zone, cut } = lineWith(100, EN);
    fitLine(zone);
    expect(cut()).toEqual(['rate']);
  });
  it('hides the word too when it is cut even without the bitrate', () => {
    const { zone, cut } = lineWith(70, EN);
    fitLine(zone);
    expect(cut()).toEqual(['word', 'rate']);
  });
  it('gives a long word the room of the bitrate', () => {
    const { zone, cut } = lineWith(150, { ...EN, word: 90 });
    fitLine(zone);
    expect(cut()).toEqual(['rate']);
  });
  it('hides a word that is cut on a line without a bitrate', () => {
    const { zone, cut } = lineWith(70, { word: 40, key: 45 });
    fitLine(zone);
    expect(cut()).toEqual(['word']);
  });
  it('keeps a word that is news and hides the key for it', () => {
    const { zone, cut } = lineWith(100, { word: 90, key: 45, rate: 60 }, false);
    fitLine(zone);
    expect(cut()).toEqual(['key', 'rate']);
  });
  it('never hides a word that is news, not even where it is too long alone', () => {
    const { zone, cut } = lineWith(50, { word: 90, key: 45 }, false);
    fitLine(zone);
    expect(cut()).toEqual(['key']);
  });
  it('hides "stream starting" where it is cut even without the key, and keeps the key', () => {
    const { zone, cut } = lineWith(80, { word: 90, key: 45, rate: 60 }, false);
    zone.querySelector(STATE_SEL).classList.add(BRIEF_CLASS);
    fitLine(zone);
    expect(cut()).toEqual(['word', 'rate']);
  });
  it('brings the key back once there is room again', () => {
    const wide = lineWith(300, { word: 90, key: 45, rate: 60 }, false);
    wide.zone.querySelector(KEY_SEL).classList.add(CUT_CLASS);
    fitLine(wide.zone);
    expect(wide.cut()).toEqual([]);
  });
  it('leaves no measuring state behind and comes to the same answer again', () => {
    const { zone, cut } = lineWith(100, EN);
    fitLine(zone);
    fitLine(zone);
    expect(cut()).toEqual(['rate']);
  });
});

// The player around the line: beside the buttons it has room px, stacked above
// them 700.
describe('fitLine in the player (#1587)', () => {
  const inPlayer = (room, link) => {
    const el = (cls, words) => ({
      classList: classes([cls]),
      textContent: cls,
      getBoundingClientRect() {
        if (this.classList.contains(CUT_CLASS)) return { width: 0 };
        return { width: this.classList.contains(MEASURE_CLASS) ? words : Math.min(words, player.classList.contains(STACKED_CLASS) ? 700 : room) };
      },
    });
    const player = { classList: classes(), clientWidth: 770, parentElement: { clientHeight: 412 } };
    const text = el('link', link);
    const zone = {
      hidden: false,
      get clientWidth() { return player.classList.contains(STACKED_CLASS) ? 700 : 260; },
      closest: (sel) => (sel === '.ui2-player' ? player : null),
      querySelector: (sel) => (sel === LINK_SEL ? text : null),
    };
    return { zone, player, stacked: () => player.classList.contains(STACKED_CLASS), text };
  };
  it('leaves a line that fits beside the buttons', () => {
    const p = inPlayer(120, 90);
    fitLine(p.zone);
    expect(p.stacked()).toBe(false);
  });
  it('gives a line whose link would be cut the whole width', () => {
    const p = inPlayer(40, 90);
    fitLine(p.zone);
    expect(p.stacked()).toBe(true);
    expect(p.text.classList.contains(CUT_CLASS)).toBe(false);
  });
  it('gives it the whole width where the link runs on under the buttons', () => {
    const p = inPlayer(120, 90);
    const at = (left, right) => ({ hidden: false, getBoundingClientRect: () => ({ left, right }) });
    p.zone.getBoundingClientRect = () => ({ left: 0, right: 260 });
    p.text.closest = () => at(170, 260);
    fitLine(p.zone);
    expect(p.stacked()).toBe(false);
    p.text.closest = () => at(170, 300);
    fitLine(p.zone);
    expect(p.stacked()).toBe(true);
  });
  it('gives it the whole width where the title would be a handful of letters', () => {
    const p = inPlayer(120, 90);
    Object.defineProperty(p.zone, 'clientWidth', { value: 150 });
    fitLine(p.zone);
    expect(p.stacked()).toBe(true);
  });
  it('gives it the whole width where the name of the group slider is cut, at a large text size only', () => {
    for (const [width, stacked] of [[770, true], [1000, false]]) {
      const p = inPlayer(120, 90);
      p.player.clientWidth = width;
      const name = { classList: classes(), getBoundingClientRect() { return { width: this.classList.contains(MEASURE_CLASS) ? 110 : 80 }; } };
      p.player.querySelector = (sel) => (sel === '.group-vol-label' ? name : null);
      fitLine(p.zone);
      expect(p.stacked(), `${width}px`).toBe(stacked);
    }
  });
  // The time comes with the music and is on the line for the measure only.
  it('asks for the line as it is while the music plays, whatever plays now', () => {
    for (const [word, stacked] of [[SPARE_CLASS, true], [BRIEF_CLASS, true], ['is-news', false]]) {
      const p = inPlayer(120, 90);
      const small = p.text.getBoundingClientRect;
      p.text.getBoundingClientRect = function rect() {
        const r = small.call(this);
        return p.player.classList.contains(FITTING_CLASS) && !this.classList.contains(MEASURE_CLASS) ? { width: r.width - 40 } : r;
      };
      const state = { classList: classes(['now-state', word]), getBoundingClientRect: () => ({ width: 0 }) };
      const link = p.zone.querySelector;
      p.zone.querySelector = (sel) => (sel === STATE_SEL ? state : link(sel));
      fitLine(p.zone);
      expect(p.stacked(), word).toBe(stacked);
      expect(p.player.classList.contains(FITTING_CLASS)).toBe(false);
    }
  });
  it('looks again when the window gets higher, the link changes or a group comes or goes', () => {
    for (const [what, change] of [
      ['height', (p) => { p.player.parentElement.clientHeight = 600; }],
      ['link', (p) => { p.text.textContent = 'Radio'; }],
      ['group', (p) => { p.player.classList.add('is-grouped'); }],
    ]) {
      let words = 90;
      const p = inPlayer(40, 90);
      const rect = p.text.getBoundingClientRect;
      p.text.getBoundingClientRect = function r() { return words === 90 ? rect.call(this) : { width: words }; };
      fitLine(p.zone);
      words = 30;
      fitLine(p.zone);
      expect(p.stacked(), `${what} as before`).toBe(true);
      change(p);
      fitLine(p.zone);
      expect(p.stacked(), what).toBe(false);
    }
  });
  it('keeps it there until the window or the link changes', () => {
    const p = inPlayer(40, 90);
    fitLine(p.zone);
    const short = inPlayer(40, 30).zone.querySelector(LINK_SEL);
    short.textContent = 'link';
    p.zone.querySelector = (sel) => (sel === LINK_SEL ? short : null);
    fitLine(p.zone);
    expect(p.stacked()).toBe(true);
    p.player.clientWidth = 1200;
    fitLine(p.zone);
    expect(p.stacked()).toBe(false);
  });
  it('gives the room back once the link is gone', () => {
    const p = inPlayer(40, 90);
    fitLine(p.zone);
    p.text.closest = () => ({ hidden: true });
    p.zone.querySelector = (sel) => (sel === LINK_SEL ? { ...p.text, getBoundingClientRect: () => ({ width: 0 }) } : null);
    fitLine(p.zone);
    expect(p.stacked()).toBe(false);
  });
});

describe('ownToggle', () => {
  const brNode = { classList: classes(['now-bitrate']) };
  const wordNode = { classList: classes(['now-state']) };
  const other = { classList: classes(['track-bar']) };
  it('ignores the fit\'s own class changes, so it cannot loop', () => {
    expect(ownToggle([{ type: 'attributes', target: brNode }])).toBe(true);
    expect(ownToggle([{ type: 'attributes', target: wordNode }, { type: 'attributes', target: { classList: classes(['now-key']) } }, { type: 'attributes', target: brNode }])).toBe(true);
  });
  it('fits again for anything else on the line', () => {
    expect(ownToggle([{ type: 'childList', target: other }])).toBe(false);
    expect(ownToggle([{ type: 'attributes', target: other }])).toBe(false);
    expect(ownToggle([{ type: 'attributes', target: brNode }, { type: 'childList', target: other }])).toBe(false);
    expect(ownToggle([])).toBe(false);
  });
});

describe('clockTick', () => {
  const time = { classList: classes(['track-time']) };
  const tick = (was, is, target = time) => ({ type: 'childList', target, removedNodes: was === '' ? [] : [{ textContent: was }], addedNodes: is === '' ? [] : [{ textContent: is }] });
  it('is the clock counting on with as many digits', () => {
    expect(clockTick([tick('1:05', '1:06')])).toBe(true);
  });
  it('is not a clock that gets longer, comes or goes, nor anything else on the line', () => {
    expect(clockTick([tick('9:59', '10:00')])).toBe(false);
    expect(clockTick([tick('', '3:40')])).toBe(false);
    expect(clockTick([tick('3:40', '')])).toBe(false);
    expect(clockTick([tick('1:05', '1:06', { classList: classes(['now']) })])).toBe(false);
    expect(clockTick([tick('1:05', '1:06'), { type: 'attributes', target: time }])).toBe(false);
    expect(clockTick([])).toBe(false);
  });
});

describe('watchLineFit', () => {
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
    watchLineFit(zone, win);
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

  it('watches the height of the window too', () => {
    const { zone } = zoneWith(40);
    const shell = {};
    const player = { classList: classes(), clientWidth: 770, parentElement: { clientHeight: 412 } };
    zone.closest = (sel) => (sel === '.ui2-shell' ? shell : player);
    const seen = [];
    watchLineFit(zone, { ResizeObserver: class { observe(el) { seen.push(el); } } });
    expect(seen).toEqual([zone, shell]);
  });

  it('runs without the observers an old engine may lack', () => {
    const { br, zone } = zoneWith(40);
    expect(() => watchLineFit(zone, {})).not.toThrow();
    expect(br.classList.contains(CUT_CLASS)).toBe(true);
    expect(() => watchLineFit(null, {})).not.toThrow();
  });
});
