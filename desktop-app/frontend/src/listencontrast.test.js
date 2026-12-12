// The Listen screen (the music tab, the Radio page of the UI 2.0 preview)
// meets WCAG 2.2 AA colour contrast in the dark and the light theme
// (discussion #1587): 4.5:1 for text, 3:1 for the edge of a control (a
// button, a field, a speaker or key tile, a tab, a chip), for a slider's
// track and thumb and for an icon that carries meaning (WCAG 1.4.3, 1.4.11).
//
// The pairs are the token values as the stylesheets define them, so a later
// palette tweak that drops one under its line fails here. The second half
// checks that the rules on the screen actually draw with those tokens: a
// passing token nobody uses would prove nothing.
import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';

const read = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');
const styleCss = read('./style.css');
const shell2Css = read('./shell2/shell2.css');
const radioCss = read('./views/music/ui2radio.css');

const norm = (h) => {
  h = h.toLowerCase();
  return h.length === 4 ? '#' + [...h.slice(1)].map((c) => c + c).join('') : h;
};

// tokens reads the custom properties of one block; var() references are
// resolved later against the theme they end up in.
function tokens(css, selector) {
  const i = css.indexOf(selector + ' {');
  if (i < 0) throw new Error('no block ' + selector);
  const end = css.indexOf('\n}', i);
  const body = css.slice(i, end).replace(/\/\*[\s\S]*?\*\//g, '');
  const tok = {};
  for (const m of body.matchAll(/--([a-z0-9-]+):\s*([^;]+);/g)) tok[m[1]] = m[2].trim();
  return tok;
}

function resolve(t) {
  const out = {};
  const get = (k, depth = 0) => {
    const v = t[k];
    if (v === undefined || depth > 5) return undefined;
    const ref = v.match(/^var\(--([a-z0-9-]+)\)$/);
    if (ref) return get(ref[1], depth + 1);
    return /^#[0-9a-fA-F]{3,6}$/.test(v) ? norm(v) : v;
  };
  for (const k of Object.keys(t)) out[k] = get(k);
  return out;
}

const root = tokens(styleCss, ':root');
const CLASSIC = {
  dark: resolve(root),
  light: resolve({ ...root, ...tokens(styleCss, 'html.a11y-light') }),
};
const ui2Base = tokens(shell2Css, 'html.ui2');
// The UI 2.0 slider colours are set on the slider (shell2.css) from the u-tokens.
const ui2Range = (() => {
  const m = shell2Css.match(/\nhtml\.ui2 input\[type=range\] \{([^}]*)\}/);
  const tok = {};
  if (m) for (const d of m[1].matchAll(/--([a-z0-9-]+):\s*([^;]+);/g)) tok[d[1]] = d[2].trim();
  return tok;
})();
const UI2 = {
  dark: resolve({ ...ui2Base, ...ui2Range }),
  light: resolve({ ...ui2Base, ...tokens(shell2Css, 'html.ui2.a11y-light'), ...ui2Range }),
};

function lum(hex) {
  const c = [1, 3, 5].map((i) => {
    const x = parseInt(hex.slice(i, i + 2), 16) / 255;
    return x <= 0.03928 ? x / 12.92 : ((x + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * c[0] + 0.7152 * c[1] + 0.0722 * c[2];
}
function ratio(a, b) {
  const [x, y] = [lum(a), lum(b)].sort((p, q) => q - p);
  return (x + 0.05) / (y + 0.05);
}

// check collects every pair under its line, so a failure names all of them.
function check(t, pairs) {
  const bad = [];
  for (const [fg, bgs, min] of pairs) {
    for (const bg of bgs) {
      expect(t[fg], `--${fg}`).toMatch(/^#[0-9a-f]{6}$/);
      expect(t[bg], `--${bg}`).toMatch(/^#[0-9a-f]{6}$/);
      const r = ratio(t[fg], t[bg]);
      if (r < min) bad.push(`--${fg} ${t[fg]} on --${bg} ${t[bg]}: ${r.toFixed(2)}, needs ${min}`);
    }
  }
  return bad;
}

// The grounds a control or a word can sit on, per layout.
const C_GROUNDS = ['c-bg', 'c-surface', 'c-surface-2', 'brand-bg'];
const U_GROUNDS = ['u-bg', 'u-sidebar', 'u-surface'];

describe('Listen screen contrast, classic layout', () => {
  for (const [name, t] of Object.entries(CLASSIC)) {
    describe(name, () => {
      it('words: 4.5:1 for text, hints and the placeholder in the search field', () => {
        expect(check(t, [
          ['c-text', C_GROUNDS, 4.5],
          ['c-text-2', C_GROUNDS, 4.5],
          ['c-muted', C_GROUNDS, 4.5],
          ['c-faint', C_GROUNDS, 4.5],
          ['brand', ['c-bg', 'c-surface', 'c-surface-2'], 4.5],
          ['brand-text', ['brand-bg'], 4.5],
          ['signal-green', ['c-bg', 'c-surface', 'c-tile-play-a', 'c-tile-play-b'], 4.5],
          // The field is --c-bg, the search row sits on --c-surface.
          ['c-placeholder', ['c-bg', 'c-surface'], 4.5],
        ])).toEqual([]);
      });

      it('control edges: 3:1 for buttons, fields, tiles, tabs and chips', () => {
        expect(check(t, [
          ['c-edge', C_GROUNDS, 3],
          ['brand-border', ['c-bg', 'c-surface', 'c-surface-2'], 3],
          // The chosen tab's underline and a hovered chip's edge.
          ['brand', ['c-bg', 'c-surface'], 3],
        ])).toEqual([]);
      });

      it('slider: the track, the filled part and the thumb reach 3:1 against the page', () => {
        expect(check(t, [
          ['range-track', ['c-bg', 'c-surface', 'c-surface-2'], 3],
          ['range-fill', ['c-bg', 'c-surface', 'c-surface-2'], 3],
          ['range-thumb', ['c-bg', 'c-surface', 'c-surface-2'], 3],
        ])).toEqual([]);
      });
    });
  }
});

describe('Listen screen contrast, UI 2.0 preview', () => {
  for (const [name, t] of Object.entries(UI2)) {
    describe(name, () => {
      it('words: 4.5:1 for text, muted text and the accent on every ground and on a tile', () => {
        expect(check(t, [
          ['u-text', [...U_GROUNDS, 'u-raised', 'u-selected'], 4.5],
          ['u-muted', [...U_GROUNDS, 'u-raised', 'u-selected'], 4.5],
          ['u-accent', [...U_GROUNDS, 'u-selected'], 4.5],
          ['u-ok', [...U_GROUNDS, 'u-selected'], 4.5],
        ])).toEqual([]);
      });

      it('control edges: 3:1 for the key tiles, buttons, tabs and the search field', () => {
        expect(check(t, [
          ['u-raised-edge', U_GROUNDS, 3],
          ['u-border', U_GROUNDS, 3],
          // The playing tile's edge and the chosen tab's underline.
          ['u-accent', U_GROUNDS, 3],
        ])).toEqual([]);
      });

      it('slider: the track, the filled part and the thumb reach 3:1 against the bar and a card', () => {
        expect(check(t, [
          ['range-track', U_GROUNDS, 3],
          ['range-fill', U_GROUNDS, 3],
          ['range-thumb', U_GROUNDS, 3],
        ])).toEqual([]);
      });
    });
  }
});

describe('the Listen screen draws with the checked tokens', () => {
  const rule = (css, sel) => {
    const at = css.indexOf('\n' + sel + ' {');
    if (at < 0) throw new Error('no rule ' + sel);
    return css.slice(at, css.indexOf('}', at));
  };

  it('classic: buttons, the search field, speaker and key tiles, chips and the header menus use the control edge', () => {
    expect(styleCss).toMatch(/\n\.btn \{[^}]*border: 1px solid var\(--c-edge\)/);
    expect(styleCss).toMatch(/\n\.search-input-row input \{[^}]*border: 1px solid var\(--c-edge\)/);
    expect(rule(styleCss, '.box-btn')).toMatch(/border: 1px solid var\(--c-edge\)/);
    expect(rule(styleCss, '.preset')).toMatch(/border: 1px solid var\(--c-edge\)/);
    // A Bose original ("Ready for STR") keeps its dashed edge, at the same contrast.
    expect(rule(styleCss, '.box-btn.stock')).toMatch(/border-style: dashed;\s*border-color: var\(--c-edge\)/);
    // The chip's rule follows another on the same line.
    expect(styleCss).toMatch(/(?:\n|\})\.group-chip \{[^}]*border: 1px solid var\(--c-edge\)/);
    expect(rule(styleCss, '.a11y-dd-trigger')).toMatch(/border: 1px solid var\(--c-edge\)/);
    expect(rule(styleCss, '.locale-dd-trigger')).toMatch(/border: 1px solid var\(--c-edge\)/);
    expect(rule(styleCss, '.preset-row-tab[aria-selected="true"]')).toMatch(/border-color: var\(--c-edge\)/);
  });

  it('classic: the placeholder has its own checked colour', () => {
    expect(styleCss).toMatch(/\ninput::placeholder, textarea::placeholder \{ color: var\(--c-placeholder\); opacity: 1; \}/);
  });

  it('UI 2.0: a key tile is edged like a control, never with the decorative hairline', () => {
    expect(radioCss).toMatch(/\nhtml\.ui2 #view-box \.preset \{[^}]*border: 1px solid var\(--u-raised-edge\)/);
    expect(radioCss).not.toMatch(/\nhtml\.ui2 #view-box \.preset \{[^}]*var\(--u-hairline\)/);
  });

  it('every slider draws its track and thumb from the range tokens', () => {
    const track = rule(styleCss, 'input[type=range]::-webkit-slider-runnable-track');
    expect(track).toMatch(/var\(--range-fill\) 0 calc\(8px \+ \(100% - 16px\) \* var\(--fill, 0\.5\)\)/);
    expect(track).toMatch(/var\(--range-track\) calc\(8px \+ \(100% - 16px\) \* var\(--fill, 0\.5\)\) 100%/);
    expect(rule(styleCss, 'input[type=range]::-webkit-slider-thumb')).toMatch(/background: var\(--range-thumb\)/);
    expect(rule(styleCss, 'input[type=range]')).toMatch(/appearance: none/);
    // UI 2.0 sets the same three from its own tokens.
    expect(Object.keys(ui2Range).sort()).toEqual(['range-fill', 'range-thumb', 'range-track']);
  });

  it('the thumb is the 16px startvolmark.js reckons with', async () => {
    const { THUMB_PX } = await import('./startvolmark.js');
    expect(rule(styleCss, 'input[type=range]::-webkit-slider-thumb')).toMatch(new RegExp(`width: ${THUMB_PX}px;[^}]*height: ${THUMB_PX}px`));
  });
});
