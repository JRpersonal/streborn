// Discussion #2434: a long save notice in a key's own line ran down the tile
// one or two words per line, because the line fell into the grid column
// "Key n" sits in, which a "Blocked" badge in the head shrinks to a few words.
// The line spans the whole tile, stops after four lines and keeps the whole
// text as its tooltip.
import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url));

describe('the key tile line in the UI 2.0 layout', () => {
  const css = readFileSync(join(here, 'ui2radio.css'), 'utf8');
  const rule = /html\.ui2 #view-box \.preset \.ui2-key-status \{([^}]*)\}/.exec(css)[1];

  it('spans the whole tile, not the column "Key n" sits in', () => {
    expect(rule).toMatch(/grid-column:\s*1\s*\/\s*-1/);
  });

  it('stops after four lines and breaks only words wider than the tile', () => {
    expect(rule).toMatch(/-webkit-line-clamp:\s*4/);
    expect(rule).toMatch(/overflow:\s*hidden/);
    expect(rule).toMatch(/overflow-wrap:\s*break-word/);
    expect(rule).not.toMatch(/overflow-wrap:\s*anywhere/);
  });

  it('still takes no room while empty', () => {
    expect(css).toMatch(/html\.ui2 #view-box \.preset \.ui2-key-status:empty \{ display: none; \}/);
  });

  it('keeps the whole text as the tooltip', () => {
    const js = readFileSync(join(here, 'ui2radio.js'), 'utf8');
    const fn = js.slice(js.indexOf('function keyStatusLine('), js.indexOf('export function keyReport('));
    expect(fn).toContain('line.title = st.text');
    expect(fn).toContain("line.removeAttribute('title')");
  });
});
