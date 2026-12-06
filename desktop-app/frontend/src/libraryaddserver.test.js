import { describe, it, expect } from 'vitest';
import { addServerErrorText } from './views/library.js';
import { t } from './i18n/index.js';

// A manual add where nothing listened at any address tried says so in the
// app's own words (mail report 2026-12-06: Twonky was switched off, and the
// raw error named only the first path tried). Any other failure keeps the
// underlying error after the usual sentence.
describe('addServerErrorText', () => {
  it('names the switched-off or mistyped server when nothing answered', () => {
    const e = 'STR_NO_ANSWER: nothing listens at "192.0.2.21:9000": Get "http://192.0.2.21:9000/rootDesc.xml": dial tcp 192.0.2.21:9000: connectex: refused';
    expect(addServerErrorText(e)).toBe(t('library.addServerNoAnswer'));
    expect(addServerErrorText(new Error(e))).toBe(t('library.addServerNoAnswer'));
  });

  it('keeps the raw error when a server answered with something else', () => {
    const e = 'no media server found at "192.0.2.21": device at http://192.0.2.21:5000/x exposes no ContentDirectory service';
    expect(addServerErrorText(e)).toBe(`${t('library.addServerError')}: ${e}`);
  });
});
