// phone-key-hyphens: a long word in a key's name is divided at a syllable,
// with a hyphen, instead of wherever the tile ends ("Deutschlan / dfunk" on a
// 360px phone). A word with no such place still never leaves the tile, the
// name keeps its three lines at most and the keys keep one height.
//
//   E2E_PORT=4197 npx playwright test specs/phone-key-hyphens.spec.mjs

import { test, expect } from '../fixtures.mjs';
import { PHONE } from '../../testkit/demo-data.mjs';

const NAMES = ['Deutschlandfunk', 'Antenne Niedersachsen', 'WWWWWWWWWWWWWWWWWWWWWWWWWWWWWW', 'Radio Eins', 'Südwestrundfunk', 'Радиостанция'];
test.use({ phoneOverrides: { '/api/presets': { body: PHONE.PRESETS.map((p, i) => ({ ...p, name: NAMES[i] })) } } });

// The text of each painted line of a name, the soft hyphens written as "-".
function paintedLines(el) {
  const text = el.firstChild;
  const out = [];
  let top = null;
  for (let i = 0; i < text.length; i++) {
    const r = document.createRange();
    r.setStart(text, i);
    r.setEnd(text, i + 1);
    const box = [...r.getClientRects()].filter((b) => b.width > 0).pop();
    // The last box: the letter after a drawn hyphen also reports the hyphen's.
    // A soft hyphen is only drawn, and only has a width, at the end of a line.
    if (!box) continue;
    if (top === null || box.top > top + 4) { out.push(''); top = box.top; }
    out[out.length - 1] += text.data[i] === '\u00ad' ? '-' : text.data[i];
  }
  return out.map((l) => l.trim());
}

for (const w of [320, 360, 390]) {
  test(`long station names on the keys at ${w}px`, async ({ phone }) => {
    const { page } = phone;
    await page.setViewportSize({ width: w, height: 740 });
    await expect(page.locator('#presets .preset.has-art')).toHaveCount(6);
    const names = page.locator('#presets .preset .name');
    const lines = await names.evaluateAll((els, src) => {
      const fn = new Function(`return (${src})`)();
      return els.map((e) => fn(e));
    }, paintedLines.toString());
    if (w === 360) expect(lines[0]).toEqual(['Deutsch-', 'landfunk']);
    // Every division inside these words carries a hyphen. Not asked at 320px:
    // "Deutsch-" fits there with 3px to spare, less than CI's wider fonts take.
    for (const i of w >= 360 ? [0, 1, 4] : []) {
      expect(lines[i].join(' ').replace(/- /g, ''), `${lines[i]}`).toBe(NAMES[i]);
    }
    expect(lines[3].join(' ')).toBe('Radio Eins');
    await expect(names.first()).toHaveAttribute('title', 'Deutschlandfunk');

    const tiles = await page.locator('#presets .preset').evaluateAll((els) => els.map((e) => {
      const n = e.querySelector('.name');
      const lh = parseFloat(getComputedStyle(n).lineHeight) || parseFloat(getComputedStyle(n).fontSize) * 1.2;
      return {
        h: e.offsetHeight, over: n.scrollWidth - n.clientWidth, lines: Math.round(n.offsetHeight / lh),
        inside: n.getBoundingClientRect().right <= e.getBoundingClientRect().right,
      };
    }));
    expect(new Set(tiles.map((t) => t.h)).size).toBe(1);
    for (const t of tiles) {
      expect(t.over).toBeLessThanOrEqual(0);
      expect(t.inside).toBe(true);
      expect(t.lines).toBeLessThanOrEqual(3);
    }
    if (process.env.E2E_SHOTS) await page.screenshot({ path: `${process.env.E2E_SHOTS}/phone-key-hyphens-${w}.png` });
  });
}
