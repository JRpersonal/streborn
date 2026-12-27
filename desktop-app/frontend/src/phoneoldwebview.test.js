// The phone page on an old browser engine (#2848): Chromium before 84 has no
// gap in flex containers and before 87 no "inset". The script in the page's
// <head> derives rules those engines know from the page's own sheet. These
// tests run that script against a stub of such an engine, so a rule it cannot
// translate is found here and not on somebody's old phone.

import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const PAGE = readFileSync(fileURLToPath(new URL('../../../internal/webui/assets/index.html', import.meta.url)), 'utf8').replace(/\r\n/g, '\n');
const SHEET = PAGE.slice(PAGE.indexOf('<style>') + 7, PAGE.indexOf('</style>'));
const SCRIPT = [...PAGE.matchAll(/<script>([\s\S]*?)<\/script>/g)].map((m) => m[1]).find((s) => s.includes('no-flex-gap'));

function run(knows, { flexGap = false, sheet = SHEET } = {}) {
  const classes = new Set();
  const added = [];
  const own = { textContent: sheet, nextSibling: 'next', parentNode: { insertBefore: (s, at) => added.push({ late: at === 'next', css: s.textContent }) } };
  const document = {
    documentElement: { classList: { add: (c) => classes.add(c), remove: (c) => classes.delete(c) }, appendChild() {}, removeChild() {} },
    querySelector(q) { if (q === 'style') return own; throw new SyntaxError(q); },
    createElement: () => ({ style: {}, offsetWidth: flexGap ? 1 : 0 }),
    addEventListener() {},
  };
  new Function('document', 'CSS', SCRIPT)(document, { supports: (p) => knows.includes(p) });
  return { classes: [...classes], before: added.filter((a) => !a.late).map((a) => a.css).join(''), after: added.filter((a) => a.late).map((a) => a.css).join('') };
}

const OLD = ['gap'];

// Every rule of the sheet: { at, sel, css }.
function rulesOf(sheet) {
  const out = [], open = [];
  for (const [, body, brace] of sheet.replace(/\/\*[\s\S]*?\*\//g, '').matchAll(/([^{}]*)([{}])/g)) {
    if (brace === '{') { open.push(body.trim()); continue; }
    const sel = open.pop();
    if (body.trim()) out.push({ at: open[0] || '', sel, css: body.trim() });
  }
  return out;
}
const RULES = rulesOf(SHEET).filter((r) => !/^@(keyframes|container)/.test(r.at));
const split = (sel) => sel.split(/\s*,\s*(?![^(]*\))/);

describe('phone page on an old engine', () => {
  it('a current browser gets no class and no rule', () => {
    const r = run(['accent-color', 'inset', 'gap', 'overflow-wrap']);
    expect(r).toEqual({ classes: [], before: '', after: '' });
  });

  it('an engine without accent-color alone only gets the drawn slider and checkbox', () => {
    expect(run(['inset', 'gap', 'overflow-wrap'])).toEqual({ classes: ['old-forms'], before: '', after: '' });
  });

  it('an engine with the flex gap but without inset gets no margins on top of it', () => {
    const r = run(OLD, { flexGap: true });
    expect(r.classes).toEqual(['old-forms', 'old-css']);
    expect(r.before).not.toContain('>*');
  });

  it('every flex container with a gap gets its space from margins', () => {
    const r = run(OLD);
    const missing = [];
    for (const rule of RULES) {
      if (!/(^|[;\s])gap\s*:/.test(rule.css) || !/display\s*:\s*(inline-)?flex/.test(rule.css)) continue;
      for (const s of split(rule.sel)) if (!r.before.includes(`${s}>*`)) missing.push(s);
    }
    expect(missing).toEqual([]);
    expect(r.before).not.toMatch(/undefined|NaN/);
    expect(r.after).not.toMatch(/undefined|NaN/);
  });

  // The script tells a flex gap from a grid gap by the display it can find: in
  // the rule, in another rule of the same selector, or of a class it adds to.
  it('every rule with a gap says or inherits whether it is flex or grid', () => {
    const bare = (s) => s.replace(/^html\S*\s+/, ''); // a theme, text size or layout on <html>
    const shown = new Set();
    for (const rule of RULES) if (/display\s*:\s*(inline-)?(flex|grid)/.test(rule.css)) split(rule.sel).forEach((s) => shown.add(bare(s)));
    const grids = /grid-(template|auto)-/;
    const unclear = [];
    for (const rule of RULES) {
      if (!/(^|[;\s])((row|column)-)?gap\s*:/.test(rule.css) || /display\s*:/.test(rule.css) || grids.test(rule.css)) continue;
      for (const s of split(rule.sel)) {
        const parts = s.split(/\s+/).pop().match(/^[a-z]+|[.#][\w-]+/g) || [];
        if (!shown.has(bare(s)) && !parts.some((p) => shown.has(p))) unclear.push(s);
      }
    }
    expect(unclear, 'add display:flex or display:grid to the rule').toEqual([]);
  });

  it('inset and the inline shorthands are written out', () => {
    const r = run(OLD);
    const missing = [];
    for (const rule of RULES) {
      if (!/(^|[;\s])(inset(-inline-(start|end))?|(margin|padding)-inline)\s*:/.test(rule.css)) {
        // What the script does not translate must not come in unnoticed.
        if (/(^|[;\s])(inset-(block|inline)\b(?!-start|-end)|inset-block-|(margin|padding)-block)/.test(rule.css)) missing.push(rule.sel);
        continue;
      }
      for (const s of split(rule.sel)) if (!r.after.includes(`${s}{`)) missing.push(s);
    }
    expect(missing).toEqual([]);
    expect(r.after).toContain('.preset .ren{right:0}');
  });

  // One selector an engine does not know drops the whole rule, also for the
  // selectors beside it.
  it('no rule mixes a newer selector with ones an old engine knows', () => {
    const newer = /:(has|is|where|focus-visible)\b/;
    const mixed = RULES.filter((r) => { const n = split(r.sel).filter((s) => newer.test(s)).length; return n > 0 && n < split(r.sel).length; });
    expect(mixed.map((r) => r.sel), 'give the newer selector a rule of its own').toEqual([]);
  });

  it('a wrapping row keeps its own margins and takes the space of its items back', () => {
    const r = run(OLD, { sheet: '.a { display:flex; flex-wrap:wrap; gap:4px 16px; margin-bottom:6px; } @media (min-width:600px) { .b { display:flex; } } .b { display:grid; gap:10px; }' });
    expect(r.before).toContain('.a>*{-webkit-margin-start:0;--in-e:16px;--in-b:4px');
    expect(r.after).toContain('margin-bottom:calc(6px + var(--in-b) - var(--out-b))');
    expect(r.before).toContain('@media (min-width:600px){.b>*+*{-webkit-margin-start:10px}}');
  });
});
