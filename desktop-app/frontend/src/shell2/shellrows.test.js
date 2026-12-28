// The shell's grid rows (discussion #2861). The shell is a size container, and
// the WebKit of Safari 18.4 to 26.0 leaves an `auto` row of such a grid at its
// items' minimum (min-height 0): the tab row was 1px high in the macOS app and
// the page lay under the tabs. Chromium and newer WebKit do not show it, so the
// rule itself is checked here; e2e/specs/desktop-ui2-menu-row.spec.mjs measures
// the page.
import { describe, expect, it } from 'vitest';
import { readFileSync } from 'node:fs';

const css = readFileSync(new URL('./shell2.css', import.meta.url), 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');

describe('the shell grid', () => {
  it('has no auto row', () => {
    const rows = [...css.matchAll(/\.ui2-shell\s*\{([^}]*)\}/g)]
      .flatMap((m) => [...m[1].matchAll(/grid-template-rows:([^;]+);/g)])
      .map((m) => m[1].trim());
    expect(rows.length).toBeGreaterThan(0);
    for (const r of rows) expect(r).not.toMatch(/\bauto\b/);
  });
});
