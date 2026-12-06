// The Deezer card's vote box (views/deezercard.js deezerSupportHTML): Deezer
// support answers owners who write in by pointing them at its ideas forum, so
// the card leads with one box that sends everybody to the same idea in the
// Deezer Community, with the steps from the button to a comment. It sits above
// the speaker's own Deezer state, in both layouts.
//
//   E2E_PORT=4185 npx playwright test specs/desktop-deezer-vote.spec.mjs
//   SHOOT_DIR=<dir> ... saves a picture of the card in each layout.

import { test, expect } from '../fixtures.mjs';
import { en } from '../helpers/i18n.mjs';

const IDEA = /^https:\/\/en\.deezercommunity\.com\/ideas\/[a-z0-9-]+-83639$/;

for (const ui2 of [false, true]) {
  const layout = ui2 ? 'UI 2.0' : 'classic';
  test.describe(`Deezer vote box, ${layout} layout`, () => {
    test.use({ ui2, scenario: { bindings: { DeezerStatus: { value: { state: 'not-connected' } } } } });

    test('leads the card with the steps and opens the one idea', async ({ app, mock }) => {
      const { page } = app;
      if (ui2) {
        await page.locator('#ui2Tabs .ui2-nav-item[data-view="spotify"]').click();
      } else {
        await page.locator('.tab-btn[data-view="spotify"]').click();
      }
      // Deezer has a tab of its own in Music services.
      await page.locator('#msTab-deezer').click();
      const card = page.locator('#deezerCard');
      await expect(card).toBeVisible();
      const box = card.locator('.deezer-vote');
      await expect(box).toBeVisible();
      await expect(box.locator('#deezerVoteTitle')).toHaveText(en('deezer.voteTitle'));
      await expect(box.locator('ol li')).toHaveCount(4);
      // The box comes before the speaker's own Deezer state.
      const order = await card.evaluate((el) => {
        const b = el.querySelector('.deezer-vote');
        const st = el.querySelector('[role="status"]');
        return !!(b && st && (b.compareDocumentPosition(st) & Node.DOCUMENT_POSITION_FOLLOWING));
      });
      expect(order).toBe(true);
      if (process.env.SHOOT_DIR) {
        await card.screenshot({ path: `${process.env.SHOOT_DIR}/deezer-vote-${ui2 ? 'ui2' : 'classic'}.png`, animations: 'disabled' });
      }
      await box.locator('#deezerSupportVote').click();
      await expect.poll(async () => (await mock.calls('runtime.BrowserOpenURL')).map((c) => c.args[0]).find((u) => IDEA.test(u)) || '').toMatch(IDEA);
    });
  });
}
