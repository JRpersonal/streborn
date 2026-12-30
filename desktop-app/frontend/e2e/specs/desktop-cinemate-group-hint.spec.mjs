// The hint for a CineMate in a multiroom group (#2755, src/consolehint.js) in
// every place of the app where speakers are picked for a group, in both
// layouts, and nowhere while no CineMate is picked.
//
//   E2E_PORT=4190 npx playwright test specs/desktop-cinemate-group-hint.spec.mjs --project=desktop
//   E2E_SHOTS=<dir> also saves pictures.

import { test, expect } from '../fixtures.mjs';
import { settle } from '../helpers/clock.mjs';
import { en } from '../helpers/i18n.mjs';
import { noHorizontalOverflow } from '../helpers/layout.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';

const LR = ROSTER.livingRoom;
const TV = ROSTER.bedroom;
const OTHER = ROSTER.dining;
const HINT = en('group.consoleHint');
const as = (b, name) => ({ deviceID: b.deviceID, ip: b.host, name });
const FILM = { name: 'Film', master: as(OTHER, 'Dining room'), members: [as(TV, 'TV')], permanent: true };
const scenario = {
  bindings: {
    GetGroupKeys: { value: { templates: [FILM], bindings: {} } },
    RunSavedGroup: { value: { ok: true, outcome: 'formed-deferred' } },
  },
  boxes: ['livingRoom', 'bedroom', 'dining'],
  boxPatches: { bedroom: { model: 'Cinemate', name: 'TV', friendlyName: 'TV' } },
};

async function shot(page, name) {
  if (process.env.E2E_SHOTS) await page.screenshot({ path: `${process.env.E2E_SHOTS}/${name}.png`, fullPage: true });
}

for (const ui2 of [false, true]) {
  test.describe(ui2 ? 'UI 2.0' : 'classic', () => {
    test.use({ ui2, fakeClock: true, scenario });

    test('beside the speaker list, once the CineMate joins', async ({ app, mock }) => {
      const { page } = app;
      await settle(page, 10_000);
      const area = page.locator(ui2 ? '#ui2SpkLists' : '#groupControl');
      const add = (box) => (ui2
        ? page.locator('#ui2SpkLists .ui2-spk-row').filter({ has: page.locator(`.ui2-spk-pick[data-host="${box.host}"]`) }).locator('.ui2-spk-act')
        : page.locator(`#groupControl .group-chip[data-host="${box.host}"]`));
      await add(OTHER).click();
      await settle(page, 3_000);
      await mock.expectCalled('FormZone', { times: 1 });
      await expect(area).not.toContainText(HINT);
      await add(TV).click();
      await settle(page, 3_000);
      await mock.expectCalled('FormZone', { times: 2 });
      await expect(area.getByText(HINT)).toBeVisible();
      await shot(page, `${ui2 ? 'ui2' : 'classic'}-list`);
      // The group falls apart (the speakers report none): the hint stays.
      await settle(page, 20_000);
      await expect(area.getByText(HINT)).toBeVisible();
      // Five minutes on: fast-forward, not every timer in between.
      await page.clock.fastForward(300_000);
      await settle(page, 10_000);
      await expect(area.getByText(HINT)).toHaveCount(0);
    });

    test('in the group editor, while the CineMate is picked or leads', async ({ app }) => {
      const { page } = app;
      await settle(page, 10_000);
      if (ui2) {
        await page.locator('#ui2Tabs .ui2-nav-item[data-view="speakers"]').click();
        await page.locator('#ui2SpkSubnav .spa-sub[data-route="groups"]').click();
      } else {
        await page.locator('.tab-btn[data-view="multiroom"]').click();
      }
      const view = page.locator('#view-multiroom');
      const card = (box) => view.locator(`.zone-card[data-id="${box.deviceID}"]`);
      const toggle = (box) => (ui2 ? card(box).locator('.ui2-grp-toggle') : card(box)).click();
      const hint = view.getByText(HINT);
      await card(LR).locator('.zone-makemain').click({ timeout: 1_000 }).catch(() => { /* already the main speaker */ });
      await expect(card(LR)).toHaveClass(/\bmaster\b/);
      await toggle(OTHER);
      await expect(card(OTHER)).toHaveClass(/\bselected\b/);
      await expect(hint).toHaveCount(0);
      await toggle(TV);
      await expect(hint).toBeVisible();
      await expect(page.locator('#zoneCreate')).toBeEnabled();
      await noHorizontalOverflow(page);
      await hint.scrollIntoViewIfNeeded();
      await shot(page, `${ui2 ? 'ui2' : 'classic'}-editor`);
      await toggle(TV);
      await expect(hint).toHaveCount(0);
      await card(TV).locator('.zone-makemain').click();
      await expect(hint).toBeVisible();
      await card(LR).locator('.zone-makemain').click();
      await expect(hint).toHaveCount(0);
      // A saved group with the CineMate, started here; ungrouping ends it.
      await view.locator('.gk-row').getByRole('button', { name: 'Start: Film' }).click();
      await expect(hint).toBeVisible();
      if (!ui2) {
        await page.locator('#zoneUngroup').click();
        await expect(hint).toHaveCount(0);
      }
    });

    test('after a form that failed, until a group without the CineMate is formed', async ({ app, mock }) => {
      const { page } = app;
      await settle(page, 10_000);
      if (ui2) {
        await page.locator('#ui2Tabs .ui2-nav-item[data-view="speakers"]').click();
        await page.locator('#ui2SpkSubnav .spa-sub[data-route="groups"]').click();
      } else {
        await page.locator('.tab-btn[data-view="multiroom"]').click();
      }
      const view = page.locator('#view-multiroom');
      const card = (box) => view.locator(`.zone-card[data-id="${box.deviceID}"]`);
      const toggle = (box) => (ui2 ? card(box).locator('.ui2-grp-toggle') : card(box)).click();
      const hint = view.getByText(HINT);
      const create = async (answer) => {
        await mock.set('FormZone', answer);
        await page.locator('#zoneCreate').click();
        await settle(page, 3_000);
      };
      await card(LR).locator('.zone-makemain').click({ timeout: 1_000 }).catch(() => { /* already the main speaker */ });
      await toggle(TV);
      await create({ value: { ok: false, mode: 'native', missing: [TV.deviceID] } });
      await toggle(TV);
      await expect(card(TV)).not.toHaveClass(/\bselected\b/);
      await expect(hint).toBeVisible();
      await toggle(OTHER);
      await create({ value: { ok: true, mode: 'native', verified: 1 } });
      await expect(hint).toHaveCount(0);
    });
  });
}
