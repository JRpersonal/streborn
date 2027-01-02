import { describe, it, expect } from 'vitest';
import { readFileSync, readdirSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

// The phone page's own copies of sentences the app has too, held together here:
// the alarm editor's hints (#3074), and the way to a music server, which names
// the app's Library tab and its button by what stands on them.

const here = dirname(fileURLToPath(import.meta.url));
const page = readFileSync(join(here, '..', '..', '..', 'internal', 'webui', 'assets', 'index.html'), 'utf8').replace(/\r\n/g, '\n');
const table = (name) => {
  const start = page.indexOf(`var ${name} = {`);
  return new Function(`${page.slice(start, page.indexOf('\n};', start) + 3)}; return ${name};`)();
};
const hints = table('I18NAH');
const all = [...page.matchAll(/^ {2}'?([a-zA-Z-]+)'?:\{.*[,{]brNoServer:"([^"]*)"/gm)];
const CODE = { 'zh-Hans': 'zh', 'pt-BR': 'pt' };
const dir = join(here, 'i18n', 'bundles');

for (const file of readdirSync(dir).filter((f) => f.endsWith('.json'))) {
  const loc = file.replace('.json', '');
  const app = JSON.parse(readFileSync(join(dir, file), 'utf8'));
  const code = CODE[loc] || loc;
  describe(`phone page and app say the same, ${loc}`, () => {
    it('about the max volume and about the group', () => {
      expect(hints[code]).toEqual({ alarmOverMax: app['alarms.overMax'], alarmGroupOnly: app['alarms.groupOnly'] });
      expect(app['alarms.overMax']).toContain('{{n}}');
      if (loc !== 'en') expect(hints[code].alarmGroupOnly).not.toBe(hints.en.alarmGroupOnly);
    });
    it('about where a music server is added', () => {
      const text = (all.find((m) => m[1] === code) || [])[2];
      expect(text).toContain(app['nav.library']);
      expect(text).toContain(app['library.onSpeakersBtn']);
    });
  });
}
