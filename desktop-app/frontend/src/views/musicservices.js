// views/musicservices.js: the parts of the Music services view (the tab once
// called "Spotify & Deezer") that decide what a service's heading says, without
// touching the DOM, so vitest can pin them (musicservices.test.js).
//
// The view gives every service a section of its own, in this order: Spotify,
// Deezer, Pandora & iHeartRadio, SiriusXM. Each section opens with the
// service's name and one line that says where it stands on the selected
// speaker; everything below that line belongs to that service only. A row of
// tabs at the top shows one section at a time (the tab status and the default
// tab are at the end of this file; the tabs themselves are mstabs.js).

import { labelOf } from '../boxes.js';
import { deezerPill } from '../deezer.js';
import { state } from '../state.js';
import { US_SERVICES, usServiceState, usServicesRegionIsUS, usServicesOptIn } from '../usservices.js';

// The services in the order the view shows them. id is the section's id,
// label the service's name on its tab (a brand name, the same in every
// language), beta whether the tab carries the section's Beta pill.
export const MUSIC_SERVICES = Object.freeze([
  Object.freeze({ key: 'spotify', id: 'msSpotify', label: 'Spotify', beta: false }),
  Object.freeze({ key: 'deezer', id: 'msDeezer', label: 'Deezer', beta: true }),
  Object.freeze({ key: 'us', id: 'usServicesSection', label: 'Pandora & iHeartRadio', beta: false }),
  Object.freeze({ key: 'siriusxm', id: 'msSiriusxm', label: 'SiriusXM', beta: false }),
]);

// SIRIUSXM_VOTE_URL is the Ideas thread where owners vote for SiriusXM
// (docs/streaming/siriusxm.md: it ran through the Bose cloud, so nothing
// plays it today).
export const SIRIUSXM_VOTE_URL = 'https://github.com/JRpersonal/streborn/discussions/997';

// siriusxmStateKey is the SiriusXM heading's line (an i18n key): not
// available, unless the owner set up a SiriusXM server in their network
// (views/streamsource.js), whose stations the radio search then browses.
export function siriusxmStateKey(serverURL) {
  return serverURL ? 'musicServices.siriusxm.stateServer' : 'musicServices.siriusxm.state';
}

// speakerLabel is the selected speaker as the headings name it: the name the
// rest of the app shows (boxes.js labelOf), friendly name first. It read the
// agent name first, which is "str-<ip>" on most speakers, so the Spotify line
// said "str-192.0.2.35: Signed in" where the sidebar said "Bedroom".
export function speakerLabel(box) {
  return labelOf(box);
}

// noSpeakerLine is what a per-speaker heading says when there is nothing to
// read: no speaker chosen, a speaker without ST Reborn, or no answer.
// Returns [i18n key, params], or null when the speaker can be asked.
export function noSpeakerLine(box) {
  if (!box || !box.host) return ['musicServices.pickSpeaker', {}];
  if (box.kind === 'stock') return ['musicServices.needsStr', { name: speakerLabel(box) }];
  return null;
}

// SPOTIFY_PLAN names a login's plan (row.plan) in a word, for the heading.
const SPOTIFY_PLAN = { premium: 'musicServices.spotify.planPremium', free: 'musicServices.spotify.planFree' };

// spotifyStateLine is the Spotify heading's line for the selected speaker,
// from its row in the accounts list (spotifyui2model.js accountRow). tr is
// the translator. Without a row the speaker did not answer. A login (logged
// in or saved) carries its plan after a dot when the speaker named it, the
// way the Spotify accounts list does: "Kitchen: Logged in · Premium".
//
// A stored login is named by its account alone, "Kitchen: Anna · Premium". The
// line stands there on every visit, and "Login of Anna saved" read like the
// confirmation of something just done that never went away (#1587).
export function spotifyStateLine(row, box, tr) {
  const none = noSpeakerLine(box);
  if (none) return tr(none[0], none[1]);
  const name = speakerLabel(box);
  const r = row || { state: 'unknown' };
  let st;
  switch (r.state) {
    case 'in': st = r.account ? tr('ui2.spotify.acct.inAs', { account: r.account }) : tr('ui2.spotify.acct.pillIn'); break;
    case 'saved': st = r.account || tr('ui2.spotify.acct.pillSaved'); break;
    case 'none': st = tr('ui2.spotify.acct.pillNone'); break;
    case 'offline': st = tr('ui2.spotify.acct.pillOffline'); break;
    default: return tr('ui2.feedback.acctUnknown', { name });
  }
  const plan = (r.state === 'in' || r.state === 'saved') && SPOTIFY_PLAN[r.plan];
  if (plan) st = tr('musicServices.spotify.withPlan', { state: st, plan: tr(plan) });
  return tr('musicServices.speakerState', { name, state: st });
}

// spotifyPlayOpen says whether "Play from Spotify" starts open: only when the
// selected speaker has no Spotify login at all (row.state 'none', the same row
// the heading line names), because how to start playing is the first thing a
// new user needs. Logged in, saved, offline or no answer: the how-to stays
// folded and the things people act on come first.
export function spotifyPlayOpen(row) {
  return !!row && row.state === 'none';
}

// deezerStateLine is the Deezer heading's line: the speaker's Deezer state
// (deezer.js deezerView) in a few words, the account named when there is one.
// v null: the speaker did not answer the Deezer read.
export function deezerStateLine(v, box, tr) {
  const none = noSpeakerLine(box);
  if (none) return tr(none[0], none[1]);
  const name = speakerLabel(box);
  if (!v) return tr('ui2.feedback.acctUnknown', { name });
  const st = v.state === 'connected' && v.account
    ? tr('musicServices.connectedAs', { account: v.account })
    : tr(deezerPill(v)[1]);
  return tr('musicServices.speakerState', { name, state: st });
}

// US_FRAGMENT names a service's state in the Pandora & iHeartRadio heading.
const US_FRAGMENT = {
  ready: ['musicServices.us.ready', 'musicServices.us.readyNoName'],
  linked: ['musicServices.us.linked', 'musicServices.us.linked'],
  stale: ['musicServices.us.stale', 'musicServices.us.stale'],
  unlinked: ['musicServices.us.unlinked', 'musicServices.us.unlinked'],
};

// usStateLine is the Pandora & iHeartRadio heading's line: off outside the
// US without the opt-in, otherwise where each of the two stands.
// status null: the speaker did not answer.
export function usStateLine(status, box, tr) {
  const none = noSpeakerLine(box);
  if (none) return tr(none[0], none[1]);
  const name = speakerLabel(box);
  if (!status || typeof status !== 'object') return tr('ui2.feedback.acctUnknown', { name });
  if (!usServicesRegionIsUS(status) && !usServicesOptIn(status)) return tr('musicServices.us.off', { name });
  const part = (type) => {
    const st = usServiceState(status, type);
    const [named, plain] = US_FRAGMENT[st.state] || US_FRAGMENT.unlinked;
    return st.account ? tr(named, { account: st.account }) : tr(plain);
  };
  const [p, i] = US_SERVICES.map((s) => part(s.type));
  return tr('musicServices.us.state', { name, pandora: p, iheart: i });
}

// usSectionOpen says whether the Pandora & iHeartRadio section starts open:
// on a US speaker, and on one whose owner switched the two on outside the US
// (they use them, so the sign-in should not sit behind a click). Folded
// everywhere else.
export function usSectionOpen(status) {
  return usServicesRegionIsUS(status) || usServicesOptIn(status);
}

// ---------- The service tabs ----------
//
// The view shows one service at a time: a row of tabs at the top, one per
// section (MUSIC_SERVICES, same order), each with the service's name and a
// word or two on where it stands; only the chosen service's section shows
// below. Before, Spotify filled the screen and Deezer, Pandora & iHeartRadio
// and SiriusXM sat so far down that many never saw them (Jens, 2026-12-06).
//
// A tab's status is { key, level, tone }: key the i18n key of its words (''
// for none), level what it means for the default tab ('use': the speaker
// uses the service; 'attention': it needs a look; 'idle': neither) and tone
// how it is drawn ('ok', 'warn', 'muted'). Every status is made from what the
// section already read for its heading line; no tab asks the speaker anything.

const tabStatus = (key, level = 'idle', tone = 'muted') => Object.freeze({ key, level, tone });
// No speaker, or one without ST Reborn: the heading line says so, the tab
// adds nothing.
const STATUS_NONE = tabStatus('');

// spotifyTabStatus: the selected speaker's Spotify login, from its accounts
// row (the one the heading line names). refused: Spotify refuses the account
// on (STR); it is still the service the speaker uses, so the tab says so in
// the warning tone and stays the default. refused 'free' (spotifyOwnRefusal):
// the account is a free one, which Premium cures, so the tab says "Needs
// Premium" and not "Account refused", which read as blocked for good to an
// owner whose Premium had only run out (discussion #2737). Any other truthy
// refused is Spotify's own refusal of a Premium account.
export function spotifyTabStatus(row, box, refused = false) {
  if (noSpeakerLine(box)) return STATUS_NONE;
  if (refused === 'free') return tabStatus('musicServices.tab.needsPremium', 'use', 'warn');
  if (refused) return tabStatus('musicServices.tab.refused', 'use', 'warn');
  switch (row && row.state) {
    case 'in': return tabStatus('ui2.spotify.acct.pillIn', 'use', 'ok');
    case 'saved': return tabStatus('ui2.spotify.acct.pillSaved', 'use');
    case 'none': return tabStatus('ui2.spotify.acct.pillNone');
    case 'offline': return tabStatus('ui2.spotify.acct.pillOffline');
    default: return tabStatus('musicServices.tab.noAnswer');
  }
}

// spotifyOwnRefused reports whether Spotify blocks the account the speaker's
// row is logged in as now (accountRow), the one spotifyTabStatus describes:
// the refusal on that login, or that account in the speaker's list of
// blocked accounts. Another account Spotify blocks there does not count: a
// household whose older account is refused while the logged-in one plays read
// "Account refused" on the tab and took it for the account that plays
// (#2318). The section's panel names the blocked accounts instead.
export function spotifyOwnRefused(row) {
  return !!spotifyOwnRefusal(row);
}

// spotifyOwnRefusal says why Spotify blocks the account logged in now, for
// the tab (spotifyTabStatus): 'free' when the speaker knows it for a free (or
// lapsed) account, 'refused' for any other refusal, '' when it plays.
// refusal is a fresh refusalFromReply of the same speaker, when the caller
// has one; it goes before the row's own. The speaker lists a free logged-in
// account among its blocked ones without recording a refusal (the agent's
// freeActiveAccountLocked), so the blocked entry's free decides then. With
// nobody signed in it is about the login the speaker keeps (savedBlocked): one
// that cannot play is no "Has an account" (#2737).
export function spotifyOwnRefusal(row, refusal = null) {
  const ref = refusal || (row && row.refused ? row.refusal : null);
  if (ref) return ref.free ? 'free' : 'refused';
  if (row && row.refused) return 'refused';
  if (row && row.savedBlocked) return row.savedBlocked;
  const own = ((row && row.blocked) || []).find((b) => b && b.current);
  if (!own) return '';
  return own.free ? 'free' : 'refused';
}

// deezerTabStatus: the speaker's Deezer state in the words of the card's pill
// (deezer.js deezerPill). A connected (or connecting) login is in use; a
// failed one, one Deezer refuses or one that hangs needs a look.
export function deezerTabStatus(v, box) {
  if (noSpeakerLine(box)) return STATUS_NONE;
  if (!v) return tabStatus('musicServices.tab.noAnswer');
  const [tone, key] = deezerPill(v);
  const trouble = tone === 'warn' || !!v.rejected || !!v.stuck;
  if (v.state === 'connected' || v.state === 'connecting') return tabStatus(key, 'use', trouble ? 'warn' : tone);
  return trouble ? tabStatus(key, 'attention', 'warn') : tabStatus(key);
}

// usTabStatus: Pandora & iHeartRadio together. Off outside the US without the
// opt-in ("US only"); a service that needs a new sign-in needs a look; one
// that is connected or being set up is in use.
export function usTabStatus(st, box) {
  if (noSpeakerLine(box)) return STATUS_NONE;
  if (!st || typeof st !== 'object') return tabStatus('musicServices.tab.noAnswer');
  if (!usServicesRegionIsUS(st) && !usServicesOptIn(st)) return tabStatus('musicServices.tab.usOnly');
  const states = US_SERVICES.map((s) => usServiceState(st, s.type).state);
  if (states.includes('stale')) return tabStatus('musicServices.tab.signInAgain', 'attention', 'warn');
  if (states.includes('ready')) return tabStatus('musicServices.tab.connected', 'use', 'ok');
  if (states.includes('linked')) return tabStatus('musicServices.tab.settingUp', 'use');
  return tabStatus('musicServices.tab.notConnected');
}

// siriusxmTabStatus: a SiriusXM server of the owner's own (one for the whole
// app, not per speaker), else not available.
export function siriusxmTabStatus(serverURL) {
  return serverURL ? tabStatus('musicServices.tab.ownServer', 'use', 'ok') : tabStatus('musicServices.siriusxm.state');
}

// defaultService is the tab the view opens on while the owner has not chosen
// one in this session: the first service (in the tabs' order) the selected
// speaker uses, else the first that needs a look, else Spotify. levels maps a
// service key to its status level, undefined while that section's read is
// still out. A service still being read ahead of the first one in use could
// be the answer itself, so the choice waits for it: null means "not yet" and
// the view keeps what it shows. The second pass (needs a look) waits for all.
export function defaultService(levels) {
  const lv = levels || {};
  for (const s of MUSIC_SERVICES) {
    if (lv[s.key] === undefined) return null;
    if (lv[s.key] === 'use') return s.key;
  }
  const look = MUSIC_SERVICES.find((s) => lv[s.key] === 'attention');
  return look ? look.key : 'spotify';
}

// isMusicService says whether key names one of the tabs.
export function isMusicService(key) {
  return MUSIC_SERVICES.some((s) => s.key === key);
}

// openMusicService makes the view open on one service's tab, as if the owner
// had chosen it (kept for the session): the way in for a link that leads to
// one service, called before switchView('spotify'), which applies it. An
// unknown key changes nothing.
export function openMusicService(key) {
  if (isMusicService(key)) state.musicServicesTab = key;
}
