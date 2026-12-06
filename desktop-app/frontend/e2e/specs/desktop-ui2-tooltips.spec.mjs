// UI 2.0 hover tips (Jens, 2026-12-06): eight spots that showed a short word
// or a number without saying more now carry a title.
//
//   sidebar          the full speaker name (cut after two lines), "Update"
//                    with both versions, "Ready for STR" explained
//   Speakers list    "Update ready" with both versions, "Fixed group" and
//                    "Offline" explained
//   player           the volume number, the key that plays, the bitrate
//   keys             the count on the "Twice" tab
//
// A title never replaces an accessible name: the rows and buttons keep theirs.
//
//   E2E_PORT=4189 npx playwright test specs/desktop-ui2-tooltips.spec.mjs --project=desktop

import { test, expect } from '../fixtures.mjs';
import { settle, runFor } from '../helpers/clock.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';
import { mergeScenario, speakersScenario } from '../../testkit/scenario.mjs';
import { en } from '../helpers/i18n.mjs';

const R = ROSTER;
const LR = R.livingRoom;
const LONG = 'Bedroom upstairs next to the big wardrobe';
const pick = (page, b) => page.locator(`#ui2SpkLists .ui2-spk-pick[data-host="${b.host}"]`);
const card = (page, b) => page.locator(`#view-speakers .spl-item[data-host="${b.host}"]`);

// shot draws an element's title the way a hover shows it, then takes the
// screenshot (native tooltips are not part of a headless screenshot).
async function shot(page, area, target, name) {
  if (!process.env.E2E_SHOTS) return;
  await page.mouse.move(0, 0);
  await target.evaluate((el) => {
    const r = el.getBoundingClientRect();
    const tip = document.createElement('div');
    tip.id = 'e2eTip';
    tip.textContent = el.getAttribute('title');
    Object.assign(tip.style, {
      position: 'fixed', left: `${Math.max(4, r.left)}px`, top: `${r.bottom + 6}px`, zIndex: 99999, maxWidth: '340px',
      whiteSpace: 'pre-line', font: '12px system-ui, sans-serif', padding: '4px 8px', color: '#111',
      background: '#ffffe1', border: '1px solid #767676', boxShadow: '2px 2px 3px rgba(0,0,0,.3)',
    });
    document.body.appendChild(tip);
    // Above the element where there is no room below it (the player bar).
    const h = tip.getBoundingClientRect().height;
    if (r.bottom + 6 + h > window.innerHeight) tip.style.top = `${r.top - 6 - h}px`;
    const w = tip.getBoundingClientRect().width;
    if (r.left + w > window.innerWidth - 4) tip.style.left = `${window.innerWidth - 4 - w}px`;
  });
  // The area and the drawn tip together, so the tip is never cut off.
  const a = await area.boundingBox();
  const b = await page.locator('#e2eTip').boundingBox();
  const vp = page.viewportSize();
  const x = Math.max(0, Math.min(a.x, b.x));
  const y = Math.max(0, Math.min(a.y, b.y));
  const right = Math.min(vp.width, Math.max(a.x + a.width, b.x + b.width + 4));
  const bottom = Math.min(vp.height, Math.max(a.y + a.height, b.y + b.height + 4));
  await page.screenshot({ path: `${process.env.E2E_SHOTS}/${name}.png`, clip: { x, y, width: right - x, height: bottom - y } });
  await page.evaluate(() => document.getElementById('e2eTip')?.remove());
}

test.describe('UI 2.0 sidebar', () => {
  test.use({
    ui2: true,
    scenario: mergeScenario(speakersScenario(), {
      boxPatches: {
        bedroom: { name: LONG, friendlyName: LONG },
        livingRoom: { wifiSignal: 'EXCELLENT_SIGNAL', wifiLink: 'wifi' },
      },
    }),
  });

  test('1. names, "Update" and "Ready for STR" say more on hover', async ({ app }) => {
    const { page } = app;
    await expect(pick(page, R.oldAgent).locator('[data-chip="update"]')).toBeVisible();
    // The full name, also where the list cuts it.
    const long = pick(page, R.bedroom).locator('.ui2-spk-text');
    await expect(long).toHaveAttribute('title', LONG);
    await expect(pick(page, R.bedroom)).toHaveAttribute('aria-label', new RegExp(`^${LONG}`));
    // An offline row keeps its own tooltip under the name.
    const off = pick(page, R.office);
    const offTitle = await off.getAttribute('title');
    expect(offTitle).toMatch(/^Offline, last seen /);
    await expect(off.locator('.ui2-spk-text')).toHaveAttribute('title', `${R.office.friendlyName}\n${offTitle}`);
    // "Update": which version runs, which one the app brings.
    const chip = pick(page, R.oldAgent).locator('[data-chip="update"]');
    await expect(chip).toHaveAttribute('title', en('ui2.pill.updateTitle', { name: 'Hallway', box: 'v1.0.10', app: 'v1.0.19' }));
    // "Ready for STR" on a Bose original.
    const ready = pick(page, R.kitchen).locator('.u-pill--accent');
    await expect(ready).toHaveText(en('speaker.needsInstallBadge'));
    await expect(ready).toHaveAttribute('title', en('speaker.stockTooltip'));
    await expect(pick(page, R.kitchen)).toHaveAttribute('aria-label', new RegExp(en('speaker.needsInstallBadge')));
    // The Wi-Fi symbol beside the name keeps its own words (#2305).
    await expect(pick(page, LR).locator('.ui2-spk-text')).toHaveAttribute('title', LR.friendlyName);
    await expect(pick(page, LR).locator('.ui2-spk-wifi'))
      .toHaveAttribute('title', `${en('wifi.strong')}\n${en('wifi.reports', { word: en('signal.excellent') })}`);
    const side = page.locator('#ui2SpkLists');
    await shot(page, side, long, 'ui2-tooltip-sidebar-name');
    await shot(page, side, chip, 'ui2-tooltip-sidebar-update');
    await shot(page, side, ready, 'ui2-tooltip-sidebar-ready');
  });

  test('2. Speakers > All speakers explains "Update ready", "Fixed group" and "Offline"', async ({ app }) => {
    const { page } = app;
    await page.locator('#ui2Tabs .ui2-nav-item[data-view="speakers"]').click();
    await page.locator('#ui2SpkAll').click();
    await expect(page.locator('#view-speakers .spl-item')).toHaveCount(9);
    const upd = card(page, R.oldAgent).locator('.spl-badges .u-pill');
    await expect(upd).toHaveText(en('ui2.speakers.list.pill.updateReady'));
    await expect(upd).toHaveAttribute('title', en('ui2.pill.updateTitle', { name: 'Hallway', box: 'v1.0.10', app: 'v1.0.19' }));
    const main = card(page, R.dining).locator('.spl-badges .u-pill');
    await expect(main).toHaveText(en('ui2.speakers.list.pill.fixedGroup'));
    await expect(main).toHaveAttribute('title', en('ui2.speakers.list.pill.fixedGroupMainTitle'));
    const member = card(page, R.hall).locator('.spl-badges .u-pill');
    await expect(member).toHaveAttribute('title', en('ui2.speakers.list.pill.fixedGroupMemberTitle', { name: R.dining.friendlyName }));
    const off = card(page, R.office).locator('.spl-badges .u-pill');
    await expect(off).toHaveText(en('ui2.pill.offline'));
    await expect(off).toHaveAttribute('title', /^Offline, last seen 10 minutes ago\./);
    const list = page.locator('#view-speakers');
    await shot(page, list, upd, 'ui2-tooltip-list-update-ready');
    await shot(page, list, member, 'ui2-tooltip-list-fixed-group');
    await shot(page, list, off, 'ui2-tooltip-list-offline');
  });
});

test.describe('UI 2.0 player and keys', () => {
  test.use({ ui2: true, fakeClock: true });

  test('3. the volume number, the key, the bitrate and the "Twice" count say what they are', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    const val = page.locator('#ui2Player #musicVolumeVal');
    const level = (await val.textContent()).trim();
    expect(level).toMatch(/^\d+$/);
    await expect(val).toHaveAttribute('title', en('controls.volumeValTitle', { n: level }));
    // It follows the number.
    await page.locator('#ui2Player #volUp').click();
    const next = String(Number(level) + 1);
    await expect(val).toHaveText(next);
    await expect(val).toHaveAttribute('title', en('controls.volumeValTitle', { n: next }));
    // The key that plays (the demo plays key 2).
    const key = page.locator('#ui2Player .now-key');
    await expect(key).toHaveText(en('preset.key', { n: 2 }));
    await expect(key).toHaveAttribute('title', en('preset.nowKeyTitle', { n: 2 }));
    const rate = page.locator('#ui2Player .now-bitrate');
    await expect(rate).toHaveCount(1);
    await expect(rate).toHaveAttribute('title', en('status.bitrateTitle'));
    // The count on "Twice": two keys hold something there.
    const count = page.locator('#presetRowTab2 .prt-count');
    await expect(count).toHaveText('2');
    await expect(count).toHaveAttribute('title', en('preset.row2.countTitle.many', { n: 2 }));
    await expect(page.locator('#presetRowTab2')).toHaveAccessibleName(/Twice/);
    await shot(page, page.locator('#ui2Player'), val, 'ui2-tooltip-volume');
    await shot(page, page.locator('#ui2Player'), key, 'ui2-tooltip-key');
    await shot(page, page.locator('.ui2-keys-head'), count, 'ui2-tooltip-twice-count');
  });

  test('4. a key of the second row says it was pressed twice', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    await page.evaluate((h) => {
      const it = window.__strMock.state.item[h] || {};
      window.__strMock.state.item[h] = { ...it, location: `http://${h}:8888/stream/7` };
    }, LR.host);
    await runFor(page, 16_000);
    const key = page.locator('#ui2Player .now-key');
    await expect(key).toHaveText(en('preset.row2.key', { n: 1 }));
    await expect(key).toHaveAttribute('title', en('preset.row2.nowKeyTitle', { n: 1 }));
  });
});
