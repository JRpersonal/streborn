// The Spotify accounts of the household, one entry per account (Jens,
// 2026-12-27): merged by id over every speaker, whether it plays, where it is
// missing, and what cannot be said.
import { describe, it, expect } from 'vitest';
import { readdirSync, readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { accountPill, spotifyAccountsModel } from './spotifyaccountsmodel.js';

// Placeholder ids, opaque as Spotify's are.
const ANNA = 'annaannaannaannaanna1';
const BEN = 'benbenbenbenbenbenben2';
const names = { [ANNA]: 'Anna', [BEN]: 'Ben' };
const held = (...ids) => ids.map((id) => (typeof id === 'string' ? { account: id, plan: 'premium' } : id));
const on = (account, more = {}) => ({ account, canRecall: true, product: 'premium', ...more });
const box = (name, more) => ({ name, host: `192.0.2.${name.length}`, port: 8888, ...more });
const model = (...speakers) => spotifyAccountsModel(speakers, names);
const by = (m, label) => m.accounts.find((a) => a.label === label);

describe('spotifyAccountsModel', () => {
  it('lists an account once, whichever speakers have it', () => {
    const m = model(
      box('Bath', { reply: on(ANNA), held: held(ANNA, BEN) }),
      box('Kitchen', { reply: on(BEN), held: held(BEN, ANNA) }),
    );
    expect(m.accounts.map((a) => [a.label, a.state, a.plan, a.where.kind])).toEqual([
      ['Anna', 'plays', 'premium', 'all'], ['Ben', 'plays', 'premium', 'all'],
    ]);
    expect(m).toMatchObject({ copy: '', missingOn: [], unchecked: [], noLogin: [] });
    expect(by(m, 'Anna').on.map((s) => s.name)).toEqual(['Bath', 'Kitchen']);
  });

  it('tells accounts apart by id, not by name, and keeps the id out of sight', () => {
    const m = spotifyAccountsModel([box('Bath', { reply: on(ANNA), held: held(ANNA.toUpperCase(), BEN) })], { [ANNA]: 'Sam', [ANNA.toUpperCase()]: 'Sam', [BEN]: 'Sam' });
    expect(m.accounts).toHaveLength(2);
    expect(m.accounts.map((a) => a.label)).toContain('Sam (benben\u2026)');
    expect(JSON.stringify(m)).not.toContain(BEN);
    expect(m.accounts.map((a) => a.id)).toContain(BEN);
  });

  // #1587: "Account 316r7m…" twice, once playing and once blocked.
  it('tells two accounts without a name apart whose ids start the same', () => {
    const one = 'samestartaaaaaaaaaaaaaak2';
    const two = 'samestartbbbbbbbbbbbbbbw7';
    const m = spotifyAccountsModel([box('Bath', {
      reply: { account: '', canRecall: true, blockedAccounts: [{ account: two, kind: 'refused', premium: true }] }, held: held(one), presets: [],
    })], {});
    expect(m.accounts.map((a) => [a.label.replace(/^\S+ /, ''), a.state])).toEqual([['samest\u2026k2', 'plays'], ['samest\u2026w7', 'no']]);
  });

  it('lists one account once that the speaker both keeps a login of and calls blocked', () => {
    const m = model(box('Bath', {
      reply: { account: '', canRecall: true, blockedAccounts: [{ account: BEN, kind: 'refused', premium: true }] }, held: held(BEN), stored: BEN, presets: [],
    }));
    expect(m.accounts.map((a) => [a.label, a.state])).toEqual([['Ben', 'no']]);
  });

  it('names the speakers an account is missing on', () => {
    const m = model(
      box('Bath', { reply: on(ANNA), held: held(ANNA) }),
      box('Kitchen', { reply: on(BEN), held: held(BEN) }),
      box('Office', { reply: on(BEN), held: held(BEN) }),
    );
    expect(by(m, 'Anna').where).toEqual({ kind: 'missing', names: ['Kitchen', 'Office'] });
    expect(by(m, 'Ben').where).toEqual({ kind: 'missing', names: ['Bath'] });
    expect(m).toMatchObject({ copy: 'needed', missingOn: ['Bath', 'Kitchen', 'Office'], tooOld: [] });
  });

  it('never counts a speaker that is off or silent as missing one', () => {
    const m = model(
      box('Bath', { reply: on(ANNA), held: held(ANNA) }),
      box('Loft', { offline: true }),
      box('Kitchen', { reply: null }),
    );
    expect(by(m, 'Anna').where).toEqual({ kind: 'checked', names: [] });
    expect(m).toMatchObject({ copy: '', missingOn: [], unchecked: ['Loft', 'Kitchen'], noLogin: [] });
    expect(m.silent.map((s) => s.name)).toEqual(['Kitchen']);
  });

  it('does not say missing about a speaker whose list could not be read', () => {
    // Kitchen says who it plays with, but not what else it keeps.
    const m = model(box('Bath', { reply: on(ANNA), held: held(ANNA) }), box('Kitchen', { reply: on(BEN) }));
    expect(by(m, 'Anna').where.kind).toBe('checked');
    expect(by(m, 'Ben').where).toEqual({ kind: 'missing', names: ['Bath'] });
    expect(m).toMatchObject({ unchecked: ['Kitchen'], silent: [] });
    // With nothing known to be missing the copy stays on offer, quietly.
    expect(model(box('Bath', { reply: on(ANNA), held: held(ANNA, BEN) }), box('Kitchen', { reply: on(BEN) })).copy).toBe('maybe');
  });

  it('knows an older speaker keeps the one login it names', () => {
    const m = model(box('Bath', { reply: on(ANNA), held: held(ANNA, BEN) }), box('Kitchen', { reply: on(ANNA), stored: ANNA }));
    expect(by(m, 'Ben').where).toEqual({ kind: 'missing', names: ['Kitchen'] });
    expect(m).toMatchObject({ missingOn: ['Kitchen'], tooOld: ['Kitchen'], unchecked: [] });
  });

  it('names a speaker without any account', () => {
    const m = model(
      box('Bath', { reply: on(ANNA), held: held(ANNA) }),
      box('Kitchen', { reply: { account: '', canRecall: false }, held: [] }),
      box('Office', { reply: { account: '', canRecall: false } }),
    );
    expect(m.noLogin).toEqual(['Kitchen', 'Office']);
    expect(m.missingOn).toEqual(['Kitchen', 'Office']);
    const none = model(box('Kitchen', { reply: { account: '', canRecall: false }, held: [] }));
    expect(none).toMatchObject({ accounts: [], noLogin: ['Kitchen'], copy: '' });
  });

  it('says the plan is not known instead of "does not play"', () => {
    const m = model(box('Bath', { reply: { account: ANNA, canRecall: true, product: '' }, held: [{ account: ANNA }] }));
    expect(by(m, 'Anna')).toMatchObject({ state: 'unknown', plan: '', why: [] });
  });

  it('puts a free account last, with the reason and no call to copy it', () => {
    const m = model(
      box('Bath', { reply: on(ANNA, { product: 'free', premiumRequired: true, blockedAccounts: [{ account: ANNA, kind: 'refused', free: true }] }), held: held({ account: ANNA, plan: 'free' }, BEN) }),
      box('Kitchen', { reply: on(BEN), held: held(BEN) }),
    );
    expect(m.accounts.map((a) => a.label)).toEqual(['Ben', 'Anna']);
    expect(by(m, 'Anna')).toMatchObject({ state: 'no', plan: 'free', why: [{ reason: 'free', names: [] }], where: { kind: 'on', names: ['Bath'] } });
    expect(m).toMatchObject({ copy: '', missingOn: [] });
  });

  it('believes the speaker that plays with an account about its plan', () => {
    const m = model(
      box('Bath', { reply: on(ANNA), held: held({ account: ANNA, plan: 'premium' }) }),
      box('Kitchen', { reply: on(BEN), held: held(BEN, { account: ANNA, plan: 'free' }) }),
    );
    expect(by(m, 'Anna')).toMatchObject({ state: 'plays', plan: 'premium' });
  });

  it('says where an account is refused when it is not refused everywhere', () => {
    const m = model(
      box('Bath', { reply: on(ANNA, { accountRefused: true }), held: held(ANNA) }),
      box('Kitchen', { reply: on(BEN), held: held(BEN, ANNA) }),
    );
    expect(by(m, 'Anna')).toMatchObject({ state: 'partly', why: [{ reason: 'refused', names: ['Bath'] }], where: { kind: 'all' } });
    const both = model(
      box('Bath', { reply: on(ANNA, { accountRefused: true }), held: held(ANNA) }),
      box('Kitchen', { reply: on(BEN, { blockedAccounts: [{ account: ANNA, kind: 'refused' }] }), held: held(BEN, ANNA) }),
    );
    expect(by(both, 'Anna')).toMatchObject({ state: 'no', why: [{ reason: 'refused', names: [] }] });
    expect(both.accounts.map((a) => a.label)).toEqual(['Ben', 'Anna']);
  });

  it('takes a login Spotify ended for a missing one, or says nobody is logged in with it', () => {
    const keys = [{ slot: 2, type: 'spotify', account: ANNA }];
    const ended = (kind) => box('Kitchen', { reply: on(BEN, { blockedAccounts: [{ account: ANNA, kind }] }), held: held(BEN, ANNA), presets: keys });
    for (const kind of ['loginRejected', 'noLogin']) {
      const m = model(box('Bath', { reply: on(ANNA), held: held(ANNA, BEN) }), ended(kind));
      expect(by(m, 'Anna'), kind).toMatchObject({ state: 'plays', where: { kind: 'missing', names: ['Kitchen'] } });
      const alone = model(ended(kind));
      expect(by(alone, 'Anna'), kind).toMatchObject({ state: 'no', why: [{ reason: 'signedOut', names: [] }], where: null, on: [], plan: '' });
    }
    // Not "Cannot play": nobody knows that of an account without a login (#1077).
    expect(accountPill(by(model(ended('noLogin')), 'Anna'))).toEqual(['muted', 'ui2.spotify.acct.pillNone']);
    // An old rejected login no key uses is no news.
    expect(model({ ...ended('loginRejected'), presets: [] }).accounts.map((a) => a.label)).toEqual(['Ben']);
  });

  it('keeps "Cannot play" for an account Spotify blocks, also where another speaker lacks its login', () => {
    const says = (kind) => ({ reply: on(BEN, { blockedAccounts: [{ account: ANNA, kind }] }), held: held(BEN) });
    const pill = (...boxes) => accountPill(by(model(...boxes), 'Anna'))[1];
    expect(pill(box('Bath', says('refused')))).toBe('ui2.spotify.acct.playsNot');
    expect(pill(box('Bath', says('refused')), box('Kitchen', says('noLogin')))).toBe('ui2.spotify.acct.playsNot');
    expect(pill(box('Bath', { reply: on(ANNA), held: held({ account: ANNA, plan: 'premium' }) }))).toBe('ui2.spotify.acct.plays');
  });

  it('says of an account without a login what is true, in every language', () => {
    const dir = join(dirname(fileURLToPath(import.meta.url)), '..', 'i18n', 'bundles');
    for (const f of readdirSync(dir)) {
      const text = JSON.parse(readFileSync(join(dir, f), 'utf8'))['ui2.spotify.acct.signedOut'];
      for (const word of ['(STR)', 'Premium', 'Spotify']) expect(text, f).toContain(word);
      expect(text, f).not.toMatch(/[–—]| - /);
    }
  });

  it('leaves out where an account is with one speaker in the house', () => {
    expect(by(model(box('Bath', { reply: on(ANNA), held: held(ANNA) })), 'Anna').where).toBeNull();
    expect(spotifyAccountsModel(null, null)).toMatchObject({ accounts: [], copy: '' });
  });
});
