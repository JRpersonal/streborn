// views/musicservices.js: the parts of the Music services view (the tab once
// called "Spotify & Deezer") that decide what a service's heading says, without
// touching the DOM, so vitest can pin them (musicservices.test.js).
//
// The view gives every service a section of its own, in this order: Spotify,
// Deezer, Pandora & iHeartRadio, SiriusXM. Each section opens with the
// service's name and one line that says where it stands on the selected
// speaker; everything below that line belongs to that service only.

import { labelOf } from '../boxes.js';
import { deezerPill } from '../deezer.js';
import { US_SERVICES, usServiceState, usServicesRegionIsUS, usServicesOptIn } from '../usservices.js';

// The services in the order the view shows them. id is the section's id.
export const MUSIC_SERVICES = Object.freeze([
  Object.freeze({ key: 'spotify', id: 'msSpotify' }),
  Object.freeze({ key: 'deezer', id: 'msDeezer' }),
  Object.freeze({ key: 'us', id: 'usServicesSection' }),
  Object.freeze({ key: 'siriusxm', id: 'msSiriusxm' }),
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

// spotifyStateLine is the Spotify heading's line for the selected speaker,
// from its row in the accounts list (spotifyui2model.js accountRow). tr is
// the translator. Without a row the speaker did not answer.
export function spotifyStateLine(row, box, tr) {
  const none = noSpeakerLine(box);
  if (none) return tr(none[0], none[1]);
  const name = speakerLabel(box);
  const r = row || { state: 'unknown' };
  let st;
  switch (r.state) {
    case 'in': st = r.account ? tr('ui2.spotify.acct.inAs', { account: r.account }) : tr('ui2.spotify.acct.pillIn'); break;
    case 'saved': st = r.account ? tr('musicServices.spotify.savedAs', { account: r.account }) : tr('ui2.spotify.acct.pillSaved'); break;
    case 'none': st = tr('ui2.spotify.acct.pillNone'); break;
    case 'offline': st = tr('ui2.spotify.acct.pillOffline'); break;
    default: return tr('ui2.feedback.acctUnknown', { name });
  }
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
