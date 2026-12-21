// The batch update's pre-scan warns about a USB stick and about weak Wi-Fi,
// and until now it never looked at storage at all.
//
// The single-box update has asked since the ST30 reports and stops to confirm
// when it is tight. So the owner of a tight speaker got a warning or no warning
// depending purely on which button he pressed, and the batch is exactly the
// button somebody with five speakers uses.
import { describe, it, expect } from 'vitest';
import { readFileSync } from 'fs';
import { fileURLToPath } from 'url';
import { dirname, join } from 'path';
import { srcOf } from './test/source.js';

const here = dirname(fileURLToPath(import.meta.url));
const bundleDir = join(here, 'i18n', 'bundles');
const langs = ['ar', 'de', 'en', 'es', 'fr', 'ja', 'lt', 'lv', 'nl', 'pl', 'tr', 'uk', 'zh-Hant', 'zh-Hans', 'pt-BR', 'sv', 'da', 'nb', 'fi'];
const KEY = 'updateAll.noteTightNand';

// The pre-scan loop of the batch update, from the notes array to the prompt
// that renders it.
const batch = srcOf('runUpdateAllBoxes');
const scan = batch.slice(batch.indexOf('const notes = []'), batch.indexOf('const notes = []') + 3200);

describe('the batch update warns about tight storage', () => {
  it('takes the storage reading from the Go plan', () => {
    // PlanUpdateAll (fleetops.go) asks BoxStoragePreflight for every update
    // target; the window renders the reading and never asks the speaker twice.
    expect(batch).toContain('PlanUpdateAll(candidates)');
    expect(batch).toContain('plan.storage');
    expect(scan).toContain('storage[b.host]');
    expect(scan).toContain(KEY);
    expect(scan).not.toContain('BoxStoragePreflight(');
  });

  it('renders the gate verdict instead of deciding for itself', () => {
    // Deriving this in JavaScript went wrong twice on the single-box path: it
    // compared the raw agent size instead of the compression-credited need,
    // and it credited a present engine only when one field was reported.
    expect(scan).toContain('pf.tight');
    expect(scan).toContain('pf.freeBytes');
    expect(scan).toContain('pf.needBytes');
    expect(scan).not.toMatch(/nandNeed|0\.7|ubifs/i);
  });

  it('never blocks a batch when the headroom is unknown', () => {
    // An older agent reports no free figure at all, and a speaker that cannot
    // answer must not stop the other four from being updated: the plan leaves
    // such a speaker out of its storage list, and the note is skipped.
    const at = scan.indexOf('storage[b.host]');
    expect(scan.slice(at, at + 120)).toMatch(/if \(pf && pf\.tight\)/);
  });

  it('is a note, not a second confirmation', () => {
    // The batch already asks once for the whole run. Tight storage costs a
    // re-delivered engine after the reboot, which the flow does by itself.
    const at = scan.indexOf('storage[b.host]');
    const end = scan.indexOf('const warnings');
    expect(at).toBeGreaterThan(0);
    expect(scan.slice(at, end)).not.toContain('confirmWarn');
  });

  it('has the string in every language, with the same placeholders', () => {
    for (const lang of langs) {
      const b = JSON.parse(readFileSync(join(bundleDir, `${lang}.json`), 'utf8'));
      expect(b[KEY], `${lang} is missing ${KEY}`).toBeTruthy();
      for (const ph of ['{{name}}', '{{freeMB}}', '{{needMB}}']) {
        expect(b[KEY], `${lang} lost ${ph}`).toContain(ph);
      }
    }
  });

  it('keeps real umlauts in the German string', () => {
    const de = JSON.parse(readFileSync(join(bundleDir, 'de.json'), 'utf8'))[KEY];
    expect(de).toMatch(/[äöüß]/);
    expect(de).not.toMatch(/\b(noetig|laeuft|fuer|ueber)\b/);
  });
});
