// Discussion #2230: the track on the speaker's panel can show for 10 s after
// each change of song or station instead of all the time. These tests pin
// the wiring in Speaker settings, Sound & display: the choice goes out alone
// through an optional binding, the row shows only where the agent draws on
// the panel and answers brief at all, and every bundle names both choices.
import { describe, it, expect } from 'vitest';
import { readdirSync, readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { allSource, srcOf } from './test/source.js';

const all = allSource();
const BUNDLES = join(dirname(fileURLToPath(import.meta.url)), 'i18n', 'bundles');

describe('display track brief choice (#2230)', () => {
  it('writes the choice alone, through an optional binding', () => {
    expect(srcOf('SetDisplayTrackBrief')).toContain("callOptionalBinding('SetDisplayTrackBrief', [host, port, brief])");
    expect(all).toContain('await SetDisplayTrackBrief(box.host, box.port, brief);');
  });

  it('offers the row only with the track on, on the panel, and with an agent that answers brief', () => {
    expect(all).toContain('id="displayTrackBriefRow"');
    expect(all).toContain("dtBrief = r && typeof r.brief === 'boolean' ? r.brief : null;");
    expect(all).toContain("dtBriefRow.classList.toggle('hidden', !(dtEnabled === true && dtOnPanel && dtBrief !== null))");
  });

  it('puts the previous choice back when the speaker refuses it', () => {
    expect(all).toMatch(/catch \(e\) \{\s*dtBrief = before;\s*paintDtBrief\(\);/);
  });

  it('names both choices in every bundle', () => {
    for (const f of readdirSync(BUNDLES).filter((n) => n.endsWith('.json'))) {
      const b = JSON.parse(readFileSync(join(BUNDLES, f), 'utf8'));
      for (const k of ['settingsView.displayTrackDurationLabel', 'settingsView.displayTrackAlways', 'settingsView.displayTrackBrief']) {
        expect(typeof b[k], `${f} ${k}`).toBe('string');
        expect(b[k].length, `${f} ${k}`).toBeGreaterThan(0);
      }
    }
  });
});
