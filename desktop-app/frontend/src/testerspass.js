// testerspass.js: a hidden toggle for a tester, see the PR that added this
// file.
//
// The donate card stays prominent for everyone (PR #2630). One phrase, typed
// into the Radio search and sent with Search or Enter, swaps the card for a
// slim thank-you ribbon in the same spot; the same phrase brings the card
// back. Both layouts: the UI 2.0 card (#ui2Support) and the classic rail
// (#donateSide) share one stored state.
//
// The phrase is not in the source, only the SHA-256 of its normalised form
// (trimmed, lower case, inner whitespace collapsed to one space). The hash is
// computed here in plain JS rather than with crypto.subtle.digest: that one is
// async, so every ordinary search would wait behind a promise before it reads
// the field (which loses the "field emptied while the search was on its way"
// race, searchclear.test.js), and it only exists in a secure context, which
// the wails:// scheme of the macOS and Linux builds is not guaranteed to be.

import { t } from './i18n/index.js';
import { escapeAttr, escapeHtml } from './utils.js';
import './testerspass.css';

export const TESTERS_PASS_KEY = 'str.testersPass';
// Hidden toggle for a tester, see PR. SHA-256 (hex) of the normalised phrase.
export const TESTERS_PASS_HASH = '03f1b6cdc1f528ebed78ad6bb0973da4dabdb178907b1d8361de2596d91ca19b';

// The hosts the state applies to: the UI 2.0 card and the classic rail.
const HOST_IDS = ['ui2Support', 'donateSide'];
// How long the stamp stays before the card folds, and how long the fold takes.
const HOLD_MS = 1300;
const FOLD_MS = 240;
const BACK_MS = 1600;

// normalizePhrase: trim, lower case, any run of whitespace as one space.
export function normalizePhrase(s) {
  return String(s ?? '').trim().toLowerCase().replace(/\s+/g, ' ');
}

const K = new Uint32Array([
  0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4, 0xab1c5ed5,
  0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe, 0x9bdc06a7, 0xc19bf174,
  0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f, 0x4a7484aa, 0x5cb0a9dc, 0x76f988da,
  0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7, 0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967,
  0x27b70a85, 0x2e1b2138, 0x4d2c6dfc, 0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85,
  0xa2bfe8a1, 0xa81a664b, 0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070,
  0x19a4c116, 0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
  0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7, 0xc67178f2,
]);
const ror = (x, n) => (x >>> n) | (x << (32 - n));

// sha256Hex is FIPS 180-4 SHA-256 of the UTF-8 bytes of text, as lower-case
// hex. Synchronous, no platform API (see the head of the file).
export function sha256Hex(text) {
  const bytes = new TextEncoder().encode(String(text));
  const total = ((bytes.length + 9 + 63) >> 6) << 6;
  const buf = new Uint8Array(total);
  buf.set(bytes);
  buf[bytes.length] = 0x80;
  const dv = new DataView(buf.buffer);
  const bits = bytes.length * 8;
  dv.setUint32(total - 8, Math.floor(bits / 0x100000000));
  dv.setUint32(total - 4, bits >>> 0);
  const H = new Uint32Array([0x6a09e667, 0xbb67ae85, 0x3c6ef372, 0xa54ff53a, 0x510e527f, 0x9b05688c, 0x1f83d9ab, 0x5be0cd19]);
  const W = new Uint32Array(64);
  for (let off = 0; off < total; off += 64) {
    for (let i = 0; i < 16; i++) W[i] = dv.getUint32(off + i * 4);
    for (let i = 16; i < 64; i++) {
      const s0 = ror(W[i - 15], 7) ^ ror(W[i - 15], 18) ^ (W[i - 15] >>> 3);
      const s1 = ror(W[i - 2], 17) ^ ror(W[i - 2], 19) ^ (W[i - 2] >>> 10);
      W[i] = W[i - 16] + s0 + W[i - 7] + s1;
    }
    let [a, b, c, d, e, f, g, h] = H;
    for (let i = 0; i < 64; i++) {
      const t1 = (h + (ror(e, 6) ^ ror(e, 11) ^ ror(e, 25)) + ((e & f) ^ (~e & g)) + K[i] + W[i]) | 0;
      const t2 = ((ror(a, 2) ^ ror(a, 13) ^ ror(a, 22)) + ((a & b) ^ (a & c) ^ (b & c))) | 0;
      h = g; g = f; f = e; e = (d + t1) | 0;
      d = c; c = b; b = a; a = (t1 + t2) | 0;
    }
    H[0] += a; H[1] += b; H[2] += c; H[3] += d;
    H[4] += e; H[5] += f; H[6] += g; H[7] += h;
  }
  return Array.from(H, (x) => x.toString(16).padStart(8, '0')).join('');
}

// isTestersPass tells whether the search field holds the phrase.
export function isTestersPass(input) {
  const n = normalizePhrase(input);
  if (!n) return false;
  try { return sha256Hex(n) === TESTERS_PASS_HASH; } catch { return false; }
}

function store() {
  try { return globalThis.localStorage || null; } catch { return null; }
}

export function testersPassOn() {
  try { return store()?.getItem(TESTERS_PASS_KEY) === '1'; } catch { return false; }
}

function saveTestersPass(on) {
  const s = store();
  if (!s) return;
  try { if (on) s.setItem(TESTERS_PASS_KEY, '1'); else s.removeItem(TESTERS_PASS_KEY); } catch { /* storage full or blocked: the state lives until the app closes */ }
}

// ribbonHTML is the one line the card folds into: a medal and a quiet thanks.
export function ribbonHTML() {
  return `<p class="tp-ribbon" title="${escapeAttr(t('testersPass.ribbonTitle'))}">`
    + '<span class="tp-medal" aria-hidden="true">&#127941;</span>'
    + `<span class="tp-ribbon-text">${escapeHtml(t('testersPass.ribbon'))}</span></p>`;
}

// stampHTML is the stamp that lands on the card when it switches: a green
// tick when it folds, the cup when it comes back. Folding adds a few pieces
// of confetti; the CSS leaves them out under prefers-reduced-motion.
export function stampHTML(on) {
  const confetti = on
    ? `<span class="tp-confetti" aria-hidden="true">${'<i></i>'.repeat(10)}</span>`
    : '';
  const mark = on ? '&#10003;' : '&#9749;';
  const words = on ? t('testersPass.stamp') : t('testersPass.back');
  return `<div class="tp-stamp tp-stamp--${on ? 'pass' : 'back'}" role="status">`
    + `<span class="tp-stamp-mark" aria-hidden="true">${mark}</span> ${escapeHtml(words)}</div>${confetti}`;
}

// applyTestersPass puts one host in the stored state (or the given one),
// without any motion: at mount, after the rail is rendered, and at the end of
// the celebration. The card's own children stay in the DOM; testerspass.css
// hides them while the ribbon shows, so the donate buttons are not focusable
// either.
export function applyTestersPass(host, on = testersPassOn()) {
  if (!host || !host.classList) return;
  host.classList.toggle('tp-passed', !!on);
  const ribbon = host.querySelector(':scope > .tp-ribbon');
  if (on && !ribbon) host.insertAdjacentHTML('beforeend', ribbonHTML());
  if (!on && ribbon) ribbon.remove();
}

function clearCelebration(host) {
  for (const id of host._tpTimers || []) clearTimeout(id);
  host._tpTimers = [];
  host.querySelectorAll(':scope > .tp-stamp, :scope > .tp-confetti').forEach((n) => n.remove());
  host.classList.remove('tp-fold', 'tp-arrive');
}

function later(host, ms, fn) {
  host._tpTimers = host._tpTimers || [];
  host._tpTimers.push(setTimeout(fn, ms));
}

// celebrate switches one host with its little show. A host that is not on
// screen (the other layout's) just switches.
function celebrate(host, on) {
  clearCelebration(host);
  if (!host.getClientRects || host.getClientRects().length === 0) {
    applyTestersPass(host, on);
    return;
  }
  host.classList.add('tp-host');
  if (on) {
    host.insertAdjacentHTML('beforeend', stampHTML(true));
    later(host, HOLD_MS, () => host.classList.add('tp-fold'));
    later(host, HOLD_MS + FOLD_MS, () => {
      host.querySelectorAll(':scope > .tp-stamp, :scope > .tp-confetti').forEach((n) => n.remove());
      host.classList.remove('tp-fold');
      applyTestersPass(host, true);
      host.classList.add('tp-arrive');
    });
    return;
  }
  applyTestersPass(host, false);
  host.classList.add('tp-arrive');
  host.insertAdjacentHTML('beforeend', stampHTML(false));
  later(host, BACK_MS, () => clearCelebration(host));
}

// toggleTestersPass flips the stored state and shows it on both hosts.
// Returns the new state.
export function toggleTestersPass(doc = globalThis.document) {
  const on = !testersPassOn();
  saveTestersPass(on);
  if (doc && doc.getElementById) {
    for (const id of HOST_IDS) {
      const host = doc.getElementById(id);
      if (host) celebrate(host, on);
    }
  }
  return on;
}
