// glyphs.js: the symbols the app draws as inline SVG instead of as a character.
//
// Power (U+23FB), the medium play triangle (U+23F5) and the circled i (U+24D8)
// are in Segoe UI Symbol and in the macOS fonts, but not in what a Debian
// desktop ships (DejaVu Sans plus Noto Color Emoji): there each one was a
// tofu box, the On/Off button of the Music view first (#1948). An SVG needs no
// font. Each icon takes the text colour (currentColor) and, sized in em, the
// size of the text it stands in, so it sits where the character sat. They are
// decorative (aria-hidden): the button around them keeps its aria-label or
// its words.
//
// Pure strings, so vitest reads them without a DOM. The `glyph` class
// (style.css) aligns an icon on the text baseline.

const svg = (body, attrs = '') =>
  `<svg class="glyph" viewBox="0 0 24 24" width="1em" height="1em" aria-hidden="true" focusable="false"${attrs}>${body}</svg>`;

// One action, one drawing (discussion #2796): the player, the rows, the menus,
// the remote drawing in Settings and the texts all take the symbol of an action
// from here, never an emoji, which every
// system draws differently. They are the drawings of the phone page's Now
// playing card (internal/webui); glyphs.test.js compares the two.
const LINE = ' fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"';
const SOLID = ' fill="currentColor" stroke="currentColor" stroke-width="1.8" stroke-linejoin="round"';

// PLAY_ICON is the play triangle. data-glyph="play" is how the UI 2.0 player
// tells a Play/Pause button that offers Play (shell2/transport.js), now that
// the button's text no longer holds a play character.
export const PLAY_ICON = svg('<path d="M8 5.5v13l10.5-6.5z"/>', `${SOLID} data-glyph="play"`);
export const PAUSE_ICON = svg('<rect x="6.5" y="5" width="3.5" height="14" rx="1"/><rect x="14" y="5" width="3.5" height="14" rx="1"/>', SOLID);
export const STOP_ICON = svg('<rect x="6" y="6" width="12" height="12" rx="1.5"/>', SOLID);
export const PREV_ICON = svg('<path d="M18 5.5v13L8.5 12z" fill="currentColor"/><line x1="6" y1="5.5" x2="6" y2="18.5"/>', LINE);
export const NEXT_ICON = svg('<path d="M6 5.5v13l9.5-6.5z" fill="currentColor"/><line x1="18" y1="5.5" x2="18" y2="18.5"/>', LINE);
export const SHUFFLE_ICON = svg('<polyline points="16 4 20 4 20 8"/><line x1="4" y1="20" x2="20" y2="4"/><polyline points="20 16 20 20 16 20"/><line x1="14.5" y1="14.5" x2="20" y2="20"/><line x1="4" y1="4" x2="9" y2="9"/>', LINE);
const REPEAT = '<polyline points="17 2.5 20.5 6 17 9.5"/><path d="M3.5 11.5V10a4 4 0 0 1 4-4h13"/><polyline points="7 21.5 3.5 18 7 14.5"/><path d="M20.5 12.5V14a4 4 0 0 1-4 4h-13"/>';
export const REPEAT_ICON = svg(REPEAT, LINE);
// The 1 inside tells "repeat one" from "repeat all".
export const REPEAT_ONE_ICON = svg(`${REPEAT}<path d="M11 10.5l1.5-1v5"/>`, LINE);
const SPEAKER = '<path d="M4 9h4l5-4v14l-5-4H4z"/>';
export const VOLUME_ICON = svg(`${SPEAKER}<path d="M16.5 8.5a5 5 0 0 1 0 7"/><path d="M19.3 5.7a9 9 0 0 1 0 12.6"/>`, LINE);
export const MUTED_ICON = svg(`${SPEAKER}<line x1="16" y1="9.5" x2="21" y2="14.5"/><line x1="21" y1="9.5" x2="16" y2="14.5"/>`, LINE);
// PLUS_ICON saves to a key, REFRESH_ICON looks again (speakers, networks, the
// library).
export const PLUS_ICON = svg('<path d="M12 5v14M5 12h14"/>', LINE.replace('1.8', '2.2'));
export const REFRESH_ICON = svg('<path d="M19.5 12a7.5 7.5 0 1 1-2.2-5.3"/><path d="M19.5 4.5v4.2h-4.2"/>', LINE.replace('1.8', '2'));

// The thumb saves a song; turned over it is the remote's other thumb key.
const THUMB = '<path d="M7 10.5l4.1-7.3c1.7 0 2.8 1.3 2.5 3l-.6 3.3h5.4a2.2 2.2 0 0 1 2.2 2.6l-1.2 6.6a2.4 2.4 0 0 1-2.4 2H5a2 2 0 0 1-2-2v-6.2a2 2 0 0 1 2-2h2v10.2"/>';
export const THUMB_ICON = svg(THUMB, LINE.replace('1.8', '2'));
export const THUMB_DOWN_ICON = svg(`<g transform="rotate(180 12 12)">${THUMB}</g>`, LINE.replace('1.8', '2'));

// sized is an icon at a fixed size in px instead of the text's; at places it
// inside another drawing (the remote in Settings).
export function sized(icon, px, at) {
  return icon.replace('class="glyph" ', at ? `x="${at.x}" y="${at.y}" ` : '')
    .replace('width="1em" height="1em"', `width="${px}" height="${px}"`);
}

// POWER_ICON is the power symbol of the phone remote's power button
// (internal/webui), the same drawing at the size of the input row's
// Bluetooth icon.
export const POWER_ICON = '<svg class="glyph" viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" aria-hidden="true" focusable="false"><line x1="12" y1="2.5" x2="12" y2="12"></line><path d="M7.5 6.3a7 7 0 1 0 9 0"></path></svg>';

// INFO_ICON is the circled "i" in front of a hint and on a station row's
// details button.
export const INFO_ICON = svg('<circle cx="12" cy="12" r="9.5" fill="none" stroke="currentColor" stroke-width="1.8"/>'
  + '<circle cx="12" cy="7.6" r="1.3" fill="currentColor"/>'
  + '<path d="M12 11v6.5" stroke="currentColor" stroke-width="2.2" stroke-linecap="round"/>');

// POWER_ICON_PATHS is the power symbol as bare SVG paths, for the remote drawing
// in Settings (an <svg> of its own, where a nested icon is placed by a
// transform): a 24 x 24 box, stroked by the caller's class.
export const POWER_ICON_PATHS = '<line x1="12" y1="2.5" x2="12" y2="12"></line><path d="M7.5 6.3a7 7 0 1 0 9 0"></path>';
