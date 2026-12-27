// phone-fonts (#2796): the Listen tab holds with another font than the one it
// was drawn with, one with lower lines (Arial, CI's Linux) and one with wide
// letters (Verdana), on narrow phones and with extra large text.
// E2E_FONT=arial|wide runs all phone specs that way.
//
//   E2E_PORT=4643 npx playwright test specs/phone-fonts.spec.mjs

import { test, expect } from '../fixtures.mjs';

const KEYS = [
  { slot: 1, name: 'Evening Mix Collection', type: 'spotify', uri: 'spotify:playlist:37i9dQZF1DXaaaa' },
  { slot: 2, name: 'NPR News', type: 'radio', stream_url: 'http://example.com/2' },
  { slot: 3, name: 'Rock Classics', type: 'native', native: { source: 'IHEART' } },
  { slot: 4, name: 'Rachmaninoff Radio', type: 'native', native: { source: 'PANDORA' } },
  { slot: 5, name: 'Deutschlandfunk', type: 'radio', stream_url: 'http://example.com/5' },
  { slot: 6, name: 'Flow', type: 'native', native: { source: 'DEEZER' } },
];

for (const font of ['arial', 'wide']) for (const width of [320, 360, 390]) for (const scale of ['1', '3']) {
  test.describe(`${font} font, ${width}px, text size ${scale}`, () => {
    test.use({ viewport: { width, height: 844 }, phoneFont: font, phoneLayout: 'unset', phoneOverrides: { '/api/presets': { body: KEYS } } });
    test('sources are whole and clear of the dots, short words stay on one line', async ({ phone }) => {
      const { page } = phone;
      await page.evaluate((s) => { localStorage.setItem('a11yScale', s); window.a11yApply(); }, scale);
      await expect(page.locator('#presets .svc')).toHaveCount(6);
      const bad = await page.evaluate((short) => {
        const out = [];
        const rects = (el) => { const r = document.createRange(); r.selectNodeContents(el); return [...r.getClientRects()].filter((b) => b.width > 0); };
        const oneLine = (el, what) => { const r = rects(el); if (r.some((b) => b.top > r[0].top + 4)) out.push(`${what} breaks`); };
        for (const k of document.querySelectorAll('#presets .preset')) {
          const svc = k.querySelector('.svc'), dots = k.querySelector('.ren svg').getBoundingClientRect();
          if (svc.scrollWidth > svc.clientWidth) out.push(`${svc.textContent} is cut`);
          for (const n of k.querySelector('.num').childNodes) {
            if (rects(n).some((r) => r.right > dots.left && r.bottom > dots.top && r.top < dots.bottom)) out.push(`${k.dataset.slot} runs into the dots`);
          }
          if (short.includes(k.querySelector('.name').textContent)) oneLine(k.querySelector('.name'), k.querySelector('.name').textContent);
        }
        oneLine(document.getElementById('lblPresets'), 'the heading');
        const st = document.querySelector('header .u2-status');
        if (st && st.getClientRects().length && st.firstChild) oneLine(st.firstChild, 'the status');
        if (document.documentElement.scrollWidth > window.innerWidth) out.push('the page scrolls sideways');
        return out;
        // Verdana's "NPR News" is wider than a key of a narrow phone.
      }, font === 'wide' ? ['Flow'] : ['Flow', 'NPR News']);
      expect(bad).toEqual([]);
    });
  });
}
