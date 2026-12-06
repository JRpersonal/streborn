// The speaker list's Wi-Fi symbol (wifisignal.js): the speaker's own signal
// class as one to three arcs, a plug on a cable, nothing when not known.
import { describe, it, expect } from 'vitest';
import { wifiLevel, wifiOf, wifiOfMany, wifiSVG, wifiSymbolHTML, wifiTitle, wifiWords } from './wifisignal.js';
import { weakWifiSignal } from './update/preflight.js';
import { setLocale } from './i18n/index.js';

setLocale('en');

const box = (extra = {}) => ({ host: '192.0.2.10', port: 8888, kind: 'str', ...extra });

describe('wifiLevel', () => {
  // Only POOR is weak (Jens, 2026-12-06): MARGINAL is about -67 to -75 dBm,
  // fine for streaming, and shows two arcs.
  it('maps the firmware classes to three, three, two and one arc', () => {
    expect(wifiLevel('EXCELLENT_SIGNAL')).toBe(3);
    expect(wifiLevel('GOOD_SIGNAL')).toBe(3);
    expect(wifiLevel('MARGINAL_SIGNAL')).toBe(2);
    expect(wifiLevel('POOR_SIGNAL')).toBe(1);
    expect(wifiLevel(' marginal_signal ')).toBe(2);
  });

  it('draws nothing for a class that is no reading', () => {
    for (const s of ['NO_SIGNAL', 'INVALID_SIGNAL', '', undefined, null, 'GREAT']) expect(wifiLevel(s)).toBe(0);
  });

  // One arc is exactly where the update pre-flight warns, so the list and the
  // warning never disagree about which speaker is weak.
  it('one arc is exactly the update warning\'s "weak"', async () => {
    for (const s of ['EXCELLENT_SIGNAL', 'GOOD_SIGNAL', 'MARGINAL_SIGNAL', 'POOR_SIGNAL', 'NO_SIGNAL']) {
      globalThis.window = globalThis.window || {};
      const settings = { network: { interfaces: [{ type: 'WIFI_INTERFACE', state: 'NETWORK_WIFI_CONNECTED', signal: s }] } };
      const go = { main: { App: { BoxSettings: async () => settings } } };
      window.go = go;
      const weak = await weakWifiSignal(box());
      expect(weak, s).toBe(wifiLevel(s) === 1);
      expect(weak, s).toBe(s === 'POOR_SIGNAL');
    }
  });
});

describe('wifiOf / wifiOfMany', () => {
  it('reads a speaker on Wi-Fi, on a cable, and one it cannot tell', () => {
    expect(wifiOf(box({ wifiSignal: 'GOOD_SIGNAL', wifiLink: 'wifi' }))).toEqual({ kind: 'wifi', level: 3, signal: 'GOOD_SIGNAL' });
    expect(wifiOf(box({ wifiSignal: 'MARGINAL_SIGNAL', wifiLink: 'wifi' }))).toEqual({ kind: 'wifi', level: 2, signal: 'MARGINAL_SIGNAL' });
    expect(wifiOf(box({ wifiLink: 'wired' }))).toEqual({ kind: 'wired' });
    expect(wifiOf(box())).toBeNull();
    expect(wifiOf(box({ wifiSignal: 'NO_SIGNAL', wifiLink: 'wifi' }))).toBeNull();
  });

  it('shows nothing for an offline or unreachable speaker', () => {
    expect(wifiOf(box({ wifiSignal: 'EXCELLENT_SIGNAL', offline: true }))).toBeNull();
    expect(wifiOf(box({ wifiSignal: 'EXCELLENT_SIGNAL', unreachable: true }))).toBeNull();
  });

  it('a pair shows its weaker half, and says so', () => {
    const w = wifiOfMany([box({ wifiSignal: 'EXCELLENT_SIGNAL' }), box({ wifiSignal: 'MARGINAL_SIGNAL' })]);
    expect(w).toMatchObject({ kind: 'wifi', level: 2, signal: 'MARGINAL_SIGNAL', weakest: true });
    expect(wifiTitle(w)).toBe('Wi-Fi signal: fair\nShown for the weaker of the two speakers');
    // EXCELLENT and GOOD draw the same three arcs; the pair still names the
    // weaker class, in either order.
    for (const pair of [['EXCELLENT_SIGNAL', 'GOOD_SIGNAL'], ['GOOD_SIGNAL', 'EXCELLENT_SIGNAL']]) {
      const g = wifiOfMany(pair.map((s) => box({ wifiSignal: s })));
      expect(g, pair.join('+')).toMatchObject({ level: 3, signal: 'GOOD_SIGNAL', weakest: true });
      expect(wifiWords(g)).toBe('Wi-Fi signal: good');
    }
    expect(wifiOfMany([box({ wifiSignal: 'POOR_SIGNAL' }), box({ wifiSignal: 'MARGINAL_SIGNAL' })])).toMatchObject({ level: 1, signal: 'POOR_SIGNAL' });
    // A half on the cable does not hide the other half's weak Wi-Fi.
    expect(wifiOfMany([box({ wifiLink: 'wired' }), box({ wifiSignal: 'POOR_SIGNAL' })])).toMatchObject({ level: 1 });
    expect(wifiOfMany([box({ wifiLink: 'wired' }), box({ wifiLink: 'wired' })])).toEqual({ kind: 'wired' });
    expect(wifiOfMany([box({ wifiLink: 'wired' }), box()])).toBeNull();
    expect(wifiOfMany([box({ wifiSignal: 'GOOD_SIGNAL' })])).toEqual({ kind: 'wifi', level: 3, signal: 'GOOD_SIGNAL' });
    expect(wifiOfMany([])).toBeNull();
  });
});

describe('words and tooltip', () => {
  // One scale, one word (Jens, 2026-12-06): "medium" over "The speaker
  // reports: Good" read as two different readings.
  // One word per class, from the class and not the arcs.
  const w = (signal) => wifiOf(box({ wifiSignal: signal }));
  it('says the class in one word of one scale, on one line', () => {
    expect(wifiWords(w('EXCELLENT_SIGNAL'))).toBe('Wi-Fi signal: excellent');
    expect(wifiWords(w('GOOD_SIGNAL'))).toBe('Wi-Fi signal: good');
    expect(wifiWords(w('MARGINAL_SIGNAL'))).toBe('Wi-Fi signal: fair');
    expect(wifiWords(w('POOR_SIGNAL'))).toBe('Wi-Fi signal: weak');
    expect(wifiWords({ kind: 'wired' })).toBe('Connected via network cable');
    expect(wifiWords(null)).toBe('');
    expect(wifiWords({ kind: 'wifi', level: 3 })).toBe('');
    for (const s of ['EXCELLENT_SIGNAL', 'GOOD_SIGNAL', 'MARGINAL_SIGNAL', 'POOR_SIGNAL']) {
      expect(wifiTitle(w(s)), s).toBe(wifiWords(w(s)));
    }
  });

  it('German carries real umlauts', () => {
    setLocale('de');
    try {
      expect(wifiWords(w('EXCELLENT_SIGNAL'))).toBe('WLAN-Signal: sehr gut');
      expect(wifiWords(w('GOOD_SIGNAL'))).toBe('WLAN-Signal: gut');
      expect(wifiWords(w('MARGINAL_SIGNAL'))).toBe('WLAN-Signal: ausreichend');
      expect(wifiWords(w('POOR_SIGNAL'))).toBe('WLAN-Signal: schwach');
      expect(wifiTitle(w('GOOD_SIGNAL'))).toBe('WLAN-Signal: gut');
      expect(wifiWords({ kind: 'wired' })).toBe('Über Netzwerkkabel verbunden');
    } finally {
      setLocale('en');
    }
  });
});

describe('markup', () => {
  const filled = (html) => (html.match(/stroke-width="2.4"/g) || []).length;
  const hollow = (html) => (html.match(/data-empty="1"/g) || []).length;

  it('fills as many arcs as the level and outlines the rest (shape, not colour)', () => {
    for (const level of [1, 2, 3]) {
      const svg = wifiSVG(level);
      expect(filled(svg), `level ${level}`).toBe(level);
      expect(hollow(svg), `level ${level}`).toBe(3 - level);
    }
  });

  it('a labelled symbol is an image named by its words, with the tooltip', () => {
    const html = wifiSymbolHTML({ kind: 'wifi', level: 3, signal: 'EXCELLENT_SIGNAL' }, { cls: 'box-wifi' });
    expect(html).toContain('class="wifi-sym box-wifi"');
    expect(html).toContain('data-wifi="3"');
    expect(html).toContain('role="img" aria-label="Wi-Fi signal: excellent"');
    expect(html).toContain('title="Wi-Fi signal: excellent"');
  });

  it('an unlabelled symbol is hidden from screen readers and keeps its tooltip', () => {
    const html = wifiSymbolHTML({ kind: 'wired' }, { labelled: false });
    expect(html).toContain('data-wifi="wired"');
    expect(html).toContain('aria-hidden="true"');
    expect(html).not.toContain('role="img"');
    expect(html).toContain('title="Connected via network cable"');
  });

  it('draws nothing without a reading', () => {
    expect(wifiSymbolHTML(null)).toBe('');
    expect(wifiSymbolHTML({ kind: 'wifi', level: 0 })).toBe('');
  });
});
