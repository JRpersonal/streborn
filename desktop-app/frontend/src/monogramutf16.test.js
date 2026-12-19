// #2640: on the macOS app v1.20.2, Find stations for "RFI" showed only
// "Error: String contained an illegal UTF-16 sequence" and no results. One
// radio-browser result is named "\u{1F4FA} RFI Monde": the TV emoji lies
// outside the Basic Multilingual Plane, so in a JS string it is a surrogate
// pair. Every result row draws a monogram tile from the name's first
// character, which was charAt(0), the first UTF-16 code unit, so half of the
// pair. encodeURIComponent throws a URIError on a lone surrogate (WebKit's
// wording is the one in the report, V8 says "URI malformed"), the throw left
// the row renderer, and the search's catch replaced the whole list with it.
// The phone page's preset keys and favourites drew the same monogram.
import { describe, it, expect } from 'vitest';
import { readFileSync } from 'fs';
import { fileURLToPath } from 'url';
import { dirname, join } from 'path';
import { logoImgTag, monogramDataUri, monogramLetter } from './logos.js';
import { decodeXmlEntities, encodeURIStrict, rowsHTML, wellFormed } from './utils.js';

const RFI_MONDE = '\u{1F4FA} RFI Monde';
const HIGH = RFI_MONDE.charAt(0); // '\uD83D', the cut the old code made
const LOW = RFI_MONDE.charAt(1); // '\uDCFA'
// Names cut right inside the emoji, the way a per-code-unit slice cuts them.
const CUT = [HIGH, `RFI ${HIGH}`, `${LOW} RFI Monde`, `RFI ${HIGH}x${LOW}`];

const isWellFormed = (s) => { try { encodeURIComponent(s); return true; } catch { return false; } };
const shownLetter = (uri) => decodeURIComponent(uri.split(',')[1]).match(/<text[^>]*>([^<]*)<\/text>/)[1];

describe('monogram of a name with an emoji (#2640)', () => {
  it('the old first-code-unit cut is what made encodeURIComponent throw', () => {
    expect(isWellFormed(HIGH)).toBe(false);
    expect(() => encodeURIComponent(`<text>${HIGH}</text>`)).toThrow(URIError);
  });

  it('draws "\u{1F4FA} RFI Monde" with its first letter and does not throw', () => {
    expect(monogramLetter(RFI_MONDE)).toBe('R');
    const uri = monogramDataUri(RFI_MONDE);
    expect(uri.startsWith('data:image/svg+xml;utf8,')).toBe(true);
    expect(shownLetter(uri)).toBe('R');
  });

  it('shows a name made only of emoji whole, never half of it', () => {
    expect(monogramLetter('\u{1F4FA}\u{1F4FB}')).toBe('\u{1F4FA}');
    expect(shownLetter(monogramDataUri('\u{1F4FA}'))).toBe('\u{1F4FA}');
  });

  it('survives a name already cut inside the emoji', () => {
    for (const name of CUT) {
      expect(() => monogramDataUri(name), JSON.stringify(name)).not.toThrow();
      expect(isWellFormed(shownLetter(monogramDataUri(name))), JSON.stringify(name)).toBe(true);
    }
    expect(monogramLetter(HIGH)).toBe('\ufffd');
    expect(monogramLetter(`${LOW} RFI Monde`)).toBe('R');
  });

  it('keeps the letters it showed before for ordinary names', () => {
    expect(monogramLetter('bayern 3')).toBe('B');
    expect(monogramLetter('  1LIVE')).toBe('1');
    expect(monogramLetter('\u00d6 1')).toBe('\u00d6');
    expect(monogramLetter('')).toBe('?');
    expect(monogramLetter(undefined)).toBe('?');
    // A name opening with punctuation shows its first letter now.
    expect(monogramLetter('- TOP 100 -')).toBe('T');
    expect(shownLetter(monogramDataUri('<R&B>'))).toBe('R');
  });

  it('builds the result row logo for the station', () => {
    const tag = logoImgTag({ name: RFI_MONDE, url: 'https://rfi.example/rfimonde-64.mp3' }, 'fav');
    expect(tag).toContain('data-logo-mono="data:image/svg+xml;utf8,');
  });
});

describe('wellFormed', () => {
  const run = (impl) => {
    expect(impl(RFI_MONDE)).toBe(RFI_MONDE);
    expect(impl(HIGH)).toBe('\ufffd');
    expect(impl(`RFI ${HIGH}`)).toBe('RFI \ufffd');
    expect(impl(`${LOW} RFI`)).toBe('\ufffd RFI');
    expect(impl(`${HIGH}${HIGH}${LOW}`)).toBe(`\ufffd${HIGH}${LOW}`);
    expect(impl(null)).toBe('');
    for (const s of CUT) expect(isWellFormed(impl(s)), JSON.stringify(s)).toBe(true);
  };

  it('replaces lone surrogates and keeps pairs, with String.prototype.toWellFormed', () => run(wellFormed));

  it('does the same on an engine without toWellFormed', () => {
    const native = String.prototype.toWellFormed;
    delete String.prototype.toWellFormed;
    try {
      run(wellFormed);
    } finally {
        if (native) String.prototype.toWellFormed = native;
    }
  });

  it('lets encodeURIStrict take a cut name', () => {
    expect(encodeURIStrict(`RFI ${HIGH}`)).toBe('RFI%20%EF%BF%BD');
    expect(encodeURIStrict(RFI_MONDE)).toBe('%F0%9F%93%BA%20RFI%20Monde');
  });
});

describe('decodeXmlEntities with characters past the BMP', () => {
  it('decodes a numeric reference to the emoji whole', () => {
    expect(decodeXmlEntities('&#128250; RFI Monde')).toBe(RFI_MONDE);
    expect(decodeXmlEntities('&#x1F4FA; RFI Monde')).toBe(RFI_MONDE);
    expect(decodeXmlEntities('Rock &amp; Roll &#233;')).toBe('Rock & Roll \u00e9');
  });

  it('turns a reference to a lone surrogate or past U+10FFFF into U+FFFD', () => {
    expect(decodeXmlEntities('&#xD83D;')).toBe('\ufffd');
    expect(decodeXmlEntities('&#55357;')).toBe('\ufffd');
    expect(decodeXmlEntities('&#x110000;')).toBe('\ufffd');
    expect(decodeXmlEntities('&#0;')).toBe('\ufffd');
  });
});

describe('one bad entry never takes the list down', () => {
  it('rowsHTML drops only the row that throws and keeps the indices', () => {
    const list = [{ name: 'A' }, { name: 'boom' }, { name: 'C' }];
    const warn = console.warn;
    console.warn = () => {};
    try {
      const html = rowsHTML(list, (s, i) => {
        if (s.name === 'boom') throw new URIError('String contained an illegal UTF-16 sequence');
        return `<li data-i="${i}">${s.name}</li>`;
      });
      expect(html).toBe('<li data-i="0">A</li><li data-i="2">C</li>');
    } finally {
      console.warn = warn;
    }
    expect(rowsHTML(null, () => 'x')).toBe('');
  });
});

describe('phone page monogram (#2640)', () => {
  const here = dirname(fileURLToPath(import.meta.url));
  const phone = readFileSync(join(here, '..', '..', '..', 'internal', 'webui', 'assets', 'index.html'), 'utf8').replace(/\r\n/g, '\n');
  const fn = (name) => {
    const start = phone.indexOf(`function ${name}(`);
    if (start < 0) throw new Error(`${name} not found on the phone page`);
    return phone.slice(start, phone.indexOf('\n}\n', start) + 2);
  };
  const letterRe = phone.match(/\nvar MONO_LETTER = null;\ntry \{[^\n]*\} catch \(e\) \{\}\n/);
  const presetMonogram = new Function(
    `${fn('wellFormedText')}\n${letterRe[0]}\n${fn('presetMonogramLetter')}\n${fn('presetMonogram')}\nreturn presetMonogram;`)();

  it('draws the preset key and favourite of "\u{1F4FA} RFI Monde" with its first letter', () => {
    expect(shownLetter(presetMonogram(RFI_MONDE))).toBe('R');
  });

  it('survives a name cut inside the emoji', () => {
    for (const name of CUT) {
      expect(() => presetMonogram(name), JSON.stringify(name)).not.toThrow();
    }
    expect(shownLetter(presetMonogram('\u{1F4FA}'))).toBe('\u{1F4FA}');
  });

  it('matches the desktop app tile for the same name', () => {
    for (const name of [RFI_MONDE, 'bayern 3', 'Radio <1>', '\u{1F4FA}', ...CUT]) {
      expect(presetMonogram(name), JSON.stringify(name)).toBe(monogramDataUri(name));
    }
  });
});
