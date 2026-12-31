// One sign per meaning, in both desktop layouts (#1587, a tester's request):
// the star marks a favourite, the plus saves to a preset key. The classic
// Library's "Save folder as preset" wore a star emoji and the UI 2.0 Library's
// folder key button a six-squares drawing, while every other key save (radio
// search, Recently played, Pandora, the UI 2.0 rows) already showed a plus.
import { describe, it, expect } from 'vitest';
import { allSource, srcContaining } from './test/source.js';
import { folderActionsHTML } from './shell2/library.js';
import { KEY_PLUS } from './shell2/keybtn.js';
import { setLocale } from './i18n/index.js';

setLocale('en');

const STARS = /&#9733;|&#9734;|&#11088;|[★☆⭐]/;
// The shared drawing, and the emoji it replaced.
const PLUS = /PLUS_ICON|&#10133;|➕/;

// Every <button ...>...</button> in the source whose class list contains cls.
function buttonsWithClass(src, cls) {
  const re = new RegExp(`<button[^>]*class="(?:[^"]*\\s)?${cls}(?:[\\s"$])[^>]*>[\\s\\S]*?</button>`, 'g');
  return src.match(re) || [];
}

describe('star = favourite, plus = save to key', () => {
  const src = allSource();

  it('no key-save button wears a star', () => {
    // The classic buttons that save to a key, by their class.
    for (const cls of ['pick', 'rc-pick', 'pandora-pick', 'lib-save-folder-btn']) {
      const found = buttonsWithClass(src, cls);
      expect(found.length, cls).toBeGreaterThan(0);
      for (const b of found) {
        expect(b, cls).not.toMatch(STARS);
        expect(b, cls).toMatch(PLUS);
      }
    }
    // The star emoji is gone from the app altogether.
    expect(src).not.toContain('&#11088;');
  });

  it('no favourite button wears a plus', () => {
    for (const cls of ['fav-toggle', 'rc-fav', 'ui2-st-fav']) {
      const found = buttonsWithClass(src, cls);
      expect(found.length, cls).toBeGreaterThan(0);
      for (const b of found) expect(b, cls).not.toMatch(PLUS);
    }
  });

  it('the UI 2.0 Library folder key is the same plus as every UI 2.0 key save', () => {
    const html = folderActionsHTML({ speaker: 'Kitchen', folder: 'Evening Sessions' });
    const key = html.match(/<button[^>]*lib2-key-folder[\s\S]*?<\/button>/)[0];
    expect(key).toContain(KEY_PLUS);
    expect(src).not.toContain('KEYS_ICON');
    expect(srcContaining('lib-save-folder-btn')).toContain('$' + '{PLUS_ICON}');
  });
});
