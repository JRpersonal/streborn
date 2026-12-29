// views/spotifyaccountsmodel.js: the Spotify accounts of the household, one
// entry per account over all speakers (unit-tested, no DOM).
//
// The card used to list the speakers, each with "Logged in" or "Login saved".
// Whoever reads it wants to know two other things: which accounts can play a
// Spotify playlist and which cannot, and on which speakers an account is
// missing (Jens, 2026-12-27).
//
// Accounts are told apart by their id, never by their name: two people can
// share a name. The id is kept out of anything that lists or prints an entry.

import { noteSpotifyAccounts, spotifyAccountLabel, spotifyAccountIdPrefix } from '../spotifyaccountlabel.js';
import { accountKeys, blockedReasonsFromReply, refusalFromReply } from '../spotifyrefused.js';

const low = (v) => String(v || '').trim().toLowerCase();
const planOf = (v) => (low(v) === 'premium' ? 'premium' : (['free', 'open'].includes(low(v)) ? 'free' : ''));

// readSpeaker is what one speaker's answers say about the accounts on it.
//
//   holds     the accounts whose login it keeps: key to {id, plan, active}
//   blocked   the accounts it says Spotify blocks: key to {id, why}
//   answered  it said something about its login at all
//   whole     holds is the full list. An agent that cannot list its logins
//             keeps one and names it; one whose list could not be read may
//             hold more than the account it plays with.
function readSpeaker(s) {
  const out = { name: s.name, host: s.host, port: s.port, holds: new Map(), blocked: new Map(), answered: false, whole: false, tooOld: false };
  if (s.offline) return out;
  const np = s.reply || null;
  const current = np ? String(np.account || '').trim() : '';
  const add = (id, plan, active) => {
    const k = low(id);
    if (!k) return;
    const was = out.holds.get(k) || { id: String(id).trim(), plan: '', active: false };
    out.holds.set(k, { id: was.id, plan: plan || was.plan, active: active || was.active });
  };
  const listed = Array.isArray(s.held);
  for (const l of listed ? s.held : []) add(l && l.account, planOf(l && l.plan), false);
  if (!listed) add(s.stored, '', false);
  if (current) add(current, planOf(np.product) || (np.premiumRequired ? 'free' : ''), true);

  const canRecall = np && np.canRecall !== null && np.canRecall !== undefined ? !!np.canRecall : undefined;
  out.answered = listed || !!low(s.stored) || !!current || canRecall !== undefined;
  out.whole = listed || !!low(s.stored) || (canRecall === false && !current);
  out.tooOld = !listed && !!low(s.stored);

  const why = blockedReasonsFromReply(np);
  for (const [id, reason] of Object.entries(why)) {
    // A login Spotify rejected is one the speaker no longer has, unless it is
    // the one it is logged in with. An old one no key here uses is no news.
    const gone = reason === 'login' || reason === 'nologin';
    if (gone && low(id) !== low(current)) {
      out.holds.delete(low(id));
      if (reason === 'login' && !(Array.isArray(s.presets) && accountKeys(s.presets, id, '').length)) continue;
    }
    out.blocked.set(low(id), { id, why: gone ? 'signedOut' : reason });
  }
  const refusal = refusalFromReply(np);
  if (refusal && current) out.blocked.set(low(current), { id: current, why: refusal.free ? 'free' : 'refused' });
  return out;
}

// planAcross is an account's plan. A speaker learns it only while the account
// is logged in there, so the ones that play with it now know best; what the
// others remember may be from before an upgrade.
function planAcross(entries) {
  const active = entries.filter((e) => e.active).map((e) => e.plan).filter(Boolean);
  const all = active.length ? active : entries.map((e) => e.plan).filter(Boolean);
  if (!all.length) return '';
  return active.length ? (all.includes('free') ? 'free' : 'premium') : (all.includes('premium') ? 'premium' : 'free');
}

// accountIdsOn is every account id a speaker's answers name.
function accountIdsOn(s) {
  const np = s.reply || {};
  const of = (list) => (Array.isArray(list) ? list : []).map((x) => x && x.account);
  return [s.stored, np.account, ...of(s.held), ...of(np.blockedAccounts)];
}

// What each state of an account reads as: the pill's tone and its word.
const PILL = {
  plays: ['ok', 'ui2.spotify.acct.plays'],
  partly: ['warn', 'ui2.spotify.acct.playsPartly'],
  unknown: ['muted', 'ui2.spotify.acct.planUnknown'],
  no: ['warn', 'ui2.spotify.acct.playsNot'],
};

// accountPill is the pill of one account of the model. An account that is only
// known from a key saved with it, with a login on no speaker, is not logged
// in: whether it could play nobody knows, and "Cannot play" read like a block
// (discussion #1077).
export function accountPill(a) {
  const signedOut = a.state === 'no' && a.why.every((w) => w.reason === 'signedOut');
  return signedOut ? ['muted', 'ui2.spotify.acct.pillNone'] : PILL[a.state];
}

const RANK = { plays: 0, unknown: 1, partly: 2, no: 3 };

// spotifyAccountsModel is the card.
//
// speakers: [{host, port, name, offline, reply, held, stored, presets}], every
// speaker with STR: reply its /spotify/info answer (null for none), held every
// login it keeps from an agent that can list them (undefined otherwise),
// stored the id of the one login an older agent names, presets its keys when
// the app has them. names: account id to display name.
//
//   accounts   one per account, the ones that cannot play last:
//                state  'plays'    a Premium account nothing is known against
//                       'unknown'  the plan is not known, nothing against it
//                       'partly'   blocked on some speakers, not on all
//                       'no'       plays nowhere
//                why    [{reason: 'free'|'refused'|'signedOut', names}], names
//                       [] when it holds everywhere
//                where  {kind: 'all'|'checked'|'missing'|'on', names}, null
//                       with one speaker in the house or with none that has it
//                on     the speakers the account can be removed from
//                hosts  every speaker that says it is blocked there
//   noLogin    the speakers without any account
//   unchecked  the speakers that are off, did not answer, or could not say
//              which logins they keep; never counted as missing one
//   silent     the ones of these that are on and did not answer: {name, host}
//   missingOn  the speakers an account that can play is missing on
//   tooOld     the ones of these that keep a single login until their update
//   copy       'needed' (missingOn), 'maybe' (not known whether one is
//              missing) or '' (nothing to copy)
export function spotifyAccountsModel(speakers, names) {
  // Before the first label: two ids that start the same are told apart.
  noteSpotifyAccounts((speakers || []).flatMap(accountIdsOn));
  const list = (speakers || []).map((s) => ({ ...readSpeaker(s), offline: !!s.offline }));
  const ids = new Map();
  for (const s of list) {
    for (const [k, h] of s.holds) if (!ids.has(k)) ids.set(k, h.id);
    for (const [k, b] of s.blocked) if (!ids.has(k)) ids.set(k, b.id);
  }
  const unsure = new Set(list.filter((s) => !s.answered));
  const missingOn = new Set();
  const accounts = [...ids].map(([k, id]) => {
    const on = list.filter((s) => s.holds.has(k));
    const plan = planAcross(on.map((s) => s.holds.get(k)));
    const said = list.filter((s) => s.blocked.has(k) && (s.blocked.get(k).why !== 'signedOut' || !on.length || s.holds.has(k)));
    // Why it does not play, speaker by speaker, over those that have it and
    // those that say it is blocked.
    const concerned = [...new Set([...on, ...said])];
    const reasonAt = (s) => (s.blocked.has(k) && said.includes(s) ? s.blocked.get(k).why : (plan === 'free' ? 'free' : ''));
    const groups = new Map();
    for (const s of concerned) {
      const r = reasonAt(s);
      if (r) groups.set(r, [...(groups.get(r) || []), s.name]);
    }
    const everywhere = groups.size > 0 && concerned.every((s) => reasonAt(s));
    const state = everywhere ? 'no' : (groups.size ? 'partly' : (plan === 'premium' ? 'plays' : 'unknown'));
    const why = [...groups].map(([reason, at]) => ({ reason, names: everywhere && groups.size === 1 ? [] : at }));

    const lacking = list.filter((s) => s.answered && !s.holds.has(k));
    const missing = lacking.filter((s) => s.whole);
    for (const s of lacking) if (!s.whole) unsure.add(s);
    let where = null;
    if (list.length > 1 && on.length) {
      if (!missing.length) where = { kind: on.length === list.length ? 'all' : 'checked', names: [] };
      else if (state === 'no') where = { kind: 'on', names: on.map((s) => s.name) };
      else where = { kind: 'missing', names: missing.map((s) => s.name) };
    }
    if (state !== 'no') for (const s of missing) missingOn.add(s);
    const entry = {
      label: spotifyAccountLabel(id, names), plan: on.length ? (plan || (groups.has('free') ? 'free' : '')) : '', state, why, where,
      on: on.map((s) => ({ host: s.host, port: s.port, name: s.name })),
      hosts: said.map((s) => s.host),
    };
    return Object.defineProperty(entry, 'id', { value: id });
  });
  // Two people with one name: the start of the id tells them apart.
  const count = {};
  for (const a of accounts) count[a.label] = (count[a.label] || 0) + 1;
  for (const a of accounts) {
    const short = count[a.label] > 1 ? spotifyAccountIdPrefix(a.id) : '';
    if (short) a.label = `${a.label} (${short})`;
  }
  accounts.sort((a, b) => (RANK[a.state] - RANK[b.state]) || a.label.localeCompare(b.label));

  const inOrder = (set) => list.filter((s) => set.has(s));
  const maybe = accounts.some((a) => a.state !== 'no') && [...unsure].some((s) => s.answered);
  return {
    accounts,
    noLogin: list.filter((s) => s.answered && s.whole && !s.holds.size).map((s) => s.name),
    unchecked: inOrder(unsure).map((s) => s.name),
    silent: list.filter((s) => !s.answered && !s.offline).map((s) => ({ name: s.name, host: s.host })),
    missingOn: inOrder(missingOn).map((s) => s.name),
    tooOld: inOrder(missingOn).filter((s) => s.tooOld).map((s) => s.name),
    copy: missingOn.size ? 'needed' : (maybe ? 'maybe' : ''),
  };
}
