// The header mark is the app icon on its own dark tile and looks the same in
// every theme (discussion #1587): its colours are fixed in the SVG, nothing in
// it follows the theme's text colour, and only the dark themes add a ring
// around the tile so it does not melt into a dark page.
import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';

const main = readFileSync(new URL('./main.js', import.meta.url), 'utf8');
const css = readFileSync(new URL('./style.css', import.meta.url), 'utf8');
const shell2 = readFileSync(new URL('./shell2/shell2.css', import.meta.url), 'utf8');

const logo = main.match(/<span class="app-logo" aria-hidden="true">([\s\S]*?)<\/span>/);

describe('header logo', () => {
  it('draws the app icon: the dark tile, light dots and line, the red heartbeat', () => {
    expect(logo).not.toBeNull();
    const svg = logo[1];
    expect(svg).toMatch(/<rect width="64" height="64" rx="10" fill="#1b2636"\/>/);
    expect(svg.match(/fill="#eef2f6"/g)).toHaveLength(1);
    expect(svg.match(/stroke="#eef2f6"/g)).toHaveLength(2);
    expect(svg).toMatch(/stroke="#cc0000"/);
  });

  it('takes no colour from the theme', () => {
    expect(logo[1]).not.toMatch(/currentColor/);
    const rule = css.match(/\n\.app-logo \{([^}]*)\}/);
    expect(rule).not.toBeNull();
    expect(rule[1]).not.toMatch(/(^|[^-])color:/);
    expect(shell2).not.toMatch(/\.app-logo \{[^}]*(^|[^-])color:/);
  });

  it('rings the tile only in the dark themes, outside its shape', () => {
    expect(css).toMatch(/\nhtml:not\(\.a11y-light\) \.app-logo \{ box-shadow: 0 0 0 1px rgba\(255, 255, 255, 0\.\d+\); \}/);
  });
});
