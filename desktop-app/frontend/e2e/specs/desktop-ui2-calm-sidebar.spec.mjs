// UI 2.0, two calmer spots (Jens, 2026-12-06):
//  - the sidebar's "Update" chips stand in one column under the names, short
//    names and long ones alike (they used to share the line of a short name
//    and drop under a long one, so they jumped around the list);
//  - "More controls" in the player bar is a small icon button with its words
//    as name and tooltip, not a wide text button.
//
//   E2E_PORT=4193 npx playwright test specs/desktop-ui2-calm-sidebar.spec.mjs --project=desktop

import { test, expect } from '../fixtures.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';
import { en } from '../helpers/i18n.mjs';

const box = (n, id, name, model) => ({
  name, friendlyName: name, host: `192.0.2.${n}`, port: 8888, deviceID: id, model,
  version: 'v1.0.19', build: '2026-10-23', serialNumber: '', kind: 'STR', portVerified: true,
});
const LIVING = { ...ROSTER.livingRoom, version: 'v1.0.19' };
const BOXES = [
  LIVING,
  box(61, 'A1A1A1A1A1A1', 'Bathroom', 'SoundTouch 10'),
  box(62, 'B2B2B2B2B2B2', 'Office Portable', 'SoundTouch Portable'),
  box(63, 'C3C3C3C3C3C3', 'Guest', 'SoundTouch 10'),
  box(64, 'D4D4D4D4D4D4', 'Kitchen', 'SoundTouch 10'),
  box(65, 'E5E5E5E5E5E5', 'Living room upstairs', 'SoundTouch 30'),
];

test.use({ ui2: true, scenario: { boxes: BOXES, current: LIVING, appInfo: { version: 'v1.0.20' } } });

test('every "Update" chip stands under its name, all in one column', async ({ app }) => {
  const { page } = app;
  const rows = page.locator('#ui2SpkLists .ui2-spk-row:not(.is-member) .ui2-spk-pick');
  await expect(rows.first().locator('[data-chip="update"]')).toBeVisible();
  const geo = await rows.evaluateAll((els) => els.map((el) => {
    const chip = el.querySelector('[data-chip="update"]');
    const name = el.querySelector('.ui2-spk-text');
    if (!chip || !name) return null;
    const c = chip.getBoundingClientRect();
    const n = name.getBoundingClientRect();
    return { name: name.textContent, chipX: Math.round(c.x), nameX: Math.round(n.x), below: c.top >= n.bottom - 1 };
  }).filter(Boolean));
  expect(geo.length).toBeGreaterThanOrEqual(4);
  const msg = JSON.stringify(geo);
  expect(new Set(geo.map((g) => g.chipX)).size, `the chips do not share one column: ${msg}`).toBe(1);
  for (const g of geo) {
    expect(g.below, `"Update" is beside ${g.name}, not under it: ${msg}`).toBe(true);
    expect(Math.abs(g.chipX - g.nameX), `"Update" does not start where ${g.name} starts: ${msg}`).toBeLessThanOrEqual(2);
  }
  if (process.env.E2E_SHOTS) await page.locator('#ui2SpkLists').screenshot({ path: `${process.env.E2E_SHOTS}/ui2-sidebar-update-column.png` });
});

test('"More controls" is a small icon button that keeps its words as name and tooltip', async ({ app }) => {
  const { page } = app;
  const btn = page.locator('#ui2MoreBtn');
  await expect(btn).toBeVisible();
  await expect(btn).toHaveAccessibleName(en('ui2.player.more'));
  await expect(btn).toHaveAttribute('title', en('ui2.player.more'));
  await expect(btn).toHaveText('');
  const b = await btn.boundingBox();
  expect(b.width, `the button is wide: ${JSON.stringify(b)}`).toBeLessThanOrEqual(48);
  expect(b.width).toBeGreaterThanOrEqual(40);
  await btn.click();
  await expect(page.locator('#ui2MorePop')).toBeVisible();
  if (process.env.E2E_SHOTS) {
    await page.locator('#ui2MorePop .u-pop-close').click();
    await page.locator('#ui2Player').screenshot({ path: `${process.env.E2E_SHOTS}/ui2-player-more-icon.png` });
  }
});
