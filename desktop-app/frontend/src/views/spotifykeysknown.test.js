// The keys of every speaker on the Spotify screen, so a blocked account
// without a known name is named by its keys on each speaker's row, not only
// on the selected speaker's (#2318, Q4).
import { describe, it, expect, beforeEach } from 'vitest';
import { state } from '../state.js';
import { keysKnownFor, readSpeakerKeys, resetSpeakerKeys, speakersNeedingKeys } from './spotifykeysknown.js';
import { accountRow } from './spotifyui2model.js';


const ANNA = 'a1b2c3d4e5f6a7b8c9d0e1f2a3';
const BEN = 'b9c8d7e6f5a4b3c2d1e0f9a8b7';
const KITCHEN = { host: '192.0.2.10', port: 8888, name: 'Kitchen' };
const BATH = { host: '192.0.2.11', port: 8888, name: 'Bath' };
const HALL = { host: '192.0.2.12', port: 8888, name: 'Hall' };
const key = (slot, account) => ({ slot, type: 'spotify', name: `Key ${slot}`, uri: 'spotify:playlist:x', account });
const blocked = (account = BEN) => ({ account, canRecall: true, blockedAccounts: [{ account: ANNA, kind: 'refused' }] });
const ok = (v) => ({ status: 'fulfilled', value: v });

describe('keys of every speaker on the Spotify screen', () => {
  beforeEach(() => {
    resetSpeakerKeys();
    state.currentBox = KITCHEN;
    state.presets = [key(1, ANNA)];
  });

  it('asks only the speakers that report a blocked account, never an offline one or the selected one with its keys at hand', () => {
    const boxes = [KITCHEN, BATH, HALL, { ...BATH, host: '192.0.2.13', offline: true }];
    const replies = [ok(blocked()), ok(blocked()), ok({ account: BEN, canRecall: true, blockedAccounts: [] }), ok(blocked())];
    expect(speakersNeedingKeys(boxes, replies).map((b) => b.host)).toEqual([BATH.host]);
    // A failed or missing reply is no reason to read.
    expect(speakersNeedingKeys([BATH], [{ status: 'rejected', reason: 'x' }])).toEqual([]);
    // The selected speaker before its keys were read is asked too.
    state.presets = [];
    expect(speakersNeedingKeys([KITCHEN], [ok(blocked())]).map((b) => b.host)).toEqual([KITCHEN.host]);
  });

  it('names a blocked account by its keys on another speaker once they were read, once per read', async () => {
    expect(keysKnownFor(BATH)).toBeUndefined();
    const asked = [];
    await readSpeakerKeys([BATH], async (host) => { asked.push(host); return [key(2, ANNA), key(5, '')]; });
    expect(asked).toEqual([BATH.host]);
    expect(keysKnownFor(BATH).map((p) => p.slot)).toEqual([2, 5]);
    // The selected speaker keeps its own, current keys.
    expect(keysKnownFor(KITCHEN)).toBe(state.presets);
    const row = accountRow(BATH, blocked(BEN), {}, '', keysKnownFor(BATH));
    expect(row.blocked[0].keys).toEqual([2]);
  });

  it('keeps what it knew when a read fails, and never makes it "no keys"', async () => {
    await readSpeakerKeys([BATH], async () => [key(3, ANNA)]);
    await readSpeakerKeys([BATH], async () => { throw new Error('offline'); });
    await readSpeakerKeys([BATH], async () => null);
    expect(keysKnownFor(BATH).map((p) => p.slot)).toEqual([3]);
  });
});
