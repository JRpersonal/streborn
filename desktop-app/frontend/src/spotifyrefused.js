// spotifyrefused.js: the notice that Spotify refuses the speaker's account on
// (STR) (discussion #1671).
//
// Some accounts never play through STR's Spotify engine: free accounts, and
// Premium accounts Spotify moved to its newer DRM. The speaker remembers which
// account it was refused for until that account plays (the agent's
// accountRefused, internal/spotify/accountrefused.go), so the notice stays up
// for as long as it is true instead of flashing past once as a toast while the
// app happened to be open.
//
// An older agent has only audioKeyRefused, its ten-minute flag. That feeds the
// same notice, so there is one message whichever agent answers.
//
// The notice says three things (Jens, 2026-12-06, reversing the 2026-11-23
// "no support step" rule):
//
//   why      Spotify only lets an account play on players like (STR) if it
//            played on such players recently, and enables no account that
//            is new to them (docs/streaming/spotify.md, "Known limitation").
//            No period is named: Spotify's own answers said one year and
//            three months (discussion #2267).
//   now      the speaker's own entry, the one without (STR), still plays the
//            account where the speaker shows it (only speakers that had an
//            account linked before the Bose cloud shut down do, #2119); the
//            Spotify keys go through (STR) and stay silent with it.
//   ask      only Spotify can enable the account: a button to Spotify's
//            contact page and one that copies a short English message for
//            Spotify support, so more people ask and Spotify feels it.
//
// A free account gets its own words instead, because the cure differs:
// Spotify on (STR) needs Premium; upgrading (then a restart) or another
// Premium account is the way on, and no support step is offered.
//
// Where it shows: under the now-playing line while STR's Spotify plays
// (folded, one line until asked), in the UI 2.0 accounts row, and, unfolded,
// in the Spotify section of Music services for the selected speaker whatever
// it plays (refusalPanelHTML). That last place is new: a key press that
// failed leaves the speaker on another source or in standby, where the
// now-playing notice never showed, and the classic layout had no other place.

import { escapeHtml } from './utils.js';

// SPOTIFY_SUPPORT_URL is Spotify's contact page. Spotify publishes no support
// mail address; this page leads to the chat and the contact form.
export const SPOTIFY_SUPPORT_URL = 'https://support.spotify.com/contact-spotify-support/';

// SPOTIFY_SUPPORT_MESSAGE is what "Copy a message for Spotify" puts on the
// clipboard. English on purpose, whatever the app's language: it goes to
// Spotify support, not to the user, and English reaches every Spotify agent.
// Short, polite, factual, no period named and no claim about the account's
// age.
export const SPOTIFY_SUPPORT_MESSAGE = [
  'Hello Spotify Support,',
  '',
  'my Spotify account cannot play on my speaker through Spotify Connect. The speaker is a Bose SoundTouch. Since Bose shut down the SoundTouch cloud in May 2026, it runs a Spotify Connect device built on librespot (go-librespot). Spotify accepts my login there, but refuses the audio key for every track, so nothing plays.',
  '',
  'Please enable my account for this Spotify Connect device.',
  '',
  'Thank you',
].join('\n');

// isFreePlan reads the plan from one /spotify/info reply: the explicit
// product when the speaker knows it, otherwise its premiumRequired flag.
function isFreePlan(np) {
  const product = String((np && np.product) || '').toLowerCase();
  if (product === 'premium') return false;
  return product === 'free' || product === 'open' || !!(np && np.premiumRequired);
}

// refusalFromReply turns one /spotify/info reply into what the notice needs,
// or null when there is nothing to say.
export function refusalFromReply(np) {
  if (!np || !(np.accountRefused || np.audioKeyRefused)) return null;
  return {
    name: np.accountRefused ? String(np.accountRefusedName || '').trim() : '',
    free: isFreePlan(np),
    premium: String(np.product || '').toLowerCase() === 'premium',
    sticky: !!np.accountRefused,
  };
}

// refusalSupportFor reports whether the notice asks people to write to
// Spotify support: for every refusal that is not a free account's. A free
// account is refused for being free, and Premium is the cure; everything
// else, an unknown plan and an older agent's ten-minute flag included, is
// Spotify's block of the account, which only Spotify can lift (Jens,
// 2026-12-06: a reporter whose ST20 only carried the ten-minute flag got no
// word about it under the old, stricter rule).
export function refusalSupportFor(ref) {
  return !!ref && !ref.free;
}

// refusalText is the notice itself: with the account's name when the speaker
// knows it, otherwise about "this account".
export function refusalText(ref, t) {
  if (!ref) return '';
  if (ref.free) {
    return ref.name ? t('spotify.accountRefusedFreeNamed', { account: ref.name }) : t('spotify.accountRefusedFree');
  }
  return ref.name ? t('spotify.accountRefusedNamed', { account: ref.name }) : t('spotify.accountRefused');
}

// refusalHelp is the "why" and the "what you can do now" under the notice.
export function refusalHelp(ref, t) {
  if (!ref) return { why: '', tryText: '' };
  return ref.free
    ? { why: t('spotify.refusedFreeWhy'), tryText: t('spotify.refusedFreeTry') }
    : { why: t('spotify.refusedWhy'), tryText: t('spotify.refusedTry') };
}

// refusalBodyHTML is the why, the what-to-do and, for a refusal only Spotify
// can lift, the request to write to Spotify support with its two buttons.
function refusalBodyHTML(ref, t) {
  const help = refusalHelp(ref, t);
  return `<p class="spotify-refused-why">${escapeHtml(help.why)}</p>`
    + `<p class="spotify-refused-try">${escapeHtml(help.tryText)}</p>`
    + refusalSupportHTML(ref, t);
}

// refusalHTML is the notice with its why, what-to-do and support step folded
// away under a short toggle, so the now-playing area stays one line until
// someone asks. opts.lead overrides the first line (the UI 2.0 accounts row
// names the account itself, so it uses the unnamed form); opts.fold false
// draws the first line alone, for a row whose speaker's full notice is drawn
// elsewhere on the page.
export function refusalHTML(ref, t, opts = {}) {
  if (!ref) return '';
  const lead = opts.lead !== undefined ? opts.lead : refusalText(ref, t);
  const head = `<span class="spotify-refused-lead">${escapeHtml(lead)}</span>`;
  if (opts.fold === false) return head;
  return head
    + `<details class="spotify-refused-more"><summary>${escapeHtml(t('spotify.refusedMore'))}</summary>`
    + refusalBodyHTML(ref, t)
    + '</details>';
}

// refusalPanelHTML is the same notice unfolded, for the Spotify section of
// Music services: the lead in bold, then the why, what to do now and the
// support step as plain lines. '' when Spotify refuses nothing.
export function refusalPanelHTML(ref, t) {
  if (!ref) return '';
  return `<p class="spotify-refused-lead"><strong>${escapeHtml(refusalText(ref, t))}</strong></p>`
    + refusalBodyHTML(ref, t);
}

// refusalSupportHTML is the request to write to Spotify support and its two
// buttons, '' unless refusalSupportFor holds. Deterministic on purpose: the
// now-playing row is rebuilt only when this HTML changes, and the click
// feedback ("Copied") is set on the live button, never in here, so a poll
// does not snap an opened toggle shut. Clicks are wired once, by delegation
// on the data-str-refusal attribute (spotifyrefusedsupport.js).
export function refusalSupportHTML(ref, t) {
  if (!refusalSupportFor(ref)) return '';
  return `<p class="spotify-refused-support">${escapeHtml(t('spotify.refusedSupport'))}</p>`
    + '<p class="spotify-refused-actions">'
    + `<button type="button" class="btn btn-mini" data-str-refusal="open">${escapeHtml(t('spotify.refusedSupportOpen'))}</button>`
    + `<button type="button" class="btn btn-mini" data-str-refusal="copy">${escapeHtml(t('spotify.refusedSupportCopy'))}</button>`
    + '</p>';
}

// strSpotifyLocation reports whether the speaker plays from STR's own Spotify
// engine: the engine's stream, or a container location that is not the
// speaker's own Spotify receiver. Same predicate the status poll asks the
// engine under, so the notice shows exactly where its answer comes from.
export function strSpotifyLocation(loc, boxSpotify) {
  return /\/spotify\/stream|\/playback\/container/.test(loc || '') && !boxSpotify;
}

// refusalFor is the refusal the now-playing area shows, null for none: only
// while the selected speaker plays from STR's Spotify, and only from an answer
// that speaker gave.
export function refusalFor(st) {
  const ref = st && st.spotifyRefusal;
  const box = st && st.currentBox;
  if (!ref || !box || ref.host !== box.host || ref.port !== box.port) return null;
  if (!strSpotifyLocation(st.nowLocation, st.nowBoxSpotify)) return null;
  return ref;
}

// refusalNoticeFor is the text the now-playing area leads with, '' for none.
export function refusalNoticeFor(st, t) {
  return refusalText(refusalFor(st), t);
}
