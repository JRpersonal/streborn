import { describe, expect, it } from 'vitest';
import { setLocale } from '../../i18n/index.js';
import { keyStripHTML, keyStripModel } from './keystrip.js';

describe('the keys above a speaker page tabs', () => {
  const model = keyStripModel(
    [{ slot: 1, name: 'BBC <1>' }, { slot: 2, name: 'Rock' }, { slot: 8, name: 'Row two' }],
    [{ slot: 1, name: 'Old' }, { slot: 4, name: 'Deezer mix' }], 2);

  it('shows six keys, STR first, then what the speaker keeps itself', () => {
    expect(model.map((k) => k.name)).toEqual(['BBC <1>', 'Rock', '', 'Deezer mix', '', '']);
    expect(model.filter((k) => k.on).map((k) => k.slot)).toEqual([2]);
  });

  it('never marks an empty key as playing', () => {
    expect(keyStripModel([], [], 3).some((k) => k.on)).toBe(false);
  });

  it('escapes names, names every key and says which one plays', () => {
    setLocale('en');
    const html = keyStripHTML(model);
    expect(html).not.toContain('<1>');
    expect(html).toContain('aria-label="Key 2: Rock"');
    expect(html.match(/aria-current="true"/g)).toHaveLength(1);
    expect(html).toContain('aria-label="Key 3: empty"');
    expect(html.match(/is-empty/g)).toHaveLength(3);
  });
});
