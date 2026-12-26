import { describe, it, expect, afterEach } from 'vitest';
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
