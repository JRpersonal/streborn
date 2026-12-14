// STR always tries the station's own pictures first (Jens, 2026-12-10). The
// order: the large icon the station's homepage declares (looked up in Go, by
// the homepage host the tile carries), the radio-browser favicon, the
// homepage's /favicon.ico, DuckDuckGo's 48 px icon per station host, an http
// favicon, the monogram. The WDR 2 key that wore a blurry DuckDuckGo favicon is
// the case this is about.
import { describe, it, expect } from 'vitest';
import { logoImgTag, stationLogoCandidates, stationLogoChain } from './logos.js';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { logoRequest } from './stickers/data.js';
import { logoImg } from './views/recent.js';

const wdr2 = {
  name: 'WDR 2 Rhein und Ruhr',
  homepage: 'http://wdr2.de/',
  url: 'https://wdr-wdr2-rheinruhr.icecastssl.wdr.de/wdr/wdr2/rheinruhr/mp3/128/stream.mp3',
  url_resolved: 'https://wdr-wdr2-rheinruhr.icecastssl.wdr.de/wdr/wdr2/rheinruhr/mp3/128/stream.mp3',
};

describe('stationLogoCandidates order', () => {
  it('puts the station\'s own pictures ahead of DuckDuckGo', () => {
    const c = stationLogoCandidates({ ...wdr2, favicon: 'https://cdn.example/wdr2.png' });
    expect(c[0]).toBe('https://cdn.example/wdr2.png');
    expect(c[1]).toBe('https://wdr2.de/favicon.ico');
    expect(c.slice(2).every((u) => u.startsWith('https://icons.duckduckgo.com/ip3/'))).toBe(true);
    expect(c[2]).toBe('https://icons.duckduckgo.com/ip3/wdr2.de.ico');
  });

  it('without a favicon starts with the homepage\'s favicon.ico, not DuckDuckGo', () => {
    const c = stationLogoCandidates(wdr2);
    expect(c[0]).toBe('https://wdr2.de/favicon.ico');
    expect(c[1]).toBe('https://icons.duckduckgo.com/ip3/wdr2.de.ico');
  });

  it('keeps an http-only favicon last', () => {
    const c = stationLogoCandidates({ ...wdr2, favicon: 'http://wdr2.de/logo.png' });
    expect(c[c.length - 1]).toBe('http://wdr2.de/logo.png');
    expect(c[0]).toBe('https://wdr2.de/favicon.ico');
  });

  it('never asks a shared or dynamic-DNS homepage host for its favicon.ico', () => {
    const c = stationLogoCandidates({ homepage: 'http://radioeure.ddns.net/', url: 'http://radioeure.ddns.net:8000/s' });
    expect(c.some((u) => u.includes('ddns.net'))).toBe(false);
  });

  it('stores the same order in the key chain', () => {
    expect(stationLogoChain(wdr2).split('|')).toEqual(stationLogoCandidates(wdr2));
  });
});

describe('the homepage host reaches the Go resolver', () => {
  it('a search tile carries the homepage host even without a favicon', () => {
    const tag = logoImgTag(wdr2, 'logo');
    expect(tag).toContain('data-logo-brand="wdr2.de"');
    expect(tag).toContain('data-logo-fav=""');
  });

  it('a key whose stored art is only DuckDuckGo icons is resolved by its homepage', () => {
    const key = {
      type: 'radio', name: 'WDR 2', homepage: 'http://wdr2.de/', stream_url: wdr2.url,
      art: 'https://icons.duckduckgo.com/ip3/wdr2.de.ico|https://icons.duckduckgo.com/ip3/wdr-wdr2-rheinruhr.icecastssl.wdr.de.ico',
    };
    const r = logoRequest(key);
    expect(r.direct).toBe('');
    expect(r.lookup.brand).toBe('wdr2.de');
  });

  it('a key saved with the homepage icon in front hands that icon over first', () => {
    const icon = 'https://www1.wdr.de/resources/img/favicon/apple-touch-icon.png';
    const key = {
      type: 'radio', name: 'WDR 2', homepage: 'http://wdr2.de/', stream_url: wdr2.url,
      art: `${icon}|https://wdr2.de/favicon.ico|https://icons.duckduckgo.com/ip3/wdr2.de.ico`,
    };
    expect(logoRequest(key).direct).toBe(icon);
  });
});

// Jens, 2026-12-10 (privacy): a station's homepage is read for its declared
// icon only for a station the user plays or keeps. A search result, browse
// list or favorites list never asks for it.
describe('the homepage is read only for stations the user plays or keeps', () => {
  it('a search or browse tile does not mark the homepage lookup', () => {
    expect(logoImgTag(wdr2, 'fav')).not.toContain('data-logo-home');
  });

  it('a key or Recently-played tile marks it', () => {
    expect(logoImgTag(wdr2, 'preset-logo', { allowHomepage: true })).toContain('data-logo-home="1"');
  });

  it('a Recently-played entry asks with the homepage allowed', () => {
    const tag = logoImg({ source: 'radio', name: 'WDR 2', url: wdr2.url, homepage: wdr2.homepage, art: '' });
    expect(tag).toContain('data-logo-home="1"');
    expect(tag).toContain('data-logo-brand="wdr2.de"');
  });

  it('a sticker of a key asks with the homepage allowed', () => {
    expect(logoRequest({ type: 'radio', name: 'WDR 2', homepage: wdr2.homepage, stream_url: wdr2.url, art: '' })
      .lookup.allowHomepage).toBe(true);
  });

  // The search and station lists render through logoImgTag without the
  // option; the key tiles and Recently played pass it. Read from the sources so
  // a later edit cannot switch a list of unplayed stations over unnoticed.
  it('only the key tiles and Recently played pass allowHomepage', () => {
    const src = (p) => readFileSync(fileURLToPath(new URL(p, import.meta.url)), 'utf8');
    for (const p of ['./views/music/search.js', './views/music/ui2stations.js']) {
      expect(src(p), p).toContain('logoImgTag(');
      expect(src(p), p).not.toContain('allowHomepage');
    }
    expect(src('./views/music/presettiles.js')).toContain("'preset-logo', { allowHomepage: true }");
    expect(src('./views/recent.js')).toContain("'rc-logo', { allowHomepage: true }");
    // The window hands the mark to Go as the resolver's fourth argument.
    expect(src('./main.js')).toContain("const allowHomepage = img.dataset.logoHome === '1';");
    expect(src('./main.js')).toContain('ResolveStationLogo(fav, brand, hosts, allowHomepage)');
  });
});

// A station logo borrowed from a sister entry (radiobrowser familylogo.go) is
// often an SVG the speaker display cannot draw. The broadcaster's site icon it
// replaced stays right behind it, the raster picture the agent hands the
// display instead.
describe('stationLogoCandidates with a borrowed station logo', () => {
  it('keeps the site icon second, before the homepage favicon.ico', () => {
    const got = stationLogoCandidates({
      favicon: 'https://www1.wdr.de/resources/img/wdr/logo/epgmodule/wdr2_logo_claim.svg',
      site_favicon: 'https://www1.wdr.de/resources-v5.139.1/img/favicon/apple-touch-icon.png',
      homepage: 'https://www1.wdr.de/radio/wdr2/',
    });
    expect(got.slice(0, 3)).toEqual([
      'https://www1.wdr.de/resources/img/wdr/logo/epgmodule/wdr2_logo_claim.svg',
      'https://www1.wdr.de/resources-v5.139.1/img/favicon/apple-touch-icon.png',
      'https://www1.wdr.de/favicon.ico',
    ]);
  });
  it('a plain http site icon is not carried', () => {
    const got = stationLogoCandidates({ favicon: 'https://a.example/logo.svg', site_favicon: 'http://a.example/favicon.ico' });
    expect(got).not.toContain('http://a.example/favicon.ico');
  });
});
