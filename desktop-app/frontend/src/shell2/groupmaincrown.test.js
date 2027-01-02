// #2357: the sidebar marks the main speaker of every fixed group with the
// Multi-Room page's crown, also while the group is idle, so the speaker that
// forms the group when it plays can be told apart before anything plays. The
// speaker that leads the group in the frame wears it for every group.
import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { sidebarHTML, sidebarModel, speakerRowLabel } from './speakers.js';
import { CROWN_ICON } from '../glyphs.js';
import { stereoPairsOf } from '../groups.js';
import { setLocale } from '../i18n/index.js';

setLocale('en');

const css = readFileSync(new URL('./shell2.css', import.meta.url), 'utf8');

const box = (n, id, name, extra = {}) => ({ host: `192.0.2.${n}`, port: 8888, deviceID: id, kind: 'STR', friendlyName: name, ...extra });
const W = box(30, 'WWW', 'Wave');
const K = box(31, 'KKK', 'Kitchen');
const B = box(32, 'BBB', 'Bath');
const L = box(33, 'LLL', 'Office');
const P1 = box(34, 'P1P', 'Terrace left');
const P2 = box(35, 'P2P', 'Terrace right');
const S = box(36, 'SSS', 'Bedroom', { kind: 'stock', port: 8090 });
const NET = [K, B, W, L, P1, P2, S];

// A fixed group stored on the Wave, idle: the Wave's own zone answer carries
// `permanent` and the remembered members, nobody follows it right now.
const STORED = {
  WWW: { permanent: true, members: [], remembered: [{ deviceID: 'KKK', ip: K.host, name: 'Kitchen' }, { ip: '192.0.2.99', name: 'Garage' }] },
  KKK: {},
  BBB: {},
  LLL: {},
  P1P: { stereo: { masterDeviceID: 'P1P', name: 'Terrace', members: [{ deviceID: 'P1P', role: 'LEFT' }, { deviceID: 'P2P', role: 'RIGHT' }] } },
  P2P: {},
};
const IDLE = { WWW: false, KKK: false, BBB: false, LLL: false, P1P: false, P2P: false };

function model(zoneLive, over = {}) {
  return sidebarModel(NET, {
    currentBox: L,
    zoneLive,
    stereoPairs: stereoPairsOf(zoneLive),
    boxPlaying: IDLE,
    pairName: (p) => p.name || '',
    ...over,
  });
}
const rows = (m) => [...m.pinned, ...m.others];
const rowOf = (m, b) => rows(m).find((r) => r.hosts.includes(b.host));
const starred = (m) => rows(m).filter((r) => r.groupMain).map((r) => r.host);

describe('main speaker star in the sidebar (#2357)', () => {
  it('stars the main speaker of an idle fixed group, and only it', () => {
    const m = model(STORED);
    expect(starred(m)).toEqual([W.host]);
    expect(rowOf(m, W).groupMain).toBe('Main speaker of a fixed group with Kitchen, Garage');
    // A member of the group, a pair, a Bose original and a plain speaker: no star.
    expect(rowOf(m, K).groupMain).toBeUndefined();
    expect(rowOf(m, P1).groupMain).toBeUndefined();
    expect(rowOf(m, S).groupMain).toBeUndefined();
  });

  it('keeps the star while the fixed group plays', () => {
    const live = {
      ...STORED,
      WWW: { master: 'WWW', permanent: true, members: [{ deviceID: 'WWW', ip: W.host }, { deviceID: 'KKK', ip: K.host }] },
      KKK: { master: 'WWW' },
    };
    const m = model(live, { currentBox: W, boxPlaying: { ...IDLE, WWW: true, KKK: true } });
    expect(starred(m)).toEqual([W.host]);
    // The pinned group leads with its main speaker, which wears the crown.
    expect(m.pinned[0].host).toBe(W.host);
    expect(rowOf(m, W).groupMain).toBe('Main speaker of a fixed group with Kitchen');
    // A follower that kept a copy of the group's document answers with the
    // leader's member list and `permanent` too: still only the leader is main.
    const copy = { ...live, KKK: { ...live.WWW, master: 'WWW' } };
    expect(starred(model(copy, { currentBox: W, boxPlaying: { ...IDLE, WWW: true, KKK: true } }))).toEqual([W.host]);
  });

  const led = (by, ...others) => {
    const z = { master: by.deviceID, members: [by, ...others].map((b) => ({ deviceID: b.deviceID, ip: b.host })) };
    return { ...STORED, WWW: {}, ...Object.fromEntries([by, ...others].map((b) => [b.deviceID, z])) };
  };
  const playing = (...boxes) => ({ ...IDLE, ...Object.fromEntries(boxes.map((b) => [b.deviceID, true])) });

  it('crowns the leader of an ordinary group in the frame, and moves with the lead', () => {
    const m = model(led(W, K), { currentBox: K, boxPlaying: playing(W, K) });
    expect(starred(m)).toEqual([W.host]);
    expect(rowOf(m, W).groupMain).toBe('Main speaker');
    expect(speakerRowLabel(rowOf(m, W))).toContain('Main speaker');
    expect(sidebarHTML(m).match(/data-kind="groupMain"/g)).toHaveLength(1);
    const moved = model(led(K, W), { currentBox: K, boxPlaying: playing(W, K) });
    expect(starred(moved)).toEqual([K.host]);
    expect(moved.pinned[0].host).toBe(K.host);
  });

  it('crowns the leader of a fixed group with guests, naming the saved members', () => {
    const z = led(W, K, B);
    z.WWW = { ...z.WWW, permanentWithGuests: true, setAside: { master: 'WWW', members: [{ deviceID: 'KKK', ip: K.host }] } };
    const m = model(z, { currentBox: W, boxPlaying: playing(W, K, B) });
    expect(starred(m)).toEqual([W.host]);
    expect(rowOf(m, W).groupMain).toBe('Main speaker of a fixed group with Kitchen');
  });

  it('gives none to a stereo pair on its own, nor to a speaker on its own', () => {
    const only = { ...STORED, WWW: {} };
    expect(starred(model(only, { currentBox: P1, boxPlaying: playing(P1) }))).toEqual([]);
    expect(starred(model(only, { currentBox: W, boxPlaying: playing(W) }))).toEqual([]);
  });

  it('gives none to an ordinary group outside the frame, nor to a fixed one without members', () => {
    const other = model(led(W, K), { currentBox: L, boxPlaying: playing(L) });
    expect(other.pinned.map((r) => r.host)).toEqual([L.host]);
    expect(starred(other)).toEqual([]);
    const lone = { ...STORED, WWW: { permanent: true, members: [], remembered: [{ deviceID: 'WWW', ip: W.host }] } };
    expect(starred(model(lone))).toEqual([]);
    expect(starred(model({}))).toEqual([]);
  });

  it('draws one star after the name, its words as tooltip and in the accessible name', () => {
    const m = model(STORED);
    const html = sidebarHTML(m);
    expect(html.match(/data-kind="groupMain"/g)).toHaveLength(1);
    const li = html.split('<li ').find((x) => x.includes(`data-host="${W.host}"`));
    expect(li).toMatch(/<span class="ui2-spk-text name-fit name-fit--2"[^>]*>Wave<\/span><span class="ui2-spk-main" data-kind="groupMain" role="img" aria-label="Main speaker of a fixed group with Kitchen, Garage" title="Main speaker of a fixed group with Kitchen, Garage" data-tap-tip><svg class="glyph"/);
    expect(li).toContain(CROWN_ICON);
    expect(li).not.toMatch(/&#9733;|★/);
    expect(speakerRowLabel(rowOf(m, W))).toContain('Main speaker of a fixed group with Kitchen, Garage');
    expect(speakerRowLabel(rowOf(m, K))).not.toContain('Main speaker');
    expect(css).toMatch(/\.ui2-spk-main\s*\{/);
  });

  it('names the members in German too', () => {
    setLocale('de');
    try {
      expect(rowOf(model(STORED), W).groupMain).toBe('Hauptlautsprecher einer festen Gruppe mit Kitchen, Garage');
    } finally {
      setLocale('en');
    }
  });
});
