// STR always tries the station's own pictures first (Jens, 2026-12-10). The
// order: the large icon the station's homepage declares (looked up in Go, by
// the homepage host the tile carries), the radio-browser favicon, the
// homepage's /favicon.ico, DuckDuckGo's 48 px icon per station host, an http
// favicon, the monogram. The WDR 2 key that wore a blurry DuckDuckGo favicon is
// the case this is about.
import { describe, it, expect } from 'vitest';
import { logoImgTag, stationLogoCandidates, stationLogoChain } from './logos.js';
import { logoRequest } from './stickers/data.js';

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
