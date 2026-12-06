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
// and the words follow its own scale:
//
//   EXCELLENT_SIGNAL  three arcs, green, "excellent"
//   GOOD_SIGNAL       three arcs, green, "good"
//   MARGINAL_SIGNAL   two arcs,   amber, "fair"
//   POOR_SIGNAL       one arc,    red,   "weak"
//
// Only POOR is weak (Jens, 2026-12-06). By the agent's own mapping of live
// dBm to the same classes (internal/wlanlive RSSIToClass: -55 dBm and better
// is EXCELLENT, -67 GOOD, -75 MARGINAL, below that POOR) a MARGINAL speaker
// sits at about -67 to -75 dBm, which carries an audio stream without
// trouble. Drawn as one red arc and called weak, it told owners of
// well-covered homes that their Wi-Fi was weak when it was not; two amber
// arcs say "fine, not more".
//
// One scale, one word per class: the tooltip used to say our level ("medium")
// and on a second line the speaker's own word for the same reading ("Good"),
// and two words for one reading read as two different things.
//
// One arc is exactly where the update pre-flight warns (update/preflight.js
// weakWifiSignal: POOR only) and where a dropout is blamed on the signal
// (weakwifi.js, internal/webui/weakwifidropout.go), so the list and the
// warnings never disagree about which speaker is weak. Anything else
// (NO_SIGNAL, INVALID_SIGNAL, which the firmware reports from a stale record,
// or no reading at all) draws nothing: no symbol is better than a wrong one.
//
// Shape, never colour alone: the arcs the signal reaches are filled, the rest
// only outlined, and the colour (green, amber, red: shell2.css, style.css)
// goes on top. EXCELLENT and GOOD look the same; only their words differ.

import { t } from './i18n/index.js';
import { escapeAttr } from './utils.js';

// The classes from best to worst. The rank orders them (a stereo pair shows
// its weaker half, and EXCELLENT and GOOD draw the same three arcs), arcs is
// what the symbol draws, key is the words: one per class, the same on the
// tooltip, the row's description and the classic tile.
const CLASSES = Object.freeze({
  EXCELLENT_SIGNAL: { rank: 4, arcs: 3, key: 'wifi.excellent' },
  GOOD_SIGNAL: { rank: 3, arcs: 3, key: 'wifi.good' },
  MARGINAL_SIGNAL: { rank: 2, arcs: 2, key: 'wifi.fair' },
  POOR_SIGNAL: { rank: 1, arcs: 1, key: 'wifi.weak' },
});

const classOf = (signal) => CLASSES[String(signal || '').trim().toUpperCase()] || null;

// wifiLevel maps a signal class to 0..3 arcs; 0 is "draw nothing".
export function wifiLevel(signal) {
  const c = classOf(signal);
  return c ? c.arcs : 0;
}

// wifiOf reads one speaker: { kind: 'wifi', level, signal } | { kind:
// 'wired' } | null, where level is the number of arcs. An offline speaker
// shows nothing: its last reading is not what it has now.
export function wifiOf(box) {
  if (!box || box.offline || box.unreachable) return null;
  const level = wifiLevel(box.wifiSignal);
  if (level) return { kind: 'wifi', level, signal: String(box.wifiSignal).trim().toUpperCase() };
  if (box.wifiLink === 'wired') return { kind: 'wired' };
  return null;
}

// wifiOfMany is one row for several speakers (a stereo pair plays only as a
// whole, so its row shows the weaker half): the worst Wi-Fi class among them,
// else "wired" when every one is on a cable, else nothing.
export function wifiOfMany(boxes) {
  const all = (boxes || []).map(wifiOf);
  const wifi = all.filter((w) => w && w.kind === 'wifi');
  if (wifi.length) {
    const rank = (w) => classOf(w.signal).rank;
    const low = wifi.reduce((a, b) => (rank(b) < rank(a) ? b : a));
    return all.length > 1 ? { ...low, weakest: true } : low;
  }
  if (all.length && all.every((w) => w && w.kind === 'wired')) return { kind: 'wired' };
  return null;
}

// wifiWords is the short text alternative: "Wi-Fi signal: good", or
// "Connected by network cable". The words follow the class, not the arcs:
// EXCELLENT and GOOD draw alike and still say what the speaker reports.
export function wifiWords(w) {
  if (!w) return '';
  if (w.kind === 'wired') return t('wifi.wired');
  const c = classOf(w.signal);
  return c && w.level ? t(c.key) : '';
}

// wifiTitle is the tooltip: the same words on one line, and for a pair that
// the row shows the weaker of its two speakers.
export function wifiTitle(w) {
  const words = wifiWords(w);
  if (!words || w.kind !== 'wifi' || !w.weakest) return words;
  return `${words}\n${t('wifi.pairWeakest')}`;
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
