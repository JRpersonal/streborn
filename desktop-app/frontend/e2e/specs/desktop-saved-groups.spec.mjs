// Saved groups on the Multi-room page (#2777): start with a click, switch the
// automatic start. E2E_SHOTS=<dir> adds pictures.
//
//   E2E_PORT=4198 npx playwright test specs/desktop-saved-groups.spec.mjs
import { test, expect } from '../fixtures.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';

const SHOTS = process.env.E2E_SHOTS;
const as = (b) => ({ deviceID: b.deviceID, ip: b.host, name: b.friendlyName });
const EVENING = { name: 'Evening', master: as(ROSTER.livingRoom), members: [as(ROSTER.bedroom)], permanent: false };

test.use({
  scenario: {
    bindings: {
      GetGroupKeys: { value: { templates: [EVENING], bindings: {} } },
      RunSavedGroup: { value: { ok: true, outcome: 'formed' } },
      SetSavedGroupAutostart: { value: { ok: true, templates: [{ ...EVENING, permanent: true }] } },
    },
  },
});

const calls = (page, name) => page.evaluate((n) => window.__strMock.calls.filter((c) => c.name === n).map((c) => c.args.slice(2)), name);

for (const ui2 of [true, false]) {
  test.describe(ui2 ? 'UI 2.0' : 'classic', () => {
    test.use({ ui2 });

    test('a saved group starts with a click and can start by itself', async ({ app }) => {
      const page = app.page || app;
      if (ui2) {
        await page.locator('#ui2Tabs .ui2-nav-item[data-view="speakers"]').click();
        await page.locator('#ui2SpkSubnav .spa-sub[data-route="groups"]').click();
      } else {
        await page.locator('.tab-btn[data-view="multiroom"]').click();
      }
      const row = page.locator('#view-multiroom .gk-row');
      await expect(row).toHaveCount(1);
      if (SHOTS) await row.screenshot({ path: `${SHOTS}/desktop-saved-groups-${ui2 ? 'ui2' : 'classic'}.png` });
      await row.getByRole('button', { name: 'Start: Evening' }).click();
      await expect.poll(() => calls(page, 'RunSavedGroup')).toEqual([['Evening', true]]);
      await expect(row.locator('.gk-auto')).toBeEnabled();
      await row.locator('.gk-auto').click();
      await expect.poll(() => calls(page, 'SetSavedGroupAutostart')).toEqual([['Evening', true]]);
    });
  });
}
