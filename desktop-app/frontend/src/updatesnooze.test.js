// "Remind me in 7 days" on the app update notice (utils.js,
// snoozeUpdateNotices): every update notice stays away for exactly a week,
// across restarts, then comes back if an update is still waiting.
import { describe, it, expect, beforeEach } from 'vitest';
import { readFileSync, readdirSync } from 'node:fs';
import { clearUpdateSnooze, snoozeUpdateNotices, updateNoticesSnoozed, UPDATE_SNOOZE_DAYS } from './utils.js';
import en from './i18n/bundles/en.json';
import de from './i18n/bundles/de.json';

const DAY = 24 * 3600 * 1000;
const T0 = Date.UTC(2026, 11, 19, 12, 0, 0);

describe('update notices put off for 7 days', () => {
  beforeEach(() => clearUpdateSnooze());

  it('is a week', () => {
    expect(UPDATE_SNOOZE_DAYS).toBe(7);
  });

  it('shows the notices when nothing was put off', () => {
    expect(updateNoticesSnoozed(T0)).toBe(false);
  });

  it('hides them at once, still 6 days later, and shows them again after 7', () => {
    snoozeUpdateNotices(T0);
    expect(updateNoticesSnoozed(T0)).toBe(true);
    expect(updateNoticesSnoozed(T0 + 6 * DAY)).toBe(true);
    expect(updateNoticesSnoozed(T0 + 7 * DAY - 1000)).toBe(true);
    expect(updateNoticesSnoozed(T0 + 7 * DAY)).toBe(false);
    expect(updateNoticesSnoozed(T0 + 8 * DAY)).toBe(false);
  });

  it('forgets a snooze that ran out, so it does not come back with a clock set back', () => {
    snoozeUpdateNotices(T0);
    expect(updateNoticesSnoozed(T0 + 7 * DAY)).toBe(false);
    expect(updateNoticesSnoozed(T0 + DAY)).toBe(false);
  });

  it('never stays longer than a week when the clock was set back after snoozing', () => {
    snoozeUpdateNotices(T0);
    expect(updateNoticesSnoozed(T0 - 30 * DAY)).toBe(false);
    expect(updateNoticesSnoozed(T0)).toBe(false);
  });

  it('ends early on a manual check', () => {
    snoozeUpdateNotices(T0);
    clearUpdateSnooze();
    expect(updateNoticesSnoozed(T0 + DAY)).toBe(false);
  });

  it('has the button text in every language', () => {
    expect(en['banner.remindIn7Days']).toBe('Remind me in 7 days');
    expect(de['banner.remindIn7Days']).toBe('In 7 Tagen erinnern');
    const dir = new URL('./i18n/bundles/', import.meta.url);
    for (const f of readdirSync(dir).filter((n) => n.endsWith('.json'))) {
      const b = JSON.parse(readFileSync(new URL(f, dir), 'utf8'));
      expect(b['banner.remindIn7Days'], f).toMatch(/7/);
    }
  });
});
