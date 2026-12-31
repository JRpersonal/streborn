// A speaker that did not open its access in time gets its settings back and is
// watched on for minutes. The screen says so, with the minutes left, and the
// checklist after a failure names no cable, Wi-Fi or stick: the speaker is on
// the network, none of them opens the access.
import { describe, it, expect, afterEach } from 'vitest';
import { readFileSync, readdirSync } from 'node:fs';
import { accessWaitHint, installHelpHtml } from './installhelp.js';
import { setLocale, t } from '../../i18n/index.js';

afterEach(() => { setLocale('en'); });

describe('the late wait for the install access', () => {
  it('names the minutes left, rounded up', () => {
    setLocale('en');
    expect(accessWaitHint({ phase: 'access', remainingMs: 195000 })).toContain('up to 4 more min');
    // Singular must read correctly too: the old wording gave "1 more minutes".
    expect(accessWaitHint({ phase: 'access', remainingMs: 60000 })).toContain('up to 1 more min');
    setLocale('de');
    expect(accessWaitHint({ phase: 'access', remainingMs: 60000 })).toContain('bis zu 1 Min.');
  });
  it('stays silent during the ordinary wait and in other phases', () => {
    expect(accessWaitHint({ phase: 'access', elapsedMs: 90000 })).toBe('');
    expect(accessWaitHint({ phase: 'settle', remainingMs: 60000 })).toBe('');
    expect(accessWaitHint(null)).toBe('');
  });
  it('asks the owner to unplug when the speaker ignored the restart', () => {
    setLocale('en');
    const hint = accessWaitHint({ phase: 'access', unplug: true, remainingMs: 60000 });
    expect(hint).not.toBe('');
    // The unplug prompt wins over the minutes line.
    expect(hint).not.toContain('up to 1 more min');
    expect(hint).toBe(t('setup.unplugForRestart'));
    // Only on the access step.
    expect(accessWaitHint({ phase: 'settle', unplug: true })).toBe('');
  });
  it('the unplug prompt is in every bundle without em dashes', () => {
    const dir = new URL('../../i18n/bundles/', import.meta.url);
    for (const f of readdirSync(dir)) {
      const s = JSON.parse(readFileSync(new URL(f, dir), 'utf8'))['setup.unplugForRestart'];
      expect(s, f).toBeTruthy();
      expect(s, f).not.toContain('—');
    }
  });
  it('a restore that could not be confirmed gets a retry and the log, nothing about cable, Wi-Fi or stick', () => {
    for (const net of [true, false]) {
      const html = installHelpHtml('restore-failed', net, { model: 'Cinemate' });
      expect(html.match(/<li>/g)).toHaveLength(2);
      for (const k of ['netWifi', 'netCable', 'wifi', 'stick']) {
        expect(html).not.toContain(t('setup.help.' + k));
      }
    }
  });
  it('is in every bundle with its slot and without em dashes', () => {
    const dir = new URL('../../i18n/bundles/', import.meta.url);
    for (const f of readdirSync(dir)) {
      const s = JSON.parse(readFileSync(new URL(f, dir), 'utf8'))['setup.accessLate'];
      expect(s, f).toContain('{{min}}');
      expect(s, f).not.toContain('—');
    }
  });
  it('a failed unlock gets a retry and the log, nothing about network or stick', () => {
    for (const net of [true, false]) {
      const html = installHelpHtml('restarting-after-unlock', net, { model: 'Cinemate' });
      expect(html.match(/<li>/g)).toHaveLength(2);
      for (const k of ['netOnNetwork', 'netWifi', 'netCable', 'wifi', 'stick']) {
        expect(html).not.toContain(t('setup.help.' + k));
      }
    }
  });
});
