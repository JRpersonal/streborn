// keyblocktip.js: the tooltip of the "Blocked" badge on a Spotify key (#2353,
// spotifykeyblock.js).
//
// A browser's own title tooltip never shows for the keyboard, and a key tile
// clips anything that reaches past its edge. So the badge carries its words in
// data-key-tip and one shared tooltip, fixed to the window, shows them next to
// it: on hover, on keyboard focus, and on a click or tap (for a touch screen;
// Enter or Space on the focused badge toggles it). Escape, moving away or
// scrolling closes it.
//
// The tooltip is a picture of words the badge already holds for a screen
// reader (its aria-label), so it is aria-hidden: read once, not twice.
//
// Runtime only: wireKeyBlockTips touches the DOM when called, once.

const TIP_ID = 'keyBlockedTip';
const GAP = 6;
const EDGE = 8;

let wired = false;
let shownFor = null;

function tipEl() {
  let el = document.getElementById(TIP_ID);
  if (!el) {
    el = document.createElement('div');
    el.id = TIP_ID;
    el.className = 'key-blocked-tip';
    el.setAttribute('aria-hidden', 'true');
    el.hidden = true;
    document.body.appendChild(el);
  }
  return el;
}

const badgeOf = (target) => (target && typeof target.closest === 'function' ? target.closest('[data-key-tip]') : null);

// placeTip puts the tooltip under the badge (over it when there is no room
// below), its middle on the badge's, inside the window on both sides: so it
// works the same left to right and right to left.
export function placeTip(rect, tipW, tipH, winW, winH) {
  let top = rect.bottom + GAP;
  if (top + tipH > winH - EDGE && rect.top - GAP - tipH >= EDGE) top = rect.top - GAP - tipH;
  let left = rect.left + rect.width / 2 - tipW / 2;
  left = Math.max(EDGE, Math.min(left, winW - EDGE - tipW));
  return { top: Math.round(top), left: Math.round(left) };
}

export function showKeyBlockTip(badge) {
  if (!badge || !badge.isConnected) return;
  const el = tipEl();
  // A tooltip of more than one line leads with its point, in bold (#2737).
  const lines = (badge.getAttribute('data-key-tip') || '').split('\n');
  el.textContent = lines.pop();
  if (lines.length) {
    const lead = document.createElement('strong');
    lead.textContent = lines.join(' ');
    el.prepend(lead, document.createElement('br'));
  }
  el.dir = document.documentElement.dir || 'auto';
  el.hidden = false;
  const pos = placeTip(badge.getBoundingClientRect(), el.offsetWidth, el.offsetHeight, window.innerWidth, window.innerHeight);
  el.style.top = `${pos.top}px`;
  el.style.left = `${pos.left}px`;
  shownFor = badge;
}

// syncKeyBlockTip follows a redraw of the keys: the tooltip of a badge that
// was drawn again moves to the new badge of the same key, and one whose badge
// is gone closes.
export function syncKeyBlockTip() {
  if (!shownFor || shownFor.isConnected) return;
  const old = shownFor;
  const slot = old.getAttribute('data-slot');
  const scope = old.getAttribute('data-scope');
  const next = slot && scope ? document.querySelector(`[data-key-tip][data-scope="${scope}"][data-slot="${slot}"]`) : null;
  if (next) showKeyBlockTip(next); else hideKeyBlockTip();
}

export function hideKeyBlockTip() {
  const el = document.getElementById(TIP_ID);
  if (el) el.hidden = true;
  shownFor = null;
}

export function wireKeyBlockTips() {
  if (wired || typeof document === 'undefined') return;
  wired = true;
  document.addEventListener('mouseover', (e) => {
    const b = badgeOf(e.target);
    if (b && b !== shownFor) showKeyBlockTip(b);
  });
  document.addEventListener('mouseout', (e) => {
    const b = badgeOf(e.target);
    if (!b || b !== shownFor) return;
    if (b.contains(e.relatedTarget)) return;
    if (document.activeElement === b) return;
    hideKeyBlockTip();
  });
  document.addEventListener('focusin', (e) => {
    const b = badgeOf(e.target);
    if (b) showKeyBlockTip(b);
    else if (shownFor) hideKeyBlockTip();
  });
  document.addEventListener('focusout', (e) => {
    if (badgeOf(e.target) === shownFor && !badgeOf(e.relatedTarget)) hideKeyBlockTip();
  });
  document.addEventListener('click', (e) => {
    const b = badgeOf(e.target);
    if (!b) {
      if (shownFor) hideKeyBlockTip();
      return;
    }
    showKeyBlockTip(b);
  });
  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape' && shownFor) { hideKeyBlockTip(); return; }
    const b = badgeOf(e.target);
    if (b && (e.key === 'Enter' || e.key === ' ')) {
      // The badge's own keys: they open its tooltip, they never play the key.
      e.preventDefault();
      e.stopPropagation();
      if (shownFor === b) hideKeyBlockTip(); else showKeyBlockTip(b);
    }
  }, true);
  window.addEventListener('scroll', () => { if (shownFor) hideKeyBlockTip(); }, true);
  window.addEventListener('resize', () => { if (shownFor) hideKeyBlockTip(); });
}
