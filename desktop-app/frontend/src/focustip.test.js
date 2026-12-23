import { describe, expect, it } from 'vitest';
import { tipText } from './focustip.js';

describe('the keyboard tooltip', () => {
  it('shows the title of a control that is only an icon', () => {
    expect(tipText('Actions', '\u22EF')).toBe('Actions');
    expect(tipText('Mute', '')).toBe('Mute');
  });

  it('says nothing when there is no title or the button shows the same words', () => {
    expect(tipText('', 'Play')).toBe('');
    expect(tipText(null, 'Play')).toBe('');
    expect(tipText('Play  folder', '\u25B6 Play\nfolder')).toBe('');
  });

  it('keeps a title that says more than the button', () => {
    expect(tipText('Play the whole folder', 'Play')).toBe('Play the whole folder');
  });
});
