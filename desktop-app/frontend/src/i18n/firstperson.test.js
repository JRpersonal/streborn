// The app speaks for one person: STR is built and answered by a single
// maintainer, so no text may say "we", "us" or "our" (German: "wir", "uns",
// "unser"). A plural voice promises a team that is not there. Where the app
// talks about itself it uses "I" ("I'll keep looking") or no person at all.
//
// Only the English and German bundles are checked here; the other languages
// follow them through the translation pass.
import { describe, it, expect } from 'vitest';
import en from './bundles/en.json';
import de from './bundles/de.json';

// Strings where a match is not a pronoun: "US" the country is upper case and
// filtered below; the weekday row abbreviates Wednesday as "We".
const ALLOWED_KEYS = new Set(['alarms.dow']);

function hits(bundle, words) {
  const re = new RegExp(`(^|[^\\p{L}])(${words})(?=[^\\p{L}]|$)`, 'giu');
  const out = [];
  for (const [key, value] of Object.entries(bundle)) {
    if (typeof value !== 'string' || ALLOWED_KEYS.has(key)) continue;
    for (const m of value.matchAll(re)) {
      if (m[2] === 'US') continue;
      out.push(`${key}: ${m[2]}`);
    }
  }
  return out;
}

describe('the app texts speak in the first person singular', () => {
  it('has no "we", "us" or "our" in the English bundle', () => {
    expect(hits(en, "we|we're|we've|we'll|us|our|ours|ourselves|let's")).toEqual([]);
  });

  it('has no "wir", "uns" or "unser" in the German bundle', () => {
    expect(hits(de, 'wir|uns|unser\\p{L}*')).toEqual([]);
  });

  it('still catches the plural voice, so the checks are not vacuous', () => {
    expect(hits({ a: 'Tell us what you think', b: 'Our guide', c: 'Only in the US' }, 'us|our'))
      .toEqual(['a: us', 'b: Our']);
    expect(hits({ a: 'Sag uns, wie du es findest', b: 'Unsere Anleitung' }, 'wir|uns|unser\\p{L}*'))
      .toEqual(['a: uns', 'b: Unsere']);
  });
});
