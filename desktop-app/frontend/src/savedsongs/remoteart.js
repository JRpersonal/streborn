// savedsongs/remoteart.js: a small drawing of a remote control with its
// thumbs up key highlighted, for the saved songs' how-to (#2686).
//
// Drawn for STR: a generic remote outline with a few round keys, no maker's
// logo and no copy of any real remote's artwork. The outline and the plain
// keys are currentColor, so the drawing follows the theme (dark, light, high
// contrast); the thumbs up key is filled with the accent colour and wears a
// ring, so it stands out without relying on colour alone. The phone page
// carries the same drawing inline (internal/webui/assets/index.html).

// THUMB_PATH is a thumbs up glyph around (0, 0), about 8 units tall. Not the
// thumb of glyphs.js: on screen this one is about 6 px tall, where that line
// drawing's stroke would be half a pixel, so it is a solid shape, on the phone page too.
const THUMB_PATH = 'M-3.6 3.6v-4.6h1.8l1.9-3.7c.5-1 2.1-.7 2.1.5v2.2h2.2c.9 0 1.6.8 1.4 1.7l-.9 3.2c-.1.5-.6.7-1.1.7z';

// remoteArtSVG answers the drawing as an SVG string. label is its accessible
// name (role="img"); size is its height in px (width follows).
export function remoteArtSVG(label, size = 80) {
  const h = Math.max(48, Math.min(120, Number(size) || 80));
  const w = Math.round(h * 0.5);
  const esc = (s) => String(s || '').replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/"/g, '&quot;');
  const key = (cx, cy) => `<circle cx="${cx}" cy="${cy}" r="3" fill="currentColor" opacity="0.55"/>`;
  return `<svg class="ss-remote-art" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 48 96" width="${w}" height="${h}" role="img" aria-label="${esc(label)}" focusable="false">`
    + `<rect x="7" y="2" width="34" height="92" rx="14" fill="currentColor" fill-opacity="0.06" stroke="currentColor" stroke-width="2"/>`
    + `<circle cx="24" cy="13" r="3.6" fill="none" stroke="currentColor" stroke-width="1.6"/>`
    + key(15, 27) + key(24, 27) + key(33, 27) + key(15, 36) + key(24, 36) + key(33, 36)
    + `<circle cx="24" cy="54" r="8" fill="none" stroke="currentColor" stroke-width="1.6" opacity="0.7"/>`
    + `<circle cx="24" cy="54" r="2.4" fill="currentColor" opacity="0.55"/>`
    // Thumbs down: a plain key.
    + `<circle cx="16" cy="76" r="5.6" fill="none" stroke="currentColor" stroke-width="1.6"/>`
    + `<path d="${THUMB_PATH}" transform="translate(16 76.4) rotate(180) scale(0.82)" fill="currentColor"/>`
    // Thumbs up: the highlighted key, filled with the accent and ringed.
    + `<circle class="ss-remote-ring" cx="32" cy="76" r="9.6" fill="none" stroke-width="2"/>`
    + `<circle class="ss-remote-key" cx="32" cy="76" r="6.6"/>`
    + `<path class="ss-remote-thumb" d="${THUMB_PATH}" transform="translate(32 75.6) scale(0.95)"/>`
    + `</svg>`;
}
