// phone-twice-label: the switch over the keys names the second row by the press
// ("Press 2×"), not as "11-66", which was read as 66 stations. In every
// language, on the narrowest and a common phone and at every text size, the
// switch is whole, inside the page, and leaves the heading on one line.

import { test, expect } from '../fixtures.mjs';
import { LOCALES } from '../helpers/i18n.mjs';

const SHOTS = process.env.SHOOT_DIR;
const PAGE_CODE = { 'pt-BR': 'pt', 'zh-Hans': 'zh' };

const faults = (page) => page.evaluate(() => {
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
    // A wide font (Verdana) at the largest text may end the word in dots.
    ...(room < word * 0.5 ? ['the heading is cut down to a stump'] : []),
    ...(box.left + room > tools.left + 1 ? ['the heading runs under the switch'] : []),
    ...(tools.left < 0 || tools.right > page.clientWidth || page.scrollWidth > page.clientWidth ? ['wider than the page'] : []),
  ];
});

for (const locale of LOCALES) {
  test.describe(locale, () => {
    test.use({ phoneRow2: true, phoneLang: PAGE_CODE[locale] || locale });

    test('the second row is named by the press and fits beside the heading', async ({ phone }) => {
      const { page } = phone;
      await expect(page.locator('#presets .preset.has-art')).toHaveCount(6);
      const seg = page.locator('#presetRowSw button[data-row="2"] .seg');
      await expect(seg).toHaveText(/2×|2回|两次|兩下|مرتين/);
      await expect(seg).not.toHaveText(/11|66/);
      for (const width of [320, 412]) {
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
