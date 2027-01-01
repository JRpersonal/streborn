// speakericon.js: a small outline of the speaker's own shape, drawn left of its
// name, so a speaker is found by how it looks as well as by what it is called.
//
// Five drawings, all our own and all plain outlines (no logo, nothing traced
// from a product photo): the SoundTouch 10 as a small rounded box, the 20 as a
// wide low box, the 30 as the same width and clearly taller, the Portable with
// its carry handle, and one plain speaker for everything else (Wave, the
// soundbars such as the SoundTouch 300, SA-5, a model not known here).
//
// Which drawing a model gets is the sticker sheet's own answer (stickerKind),
// so the two never disagree about what a model is.
//
// Every drawing shares one 24-unit height and stands on the same baseline, so
// next to each other their sizes compare: the 20 is a low box on the shelf,
// the 30 a tall one. The stroke is currentColor, so an icon follows the
// theme and the row's selected, hover and offline colours. Decorative only:
// aria-hidden, the speaker's name stays its accessible label.
//
// Pure: model strings in, markup out.

import { stickerKind } from './stickers/layout.js';

export const SPEAKER_ICON_KINDS = ['st10', 'st20', 'st30', 'portable', 'plain'];

// The drawn height in px; the width follows each drawing's own proportions.
export const SPEAKER_ICON_PX = 18;
const UNITS = 24;

// Width in viewBox units, and the outline. Bottoms sit at y = 22.5.
const SHAPES = {
  st10: {
    w: 17,
    body: '<rect x="2" y="6.5" width="13" height="16" rx="4"/>'
      + '<path d="M6 10.5h5"/>',
  },
  st20: {
    w: 30,
    body: '<rect x="1.5" y="11" width="27" height="11.5" rx="3"/>'
      + '<path d="M12 14.5h6"/>',
  },
  st30: {
    w: 34,
    body: '<rect x="1.5" y="2.5" width="31" height="20" rx="3.5"/>'
      + '<path d="M14 6.5h6"/>',
  },
  portable: {
    w: 26,
    body: '<rect x="1.5" y="9" width="23" height="13.5" rx="3"/>'
      + '<path d="M7.5 9V5.5a2.5 2.5 0 0 1 2.5-2.5h6a2.5 2.5 0 0 1 2.5 2.5V9"/>',
  },
  plain: {
    w: 18,
    body: '<rect x="2" y="3" width="14" height="19.5" rx="2"/>'
      + '<circle cx="9" cy="15.5" r="3.5"/>'
      + '<circle cx="9" cy="7.5" r="1"/>',
  },
};

// speakerIconKind is the drawing a model gets: 'st10' | 'st20' | 'st30' |
// 'portable' | 'plain'. Empty, generic ("SoundTouch") or unknown is 'plain'.
export function speakerIconKind(model) {
  return stickerKind(model);
}

// speakerIconSVG is one drawing as an inline SVG, SPEAKER_ICON_PX tall.
export function speakerIconSVG(kind, px = SPEAKER_ICON_PX) {
  const s = SHAPES[kind] || SHAPES.plain;
  const k = SHAPES[kind] ? kind : 'plain';
  const h = px;
  const w = Math.round((s.w * px / UNITS) * 100) / 100;
  return `<svg class="spk-ico" data-spk-icon="${k}" viewBox="0 0 ${s.w} ${UNITS}" width="${w}" height="${h}"`
    + ' fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"'
    + ` aria-hidden="true" focusable="false">${s.body}</svg>`;
}

// speakerIconsOf is the kinds a speaker, or a stereo pair, shows: one per
// model, two for a pair. Nothing given still shows the plain speaker.
export function speakerIconsOf(models) {
  const list = Array.isArray(models) ? models : [models];
  const kinds = list.map(speakerIconKind);
  return kinds.length ? kinds : ['plain'];
}

// speakerIconHTML is the markup left of a speaker's name: the drawing of its
// model, or both halves' drawings side by side for a stereo pair (an array of
// two models). Decorative, so hidden from screen readers.
export function speakerIconHTML(models) {
  const kinds = speakerIconsOf(models);
  // Pointing at the drawing names the model (Jens, 2026-12-06). The title is
  // for the mouse only; the drawing stays hidden from screen readers, which
  // get the model from the row or card it sits in.
  const title = speakerModelTitle(models);
  return `<span class="spk-icons${kinds.length > 1 ? ' spk-icons--pair' : ''}" aria-hidden="true"`
    + (title ? ` title="${escapeModelAttr(title)}"` : '') + '>'
    + kinds.map((k) => speakerIconSVG(k)).join('')
    + '</span>';
}

// speakerModelTitle is the drawing's tooltip: the model, "2 × SoundTouch 10"
// for a pair of the same model, both names for a mixed pair, '' when unknown.
export function speakerModelTitle(models) {
  const list = (Array.isArray(models) ? models : [models])
    .map((m) => String(m || '').trim())
    .filter(Boolean);
  if (!list.length) return '';
  if (list.length > 1 && list.every((m) => m === list[0])) return `${list.length} × ${list[0]}`;
  return list.join(' + ');
}

// escapeModelAttr makes a model name safe inside a double-quoted attribute.
function escapeModelAttr(s) {
  return String(s).replace(/&/g, '&amp;').replace(/"/g, '&quot;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
}

// SPEAKER_ICONS_MIN_PX is the narrowest the drawing's slot gets (style.css
// .spk-icons min-width), so names start in one column whatever the model;
// SPEAKER_ICONS_GAP_PX the space between a pair's two halves (its gap).
export const SPEAKER_ICONS_MIN_PX = 28;
const SPEAKER_ICONS_GAP_PX = 2;

// speakerIconsWidth is the width in px the drawing's slot takes left of a
// name: one drawing, or both halves of a stereo pair side by side, never
// below the slot's minimum. The UI 2.0 sidebar lays a row's Play/Pause over
// exactly that slot (shell2/speakers.js).
export function speakerIconsWidth(models, px = SPEAKER_ICON_PX) {
  const kinds = speakerIconsOf(models);
  const drawn = kinds.reduce((sum, k) => sum + ((SHAPES[k] || SHAPES.plain).w * px) / UNITS, 0)
    + SPEAKER_ICONS_GAP_PX * (kinds.length - 1);
  return Math.max(SPEAKER_ICONS_MIN_PX, Math.ceil(drawn));
}

// playingMarkSVG is the small "plays right now" mark: a speaker with two sound
// waves. The classic picker draws it on a playing tile (views/boxpicker.js
// .box-playing), the UI 2.0 sidebar in place of the word "Playing"
// (discussion #2296). Decorative: whoever draws it gives it its words.
export function playingMarkSVG(px = 13) {
  return `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" width="${px}" height="${px}" aria-hidden="true" focusable="false">`
    + '<polygon points="11 5 6 9 2 9 2 15 6 15 11 19 11 5"></polygon>'
    + '<path d="M15.54 8.46a5 5 0 0 1 0 7.07"></path><path d="M19.07 4.93a10 10 0 0 1 0 14.14"></path></svg>';
}
