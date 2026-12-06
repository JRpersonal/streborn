// wifisignal.js: the small Wi-Fi symbol in the speaker lists (the UI 2.0
// sidebar and the classic picker): one, two or three arcs for the signal at
// the speaker, a plug for a speaker on a network cable, nothing when it is not
// known.
//
// The reading is the speaker's own: its firmware's signal class from :8090
// /networkInfo, which the app reads next to the speaker refresh it already
// runs, at most every five minutes per speaker (desktop-app/wifisignal.go,
// box.wifiSignal and box.wifiLink). A coprocessor speaker (scm SoundTouch 20,
// SoundTouch 30, Portable) shows its Wi-Fi chip there as a cable, so for it
// the same read asks the firmware's /netStats, which says Wi-Fi or cable and
// carries the class. The firmware reports a class, not dBm, so the arcs
// follow its words:
//
//   EXCELLENT_SIGNAL  three arcs, "strong"
//   GOOD_SIGNAL       two arcs,   "medium"
//   MARGINAL_SIGNAL   one arc,    "weak"
//   POOR_SIGNAL       one arc,    "weak"
//
// One arc is exactly where the update pre-flight warns (update/preflight.js
// weakWifiSignal: MARGINAL or POOR), so the list and the warning never
// disagree about which speaker is weak. For scale, the agent maps live dBm to
// the same classes (internal/wlanlive RSSIToClass): -55 dBm and better is
// EXCELLENT, -67 GOOD, -75 MARGINAL, below that POOR. Anything else
// (NO_SIGNAL, INVALID_SIGNAL, which the firmware reports from a stale record,
// or no reading at all) draws nothing: no symbol is better than a wrong one.
//
// Shape, never colour alone: the arcs the signal reaches are filled, the rest
// only outlined, and the weak state adds the warning colour on top.

import { t } from './i18n/index.js';
import { escapeAttr } from './utils.js';

const LEVELS = Object.freeze({
  EXCELLENT_SIGNAL: 3,
  GOOD_SIGNAL: 2,
  MARGINAL_SIGNAL: 1,
  POOR_SIGNAL: 1,
});

// The firmware's own word for its class, for the tooltip (the settings
// screen's keys, so both say the same).
const WORD_KEYS = Object.freeze({
  EXCELLENT_SIGNAL: 'signal.excellent',
  GOOD_SIGNAL: 'signal.good',
  MARGINAL_SIGNAL: 'signal.marginal',
  POOR_SIGNAL: 'signal.poor',
});

const LEVEL_KEYS = Object.freeze({ 3: 'wifi.strong', 2: 'wifi.medium', 1: 'wifi.weak' });

// wifiLevel maps a signal class to 0..3 arcs; 0 is "draw nothing".
export function wifiLevel(signal) {
  return LEVELS[String(signal || '').trim().toUpperCase()] || 0;
}

// wifiOf reads one speaker: { kind: 'wifi', level, signal } | { kind:
// 'wired' } | null. An offline speaker shows nothing: its last reading is not
// what it has now.
export function wifiOf(box) {
  if (!box || box.offline || box.unreachable) return null;
  const level = wifiLevel(box.wifiSignal);
  if (level) return { kind: 'wifi', level, signal: String(box.wifiSignal).trim().toUpperCase() };
  if (box.wifiLink === 'wired') return { kind: 'wired' };
  return null;
}

// wifiOfMany is one row for several speakers (a stereo pair plays only as a
// whole, so its row shows the weaker half): the lowest Wi-Fi level among them,
// else "wired" when every one is on a cable, else nothing.
export function wifiOfMany(boxes) {
  const all = (boxes || []).map(wifiOf);
  const wifi = all.filter((w) => w && w.kind === 'wifi');
  if (wifi.length) {
    const low = wifi.reduce((a, b) => (b.level < a.level ? b : a));
    return all.length > 1 ? { ...low, weakest: true } : low;
  }
  if (all.length && all.every((w) => w && w.kind === 'wired')) return { kind: 'wired' };
  return null;
}

// wifiWords is the short text alternative: "Wi-Fi signal: strong", or
// "Connected by network cable".
export function wifiWords(w) {
  if (!w) return '';
  if (w.kind === 'wired') return t('wifi.wired');
  return LEVEL_KEYS[w.level] ? t(LEVEL_KEYS[w.level]) : '';
}

// wifiTitle is the tooltip: the same words, then what the speaker itself
// reports, and for a pair that the row shows the weaker of its two speakers.
export function wifiTitle(w) {
  const words = wifiWords(w);
  if (!words || w.kind !== 'wifi') return words;
  const lines = [words];
  if (WORD_KEYS[w.signal]) lines.push(t('wifi.reports', { word: t(WORD_KEYS[w.signal]) }));
  if (w.weakest) lines.push(t('wifi.pairWeakest'));
  return lines.join('\n');
}

// The drawing, on a 20 x 16 grid: a dot and three quarter-circle arcs around
// it. The arcs the signal reaches are drawn solid and thick, the rest as a
// thin line: at 16 px a hollow band is too narrow to read as hollow, while a
// 2.4 px stroke beside a 1 px one is plain at any zoom.
const CX = 10;
const CY = 14.4;
const RADII = [4.9, 8.6, 12.3];
const S45 = Math.SQRT1_2;
const f = (n) => Number(n.toFixed(2));
function arc(r) {
  const o = r * S45;
  return `M${f(CX - o)} ${f(CY - o)}A${r} ${r} 0 0 1 ${f(CX + o)} ${f(CY - o)}`;
}
const ARC_PATHS = RADII.map(arc);

// wifiSVG draws `level` solid arcs (0..3) and thin lines for the rest.
export function wifiSVG(level, px = 16) {
  const w = Math.round((px * 20) / 16);
  const paths = ARC_PATHS.map((d, i) => (i < level
    ? `<path d="${d}" stroke-width="2.4"/>`
    : `<path d="${d}" stroke-width="1" data-empty="1"/>`)).join('');
  return `<svg viewBox="0 0 20 16" width="${w}" height="${px}" aria-hidden="true" focusable="false" fill="none" stroke="currentColor" stroke-linecap="round">`
    + `<circle cx="${CX}" cy="${CY}" r="1.6" fill="currentColor" stroke="none"/>${paths}</svg>`;
}

// wiredSVG is a network plug: the speaker is on a cable.
export function wiredSVG(px = 16) {
  const w = Math.round((px * 20) / 16);
  return `<svg viewBox="0 0 20 16" width="${w}" height="${px}" aria-hidden="true" focusable="false" fill="none" stroke="currentColor"`
    + ' stroke-width="1.4" stroke-linejoin="round" stroke-linecap="round">'
    + '<path d="M5 3h10v7h-2.5v2.5h-5V10H5z"/><path d="M8 3v2.5M10 3v2.5M12 3v2.5"/><path d="M10 12.5V15"/></svg>';
}

// wifiSymbolHTML is the symbol with its tooltip. Two ways to carry the words:
//   labelled  true: an image with the words as its name, for a control that
//             takes its name from its content (the classic tile);
//             false: hidden from screen readers, for a control that has a
//             name of its own and gets the words as its description instead
//             (the UI 2.0 row, speakers.js).
export function wifiSymbolHTML(w, { cls = '', labelled = true, px = 16 } = {}) {
  if (!w) return '';
  const words = wifiWords(w);
  if (!words) return '';
  const data = w.kind === 'wired' ? 'wired' : String(w.level);
  const a11y = labelled ? ` role="img" aria-label="${escapeAttr(words)}"` : ' aria-hidden="true"';
  const svg = w.kind === 'wired' ? wiredSVG(px) : wifiSVG(w.level, px);
  return `<span class="wifi-sym${cls ? ` ${cls}` : ''}" data-wifi="${data}" title="${escapeAttr(wifiTitle(w))}"${a11y}>${svg}</span>`;
}
