// The crown of a group's main speaker on the phone page (discussion #2796):
// larger than the name beside it, in the accent, and a tap says what it means.
//
//   E2E_PORT=4462 npx playwright test specs/phone-group-marks.spec.mjs
//   E2E_SHOTS=<dir> adds pictures of the whole page.

import { test, expect } from '../fixtures.mjs';

const SHOTS = process.env.E2E_SHOTS;
const WORD = { en: 'Main speaker', ar: 'مكبر الصوت الرئيسي', fi: 'Pääkaiutin' };

for (const scheme of ['dark', 'light']) {
  for (const lang of Object.keys(WORD)) {
    test.describe(`${scheme} ${lang}`, () => {
      test.use({ colorScheme: scheme, phoneLang: lang, phoneGrouped: true });

      test('the crown is named, in the accent, and a tap shows its words', async ({ phone }) => {
        const { page, handler } = phone;
        handler.options.permanent = true;
        expect(await page.evaluate(() => document.documentElement.classList.contains('a11y-light'))).toBe(scheme === 'light');
        await page.locator('#tabSpeakers').click();
        const crown = page.locator('#members').getByRole('img', { name: WORD[lang] });
        await expect(crown).toHaveCount(1);
        const c = await crown.evaluate((el) => ({
          w: el.querySelector('svg').getBoundingClientRect().width,
          font: parseFloat(getComputedStyle(el).fontSize),
          color: getComputedStyle(el).color,
          accent: (() => { const i = document.createElement('i'); i.style.color = 'var(--accent)'; document.body.appendChild(i); const v = getComputedStyle(i).color; i.remove(); return v; })(),
        }));
        expect(c.w).toBeGreaterThanOrEqual(c.font + 2);
        expect(c.color).toBe(c.accent);
        for (const [name, width, height] of [['narrow', 320, 640], ['medium', 390, 844], ['wide', 1000, 900]]) {
          await page.setViewportSize({ width, height });
          expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
          if (!SHOTS) continue;
          await page.locator('#groupCard').scrollIntoViewIfNeeded();
          await page.screenshot({ path: `${SHOTS}/phone-${scheme}-${lang}-${name}.png` });
        }
        await page.setViewportSize({ width: 390, height: 844 });
        await crown.tap();
        await expect(page.locator('#focusTip')).toHaveText(WORD[lang]);
        if (SHOTS) await page.screenshot({ path: `${SHOTS}/phone-tap-${scheme}-${lang}.png` });
        await page.locator('#lblGroup').tap();
        await expect(page.locator('#focusTip')).toBeHidden();
      });
    });
  }
}
