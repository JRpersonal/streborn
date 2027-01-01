// The sticker painter, run against a recording 2D context: no canvas in the
// node test environment, so the calls are what is checked.
import { describe, expect, it } from 'vitest';
import { drawPage } from './draw.js';
import { layoutStickers } from './layout.js';

const measure = (text, { size }) => Array.from(String(text)).length * size * 0.5;

// recordingCanvas answers every context method and remembers the fills and
// the text it was asked to draw, each with the fill style of that moment.
function recordingCanvas() {
  const log = [];
  const state = { fillStyle: '' };
  const ctx = new Proxy(state, {
    get(target, prop) {
      if (prop in target) return target[prop];
      if (prop === 'fill') return () => log.push({ op: 'fill', style: target.fillStyle });
      if (prop === 'fillText') return (text) => log.push({ op: 'text', text, style: target.fillStyle });
      return () => {};
    },
    set(target, prop, value) {
      target[prop] = value;
      return true;
    },
  });
  return { canvas: { width: 0, height: 0, getContext: () => ctx }, log };
}

describe('drawPage', () => {
  // #2560: the pressed-twice marker is drawn on an ink capsule in the paper
  // colour, on the speaker sticker and on the remote sticker alike.
  for (const housing of ['white', 'dark']) {
    it(`paints the 11 marker as a pill, ${housing} housing`, () => {
      const twice = { name: 'Late Jazz', kind: 'station' };
      const keys = [1, 2, 3, 4, 5, 6].map((n) => ({ n, name: `Station ${n}`, kind: 'station', logo: null, twice: n === 1 ? twice : null }));
      const sp = { name: 'Den', model: 'SoundTouch 20', housing, keys, qr: 'data:image/png;base64,AAAA' };
      const { pages } = layoutStickers([sp], { measure, texts: { remote: 'Remote' } });
      const { canvas, log } = recordingCanvas();
      drawPage(canvas, pages[0], { dpi: 72 });
      const pal = pages[0].pieces[0].pal;
      const marks = log.map((e, i) => ({ e, i })).filter(({ e }) => e.op === 'text' && /^([1-6])\1$/.test(e.text));
      // The ST20 sticker and its remote sticker each carry one.
      expect(marks).toHaveLength(2);
      for (const { e, i } of marks) {
        expect(e.style).toBe(pal.paper);
        const before = log.slice(0, i).filter((x) => x.op === 'fill').pop();
        expect(before.style).toBe(pal.ink);
      }
      // The name beside it keeps the ink.
      expect(log.filter((e) => e.op === 'text' && e.text === 'Late Jazz').map((e) => e.style)).toEqual([pal.ink, pal.ink]);
    });
  }
});
