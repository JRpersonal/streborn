import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { skipRangeDays, skipRuns } from './views/settings/alarmsmodel.js';

// Ranges of days without an alarm (Ideas discussion #2312) exist twice: in the
// app (views/settings/alarmsmodel.js) and on the phone page the speaker serves
// without a bundler (internal/webui/assets/index.html). Both have to cut the
// same days out of a range and group the same runs, or the two editors would
// show one list two ways. This lifts the phone's functions off the page and
// holds them to the app's.

const here = dirname(fileURLToPath(import.meta.url));
const page = readFileSync(join(here, '..', '..', '..', 'internal', 'webui', 'assets', 'index.html'), 'utf8');

function lift(name) {
  const start = page.indexOf(`function ${name}(`);
  expect(start, `${name} missing from the phone page`).toBeGreaterThan(-1);
  const end = page.indexOf('\n}\n', start);
  return page.slice(start, end + 2);
}

const phone = new Function(
  `${lift('alarmAddDays')}\n${lift('alarmRangeDays')}\n${lift('alarmSkipRuns')}\nreturn { alarmRangeDays, alarmSkipRuns };`,
)();

describe('phone page and app agree on skip ranges', () => {
  const ranges = [
    ['2026-12-24', '2027-01-06'],
    ['2026-12-24', ''],
    ['2026-12-24', '2026-12-23'],
    ['2028-02-27', '2028-03-01'],
    ['2026-10-24', '2026-10-27'],
    ['2026-02-30', '2026-03-02'],
  ];
  for (const [from, to] of ranges) {
    it(`expands ${from} to ${to || '(none)'} the same way`, () => {
      expect(phone.alarmRangeDays(from, to)).toEqual(skipRangeDays(from, to));
    });
  }

  it('groups the same runs', () => {
    const list = ['2027-01-01', '2026-12-24', '2026-12-25', '2026-12-26', '2026-12-31', '2026-12-25', 'bad', '2027-03-01'];
    expect(phone.alarmSkipRuns(list)).toEqual(skipRuns(list));
    expect(phone.alarmSkipRuns([])).toEqual([]);
  });
});
