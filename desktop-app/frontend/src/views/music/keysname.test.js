// The keys of half of a stereo pair name the pair (discussion #2272).
//
// The keys are drawn when a speaker is chosen, often before the first zone
// round says it is half of a pair, and drawn again only when something on
// them changes. A pair in standby changes nothing, so the heading over the
// keys kept the half's name ("Keys on Bose (Grace left)") under a sidebar
// that named the pair. keysNameStale tells the zone round (main.js
// onZoneLive) when the name changed under the keys, and only then.
import { readFileSync, readdirSync } from 'node:fs';
import { beforeEach, describe, expect, it, vi } from 'vitest';

// The pair's stored name is never looked up here: the speakers' own name is
// the one shown.
vi.mock('../../api.js', async (importOriginal) => ({
  ...(await importOriginal()),
  GetStereoPairName: vi.fn(() => new Promise(() => {})),
}));

let tiles;
let state;

const left = { host: '192.0.2.11', port: 8888, deviceID: 'AA0000000001', friendlyName: 'Grace left' };
const right = { host: '192.0.2.12', port: 8888, deviceID: 'AA0000000002', friendlyName: 'Grace right' };
const solo = { host: '192.0.2.13', port: 8888, deviceID: 'AA0000000003', friendlyName: 'Office' };
const pairDoc = (name) => ({ stereo: { id: 'pair-1', masterDeviceID: left.deviceID, name, members: [
  { deviceID: left.deviceID, ip: left.host, role: 'LEFT' },
  { deviceID: right.deviceID, ip: right.host, role: 'RIGHT' },
] } });
const paired = (name) => ({ [left.deviceID]: pairDoc(name), [right.deviceID]: pairDoc(name) });

beforeEach(async () => {
  vi.resetModules();
  ({ state } = await import('../../state.js'));
  (await import('../../i18n/index.js')).setLocale('en');
  state.boxes = [left, right, solo];
  state.zoneLive = {};
  state.currentBox = left;
  tiles = await import('./presettiles.js');
});

describe('keysNameStale', () => {
  it('is stale once the zone round finds the chosen speaker half of a pair', () => {
    tiles.noteKeysNamed(left);
    expect(tiles.keysNameStale(left)).toBe(false);
    state.zoneLive = paired('Kitchen pair');
    expect(tiles.keysNameStale(left)).toBe(true);
    // Drawn again under the pair's name: nothing more to do on the next round.
    tiles.noteKeysNamed(left);
    expect(tiles.keysNameStale(left)).toBe(false);
  });

  it('is stale when the pair is undone under the keys', () => {
    state.zoneLive = paired('Kitchen pair');
    tiles.noteKeysNamed(left);
    state.zoneLive = {};
    expect(tiles.keysNameStale(left)).toBe(true);
  });

  it('is stale when the pair gets another name', () => {
    state.zoneLive = paired('Kitchen pair');
    tiles.noteKeysNamed(left);
    state.zoneLive = paired('Living pair');
    expect(tiles.keysNameStale(left)).toBe(true);
  });

  it('stays quiet for a speaker in no pair, whatever the zone round says', () => {
    state.currentBox = solo;
    tiles.noteKeysNamed(solo);
    state.zoneLive = paired('Kitchen pair');
    expect(tiles.keysNameStale(solo)).toBe(false);
  });

  it('stays quiet before the keys were drawn, and for keys drawn for another speaker', () => {
    expect(tiles.keysNameStale(left)).toBe(false);
    tiles.noteKeysNamed(solo);
    state.zoneLive = paired('Kitchen pair');
    expect(tiles.keysNameStale(left)).toBe(false);
    expect(tiles.keysNameStale(null)).toBe(false);
  });
});

describe('the zone round redraws keys whose name changed', () => {
  it('main.js hangs renameKeysIfStale on every zone round', () => {
    const main = readFileSync(new URL('../../main.js', import.meta.url), 'utf8');
    expect(main).toContain('onZoneLive(renameKeysIfStale);');
  });

  // Discussion #2272: the sidebar marks the speaker you control, so the
  // UI 2.0 heading over the keys is the section's name alone, in every
  // language; the keys and the Once | Twice tabs keep naming the speaker.
  it('heads the keys "Keys", with no speaker name in any language', () => {
    const src = readFileSync(new URL('./ui2radio.js', import.meta.url), 'utf8');
    expect(src).toContain("t('ui2.radio.keysTitle')");
    expect(src).not.toContain('ui2.radio.keysOn');
    const dir = new URL('../../i18n/bundles/', import.meta.url);
    const files = readdirSync(dir).filter((f) => f.endsWith('.json'));
    expect(files.length).toBe(14);
    for (const f of files) {
      const bundle = JSON.parse(readFileSync(new URL(f, dir), 'utf8'));
      expect(bundle['ui2.radio.keysTitle'], f).toBeTruthy();
      expect(bundle['ui2.radio.keysTitle'], f).not.toContain('{{');
      expect(bundle['ui2.radio.keysOn'], f).toBeUndefined();
    }
    expect(JSON.parse(readFileSync(new URL('en.json', dir), 'utf8'))['ui2.radio.keysTitle']).toBe('Keys');
  });

  it('renderPresets notes the name the keys are drawn under', () => {
    const src = readFileSync(new URL('./presettiles.js', import.meta.url), 'utf8');
    const at = src.indexOf('export function renderPresets()');
    const body = src.slice(at, src.indexOf('\n}', at));
    expect(body).toContain('noteKeysNamed(state.currentBox);');
  });
});
