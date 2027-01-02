// The sticker painter, run against a recording 2D context: no canvas in the
// node test environment, so the calls are what is checked.
import { describe, expect, it } from 'vitest';
import { drawPage } from './draw.js';
import { layoutStickers } from './layout.js';

const measure = (text, { size }) => Array.from(String(text)).length * size * 0.5;

// recordingCanvas answers every context method and remembers the fills, the
// strokes and the text it was asked to draw, each with its style of that moment.
function recordingCanvas() {
  const log = [];
  const state = { fillStyle: '', strokeStyle: '' };
  const ctx = new Proxy(state, {
    get(target, prop) {
      if (prop in target) return target[prop];
      if (prop === 'fill') return () => log.push({ op: 'fill', style: target.fillStyle });
      if (prop === 'stroke') return () => log.push({ op: 'stroke', style: target.strokeStyle });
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
  // A key is drawn as a flat outlined cap with its number, two of them for a
  // key pressed twice, in the colour of its digits.
  for (const housing of ['white', 'dark']) {
    it(`draws the keys as outlined caps, ${housing} housing`, () => {
      const twice = { name: 'Late Jazz', kind: 'station' };
      const keys = [1, 2, 3, 4, 5, 6].map((n) => ({ n, name: `Station ${n}`, kind: 'station', logo: null, twice: n === 1 ? twice : null }));
      const sp = { name: 'Den', model: 'SoundTouch 20', housing, keys, qr: 'data:image/png;base64,AAAA' };
      const { pages } = layoutStickers([sp], { measure, texts: { remote: 'Remote' } });
      const { canvas, log } = recordingCanvas();
      drawPage(canvas, pages[0], { dpi: 72 });
      const digits = log.map((e, i) => ({ e, i })).filter(({ e }) => e.op === 'text' && /^[1-6]$/.test(e.text));
      // Six keys and one pair, on the ST20 sticker and on its remote sticker.
      expect(digits).toHaveLength(2 * (6 + 2));
      for (const { e, i } of digits) expect(log[i - 1]).toEqual({ op: 'stroke', style: e.style });
      const { ink } = pages[0].pieces[0].pal;
      expect(log.filter((e) => e.op === 'text' && e.text === 'Late Jazz').map((e) => e.style)).toEqual([ink, ink]);
    });
  }
});
