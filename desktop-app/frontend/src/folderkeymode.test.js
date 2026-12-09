// #2269: a folder key keeps the shuffle and repeat it was saved with. The
// Library's "Save to key" sends both, so the speaker can start the folder
// with them on every press of the key.
import { describe, it, expect } from 'vitest';
import { srcOf } from './test/source.js';

describe('folder key mode', () => {
  it('Save to key sends the Library shuffle and repeat along', () => {
    const save = srcOf('librarySaveFolderAsPreset');
    expect(save).toContain('shuffle: !!libState.shuffle');
    expect(save).toContain("repeat_mode: libState.repeat || 'off'");
  });
});
