// desktop-focus-tips: a control reached with the keyboard shows its tooltip,
// Escape closes it without moving the focus, and a mouse click shows none
// (discussion #1587).
//
//   E2E_PORT=4392 npx playwright test specs/desktop-focus-tips.spec.mjs

import { test, expect } from '../fixtures.mjs';
import { speakersScenario } from '../../testkit/scenario.mjs';

for (const ui2 of [false, true]) {
  test.describe(ui2 ? 'UI 2.0' : 'classic', () => {
    test.use({ ui2, scenario: speakersScenario() });

    test('Tab shows the title, Escape hides it and keeps the focus', async ({ app }) => {
      const { page } = app;
      const tip = page.locator('#focusTip');
      let title = '';
      for (let i = 0; i < 60 && !title; i++) {
        await page.keyboard.press('Tab');
        if (await tip.isVisible()) title = await page.evaluate(() => document.activeElement.getAttribute('title') || '');
      }
      expect(title).not.toBe('');
      await expect(tip).toHaveText(title.trim());
      const box = await tip.boundingBox();
      const vp = page.viewportSize();
      expect(box.x).toBeGreaterThanOrEqual(0);
      expect(box.x + box.width).toBeLessThanOrEqual(vp.width);
      if (process.env.SHOOT_DIR) await page.screenshot({ path: `${process.env.SHOOT_DIR}/focus-tip-${ui2 ? 'ui2' : 'classic'}.png` });

      await page.keyboard.press('Escape');
      await expect(tip).toBeHidden();
      expect(await page.evaluate(() => document.activeElement.getAttribute('title') || '')).toBe(title);
    });
  });
}
