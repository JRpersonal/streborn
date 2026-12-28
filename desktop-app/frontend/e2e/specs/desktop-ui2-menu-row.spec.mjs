// UI 2.0: the page starts under the tab row (Radio, Library, ...), at every
// window size and text size (discussion #2861: in the macOS app of v1.26.0 the
// tab row's grid track was 1px high and the page lay under the tabs).
//
// The tabs themselves are measured, not only their row: with the fault the row
// was 1px high and the tabs hung out of it, so the row's own edge looked right.
// The fault needs the WebKit of Safari 18.4 to 26.0; the WebKit of the current
// Playwright no longer has it, so shell2/shellrows.test.js guards the rule too.
//
//   E2E_WEBKIT=1 npx playwright test specs/desktop-ui2-menu-row.spec.mjs

import { test, expect } from '../fixtures.mjs';

const SIZES = [[1000, 536], [1240, 740], [1900, 1000]];

const edges = (page) => page.evaluate(() => {
  const rect = (el) => el.getBoundingClientRect();
  const tabs = [...document.querySelectorAll('#ui2Tabs .ui2-nav-item')].filter((e) => rect(e).height > 0);
  const main = rect(document.querySelector('#ui2Main'));
  const player = rect(document.querySelector('#ui2Player'));
  return {
    tabs: tabs.length,
    tabsBottom: Math.max(...tabs.map((e) => rect(e).bottom)),
    rowBottom: rect(document.querySelector('#ui2Tabs')).bottom,
    mainTop: main.top,
    mainBottom: main.bottom,
    playerTop: player.top,
  };
});

for (const [name, scale] of [['Normal', '1'], ['Extra large', '3']]) {
  test.describe(`${name} text`, () => {
    test.use({ ui2: true, scale });

    test('the page starts under the tabs and ends above the player', async ({ app }) => {
      const { page } = app;
      for (const [width, height] of SIZES) {
        await page.setViewportSize({ width, height });
        for (const view of ['box', 'library', 'recent']) {
          await page.locator(`#ui2Tabs .ui2-nav-item[data-view="${view}"]`).click();
          await expect(page.locator(`#view-${view}`)).toBeVisible();
          await expect(async () => {
            const e = await edges(page);
            const at = `${view} at ${width}x${height}: ${JSON.stringify(e)}`;
            expect(e.tabs, at).toBeGreaterThan(4);
            expect(e.mainTop, at).toBeGreaterThanOrEqual(e.tabsBottom - 0.5);
            expect(e.mainTop, at).toBeGreaterThanOrEqual(e.rowBottom - 0.5);
            expect(e.mainBottom, at).toBeLessThanOrEqual(e.playerTop + 0.5);
          }).toPass({ timeout: 5_000 });
        }
      }
    });
  });
}
