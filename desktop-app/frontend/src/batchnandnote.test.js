// Tight storage on a speaker is no question for its owner. What the update
// clears is STR's own and comes back by itself, and nobody can judge from a
// dialog whether deleting it is a good idea (Jens, 2026-12-23). So neither the
// single update nor "Update all" asks or mentions it. The one thing said is
// that another SoundTouch tool left something on the speaker: the owner put
// that there and can remove it.
import { describe, it, expect } from 'vitest';
import { readFileSync } from 'fs';
import { fileURLToPath } from 'url';
import { dirname, join } from 'path';
import { srcOf } from './test/source.js';
import { knownForeignSoftware } from './update/single.js';

const here = dirname(fileURLToPath(import.meta.url));
const bundleDir = join(here, 'i18n', 'bundles');
const langs = ['ar', 'de', 'en', 'es', 'fr', 'it', 'ja', 'lt', 'lv', 'nl', 'pl', 'cs', 'tr', 'uk', 'zh-Hant', 'zh-Hans', 'pt-BR', 'sv', 'da', 'nb', 'fi'];
const bundle = (l) => JSON.parse(readFileSync(join(bundleDir, `${l}.json`), 'utf8'));
const KEY = 'update.foreignSoftwareNote';

const batch = srcOf('runUpdateAllBoxes');
const single = srcOf('runSingleBoxUpdate');
const singleStorage = single.slice(single.indexOf('BoxStoragePreflight('), single.indexOf('mayStayDark('));

describe('tight storage before an update', () => {
  it('names another SoundTouch tool, and only one STR knows', () => {
    expect(knownForeignSoftware({ conflictingMod: 'AfterTouch', foreignDirs: 'aftertouch' })).toBe('AfterTouch');
    expect(knownForeignSoftware({ foreignDirs: 'sixback, soundploy' })).toBe('SixBack, SoundPloy');
    // A folder STR does not recognise may be the speaker's own.
    expect(knownForeignSoftware({ foreignDirs: 'somedir' })).toBe('');
    expect(knownForeignSoftware({ freeBytes: 1, needBytes: 2, tight: true })).toBe('');
    expect(knownForeignSoftware(null)).toBe('');
  });

  it('the single update informs and never asks', () => {
    expect(singleStorage).toContain('pf.tight');
    expect(singleStorage).toContain(KEY);
    expect(singleStorage).not.toContain('confirmWarn');
    expect(singleStorage).not.toContain('return;');
  });

  it('"Update all" takes the reading from the Go plan and notes only the tool', () => {
    expect(batch).toContain('PlanUpdateAll(candidates)');
    expect(batch).toContain('storage[b.host]');
    expect(batch).toContain(KEY);
    expect(batch).not.toContain('BoxStoragePreflight(');
    expect(batch).not.toContain('needBytes');
  });

  it('has the note in every language, and the old questions are gone', () => {
    for (const l of langs) {
      const b = bundle(l);
      for (const ph of ['{{name}}', '{{software}}']) expect(b[KEY], `${l} ${ph}`).toContain(ph);
      expect(b[KEY], l).not.toMatch(/[–—!?？]| - /);
      if (l !== 'en') expect(b[KEY], l).not.toBe(bundle('en')[KEY]);
      for (const gone of ['update.tightNandTitle', 'update.tightNandBody', 'update.tightNandNamedBody', 'updateAll.noteTightNand', 'update.spotifyTooFullToast']) {
        expect(b[gone], `${l} ${gone}`).toBeUndefined();
      }
    }
  });
});
