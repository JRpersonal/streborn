// Faults of the speaker itself (speakerfaults.js): the agent's codes become
// words the owner can act on, a code this app does not know is never shown,
// and a speaker whose reading is not fresh shows none.
import { describe, it, expect } from 'vitest';
import { setLocale, t } from './i18n/index.js';
import { FAULTS, faultBlocking, faultText, faultTextKey, speakerFaultBoxes, speakerFaultCodes } from './speakerfaults.js';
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

  it('a follower that keeps losing the group\'s sound is a notice that names the usual cause', () => {
    expect(faultBlocking('group-audio-lost')).toBe(false);
    expect(speakerFaultCodes(portable({ speakerFaults: 'group-audio-lost,battery-no-answer' })))
      .toEqual(['group-audio-lost', 'battery-no-answer']);
    setLocale('en');
    const keys = faultText('group-audio-lost');
    expect(t(keys.title, { name: 'Hi-fi' })).toBe('Hi-fi keeps losing the group\'s sound.');
    expect(t(keys.text)).toBe('The music reaches it from the group\'s main speaker over your network, and that path '
      + 'keeps breaking. This often happens when the path between the two speakers runs over a mesh node or '
      + 'repeater, also when one of them is on a cable. Connect both to the same access point, or connect the mesh '
      + 'node or repeater to your router by cable.');
    // The cable goes to the mesh node or repeater, never to the speaker: a
    // Wireless Link Adapter has no network socket, and a wired follower
    // (field screenshot 2026-12-11) already has one.
    expect(t(keys.text)).not.toMatch(/ethernet|connect (it|the speaker) .*cable/i);
  });

  it('Bose software that did not finish starting blocks playing and says to cut the power', () => {
    expect(faultBlocking('bose-not-started')).toBe(true);
    expect(speakerFaultCodes(portable({ speakerFaults: 'bose-not-started' }))).toEqual(['bose-not-started']);
    setLocale('en');
    const keys = faultText('bose-not-started');
    expect(t(keys.title, { name: 'Kitchen' })).toBe('The Bose software of Kitchen did not finish starting.');
    expect(t(faultTextKey('bose-not-started', false))).toBe('The speaker\'s own software got stuck while starting up, '
      + 'so it plays nothing. Unplug it from power for a minute, then plug it back in. If it still does not play, '
      + 'leave it unplugged for a few hours and try again.');
    // A Portable's battery stays in: it gets its AUX restart instead.
    expect(t(faultTextKey('bose-not-started', true))).toContain('hold AUX for about ten seconds');
    // The other codes have one sentence for every speaker.
    expect(faultTextKey('battery-no-answer', true)).toBe('speaker.faultBatteryText');
    expect(faultTextKey('some-future-fault', false)).toBe('');
    expect(de['speaker.faultBootTitle']).toBe('Die Bose-Software von {{name}} ist nicht fertig gestartet.');
    expect(de['speaker.faultBootText']).toContain('Zieh den Stecker für eine Minute');
    expect(de['speaker.faultBootText']).toContain('ein paar Stunden ohne Strom');
  });

  it('German says du, with real umlauts', () => {
    expect(de['speaker.faultGroupAudioTitle']).toBe('{{name}} verliert immer wieder den Ton der Gruppe.');
    expect(de['speaker.faultGroupAudioText']).toContain('über dein Netzwerk');
    expect(de['speaker.faultGroupAudioText']).toContain('reißt');
    expect(de['speaker.faultGroupAudioText']).toContain('Verbinde beide');
    expect(de['speaker.faultGroupAudioText']).toContain('schließ den Mesh-Knoten');
    expect(de['speaker.faultGroupAudioText']).not.toMatch(/ueber|reisst|Ihr |Sie mit/);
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
        expect(`${bundle[def.title]} ${bundle[def.text]}`, file).not.toMatch(/[–—]| - /);
        if (def.textPortable) {
          expect(bundle[def.textPortable], `${file} ${def.textPortable}`).toBeTruthy();
          expect(bundle[def.textPortable], file).not.toMatch(/[–—]| - /);
        }
      }
    }
    // What each one says to try, in every language: Bluetooth for the
    // battery, the mesh node or repeater for the group's sound.
    for (const [file, bundle] of Object.entries(BUNDLES)) {
      expect(bundle['speaker.faultBatteryText'], file).toContain('Bluetooth');
      expect(bundle['speaker.faultGroupAudioText'], file).toMatch(/mesh|メッシュ/i);
      // The Portable restarts with AUX on its charger, never by its plug.
      expect(bundle['speaker.faultBootTextPortable'], file).toContain('AUX');
      expect(bundle['speaker.faultBootTextPortable'], file).toContain('Portable');
      expect(bundle['speaker.faultBootText'], file).not.toContain('AUX');
    }
  });
});
