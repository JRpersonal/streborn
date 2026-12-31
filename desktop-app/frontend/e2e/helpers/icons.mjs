// helpers/icons.mjs: which of the app's icons (src/glyphs.js) an element shows.

import { expect } from '@playwright/test';
import * as glyphs from '../../src/glyphs.js';

const ICONS = Object.entries(glyphs).filter(([k]) => k.endsWith('_ICON') && k !== 'REPEAT_ONE_ICON');

// iconsIn names the icons drawn inside loc, in order: "PAUSE", "REPEAT 1" with
// the 1 beside the loop, "?" for a drawing glyphs.js does not have.
async function iconsIn(loc) {
  return loc.evaluate((el, icons) => {
    const body = (svg) => svg.innerHTML;
    const names = new Map(icons.map(([name, html]) => {
      const t = document.createElement('div');
      t.innerHTML = html;
      return [body(t.querySelector('svg')), name.replace('_ICON', '')];
    }));
    return [...el.querySelectorAll('svg')].map((svg) => {
      const one = svg.parentElement.querySelector(':scope > .rep1');
      return (names.get(body(svg)) || '?') + (one ? ` ${one.textContent}` : '');
    });
  }, ICONS);
}

// expectIcon waits until loc shows exactly the named icons.
export const expectIcon = (loc, ...names) => expect.poll(() => iconsIn(loc), { message: String(loc) }).toEqual(names);
