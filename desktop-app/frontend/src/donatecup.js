// donatecup.js: the coffee cup in the donate card, and the card's three looks.
//
// The donate card stays prominent for everyone (PR #2630). Nobody is offered a
// way to hide it, but the cup above the buttons hides one: five quick taps on
// it (clicks, or Enter / Space with the cup focused) step the card through
//
//   card  the full card (the default)
//   line  one quiet line in the sidebar's own colours: a small cup and a thanks
//   cup   only the small cup, in the same spot
//
// and back to the card. The cup wobbles a little more on every tap; on the
// fifth it tips over, spills, and the card drains away into the line; from the
// lone cup a few drops refill it and the card fills back up. Without motion
// (prefers-reduced-motion) the look just switches.
//
// The look is kept twice: in localStorage (str.testersPass, read at once so the
// card never flashes at start) and in the app's own settings on the Go side
// (GetDonateCard / SetDonateCard, app_donatecard.go), which survive an update,
// a reinstall and a WebView profile that lost its storage. At start the Go copy
// wins once it answers. Both layouts share the look: the UI 2.0 card
// (#ui2Support) and the classic rail (#donateSide).

import { t } from './i18n/index.js';
import { escapeAttr, escapeHtml } from './utils.js';
import { GetDonateCard, SetDonateCard } from './api.js';
import './donatecup.css';

export const DONATE_CUP_KEY = 'str.testersPass';
export const LOOKS = ['card', 'line', 'cup'];
// Taps that switch the look, and the longest pause between two of them.
export const TAPS = 5;
export const TAP_GAP_MS = 1500;

const HOST_IDS = ['ui2Support', 'donateSide'];
// The tip and the spill, then the drain; the refill, then the card filling up;
// the line's words leaving.
const TIP_MS = 900;
const DRAIN_MS = 450;
const REFILL_MS = 750;
const FILL_MS = 500;
const SHRINK_MS = 260;

// normalizeLook maps a stored value to a look, or null. '1' is what the first
// version of this toggle stored for the folded card (PR #2637).
export function normalizeLook(v) {
  if (v === '1') return 'line';
  return LOOKS.includes(v) ? v : null;
}

export function nextLook(look) {
  return LOOKS[(LOOKS.indexOf(normalizeLook(look) || 'card') + 1) % LOOKS.length];
}

function store() {
  try { return globalThis.localStorage || null; } catch { return null; }
}

// current is the look in this run; it outlives a storage that throws.
let current = null;

export function donateLook() {
  if (current) return current;
  let v = null;
  try { v = store()?.getItem(DONATE_CUP_KEY) ?? null; } catch { v = null; }
  current = normalizeLook(v) || 'card';
  return current;
}

function saveLocal(look) {
  current = look;
  const s = store();
  if (!s) return;
  try {
    if (look === 'card') s.removeItem(DONATE_CUP_KEY); else s.setItem(DONATE_CUP_KEY, look);
  } catch { /* storage full or blocked: the Go copy and this run still have it */ }
}

function saveGo(look) {
  try { Promise.resolve(SetDonateCard(look)).catch(() => {}); } catch { /* no binding: localStorage only */ }
}

// cupAttrs are the cup's attributes in the card (shell2/markup.js and the
// classic rail in main.js): focusable, so a keyboard can tap it too, and named
// plainly, so nothing gives the secret away.
export function cupAttrs() {
  return `role="button" tabindex="0" aria-label="${escapeAttr(t('donateCup.cup'))}"`;
}

// quietHTML is the line the card folds into. In the "cup" look the words hide
// and the cup stays alone.
export function quietHTML() {
  const thanks = t('donateCup.thanks');
  return `<p class="dc-quiet" title="${escapeAttr(thanks)}">`
    + `<span class="dc-cup" ${cupAttrs()}>&#9749;</span>`
    + `<span class="dc-quiet-text">${escapeHtml(thanks)}</span></p>`;
}

const reducedMotion = () => {
  try { return !!globalThis.matchMedia?.('(prefers-reduced-motion: reduce)').matches; } catch { return false; }
};

// applyDonateLook puts one host in the stored look (or the given one), without
// any motion: at mount, after the classic rail is rendered, after Go answered
// and at the end of a switch. The card's own children stay in the DOM;
// donatecup.css hides them in the folded looks, so the donate buttons are not
// focusable either.
export function applyDonateLook(host, look = donateLook()) {
  if (!host || !host.classList) return;
  wireCup(host);
  const folded = look !== 'card';
  host.classList.toggle('dc-folded', folded);
  host.classList.toggle('dc-cup-only', look === 'cup');
  const quiet = host.querySelector(':scope > .dc-quiet');
  if (folded && !quiet) host.insertAdjacentHTML('beforeend', quietHTML());
  if (!folded && quiet) quiet.remove();
}

// ---------- the taps ----------

let taps = 0;
let lastTap = -Infinity;

const now = () => (globalThis.performance?.now ? globalThis.performance.now() : Date.now());

// wireCup listens on the host once, for taps on whichever cup it shows (the
// card's or the quiet line's). The donate buttons are not the cup, so a click
// on Sponsor, PayPal or Ko-fi never counts.
function wireCup(host) {
  if (host._dcWired || !host.addEventListener) return;
  host._dcWired = true;
  host.addEventListener('click', (e) => {
    const cup = e.target?.closest?.('.dc-cup');
    if (cup && host.contains(cup)) tapCup(cup);
  });
  host.addEventListener('keydown', (e) => {
    if (e.key !== 'Enter' && e.key !== ' ' && e.key !== 'Spacebar') return;
    const cup = e.target?.closest?.('.dc-cup');
    if (!cup || !host.contains(cup)) return;
    e.preventDefault();
    if (!e.repeat) tapCup(cup);
  });
}

// tapCup counts one tap. Returns the new look on the fifth, else null.
export function tapCup(cup, doc = globalThis.document, at = now()) {
  taps = at - lastTap > TAP_GAP_MS ? 1 : taps + 1;
  lastTap = at;
  if (taps < TAPS) {
    wobble(cup, taps);
    return null;
  }
  taps = 0;
  lastTap = -Infinity;
  return switchLook(doc);
}

// resetTaps is for tests.
export function resetTaps() {
  taps = 0;
  lastTap = -Infinity;
  current = null;
}

function restartClass(el, cls) {
  if (!el?.classList) return;
  el.classList.remove('dc-wob1', 'dc-wob2', 'dc-wob3');
  void el.offsetWidth; // a new animation, not the running one
  el.classList.add(cls);
}

// wobble: a nudge on taps one and two, more on three, a lot on four.
function wobble(cup, n) {
  if (reducedMotion()) return;
  restartClass(cup, n <= 2 ? 'dc-wob1' : n === 3 ? 'dc-wob2' : 'dc-wob3');
}

// ---------- the switch ----------

function clearShow(host) {
  for (const id of host._dcTimers || []) clearTimeout(id);
  host._dcTimers = [];
  host.querySelectorAll?.(':scope > .dc-spill').forEach((n) => n.remove());
  host.classList.remove('dc-drain', 'dc-fill', 'dc-arrive', 'dc-shrink');
  host.querySelectorAll?.('.dc-cup').forEach((c) => c.classList.remove('dc-tip', 'dc-refill', 'dc-wob1', 'dc-wob2', 'dc-wob3'));
}

function later(host, ms, fn) {
  host._dcTimers = host._dcTimers || [];
  host._dcTimers.push(setTimeout(fn, ms));
}

// visibleCup is the cup a host shows in a look: the card's, or the line's.
function visibleCup(host, look) {
  if (!host.querySelector) return null;
  return look === 'card'
    ? host.querySelector(':scope > :not(.dc-quiet) .dc-cup, :scope > .dc-cup')
    : host.querySelector(':scope > .dc-quiet .dc-cup');
}

// spillHTML is a few drops, placed at the cup's lip: out of the tipped cup, or
// into the lone one from above.
function spillHTML(host, cup, kind) {
  let x = 0;
  let y = 0;
  try {
    const h = host.getBoundingClientRect();
    const c = cup.getBoundingClientRect();
    // The tipped cup pours over its right rim; the drips fall onto its middle.
    x = Math.round(c.left - h.left + (kind === 'spill' ? c.width * 0.9 : c.width / 2));
    y = Math.round(c.top - h.top + (kind === 'spill' ? c.height * 0.55 : 0));
  } catch { /* no layout: the drops start at the corner */ }
  return `<span class="dc-spill dc-spill--${kind}" aria-hidden="true" style="left:${x}px;top:${y}px">${'<i></i>'.repeat(5)}</span>`;
}

// show switches one host from one look to the next with its little scene. A
// host that is not on screen (the other layout's), or a window without motion,
// just switches. Keyboard focus follows the cup into the new look.
function show(host, from, to) {
  clearShow(host);
  const active = globalThis.document?.activeElement;
  const hadFocus = !!active && typeof active.closest === 'function' && !!active.closest('.dc-cup') && host.contains?.(active);
  const settle = () => {
    clearShow(host);
    applyDonateLook(host, to);
    if (hadFocus) visibleCup(host, to)?.focus?.();
  };
  const onScreen = host.getClientRects && host.getClientRects().length > 0;
  if (!onScreen || reducedMotion()) {
    settle();
    return;
  }
  const cup = visibleCup(host, from);
  if (from === 'card') {
    // Tip, spill, drain; then the quiet line arrives.
    cup?.classList.add('dc-tip');
    if (cup) host.insertAdjacentHTML('beforeend', spillHTML(host, cup, 'spill'));
    later(host, TIP_MS, () => host.classList.add('dc-drain'));
    later(host, TIP_MS + DRAIN_MS, () => { settle(); host.classList.add('dc-arrive'); });
    return;
  }
  if (from === 'line') {
    // The words leave; the cup stays where it is.
    host.classList.add('dc-shrink');
    later(host, SHRINK_MS, settle);
    return;
  }
  // From the lone cup: a few drops refill it, then the card fills back up.
  cup?.classList.add('dc-refill');
  if (cup) host.insertAdjacentHTML('beforeend', spillHTML(host, cup, 'drip'));
  later(host, REFILL_MS, () => {
    settle();
    host.classList.add('dc-fill');
    later(host, FILL_MS, () => host.classList.remove('dc-fill'));
  });
}

// switchLook moves on to the next look, stores it (here and on the Go side)
// and shows it on both hosts. Returns the new look.
let switches = 0;

export function switchLook(doc = globalThis.document) {
  switches += 1;
  const from = donateLook();
  const to = nextLook(from);
  saveLocal(to);
  saveGo(to);
  if (doc && doc.getElementById) {
    for (const id of HOST_IDS) {
      const host = doc.getElementById(id);
      if (host) show(host, from, to);
    }
  }
  return to;
}

// syncDonateLook asks the Go side once at start. Its look wins and is copied
// into localStorage; when it has none yet (the first start with this version)
// a look kept in localStorage is copied over to Go. Resolves to the look in
// force afterwards.
export async function syncDonateLook(doc = globalThis.document) {
  const before = switches;
  let goLook = null;
  try { goLook = normalizeLook(await GetDonateCard()); } catch { return donateLook(); }
  // Tapped through while Go was still answering: the taps are newer.
  if (switches !== before) return donateLook();
  const local = donateLook();
  if (!goLook) {
    if (local !== 'card') saveGo(local);
    return local;
  }
  if (goLook !== local) {
    saveLocal(goLook);
    if (doc && doc.getElementById) {
      for (const id of HOST_IDS) {
        const host = doc.getElementById(id);
        if (host) applyDonateLook(host, goLook);
      }
    }
  }
  return goLook;
}
