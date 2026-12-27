// The phone page (internal/webui/assets/index.html) carries its own copy of
// the Wi-Fi symbol (wifisignal.js), because the speaker serves it without a
// bundler. This holds the two together: the same drawing, the same scale and,
// in every language, the same words (discussion #2826).

import { describe, expect, it, vi } from 'vitest';
import { readdirSync, readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { wifiLevel, wifiSVG, wiredSVG } from './wifisignal.js';

const here = dirname(fileURLToPath(import.meta.url));
const page = readFileSync(join(here, '..', '..', '..', 'internal', 'webui', 'assets', 'index.html'), 'utf8').replace(/\r\n/g, '\n');
const bundles = join(here, 'i18n', 'bundles');

const slice = (from, to) => {
  const i = page.indexOf(from);
  expect(i, from).toBeGreaterThan(-1);
  return page.slice(i, page.indexOf(to, i));
};
const words = new Function(`${slice('var I18NWF = {', '\n};')}\n}; return I18NWF;`)();
const code = slice('var WIFI_EVERY_MS', '\nvar peersList');

// load runs the page's own Wi-Fi code on a stand-in page.
function load({ zone = {}, offline = false, visible = 'visible', fetch } = {}) {
  const env = { visibilityState: visible };
  const document = {
    get visibilityState() { return env.visibilityState; },
    getElementById: (id) => (id === 'statusCard' ? { classList: { contains: () => offline } } : null),
    querySelectorAll: () => [],
  };
  const api = new Function('document', 'fetch', 'T', 'zone', 'escapeHtml', `${code}
    return { wifiOf, wifiOwn, wifiSVG, wifiSymbol, wifiWords, loadWifi, set: function(v){ wifiSeen = v; }, get: function(){ return wifiSeen; } };`)(
    document, fetch, words.en, zone, (s) => String(s).replace(/"/g, '&quot;'));
  return { ...api, env };
}

const paths = (svg) => [...svg.matchAll(/<(path|circle)\b([^>]*)\/>/g)].map((m) => m[1] + m[2]);

describe('the phone page draws the desktop symbol', () => {
  it('level by level, and the plug', () => {
    const p = load();
    for (const signal of ['EXCELLENT_SIGNAL', 'GOOD_SIGNAL', 'MARGINAL_SIGNAL', 'POOR_SIGNAL']) {
      p.set({ self: { signal, link: 'wifi' } });
      const w = p.wifiOf('self');
      expect(w.arcs, signal).toBe(wifiLevel(signal));
      expect(paths(p.wifiSVG(w)), signal).toEqual(paths(wifiSVG(w.arcs)));
    }
    p.set({ self: { link: 'wired' } });
    expect(paths(p.wifiSVG(p.wifiOf('self')))).toEqual(paths(wiredSVG()));
  });

  it('draws nothing for what is not known', () => {
    const p = load();
    expect(p.wifiOf('self')).toBeNull();
    p.set({ self: {}, peers: { '192.0.2.1': { link: 'wifi' }, '192.0.2.2': { signal: 'NO_SIGNAL', link: 'wifi' }, '192.0.2.3': { signal: 'constructor', link: 'wifi' } } });
    for (const who of ['self', '192.0.2.1', '192.0.2.2', '192.0.2.3', '192.0.2.4']) {
      expect(p.wifiOf(who), who).toBeNull();
      expect(p.wifiSymbol(p.wifiOf(who), true)).toBe('');
    }
  });

  it('says the same words in every language', () => {
    const codeOf = { 'pt-BR': 'pt', 'zh-Hans': 'zh' };
    const keys = { wfExcellent: 'excellent', wfGood: 'good', wfFair: 'fair', wfWeak: 'weak', wfWired: 'wired', wfPair: 'pairWeakest' };
    const files = readdirSync(bundles).filter((f) => f.endsWith('.json'));
    expect(Object.keys(words)).toHaveLength(files.length);
    for (const f of files) {
      const lang = f.replace('.json', '');
      const bundle = JSON.parse(readFileSync(join(bundles, f), 'utf8'));
      const own = words[codeOf[lang] || lang];
      for (const [k, w] of Object.entries(keys)) expect(own[k], `${lang} ${k}`).toBe(bundle[`wifi.${w}`]);
    }
  });
});

describe('this speaker', () => {
  const zone = { stereo: true, members: [{ isSelf: true, ip: '192.0.2.10' }, { ip: '192.0.2.11' }] };

  it('shows the weaker half of a stereo pair', () => {
    const p = load({ zone });
    p.set({ self: { signal: 'GOOD_SIGNAL', link: 'wifi' }, peers: { '192.0.2.11': { signal: 'POOR_SIGNAL', link: 'wifi' } } });
    expect(p.wifiOwn()).toMatchObject({ arcs: 1, pair: true });
    p.set({ self: { link: 'wired' }, peers: {} });
    expect(p.wifiOwn()).toBeNull();
    p.set({ self: { link: 'wired' }, peers: { '192.0.2.11': { link: 'wired' } } });
    expect(p.wifiOwn()).toMatchObject({ wired: true });
  });

  it('shows nothing while it does not answer', () => {
    const p = load({ offline: true });
    p.set({ self: { signal: 'GOOD_SIGNAL', link: 'wifi' } });
    expect(p.wifiOwn()).toBeNull();
  });
});

describe('asking the agent', () => {
  const answer = (status, type, body) => ({ status, ok: status < 400, headers: { get: () => type }, json: async () => body });

  it('asks at most every five minutes and never in the background', async () => {
    vi.useFakeTimers();
    try {
      const fetch = vi.fn(async () => answer(200, 'application/json', { self: { link: 'wired' }, peers: {} }));
      const p = load({ fetch, visible: 'hidden' });
      await p.loadWifi();
      expect(fetch).not.toHaveBeenCalled();
      p.env.visibilityState = 'visible';
      await p.loadWifi();
      await p.loadWifi();
      vi.advanceTimersByTime(4 * 60 * 1000);
      await p.loadWifi();
      expect(fetch).toHaveBeenCalledTimes(1);
      vi.advanceTimersByTime(60 * 1000);
      await p.loadWifi();
      expect(fetch).toHaveBeenCalledTimes(2);
      expect(fetch).toHaveBeenCalledWith('/api/wifi');
    } finally { vi.useRealTimers(); }
  });

  it.each([
    ['404', answer(404, 'text/plain')],
    ['its own page for an unknown path', answer(200, 'text/html; charset=utf-8')],
  ])('stops asking an older agent that answers %s', async (_, a) => {
    vi.useFakeTimers();
    try {
      const fetch = vi.fn(async () => a);
      const p = load({ fetch });
      await p.loadWifi();
      vi.advanceTimersByTime(60 * 60 * 1000);
      await p.loadWifi();
      expect(fetch).toHaveBeenCalledTimes(1);
      expect(p.get()).toBeNull();
    } finally { vi.useRealTimers(); }
  });

  it('keeps the last answer when one fails', async () => {
    const p = load({ fetch: async () => { throw new Error('offline'); } });
    p.set({ self: { link: 'wired' } });
    await p.loadWifi();
    expect(p.wifiOf('self')).toMatchObject({ wired: true });
  });
});
