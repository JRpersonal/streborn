// Faults of the speaker itself (speakerfaults.js): the agent's codes become
// words the owner can act on, a code this app does not know is never shown,
// and a speaker whose reading is not fresh shows none.
import { describe, it, expect } from 'vitest';
import { setLocale, t } from './i18n/index.js';
import { FAULTS, faultBlocking, faultText, speakerFaultBoxes, speakerFaultCodes } from './speakerfaults.js';
import en from './i18n/bundles/en.json';
import de from './i18n/bundles/de.json';

const BUNDLES = import.meta.glob('./i18n/bundles/*.json', { eager: true, import: 'default' });

const portable = (extra = {}) => ({
  host: '192.0.2.30', friendlyName: 'Garden', model: 'SoundTouch Portable', kind: 'str', speakerFaults: 'battery-no-answer', ...extra,
});

describe('speakerFaultCodes', () => {
  it('reads the agent\'s comma-separated codes and keeps the known ones in order', () => {
    expect(speakerFaultCodes(portable())).toEqual(['battery-no-answer']);
    expect(speakerFaultCodes(portable({ speakerFaults: ' some-future-fault , battery-no-answer,battery-no-answer' })))
      .toEqual(['battery-no-answer']);
  });

  it('shows nothing for no fault, an unknown code, or a reading that is not fresh', () => {
    expect(speakerFaultCodes(portable({ speakerFaults: '' }))).toEqual([]);
    expect(speakerFaultCodes(portable({ speakerFaults: undefined }))).toEqual([]);
    expect(speakerFaultCodes(portable({ speakerFaults: 'some-future-fault' }))).toEqual([]);
    expect(speakerFaultCodes(portable({ offline: true }))).toEqual([]);
    expect(speakerFaultCodes(portable({ kind: 'stock' }))).toEqual([]);
    expect(speakerFaultCodes(null)).toEqual([]);
    // Inherited names are no codes.
    expect(speakerFaultCodes(portable({ speakerFaults: 'toString,constructor' }))).toEqual([]);
  });

  it('keeps the fault beside a power-cycle notice: both sentences are true', () => {
    expect(speakerFaultCodes(portable({ boxHealth: 'firmware-unresponsive' }))).toEqual(['battery-no-answer']);
  });

  it('lists the speakers with a fault', () => {
    const ok = { host: '192.0.2.31', friendlyName: 'Kitchen', kind: 'str' };
    expect(speakerFaultBoxes([ok, portable()]).map((b) => b.host)).toEqual(['192.0.2.30']);
    expect(speakerFaultBoxes(undefined)).toEqual([]);
  });
});

describe('the words', () => {
  it('a battery that does not answer blocks playing and says what to try', () => {
    expect(faultBlocking('battery-no-answer')).toBe(true);
    expect(faultBlocking('some-future-fault')).toBe(false);
    expect(faultText('some-future-fault')).toBeNull();
    setLocale('en');
    const keys = faultText('battery-no-answer');
    expect(t(keys.title, { name: 'Garden' })).toBe('Check the battery of Garden.');
    expect(t(keys.text)).toBe('The battery does not answer. On a Portable this usually means the battery is worn out, '
      + 'and the speaker can then stay silent even though the display works. Try Bluetooth from your phone: '
      + 'if it stays silent too, the battery needs replacing.');
  });

  it('German says du, with real umlauts', () => {
    expect(de['speaker.faultBatteryTitle']).toBe('Prüf den Akku von {{name}}.');
    expect(de['speaker.faultBatteryText']).toContain('deinem Handy');
    expect(de['speaker.faultBatteryText']).toContain('heißt');
    expect(de['speaker.faultBatteryText']).not.toMatch(/heisst|fuer|ueber|muessen/i);
  });

  it('every bundle carries every fault\'s words, names the speaker, and uses no dash as punctuation', () => {
    const langs = Object.keys(BUNDLES);
    expect(langs.length).toBe(14);
    for (const def of Object.values(FAULTS)) {
      expect(en[def.title]).toBeTruthy();
      for (const [file, bundle] of Object.entries(BUNDLES)) {
        expect(bundle[def.title], `${file} ${def.title}`).toContain('{{name}}');
        expect(bundle[def.text], `${file} ${def.text}`).toBeTruthy();
        expect(bundle[def.text], `${file} ${def.text}`).toContain('Bluetooth');
        expect(`${bundle[def.title]} ${bundle[def.text]}`, file).not.toMatch(/[–—]| - /);
      }
    }
  });
});
