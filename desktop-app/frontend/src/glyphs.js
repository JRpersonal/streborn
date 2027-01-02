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
// from here, never an emoji, which every system draws differently. The ones the
// phone page (internal/webui) shows too are its drawings; glyphs.test.js
// compares the two.
const LINE = ' fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"';
const SOLID = ' fill="currentColor" stroke="currentColor" stroke-width="1.8" stroke-linejoin="round"';

export const PLAY_ICON = svg('<path d="M8 5.5v13l10.5-6.5z"/>', SOLID);
export const PAUSE_ICON = svg('<rect x="6.5" y="5" width="3.5" height="14" rx="1"/><rect x="14" y="5" width="3.5" height="14" rx="1"/>', SOLID);
export const STOP_ICON = svg('<rect x="6" y="6" width="12" height="12" rx="1.5"/>', SOLID);
export const PREV_ICON = svg('<path d="M18 5.5v13L8.5 12z" fill="currentColor"/><line x1="6" y1="5.5" x2="6" y2="18.5"/>', LINE);
export const NEXT_ICON = svg('<path d="M6 5.5v13l9.5-6.5z" fill="currentColor"/><line x1="18" y1="5.5" x2="18" y2="18.5"/>', LINE);
export const SHUFFLE_ICON = svg('<polyline points="16 4 20 4 20 8"/><line x1="4" y1="20" x2="20" y2="4"/><polyline points="20 16 20 20 16 20"/><line x1="14.5" y1="14.5" x2="20" y2="20"/><line x1="4" y1="4" x2="9" y2="9"/>', LINE);
export const REPEAT_ICON = svg('<polyline points="17 2.5 20.5 6 17 9.5"/><path d="M3.5 11.5V10a4 4 0 0 1 4-4h13"/><polyline points="7 21.5 3.5 18 7 14.5"/><path d="M20.5 12.5V14a4 4 0 0 1-4 4h-13"/>', LINE);
// "Repeat one" is the same loop with a bold 1 beside it, as on the phone page:
// a 1 inside the loop is a few pixels tall and does not read. The button's name
// says the mode in words, so the 1 is hidden from a screen reader.
export const REPEAT_ONE_ICON = `<span class="rep-one">${REPEAT_ICON}<span class="rep1" aria-hidden="true">1</span></span>`;
const SPEAKER = '<path d="M4 9h4l5-4v14l-5-4H4z"/>';
export const VOLUME_ICON = svg(`${SPEAKER}<path d="M16.5 8.5a5 5 0 0 1 0 7"/><path d="M19.3 5.7a9 9 0 0 1 0 12.6"/>`, LINE);
export const MUTED_ICON = svg(`${SPEAKER}<line x1="16" y1="9.5" x2="21" y2="14.5"/><line x1="21" y1="9.5" x2="16" y2="14.5"/>`, LINE);
// PLUS_ICON saves to a key, REFRESH_ICON looks again (speakers, networks, the
// library).
export const PLUS_ICON = svg('<path d="M12 5v14M5 12h14"/>', LINE.replace('1.8', '2.2'));
export const REFRESH_ICON = svg('<path d="M19.5 12a7.5 7.5 0 1 1-2.2-5.3"/><path d="M19.5 4.5v4.2h-4.2"/>', LINE.replace('1.8', '2'));

// TRASH_ICON takes an entry off a list or empties a key. A cross is not used
// for that: it closes or puts away what is on screen, or takes a speaker out of
// a group, and nothing saved is lost.
export const TRASH_ICON = svg('<path d="M4 7h16M9 7V4h6v3M6.5 7l1 13h9l1-13M10 11v5M14 11v5"/>', LINE);

// The marks of a group: the crown is its main speaker, the lock a permanent
// group. The star is a favourite and the loop is Repeat, nothing else. The
// lock marks nothing else, no password and no network. Open, it is a group for
// now that a press makes a permanent one.
export const CROWN_ICON = svg('<path d="M3.5 7.5l4.3 4.2L12 5l4.2 6.7 4.3-4.2-1.8 11H5.3z"/>', SOLID);
const LOCK_BODY = '<rect x="5.5" y="11" width="13" height="9" rx="1.5" fill="currentColor"/>';
export const LOCK_ICON = svg(`${LOCK_BODY}<path d="M8.2 11V7.6a3.8 3.8 0 0 1 7.6 0V11"/>`, LINE);
export const LOCK_OPEN_ICON = svg(`${LOCK_BODY}<path d="M8.2 11V7.6a3.8 3.8 0 0 1 7.4-1.2"/>`, LINE);

// The eye shows a typed password, crossed out it hides it again.
const EYE = '<path d="M2 12s3.6-6.5 10-6.5S22 12 22 12s-3.6 6.5-10 6.5S2 12 2 12z"/><circle cx="12" cy="12" r="3"/>';
export const EYE_ICON = svg(EYE, LINE);
export const EYE_OFF_ICON = svg(`${EYE}<line x1="4.5" y1="19.5" x2="19.5" y2="4.5"/>`, LINE);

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

// POWER_ICON_PATHS is the power symbol as bare SVG paths, for the remote drawing
// in Settings (an <svg> of its own, where a nested icon is placed by a
// transform): a 24 x 24 box, stroked by the caller's class.
export const POWER_ICON_PATHS = '<line x1="12" y1="2.5" x2="12" y2="12"></line><path d="M7.5 6.3a7 7 0 1 0 9 0"></path>';

// POWER_ICON is the power symbol of the phone remote's power button
// (internal/webui), the same drawing at the size of the input row's
// Bluetooth icon.
export const POWER_ICON = `<svg class="glyph" viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" aria-hidden="true" focusable="false">${POWER_ICON_PATHS}</svg>`;

// INFO_ICON is the circled "i" in front of a hint and on a station row's
// details button.
export const INFO_ICON = svg('<circle cx="12" cy="12" r="9.5" fill="none" stroke="currentColor" stroke-width="1.8"/>'
  + '<circle cx="12" cy="7.6" r="1.3" fill="currentColor"/>'
  + '<path d="M12 11v6.5" stroke="currentColor" stroke-width="2.2" stroke-linecap="round"/>');
