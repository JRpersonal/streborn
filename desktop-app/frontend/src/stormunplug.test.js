import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

// A speaker that refuses every key (1036) needs a restart of its own. On the
// chassis STR never restarts by software, both buttons used to restart ST
// Reborn alone, which clears nothing, while the text warned against the one
// thing that helps there: unplugging it (#2812).
const here = dirname(fileURLToPath(import.meta.url));
const read = (p) => readFileSync(join(here, p), 'utf8').replace(/\r\n/g, '\n');

describe('restart advice for a speaker that refuses its keys', () => {
  for (const [file, from] of [['banners/speaker.js', 'if (sb) sb.onclick'], ['banners/attention.js', "case 'stormRestart':"]]) {
    it(`${file} asks for the plug before restarting ST Reborn alone`, () => {
      const src = read(file);
      const block = src.slice(src.indexOf(from));
      const ask = block.indexOf('if (unplugNeeded(plan))');
      expect(ask).toBeGreaterThan(-1);
      expect(ask).toBeLessThan(block.indexOf('await restartSpeaker('));
    });
  }

  it('no longer tells anyone to leave the plug in', () => {
    expect(JSON.parse(read('i18n/bundles/en.json'))['speaker.stormBanner']).not.toMatch(/plug/i);
    expect(JSON.parse(read('i18n/bundles/de.json'))['speaker.stormBanner']).not.toMatch(/Stecker/);
  });
});
