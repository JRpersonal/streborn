// A row of the Pandora list (#1587): the station's name and its buttons, no
// "Pandora" under every name in a list that is all Pandora. The layout of the
// row is covered by e2e/specs/desktop-pandora-list.spec.mjs.
import { describe, it, expect } from 'vitest';
import { srcOf } from './test/source.js';

function render(rows) {
  const res = { innerHTML: '', querySelectorAll: () => [] };
  new Function('$', 'pandoraRows', 'isFav', 'pandoraFavFromRow', 'escapeAttr', 'escapeHtml', 't', 'PLAY_ICON', 'PLUS_ICON',
    `${srcOf('renderPandoraStations')}\nrenderPandoraStations();`)(
    () => res, rows, () => false, (s) => s, String, String, (k) => k, 'play', 'plus');
  return res.innerHTML;
}

describe('a row of the Pandora list', () => {
  it('names the station and not the service', () => {
    const html = render([{ name: 'Jazz Radio', location: '111', art: '', presetable: true }]);
    expect(html).toContain('Jazz Radio');
    expect(html).not.toContain('Pandora');
    expect(html).not.toContain('result-meta');
  });

  it('carries the class its one-line layout hangs on, and all three buttons', () => {
    const html = render([{ name: 'Jazz Radio', location: '111', art: '', presetable: true }]);
    expect(html).toContain('class="result-row pandora-row"');
    for (const c of ['pandora-play', 'pandora-pick', 'pandora-fav']) expect(html).toContain(c);
  });
});
