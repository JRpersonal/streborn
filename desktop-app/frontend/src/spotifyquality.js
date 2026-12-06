// spotifyquality.js: what the per-speaker Spotify streaming-quality row shows.
//
// A speaker without an explicit choice follows the account plan: 320 kbps on
// Premium, 160 kbps otherwise (and while the plan is not known). The row says
// which bitrate is active and why, so "320 kbps (Premium default)" is visible
// where the setting lives. Kept free of DOM and API calls so it can be tested
// on its own; views/spotify.js renders it.

import { labelOf } from './boxes.js';

// The agent's reason codes (internal/spotify/quality.go) mapped to i18n keys.
const REASON_KEYS = {
  'chosen': 'spotify.qualityReasonChosen',
  'premium-default': 'spotify.qualityReasonPremium',
  'free-default': 'spotify.qualityReasonFree',
  'plan-unknown': 'spotify.qualityReasonUnknown',
};

export const QUALITY_I18N_KEYS = [
  'spotify.qualityAuto',
  'spotify.qualityActive',
  'spotify.qualityActivePlain',
  ...Object.values(REASON_KEYS),
];

// qualityReasonKey returns the i18n key for an agent reason code, or '' for
// an unknown code (a newer agent) or an older agent that sends none.
export function qualityReasonKey(reason) {
  return REASON_KEYS[reason] || '';
}

// qualityStatusText is the "Streaming quality: 320 kbps (Premium default)"
// line. Falls back to the plain form when the reason is not known.
export function qualityStatusText(st, t) {
  if (!st || !st.ok || !st.bitrate) return '';
  const key = qualityReasonKey(st.reason);
  if (!key) return t('spotify.qualityActivePlain', { kbps: st.bitrate });
  return t('spotify.qualityActive', { kbps: st.bitrate, reason: t(key) });
}

// qualityOptions lists the selector's options. An agent that knows the
// plan-dependent default offers "Automatic" (value 0) and selects the stored
// choice; an older agent keeps the original two options keyed on the bitrate.
export function qualityOptions(st, t) {
  if (st && st.autoSupported) {
    const choice = st.choice || 0;
    return [
      { value: 0, label: t('spotify.qualityAuto'), selected: choice === 0 },
      { value: 160, label: '160 kbps', selected: choice === 160 },
      { value: 320, label: '320 kbps (Premium)', selected: choice === 320 },
    ].concat(choice === 96 ? [{ value: 96, label: '96 kbps', selected: true }] : []);
  }
  const high = !!st && st.bitrate === 320;
  return [
    { value: 160, label: '160 kbps', selected: !high },
    { value: 320, label: '320 kbps (Premium)', selected: high },
  ];
}

// qualityUnits turns the speaker list into the rows the quality list shows:
// one per speaker, except that a stereo pair is ONE row, named after the pair
// and set on its master. While two speakers are paired only the master runs
// the Spotify engine (the other half idles and plays what the master sends), so
// a row for the other half changed nothing the listener could hear, and the
// list read as if the pair were two speakers (#2100). pairFor(box) answers null
// for a speaker on its own, else { masterHost, name }. A pair whose master is
// not among the speakers keeps its halves as they are, so nobody loses a row.
export function qualityUnits(boxes, pairFor) {
  const list = boxes || [];
  const hosts = new Set(list.map((b) => b && b.host));
  const out = [];
  for (const b of list) {
    if (!b) continue;
    const p = typeof pairFor === 'function' ? pairFor(b) : null;
    if (!p || !p.masterHost || !hosts.has(p.masterHost)) {
      out.push({ box: b, name: labelOf(b) });
      continue;
    }
    if (p.masterHost !== b.host) continue;
    out.push({ box: b, name: p.name || labelOf(b) });
  }
  return out;
}
