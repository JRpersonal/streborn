// desktop-twice-label: the tab of the second row of keys names the press
// ("Press 2×"), not the range "11-66", which was read as 66 stations. In every
// language the two tabs, the count on the second one included, stay whole and
// on one line in the narrowest window at the largest text size.

import { test, expect } from '../fixtures.mjs';
import { LOCALES, bundle } from '../helpers/i18n.mjs';

const SHOTS = process.env.SHOOT_DIR;

const faults = (page) => page.evaluate(() => {
  const tabs = [...document.querySelectorAll('#presetRowTabs [role="tab"]')];
  const box = document.getElementById('view-box').getBoundingClientRect();
  const r = tabs.map((t) => t.getBoundingClientRect());
  const lines = (el) => {
    const range = document.createRange();
    range.selectNodeContents(el);
    // Right to left text with a digit has a box of its own per direction.
    return new Set([...range.getClientRects()].map((x) => Math.round(x.bottom))).size;
  };
  return [
    ...tabs.filter((t) => lines(t.querySelector('.prt-label')) > 1).map((t) => `breaks: ${t.textContent}`),
    ...tabs.flatMap((t, i) => [...t.querySelectorAll('.prt-label, .prt-count')].map((c) => c.getBoundingClientRect())
      .filter((c) => c.left < r[i].left || c.right > r[i].right)).map(() => 'runs out of its tab'),
    ...(Math.abs(r[0].top - r[1].top) > 1 ? ['two lines of tabs'] : []),
    ...(r.some((x) => x.left < box.left || x.right > box.right) ? ['out of the page'] : []),
  ];
});

for (const ui2 of [true, false]) {
  for (const appLocale of LOCALES) {
    test.describe(`${ui2 ? 'UI 2.0' : 'classic'}, ${appLocale}`, () => {
      test.use({ ui2, appLocale, scale: '3', viewport: { width: 1000, height: 536 } });

      test('the tab names the press and fits', async ({ app }) => {
        const { page } = app;
        const tab = page.locator('#presetRowTab2');
        await expect(tab.locator('.prt-label')).toHaveText(bundle(appLocale)['preset.row2.tabTwice']);
        await expect(tab.locator('.prt-count')).toHaveText('2');
        await expect.poll(() => faults(page)).toEqual([]);
        if (SHOTS) await page.screenshot({ path: `${SHOTS}/desktop-${ui2 ? 'ui2' : 'classic'}-${appLocale}-1000-3.png` });
      });
    });
  }
}
