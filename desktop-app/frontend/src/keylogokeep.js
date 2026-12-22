// keylogokeep.js: a key tile keeps its picture element across redraws.
//
// renderPresets rebuilds every tile from markup (the grid starts with
// innerHTML = ''), and a station tile's <img> starts on the letter tile and
// only turns into the real picture once ResolveStationLogo has answered
// (main.js hydrateLogo). So every redraw used to show the letter for a moment
// before the picture came back: harmless once in a while, a flicker as soon as
// something redraws the keys often. A playing Deezer key did that without end
// (user mail 2026-12-22, see shouldAdoptPresetArt in utils.js).
//
// The keeper remembers, per key, the markup its picture was drawn from and the
// element that markup became. When the next draw produces the same markup for
// the same key, the old element (already showing the resolved picture) goes
// back into the new tile in place of the fresh one. Different markup means a
// different picture: the fresh element stays and is remembered instead.

// keyLogoKeeper returns { place(slot, markup, img) }. place puts the element the
// tile should show into the tile (img must already be in it) and returns it.
// DOM-light on purpose: it needs nothing but replaceWith on the fresh element,
// so the vitest environment, which has no DOM, can drive it with plain objects.
export function keyLogoKeeper() {
  const shown = new Map(); // slot -> { markup, img } of the last draw of that key
  return {
    place(slot, markup, img) {
      if (!img) return img;
      const last = shown.get(slot);
      if (last && last.markup === markup && last.img && last.img !== img) {
        img.replaceWith(last.img);
        return last.img;
      }
      shown.set(slot, { markup, img });
      return img;
    },
  };
}
