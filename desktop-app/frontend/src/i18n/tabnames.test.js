import { describe, it, expect, afterEach } from 'vitest';
import { readFileSync } from 'node:fs';
import { AVAILABLE_LOCALES, t, tIn } from './index.js';
import { setUi2Preview } from '../uipreview.js';

// A text that sends people to a tab names it as the layout on screen does:
// the classic names lead nowhere in UI 2.0, the default.
describe('tab names in texts', () => {
  afterEach(() => { setUi2Preview(true); });

  it('follow the layout', () => {
    setUi2Preview(true);
    expect(tIn('en', 'setup.installDoneHint')).toContain('the Radio tab');
    expect(tIn('en', 'speaker.groupKeyErrorMoved', { name: 'Den' })).toMatch(/^Den: .*the Speakers > Groups tab/);
    setUi2Preview(false);
    expect(tIn('en', 'setup.installDoneHint')).toContain('the Listen to music tab');
    expect(tIn('en', 'settingsView.webhookRemoteLegendGroup')).toContain('Multi-room tab');
  });

  // The classic tab name written into a text leads nowhere in UI 2.0.
  it('stand in no text by hand', () => {
    for (const { code } of AVAILABLE_LOCALES) {
      const b = JSON.parse(readFileSync(new URL(`./bundles/${code}.json`, import.meta.url), 'utf8'));
      const name = b['nav.music'];
      const hits = Object.keys(b).filter((k) => k !== 'nav.music' && b[k].includes(name));
      expect(hits, code).toEqual([]);
    }
    setUi2Preview(true);
    expect(tIn('en', 'setup.playHowGoBtn')).toBe('Go to Radio');
    expect(tIn('en', 'spotify.presetsTwice', { twice: 'Twice' })).toContain('"Radio" tab');
  });

  it('are filled in every language', () => {
    const keys = ['setup.installDoneHint', 'setup.playHowStep1', 'setup.pairRestoreFailed', 'settingsView.webhookGroupKeyNote',
      'settingsView.webhookRemoteLegendGroup', 'settingsView.keyActionGroupConflict', 'speaker.groupKeyErrorMoved'];
    for (const { code } of AVAILABLE_LOCALES) {
      for (const k of keys) {
        const place = k === 'setup.installDoneHint' || k === 'setup.playHowStep1' ? 'ui2.nav.radio' : 'ui2.speakers.groups';
        const s = tIn(code, k, { name: 'x' });
        expect(s, `${code} ${k}`).toContain(tIn(code, place));
        expect(s, `${code} ${k}`).not.toContain('{{');
      }
    }
    expect(t('setup.installDoneHint')).not.toContain('{{');
  });
});
