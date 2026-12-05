// The speaker's shape (src/speakericon.js) in all three
// places that list speakers: the classic picker, the UI 2.0 sidebar and the
// multi-room cards (classic tab and UI 2.0 Speakers > Groups). A mixed fleet:
// one speaker of each drawing and a stereo pair of two SoundTouch 10s, which
// shows both halves side by side where it is one row or one card.
//
//   E2E_PORT=4184 npx playwright test specs/desktop-speaker-icons.spec.mjs

import { test, expect } from '../fixtures.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';

const box = (n, id, name, model) => ({
  name, friendlyName: name, host: `192.0.2.${n}`, port: 8888, deviceID: id, model,
  version: 'v1.0.19', build: '2026-10-23', serialNumber: '', kind: 'STR', portVerified: true,
});
const LIVING = { ...ROSTER.livingRoom, model: 'SoundTouch 30' };
const KITCHEN = box(61, 'A1A1A1A1A1A1', 'Kitchen', 'SoundTouch 10');
const OFFICE = box(62, 'B2B2B2B2B2B2', 'Office', 'SoundTouch 20');
const BATH = box(63, 'C3C3C3C3C3C3', 'Bathroom', 'SoundTouch Portable');
const GARDEN = box(64, 'D4D4D4D4D4D4', 'Garden', 'Wave SoundTouch');
const BED_L = box(65, 'E5E5E5E5E5E5', 'Bedroom left', 'SoundTouch 10');
const BED_R = box(66, 'F6F6F6F6F6F6', 'Bedroom right', 'SoundTouch 10');
const PAIR = {
  stereo: {
    id: 'pair-bedroom', masterDeviceID: BED_L.deviceID, name: 'Bedroom',
    members: [
      { deviceID: BED_L.deviceID, ip: BED_L.host, role: 'LEFT' },
      { deviceID: BED_R.deviceID, ip: BED_R.host, role: 'RIGHT' },
    ],
  },
};
const SCENARIO = {
  boxes: [LIVING, KITCHEN, OFFICE, BATH, GARDEN, BED_L, BED_R],
  current: LIVING,
  playing: { [LIVING.host]: 'PLAY_STATE' },
  zones: { [BED_L.host]: PAIR, [BED_R.host]: PAIR },
};
// The drawing each single speaker gets.
const SINGLES = [[LIVING, 'st30'], [KITCHEN, 'st10'], [OFFICE, 'st20'], [BATH, 'portable'], [GARDEN, 'plain']];

const kindsOf = (loc) => loc.locator('.spk-icons [data-spk-icon]').evaluateAll((els) => els.map((e) => e.getAttribute('data-spk-icon')));

// Every drawing is decorative: the wrapper is hidden from screen readers and
// carries no text, so the name stays the label.
async function expectDecorative(page, scope) {
  const icons = page.locator(`${scope} .spk-icons`);
  expect(await icons.count()).toBeGreaterThan(0);
  const bad = await icons.evaluateAll((els) => els.filter((e) => e.getAttribute('aria-hidden') !== 'true' || e.textContent.trim() !== '').length);
  expect(bad).toBe(0);
}

test.describe('classic layout', () => {
  test.use({ ui2: false, scenario: SCENARIO });

  test('the speaker picker draws each speaker shape in the bottom-right corner of its tile', async ({ app }) => {
    const { page } = app;
    for (const [b, kind] of SINGLES) {
      const tile = page.locator(`#boxSelect .box-btn[data-host="${b.host}"]`);
      await expect(tile.locator('.spk-icons')).toHaveCount(1);
      expect(await kindsOf(tile)).toEqual([kind]);
      // In the tile's free bottom-right corner, not in front of the name.
      const t = await tile.boundingBox();
      const i = await tile.locator('.spk-icons').boundingBox();
      const msg = JSON.stringify({ t, i });
      expect(t.x + t.width - (i.x + i.width), `the shape is not at the right edge: ${msg}`).toBeLessThanOrEqual(12);
      expect(t.y + t.height - (i.y + i.height), `the shape is not at the bottom: ${msg}`).toBeLessThanOrEqual(10);
      const name = await tile.evaluate((el) => el.getBoundingClientRect().x);
      expect(i.x, `the shape still stands in front of the name: ${msg}`).toBeGreaterThan(name + t.width / 2);
    }
    // The pair's halves are two tiles in the pair's frame, one drawing each.
    for (const half of [BED_L, BED_R]) {
      expect(await kindsOf(page.locator(`#boxSelect .box-btn[data-host="${half.host}"]`))).toEqual(['st10']);
    }
    await expectDecorative(page, '#boxSelect');
    if (process.env.E2E_SHOTS) await page.locator('#boxSelect').screenshot({ path: `${process.env.E2E_SHOTS}/classic-speaker-icons-tiles.png` });
  });

  test('the multi-room cards draw the shape bottom right, the pair\'s card both halves', async ({ app }) => {
    const { page } = app;
    await page.locator('.tab-btn[data-view="multiroom"]').click();
    await expect(page.locator('#view-multiroom .zone-card').first()).toBeVisible();
    for (const [b, kind] of SINGLES) {
      expect(await kindsOf(page.locator(`#view-multiroom .zone-card[data-id="${b.deviceID}"] .zone-card-name`))).toEqual([kind]);
    }
    const pairCard = page.locator('#view-multiroom .zone-card.pair');
    await expect(pairCard).toHaveCount(1);
    expect(await kindsOf(pairCard.locator('.zone-card-name'))).toEqual(['st10', 'st10']);
    await expectDecorative(page, '#view-multiroom .zone-cards');
    if (process.env.E2E_SHOTS) await page.locator('#view-multiroom .zone-cards').screenshot({ path: `${process.env.E2E_SHOTS}/classic-speaker-icons-groups.png` });
  });
});

// Every speaker one version behind the app, so each tile carries "Update".
// The chip sits right of the shape on the tile's last line and never under it
// (Jens, 2026-12-05: the shape laid over the line overlapped the chip).
test.describe('classic layout, speakers behind the app', () => {
  test.use({ ui2: false, scenario: { ...SCENARIO, appInfo: { version: 'v1.0.20' } } });

  test('"Update" stands right of the shape, the two never overlap', async ({ app }) => {
    const { page } = app;
    for (const [b] of SINGLES) {
      const tile = page.locator(`#boxSelect .box-btn[data-host="${b.host}"]`);
      const chip = tile.locator('.box-update-chip');
      await expect(chip).toBeVisible();
      const t = await tile.boundingBox();
      const i = await tile.locator('.spk-icons').boundingBox();
      const c = await chip.boundingBox();
      const msg = JSON.stringify({ t, i, c });
      expect(c.x, `"Update" is not right of the shape: ${msg}`).toBeGreaterThanOrEqual(i.x + i.width);
      expect(c.x + c.width, `"Update" leaves the tile: ${msg}`).toBeLessThanOrEqual(t.x + t.width);
      const gear = await tile.locator('.box-edit').boundingBox();
      const apart = (a, z) => a.x + a.width <= z.x || z.x + z.width <= a.x || a.y + a.height <= z.y || z.y + z.height <= a.y;
      expect(apart(gear, c), `"Update" runs into the gear: ${JSON.stringify({ gear, c })}`).toBe(true);
      expect(apart(gear, i), `the shape runs into the gear: ${JSON.stringify({ gear, i })}`).toBe(true);
    }
    if (process.env.E2E_SHOTS) await page.locator('#boxSelect').screenshot({ path: `${process.env.E2E_SHOTS}/classic-speaker-icons-update.png` });
  });
});

test.describe('UI 2.0', () => {
  test.use({ ui2: true, scenario: SCENARIO });

  test('the sidebar draws the shape inside each name, the pair row both halves', async ({ app }) => {
    const { page } = app;
    const row = (b) => page.locator(`#ui2SpkLists .ui2-spk-pick[data-host="${b.host}"]`);
    for (const [b, kind] of SINGLES) {
      await expect(row(b).locator('.ui2-spk-name .spk-icons')).toHaveCount(1);
      expect(await kindsOf(row(b))).toEqual([kind]);
    }
    const pairRow = page.locator('#ui2SpkLists .ui2-spk-row.is-pair .ui2-spk-pick');
    await expect(pairRow).toHaveCount(1);
    expect(await kindsOf(pairRow)).toEqual(['st10', 'st10']);
    // The name is still the row's text and its label.
    await expect(row(KITCHEN).locator('.ui2-spk-name')).toHaveText('Kitchen');
    await expect(row(KITCHEN)).toHaveAccessibleName(/^Kitchen/);
    await expectDecorative(page, '#ui2SpkLists');
  });

  test('the names start in one column and stay on one line', async ({ app }) => {
    const { page } = app;
    await page.setViewportSize({ width: 1110, height: 800 });
    await expect(page.locator('#ui2SpkLists .ui2-spk-row.is-pair')).toHaveCount(1);
    // The list below the pinned speaker you control (that one sits in a
    // panel of its own, inset by the panel).
    const geo = await page.locator('#ui2SpkLists .ui2-spk-row:not(.is-member) .ui2-spk-name').evaluateAll((els) => els.map((e) => {
      const ico = e.querySelector('.spk-icons');
      const r = e.getBoundingClientRect();
      // Where the name's text begins: just past the drawing's slot.
      const after = ico ? ico.getBoundingClientRect().right : r.left;
      return { textStart: Math.round(after), height: r.height, font: parseFloat(getComputedStyle(e).fontSize) };
    }));
    expect(geo.length).toBe(5);
    const starts = new Set(geo.map((g) => g.textStart));
    expect(starts.size).toBe(1);
    for (const g of geo) expect(g.height).toBeLessThan(g.font * 2);
  });

  test('Speakers > Groups draws the shape on every card', async ({ app }) => {
    const { page } = app;
    await page.locator('#ui2Tabs .ui2-nav-item[data-view="speakers"]').click();
    await page.locator('#ui2SpkSubnav .spa-sub[data-route="groups"]').click();
    await expect(page.locator('#view-multiroom .zone-card').first()).toBeAttached();
    for (const [b, kind] of SINGLES) {
      expect(await kindsOf(page.locator(`#view-multiroom .zone-card[data-id="${b.deviceID}"] .zone-card-name`))).toEqual([kind]);
    }
    expect(await kindsOf(page.locator('#view-multiroom .zone-card.pair .zone-card-name'))).toEqual(['st10', 'st10']);
  });
});
