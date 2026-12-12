// rangefill.js: keeps the filled part of every slider in step with its value.
//
// The sliders draw their own track (style.css, input[type=range]) instead of
// the engine's: the native unfilled track measured about 1.4:1 against the
// dark page in WebKit (the macOS app) and 1.6:1 in the light theme, under the
// 3:1 WCAG 1.4.11 asks of a slider track (discussion #1587). A drawn track
// cannot ask the engine where the value is, so each slider carries it as
// --fill, the share of its travel left of the thumb (0 to 1), and the track's
// gradient reads it.
//
// The value changes three ways and each one repaints:
//   - the person drags or uses the keys: an input event;
//   - code sets .value or .valueAsNumber (a volume poll, the mouse wheel,
//     sliderwheel.js): the setters are wrapped once, for range inputs only;
//   - markup arrives with value="..." (innerHTML): a MutationObserver paints
//     every new slider and follows the value, min and max attributes.

// fillOf is the share of the travel left of the thumb, 0 to 1. A slider
// without a usable range is empty.
export function fillOf(value, min, max) {
  const lo = Number.isFinite(Number(min)) && min !== '' ? Number(min) : 0;
  const hi = Number.isFinite(Number(max)) && max !== '' ? Number(max) : 100;
  const v = Number(value);
  if (!(hi > lo) || !Number.isFinite(v)) return 0;
  return Math.max(0, Math.min(1, (v - lo) / (hi - lo)));
}

const isRange = (el) => !!el && el.tagName === 'INPUT' && String(el.type).toLowerCase() === 'range';

// paintRange writes the slider's --fill. Rounded to keep the style attribute
// short; four places are far below a pixel on any slider.
export function paintRange(el) {
  if (!isRange(el)) return;
  const f = fillOf(el.value, el.min, el.max);
  el.style.setProperty('--fill', String(Math.round(f * 10000) / 10000));
}

function paintTree(node) {
  if (!node || node.nodeType !== 1) return;
  if (isRange(node)) paintRange(node);
  else if (typeof node.querySelectorAll === 'function') node.querySelectorAll('input[type="range"]').forEach(paintRange);
}

function wrapSetter(proto, prop) {
  const d = Object.getOwnPropertyDescriptor(proto, prop);
  if (!d || typeof d.set !== 'function' || d.set.__rangeFill) return;
  const set = function (v) {
    d.set.call(this, v);
    if (isRange(this)) paintRange(this);
  };
  set.__rangeFill = true;
  Object.defineProperty(proto, prop, { ...d, set });
}

// installRangeFill wires the three paths once. The arguments are for the
// tests; the app calls it with none.
export function installRangeFill({
  doc = globalThis.document,
  proto = globalThis.HTMLInputElement && globalThis.HTMLInputElement.prototype,
  Observer = globalThis.MutationObserver,
} = {}) {
  if (!doc || doc.__rangeFill) return;
  doc.__rangeFill = true;
  doc.addEventListener('input', (e) => { if (isRange(e.target)) paintRange(e.target); }, true);
  if (proto) {
    wrapSetter(proto, 'value');
    wrapSetter(proto, 'valueAsNumber');
  }
  if (Observer && doc.documentElement) {
    new Observer((muts) => {
      for (const m of muts) {
        if (m.type === 'attributes') paintRange(m.target);
        else m.addedNodes.forEach(paintTree);
      }
    }).observe(doc.documentElement, { childList: true, subtree: true, attributes: true, attributeFilter: ['value', 'min', 'max'] });
  }
  paintTree(doc.documentElement);
}
