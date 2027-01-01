// shell2/pill.js: the one status pill of UI 2.0 (docs/UI-2.0.md, "STR's real
// speaker states in one status pill used everywhere").
//
// A speaker shows at most ONE state pill and, independently of it, the chips
// for "Update" and "No internet": a playing speaker can be due an update, and
// hiding either fact behind the other would be wrong. The pill always carries
// its words; the coloured dot next to them is decoration (aria-hidden), so the
// state is never told by colour alone.
//
// Pure: markup strings only, so vitest covers the precedence without a DOM.

import { t } from '../i18n/index.js';
import { escapeAttr, escapeHtml } from '../utils.js';

// Every state the pill knows. installFailed is a component only in phase 1:
// nothing in the app derives it yet (the install flow keeps its own wording
// until the setup wizard of phase 4). startingUp ("STR starting") is a speaker
// STR ran on whose agent is not up yet after a restart (#2096).
export const PILL_KINDS = Object.freeze([
  'playing', 'standby', 'updateRunning', 'updateFinishing', 'strNotRunning', 'firmwareFirst', 'boseOriginal',
  'notReachable', 'stereoPair', 'startingUp', 'installFailed',
]);

// The words on each pill. Existing keys are reused where the app already says
// the same thing, so the two layouts name a state identically.
export const PILL_LABEL_KEYS = Object.freeze({
  playing: 'ui2.pill.playing',
  standby: 'ui2.pill.standby',
  updateRunning: 'speaker.updateRunningBadge',
  updateFinishing: 'speaker.updateFinishingBadge',
  strNotRunning: 'speaker.strNotRunningBadge',
  firmwareFirst: 'speaker.needsFirmwareBadge',
  boseOriginal: 'speaker.needsInstallBadge',
  notReachable: 'ui2.pill.offline',
  stereoPair: 'ui2.pill.stereoPair',
  startingUp: 'speaker.strStartingBadge',
  installFailed: 'ui2.pill.installFailed',
});

// The colour family of each pill, a token name from shell2.css (--u-<tone>).
const PILL_TONE = Object.freeze({
  playing: 'ok',
  standby: 'muted',
  // A running update is shown so nobody uses the speaker meanwhile (#1764):
  // the accent colour, and a dot that pulses (BUSY_PILLS).
  updateRunning: 'accent',
  updateFinishing: 'accent',
  strNotRunning: 'warn',
  firmwareFirst: 'warn',
  boseOriginal: 'accent',
  notReachable: 'danger',
  stereoPair: 'accent',
  startingUp: 'muted',
  installFailed: 'danger',
});

// The pills of a speaker that is busy with an update: their dot pulses.
const BUSY_PILLS = new Set(['updateRunning', 'updateFinishing']);

export const CHIP_LABEL_KEYS = Object.freeze({
  update: 'speaker.updateChip',
  noInternet: 'speaker.noInternetChip',
});

// speakerPillKind picks the one state a speaker tile shows, from the flags of
// speakertile.js. An unreachable speaker says so before anything else (every
// other fact about it is stale); a stock speaker is either a first install or
// a repair; then what the speaker is doing. '' means no pill.
export function speakerPillKind(tile) {
  if (!tile) return '';
  // An update from this app runs on it: it goes offline and comes back while
  // it restarts, so this comes before "not reachable" (#1764).
  if (tile.updateRunning) return 'updateRunning';
  if (tile.offline) return 'notReachable';
  if (tile.stock) {
    // An update from this app still finishing on it comes first: it is neither
    // a repair nor a first install, and saying either invites the install the
    // guard refuses (field case 2026-10-30).
    if (tile.updateFinishing) return 'updateFinishing';
    // STR ran on it and is only starting up again (#2096).
    if (tile.strStarting) return 'startingUp';
    if (tile.strNotRunning) return 'strNotRunning';
    // "Ready for STR" would be wrong: the install needs a newer firmware.
    return tile.firmwareTooOld ? 'firmwareFirst' : 'boseOriginal';
  }
  if (tile.strStarting) return 'startingUp';
  if (tile.playing) return 'playing';
  if (tile.isCurrent && tile.standby) return 'standby';
  if (tile.inStereoPair) return 'stereoPair';
  return '';
}

// speakerChipKinds lists the chips shown next to the pill, in a fixed order.
export function speakerChipKinds(tile) {
  if (!tile) return [];
  const out = [];
  // Not while the update runs: the chip would invite a second one.
  if (tile.needsUpdate && !tile.updateRunning) out.push('update');
  if (tile.noInternet) out.push('noInternet');
  return out;
}

// pillLabel is the pill's words as plain text, for an accessible name that
// has to say the state too (a sidebar row).
export function pillLabel(kind) {
  const key = PILL_LABEL_KEYS[kind];
  return key ? t(key) : '';
}

// The hover words of a pill that can say more than its label: what a Bose
// original is (the classic tile's own tooltip). The words of a speaker that is
// not reachable or busy with an update depend on the speaker (how long it has
// been gone), so their callers pass them as opts.title.
export const PILL_TITLE_KEYS = Object.freeze({
  firmwareFirst: 'speaker.stockTooltip',
  boseOriginal: 'speaker.stockTooltip',
});

export function pillTitle(kind) {
  const key = PILL_TITLE_KEYS[kind];
  return key ? t(key) : '';
}

// titleAttr is a title attribute with a leading space, '' for no words.
const titleAttr = (words) => (words ? ` title="${escapeAttr(words)}"` : '');

// statusPillHTML draws the pill; opts.title is its hover words ('' for none).
// The words are a tooltip only: the pill's label stays its text, and every
// row that shows a pill says its state in its own accessible name.
export function statusPillHTML(kind, opts) {
  if (!PILL_LABEL_KEYS[kind]) return '';
  const o = opts && typeof opts === 'object' ? opts : {};
  return `<span class="u-pill u-pill--${PILL_TONE[kind]}${BUSY_PILLS.has(kind) ? ' u-pill--busy' : ''}" data-kind="${kind}"${titleAttr(o.title)}>`
    + '<span class="u-pill-dot" aria-hidden="true"></span>'
    + `<span class="u-pill-text">${escapeHtml(pillLabel(kind))}</span></span>`;
}

// vtag writes a version the way the app shows it, with a leading "v".
const vtag = (v) => (v ? (/^v/i.test(String(v)) ? String(v) : `v${v}`) : '');

// updateTitle is the hover words of "Update" and "Update ready": which
// version the speaker runs and which one this app brings, e.g. "Hallway runs
// v1.0.10, this app brings v1.0.19". '' while either version is unknown, so a
// tooltip never says "runs ?".
//
//   info  { name, from, to }: the speaker's name, its STR version and the
//         version this app installs
export function updateTitle(info) {
  const i = info && typeof info === 'object' ? info : {};
  if (!i.from || !i.to) return '';
  return t('ui2.pill.updateTitle', { name: i.name || '', box: vtag(i.from), app: vtag(i.to) });
}

// chipHTML draws a chip. info is what its hover words need: for "Update" the
// { name, from, to } of updateTitle. As a map() callback the second argument
// would be the index, which updateTitle ignores (no versions, no words).
export function chipHTML(kind, info) {
  const key = CHIP_LABEL_KEYS[kind];
  if (!key) return '';
  const title = kind === 'update' ? updateTitle(info) : '';
  return `<span class="u-chip u-chip--${kind === 'update' ? 'action' : 'warn'}" data-chip="${kind}"${titleAttr(title)}>${escapeHtml(t(key))}</span>`;
}
