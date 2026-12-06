// The Wi-Fi symbol in the UI 2.0 sidebar (wifisignal.js, speakers.js): at the
// right end of a row's name, the speaker's own reading, a stereo pair's
// weaker half, nothing offline or unknown.
import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { sidebarHTML, sidebarModel, speakerRowLabel } from './speakers.js';
import { stereoPairsOf } from '../groups.js';
import { setLocale } from '../i18n/index.js';

setLocale('en');

const css = readFileSync(new URL('./shell2.css', import.meta.url), 'utf8');

const box = (n, id, name, extra = {}) => ({ host: `192.0.2.${n}`, port: 8888, deviceID: id, kind: 'STR', friendlyName: name, ...extra });
const M = box(20, 'MMM', 'Living room', { wifiSignal: 'EXCELLENT_SIGNAL', wifiLink: 'wifi' });
const F = box(21, 'FFF', 'Kitchen', { wifiLink: 'wired' });
const P1 = box(22, 'P1P', 'Terrace left', { wifiSignal: 'GOOD_SIGNAL', wifiLink: 'wifi' });
const P2 = box(23, 'P2P', 'Terrace right', { wifiSignal: 'POOR_SIGNAL', wifiLink: 'wifi' });
const O = box(24, 'OOO', 'Garage', { offline: true, wifiSignal: 'EXCELLENT_SIGNAL', wifiLink: 'wifi' });
const S = box(25, 'SSS', 'Bedroom', { kind: 'stock', port: 8090, wifiSignal: 'MARGINAL_SIGNAL', wifiLink: 'wifi' });
const I1 = box(26, 'II1', 'Office');
const NET = [M, F, P1, P2, O, S, I1];
const ZONES = {
  MMM: {},
  FFF: {},
  P1P: { stereo: { masterDeviceID: 'P1P', name: 'Terrace', members: [{ deviceID: 'P1P', role: 'LEFT' }, { deviceID: 'P2P', role: 'RIGHT' }] } },
  P2P: {},
  II1: {},
};
const m = sidebarModel(NET, {
  currentBox: M,
  zoneLive: ZONES,
  stereoPairs: stereoPairsOf(ZONES),
  boxPlaying: { MMM: false, FFF: false, P1P: false, P2P: false, II1: false },
  pairName: (p) => p.name || '',
});
const byHost = (b) => [...m.pinned, ...m.others].find((r) => r.hosts.includes(b.host));
const html = sidebarHTML(m);
const li = (b) => html.split('<li ').find((x) => x.includes(`class="ui2-spk-pick" data-host="${b.host}"`)) || '';

describe('sidebar Wi-Fi symbol', () => {
  it('reads each row, a pair by its weaker half, an offline row not at all', () => {
    expect(byHost(M).wifi).toEqual({ kind: 'wifi', level: 3, signal: 'EXCELLENT_SIGNAL' });
    expect(byHost(F).wifi).toEqual({ kind: 'wired' });
    expect(byHost(P1).wifi).toMatchObject({ kind: 'wifi', level: 1, signal: 'POOR_SIGNAL', weakest: true });
    // MARGINAL is a fair signal: two arcs, not the one weak arc.
    expect(byHost(S).wifi).toMatchObject({ kind: 'wifi', level: 2, signal: 'MARGINAL_SIGNAL' });
    expect(byHost(O).wifi).toBeUndefined();
    expect(byHost(I1).wifi).toBeUndefined();
  });

  it('draws the symbol inside the name, hidden, with its words as the pick\'s description', () => {
    const row = li(M);
    expect(row).toContain('aria-describedby="ui2SpkWifi-192-0-2-20"');
    expect(row).toMatch(/<span class="ui2-spk-name"[^>]*>.*<span class="wifi-sym ui2-spk-wifi" data-wifi="3"[^>]*aria-hidden="true"><svg.*<\/svg><\/span><\/span><span class="u-sr-only" id="ui2SpkWifi-192-0-2-20">Wi-Fi signal: excellent<\/span>/);
    // The row's name stays its name and state, without the signal.
    expect(speakerRowLabel(byHost(M))).not.toContain('Wi-Fi');
    expect(li(F)).toContain('data-wifi="wired"');
    expect(li(P1)).toContain('data-wifi="1"');
    expect(li(P1)).toContain('weaker of the two speakers');
    expect(li(S)).toContain('data-wifi="2"');
    expect(li(S)).toContain('Wi-Fi signal: fair');
    for (const b of [O, I1]) {
      expect(li(b)).not.toContain('wifi-sym');
      expect(li(b)).not.toContain('aria-describedby');
    }
  });

  // Three arcs (excellent, good) green, two (fair) amber, one (weak) red.
  it('stands at the right end of the name, coloured like a traffic light', () => {
    expect(css).toMatch(/\.ui2-spk-wifi \{[^}]*margin-inline-start: auto;/);
    expect(css).toMatch(/\.ui2-spk-wifi\[data-wifi="3"\] \{ color: var\(--u-ok\); \}/);
    expect(css).toMatch(/\.ui2-spk-wifi\[data-wifi="2"\] \{ color: var\(--u-warn\); \}/);
    expect(css).toMatch(/\.ui2-spk-wifi\[data-wifi="1"\] \{ color: var\(--u-danger\); \}/);
  });
});
