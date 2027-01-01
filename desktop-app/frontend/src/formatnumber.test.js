// formatNumber follows the app's language, not one fixed country.
import { afterEach, describe, expect, it } from 'vitest';
import { AVAILABLE_LOCALES, getLocale, setLocale } from './i18n/index.js';
import { formatNumber } from './utils.js';

const before = getLocale();
afterEach(() => setLocale(before));

describe('formatNumber', () => {
  it('groups the digits as the chosen language does', () => {
    const shown = {};
    for (const l of ['en', 'de', 'cs', 'ja', 'pt-BR']) {
      setLocale(l);
      shown[l] = formatNumber(1234567).replace(/\s/g, ' ');
    }
    expect(shown).toEqual({ en: '1,234,567', de: '1.234.567', cs: '1 234 567', ja: '1,234,567', 'pt-BR': '1.234.567' });
  });

  it('writes the digits 0 to 9 in every language, Arabic included', () => {
    const codes = AVAILABLE_LOCALES.map((l) => l.code || l);
    expect(codes).toContain('ar');
    for (const l of codes) {
      setLocale(l);
      expect(formatNumber(1234567).replace(/[^\p{Nd}]/gu, ''), l).toBe('1234567');
    }
  });

  it('shows 0 for nothing and for no number', () => {
    for (const v of [0, null, undefined, 'x']) expect(formatNumber(v)).toBe('0');
  });
});
