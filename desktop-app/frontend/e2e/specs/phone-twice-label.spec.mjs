// phone-twice-label: the switch over the keys names the second row by the press
// ("Press 2×"), not as "11-66", which was read as 66 stations. In every
// language, on the narrowest and the common phones and at every text size, the
// switch is whole, inside the page, and leaves the heading its whole word.

import { test, expect } from '../fixtures.mjs';
import { LOCALES } from '../helpers/i18n.mjs';

const SHOTS = process.env.SHOOT_DIR;
const PAGE_CODE = { 'pt-BR': 'pt', 'zh-Hans': 'zh' };

// A very wide font (Verdana) may end the heading in dots, no other may.
const SHARE = process.env.E2E_FONT === 'wide' ? 0.5 : 1;

const faults = (page) => page.evaluate((share) => {
  const head = document.getElementById('lblPresets');
  const range = document.createRange();
  range.selectNodeContents(head);
  // The whole word, without the dots a cut one ends in.
  head.style.overflow = 'visible';
  const word = range.getBoundingClientRect().width;
  const lines = range.getClientRects().length;
  head.style.overflow = '';
  const css = getComputedStyle(head);
  const zoom = head.getBoundingClientRect().width / head.offsetWidth;
  const room = (head.clientWidth - parseFloat(css.paddingLeft) - parseFloat(css.paddingRight)) * zoom;
  const box = head.getBoundingClientRect();
  const tools = document.getElementById('presetTools').getBoundingClientRect();
  const page = document.documentElement;
  return [
    ...[...document.querySelectorAll('#presetRowSw .seg')].filter((s) => s.scrollWidth > s.clientWidth + 1).map((s) => `cut: ${s.textContent}`),
    ...(lines > 1 ? ['the heading breaks'] : []),
    ...(room + 1 < word * share ? [`the heading shows ${Math.round(100 * room / word)} %`] : []),
    ...((page.dir === 'rtl' ? box.right - room < tools.right - 1 : box.left + room > tools.left + 1) ? ['the heading runs under the switch'] : []),
    ...(tools.left < 0 || tools.right > page.clientWidth || page.scrollWidth > page.clientWidth ? ['wider than the page'] : []),
  ];
}, SHARE);

for (const locale of LOCALES) {
  test.describe(locale, () => {
    test.use({ phoneRow2: true, phoneLang: PAGE_CODE[locale] || locale });

    test('the second row is named by the press and fits beside the heading', async ({ phone }) => {
      const { page } = phone;
      await expect(page.locator('#presets .preset.has-art')).toHaveCount(6);
      const seg = page.locator('#presetRowSw button[data-row="2"] .seg');
      await expect(seg).toHaveText(/2×|2回|两次|兩下|مرتين/);
      await expect(seg).not.toHaveText(/11|66/);
      // A screen reader hears the press first, then the same in full words.
      await expect(page.locator('#presetRowSw button[data-row="2"]')).toHaveAccessibleName(/^(?!.*(11|66)).*(2×|2回|两次|兩下|مرتين).* \S+/);
      for (const width of [320, 360, 375, 390, 412]) {
        await page.setViewportSize({ width, height: 844 });
        for (const scale of [1, 2, 3]) {
          await page.evaluate((s) => { localStorage.setItem('a11yScale', String(s)); window.a11yApply(); }, scale);
          await expect.poll(() => faults(page), `${width}px, text size ${scale}`).toEqual([]);
          if (SHOTS) await page.screenshot({ path: `${SHOTS}/phone-${locale}-${width}-${scale}.png`, fullPage: true });
        }
      }
    });
  });
}
