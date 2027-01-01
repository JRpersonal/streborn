// A failed install's message comes from the Go side in English. An ST10 owner
// on 9.0.41 with the German interface read "Installation fehlgeschlagen: The
// speaker at ... runs Bose firmware 9.0.41, which is too old for the install
// over the network ..." (2026-12-11). The codes whose advice the screen gives
// in full get a sentence from the language bundle; the English message moves
// into the install log.
import { describe, it, expect, afterEach } from 'vitest';
import { readFileSync } from 'node:fs';
import { installFailureText, installHelpHtml } from './installhelp.js';
import { setLocale } from '../../i18n/index.js';

const LANGS = ['ar', 'de', 'en', 'es', 'fr', 'it', 'ja', 'lt', 'lv', 'nl', 'pl', 'cs', 'tr', 'uk', 'zh-Hant', 'zh-Hans', 'pt-BR', 'sv', 'da', 'nb', 'fi'];
const KEYS = ['setup.fail.firmwareTooOld', 'setup.fail.speakerStarting', 'setup.fail.speakerNotSetUp', 'setup.fail.speakerSetupWifi', 'setup.help.setupWifi'];

afterEach(() => { setLocale('en'); });

describe('installFailureText', () => {
  it('says firmware-too-old in German, with the version, and no English', () => {
    setLocale('de');
    const s = installFailureText({ ok: false, code: 'firmware-too-old', firmware: '9.0.41', message: 'The speaker at 192.0.2.1 runs Bose firmware 9.0.41, which is too old' });
    expect(s).toBe('Der Lautsprecher läuft mit Bose-Firmware 9.0.41, und die ist zu alt für die Installation über das Netzwerk. ST Reborn hat am Lautsprecher nichts verändert.');
    expect(s).not.toMatch(/speaker at|too old/);
  });
  it('says it in English too, and never names the address', () => {
    setLocale('en');
    const s = installFailureText({ code: 'firmware-too-old', firmware: '9.0.41' });
    expect(s).toContain('Bose firmware 9.0.41');
    expect(s).not.toMatch(/192\.0\.2/);
  });
  it('a missing version reads as a question mark, never as a placeholder', () => {
    setLocale('de');
    const s = installFailureText({ code: 'firmware-too-old' });
    expect(s).toContain('Bose-Firmware ?');
    expect(s).not.toContain('{{');
  });
  it('the starting-up and not-set-up codes have their own sentence', () => {
    setLocale('de');
    expect(installFailureText({ code: 'speaker-starting' })).toMatch(/startet noch/);
    expect(installFailureText({ code: 'speaker-not-set-up' })).toMatch(/1038/);
  });
  it('a speaker that never came back from an earlier restart: its name, and hours without power instead of network steps', () => {
    setLocale('de');
    const box = { host: '192.0.2.61', friendlyName: 'Küche', model: 'SoundTouch 20' };
    const code = 'not-back-after-restart';
    expect(installFailureText({ code }, box)).toMatch(/^Küche antwortet nicht mehr/);
    expect(installFailureText({ code })).not.toContain('{{');
    for (const net of [true, false]) {
      const html = installHelpHtml(code, net, box);
      expect(html).toContain('mindestens über Nacht');
      expect(html).not.toContain('Akku');
      expect(html.match(/<li>/g)).toHaveLength(3);
    }
    const portable = installHelpHtml(code, true, { ...box, model: 'SoundTouch Portable' });
    expect(portable).toContain('AUX');
    expect(portable).toContain('Akku');
    expect(portable).not.toContain('Zieh den Stecker');
    expect(installHelpHtml('not-reachable', true, box)).not.toContain('über Nacht');
  });
  it('every other code keeps the English message (empty here)', () => {
    for (const code of ['install-window-closed', 'not-reachable', 'control-unresponsive', 'restarting-after-unlock', 'install-timeout', '', undefined]) {
      expect(installFailureText({ code }), String(code)).toBe('');
    }
    expect(installFailureText(null)).toBe('');
  });
  it('is in every language bundle, with the version slot and without em dashes', () => {
    for (const lang of LANGS) {
      const b = JSON.parse(readFileSync(new URL(`../../i18n/bundles/${lang}.json`, import.meta.url), 'utf8'));
      for (const k of KEYS) {
        expect(b[k], `${lang} ${k}`).toBeTruthy();
        expect(b[k], `${lang} ${k}`).not.toContain('—');
      }
      expect(b['setup.fail.firmwareTooOld'], lang).toContain('{{version}}');
    }
  });
  it('the codes are the ones the Go install reports', () => {
    const go = readFileSync(new URL('../../../../install_str.go', import.meta.url), 'utf8');
    for (const code of ['firmware-too-old', 'speaker-starting', 'speaker-not-set-up']) {
      expect(go).toContain(`res.Code = "${code}"`);
    }
  });
  it('the install screen uses the sentence as the headline and keeps the English message in the log', () => {
    const src = readFileSync(new URL('./install.js', import.meta.url), 'utf8');
    expect(src).toContain("t('setup.installFailed', { msg: localMsg || msg })");
    expect(src).toContain('localMsg && result.message ? result.message');
    // The failure report still carries the English message.
    expect(src).toContain("fillFailReport(foundBox, 'install:' + ((result && result.code) || 'unknown'), msg)");
  });
});
