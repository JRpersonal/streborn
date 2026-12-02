// domwrite.test.js: the per-poll button redraw writes only on a change (#2227).

import { describe, expect, it } from 'vitest';
import { setHTMLIfChanged } from './domwrite.js';

// An element whose innerHTML serialises differently from what was assigned,
// as a browser does with character references (&#9208; reads back as the
// character), and that counts the writes.
function fakeEl() {
  let shown = '';
  const el = { writes: 0 };
  Object.defineProperty(el, 'innerHTML', {
    get: () => shown,
    set: (v) => { el.writes++; shown = String(v).replace(/&#(\d+);/g, (_, n) => String.fromCodePoint(Number(n))); },
  });
  return el;
}

describe('setHTMLIfChanged', () => {
  it('writes the first time', () => {
    const el = fakeEl();
    expect(setHTMLIfChanged(el, '&#9208; Pause')).toBe(true);
    expect(el.innerHTML).toBe('⏸ Pause');
    expect(el.writes).toBe(1);
  });

  it('skips the same markup again, although it reads back differently', () => {
    const el = fakeEl();
    setHTMLIfChanged(el, '&#9208; Pause');
    expect(setHTMLIfChanged(el, '&#9208; Pause')).toBe(false);
    expect(el.writes).toBe(1);
  });

  it('writes new markup', () => {
    const el = fakeEl();
    setHTMLIfChanged(el, '&#9208; Pause');
    expect(setHTMLIfChanged(el, 'Play')).toBe(true);
    expect(el.innerHTML).toBe('Play');
  });

  it('writes again when someone else changed the element meanwhile', () => {
    const el = fakeEl();
    setHTMLIfChanged(el, '&#9208; Pause');
    el.innerHTML = 'something else';
    expect(setHTMLIfChanged(el, '&#9208; Pause')).toBe(true);
    expect(el.innerHTML).toBe('⏸ Pause');
  });

  it('ignores a missing element', () => {
    expect(setHTMLIfChanged(null, 'x')).toBe(false);
  });
});
