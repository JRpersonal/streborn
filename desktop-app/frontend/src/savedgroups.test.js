// Start, stop and "starts by itself" of a saved group in the app (#2777).
import { describe, it, expect } from 'vitest';
import { savedGroupLive, savedGroupAutostart } from './groupkeys.js';

const boxes = [{ deviceID: 'AA', host: '192.0.2.10' }, { deviceID: 'BB', host: '192.0.2.11' }, { deviceID: 'CC', host: '192.0.2.12' }];
const tpl = { name: 'Evening', master: { deviceID: 'aa' }, members: [{ deviceID: 'BB' }, { ip: '192.0.2.12' }], permanent: true };
const lead = (map) => (id) => map[id] || '';

describe('savedGroupLive', () => {
  it('needs every speaker of the group under its main speaker', () => {
    expect(savedGroupLive(tpl, boxes, lead({ AA: 'AA', BB: 'AA', CC: 'AA' }))).toBe(true);
    expect(savedGroupLive(tpl, boxes, lead({ AA: 'AA', BB: 'AA' }))).toBe(false);
    expect(savedGroupLive(tpl, boxes, lead({}))).toBe(false);
  });
});

describe('savedGroupAutostart', () => {
  it('follows the saved choice until the main speaker says its permanent group is gone', () => {
    expect(savedGroupAutostart(tpl, undefined)).toBe(true);
    expect(savedGroupAutostart(tpl, { permanent: true, members: [] })).toBe(true);
    expect(savedGroupAutostart(tpl, { permanent: false, members: [] })).toBe(false);
    expect(savedGroupAutostart(tpl, { permanent: false, members: [{}] })).toBe(true);
    expect(savedGroupAutostart({ ...tpl, permanent: false }, { permanent: true })).toBe(false);
  });
});
