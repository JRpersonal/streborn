// Discussion #2737 (ST10, v1.22.0): the logged-in account lapsed to Free. The
// Music services tab says "Needs Premium" for a free account instead of
// "Account refused"; what the accounts card says about it is in
// spotifyaccountsmodel.test.js.
import { describe, it, expect, vi } from 'vitest';
import { accountRow } from './spotifyui2model.js';
import { spotifyOwnRefusal, spotifyTabStatus } from './musicservices.js';
import { srcOf } from '../test/source.js';

vi.mock('../api.js', () => ({ BrowserOpenURL: vi.fn(), ClipboardSetText: vi.fn() }));

const BOX = { host: '192.0.2.10', port: 8888, kind: 'STR', name: 'Kitchen' };
// Placeholder account ids: FREE is logged in and lapsed to Free, PREM and
// MORE saved keys and are Premium.
const FREE = 'free-account-id';
const PREM = 'premium-account-id';
const MORE = 'other-account-id';
const sp = (slot, account) => ({ slot, type: 'spotify', name: `Mix ${slot}`, uri: 'spotify:playlist:37i9dQZF1DXcBWIGoYBM5M', account });
const KEYS = [sp(2, FREE), sp(3, MORE), sp(4, PREM), sp(6, FREE)];
const reply = (blocked) => ({ account: FREE, canRecall: true, product: 'free', premiumRequired: true, blockedAccounts: blocked });
const freeBlocked = { account: FREE, kind: 'refused', free: true };

describe('the Music services tab: "Needs Premium" for a free account, "Account refused" for Spotify\'s refusal', () => {
  it('a free logged-in account the speaker lists as blocked', () => {
    const r = accountRow(BOX, reply([freeBlocked]), {}, FREE, KEYS);
    expect(spotifyOwnRefusal(r)).toBe('free');
    expect(spotifyTabStatus(r, BOX, spotifyOwnRefusal(r))).toEqual({ key: 'musicServices.tab.needsPremium', level: 'use', tone: 'warn' });
  });

  it('a free account refused by the speaker\'s record, too', () => {
    const r = accountRow(BOX, { account: FREE, canRecall: true, product: 'free', accountRefused: true }, {});
    expect(spotifyOwnRefusal(r)).toBe('free');
    expect(spotifyTabStatus(r, BOX, spotifyOwnRefusal(r)).key).toBe('musicServices.tab.needsPremium');
  });

  it('a Premium account Spotify refuses (PlayPlay) keeps "Account refused"', () => {
    const r = accountRow(BOX, { account: PREM, canRecall: true, product: 'premium', accountRefused: true }, {});
    expect(spotifyOwnRefusal(r)).toBe('refused');
    expect(spotifyTabStatus(r, BOX, spotifyOwnRefusal(r))).toEqual({ key: 'musicServices.tab.refused', level: 'use', tone: 'warn' });
    const listed = accountRow(BOX, { account: PREM, canRecall: true, product: 'premium', blockedAccounts: [{ account: PREM, kind: 'refused', premium: true }] }, {});
    expect(spotifyTabStatus(listed, BOX, spotifyOwnRefusal(listed)).key).toBe('musicServices.tab.refused');
    // A fresh refusal passed in goes first.
    expect(spotifyOwnRefusal(listed, { free: true })).toBe('free');
  });

  it('a playing account: no refusal, the login\'s own words', () => {
    const r = accountRow(BOX, { account: PREM, canRecall: true, product: 'premium' }, {});
    expect(spotifyOwnRefusal(r)).toBe('');
    expect(spotifyTabStatus(r, BOX, spotifyOwnRefusal(r)).key).toBe('ui2.spotify.acct.pillIn');
  });

  it('both places that set the tab\'s status pass the kind of refusal', () => {
    expect(srcOf('spotifyStateFromRows')).toContain('spotifyOwnRefusal(row)');
    expect(srcOf('refreshSpotifyState')).toContain('spotifyOwnRefusal(row, refusal)');
  });
});
