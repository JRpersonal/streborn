// The hidden toggle for a tester (src/testerspass.js): one phrase sent from
// the Radio search swaps the donate card for a slim thank-you ribbon after a
// short stamp, the same phrase brings the card back, and the state survives a
// restart. Anything else searches as always. The phrase is kept out of plain
// text on purpose, as in the unit tests.
//
//   E2E_PORT=4198 npx playwright test specs/desktop-testers-pass.spec.mjs --project=desktop
//   E2E_SHOTS=<dir> also saves the card, the stamp and the ribbon.

import { test, expect } from '../fixtures.mjs';
import { settle, runFor } from '../helpers/clock.mjs';
import { en } from '../helpers/i18n.mjs';
import { SPEAKERS3, STATIONS } from '../../testkit/demo-data.mjs';

const SHOTS = process.env.E2E_SHOTS || '';
const PHRASE = Buffer.from('dGVzdCBwYXNzZWQ=', 'base64').toString('utf8');
const NET = { boxes: SPEAKERS3.boxes, playing: SPEAKERS3.playing, zones: SPEAKERS3.zones };
// The stamp's hold plus the fold (testerspass.js HOLD_MS + FOLD_MS), with room.
const SHOW_MS = 1800;

// stillAt waits until the CSS animations in the card have run out (the stamp
// landed, the ribbon faded in), for a screenshot of the settled moment.
async function stillAt(page) {
  await expect.poll(() => page.locator('#ui2Support, #donateSide').first().evaluate((el) => el.getAnimations({ subtree: true })
    .every((a) => a.playState === 'finished' || a.effect?.getComputedTiming().progress === null))).toBe(true);
}

async function send(page, text) {
  const q = page.locator('#searchQ');
  await q.fill(text);
  await q.press('Enter');
}

test.describe('UI 2.0 donate card', () => {
  test.use({ ui2: true, fakeClock: true, scenario: NET });

  test('folds into the ribbon after the stamp, stays so after a restart, and comes back', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 9_000);
    const card = page.locator('#ui2Support');
    await expect(card.locator('[data-donate]')).toHaveCount(3);
    await expect(card.locator('.tp-ribbon')).toHaveCount(0);
    if (SHOTS) await card.screenshot({ path: `${SHOTS}/1-card.png` });
    await mock.resetCalls();

    await send(page, `  ${PHRASE.toUpperCase()}  `);
    // The stamp first, over the card that is still there.
    const stamp = card.locator('.tp-stamp--pass');
    await expect(stamp).toBeVisible();
    await expect(stamp).toContainText(en('testersPass.stamp'));
    await expect(card.locator('[data-donate]').first()).toBeVisible();
    await expect(page.locator('#searchQ')).toHaveValue('');
    if (SHOTS) {
      await stillAt(page);
      await page.locator('#ui2Sidebar').screenshot({ path: `${SHOTS}/2-stamp.png` });
    }

    await runFor(page, SHOW_MS);
    const ribbon = card.locator('.tp-ribbon');
    await expect(ribbon).toBeVisible();
    await expect(ribbon).toContainText(en('testersPass.ribbon'));
    await expect(card.locator('.tp-stamp')).toHaveCount(0);
    for (const b of await card.locator('[data-donate]').all()) await expect(b).toBeHidden();
    await expect(card.locator('.ui2-support-head')).toBeHidden();
    // One slim line, not the card.
    const h = await card.evaluate((el) => el.getBoundingClientRect().height);
    expect(h).toBeLessThan(44);
    expect(await page.evaluate(() => localStorage.getItem('str.testersPass'))).toBe('1');
    // Not a search: the directory was not asked.
    expect(await mock.count('RadioSearchDetailed')).toBe(0);
    expect(await mock.count('RadioSearch')).toBe(0);
    if (SHOTS) {
      await stillAt(page);
      await page.locator('#ui2Sidebar').screenshot({ path: `${SHOTS}/3-ribbon.png` });
      await page.screenshot({ path: `${SHOTS}/3-ribbon-window.png` });
    }

    await page.reload();
    await expect(page.locator('html.ui2 #ui2Shell')).toBeVisible();
    await expect(page.locator('#ui2Support .tp-ribbon')).toBeVisible();
    await expect(page.locator('#ui2Support [data-donate]').first()).toBeHidden();

    await send(page, PHRASE);
    const back = page.locator('#ui2Support .tp-stamp--back');
    await expect(back).toBeVisible();
    await expect(back).toContainText(en('testersPass.back'));
    await expect(page.locator('#ui2Support .tp-ribbon')).toHaveCount(0);
    for (const b of await page.locator('#ui2Support [data-donate]').all()) await expect(b).toBeVisible();
    if (SHOTS) {
      await stillAt(page);
      await page.locator('#ui2Sidebar').screenshot({ path: `${SHOTS}/4-back.png` });
    }
    expect(await page.evaluate(() => localStorage.getItem('str.testersPass'))).toBe(null);
  });

  test('anything else is a search, and the card stays', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 9_000);
    await mock.resetCalls();
    const [a, b] = PHRASE.split(' ');
    await send(page, `${a}${b}`);
    await expect.poll(() => mock.count('RadioSearchDetailed')).toBe(1);
    await send(page, 'rock');
    await expect(page.locator('#searchResults .ui2-st').first()).toBeVisible();
    expect(await page.locator('#searchResults .ui2-st').count()).toBe(STATIONS.length);
    await runFor(page, SHOW_MS);
    await expect(page.locator('#ui2Support .tp-ribbon, #ui2Support .tp-stamp')).toHaveCount(0);
    await expect(page.locator('#ui2Support [data-donate]')).toHaveCount(3);
    for (const btn of await page.locator('#ui2Support [data-donate]').all()) await expect(btn).toBeVisible();
    expect(await page.evaluate(() => localStorage.getItem('str.testersPass'))).toBe(null);
  });
});

test.describe('classic layout donate rail', () => {
  test.use({ ui2: false, fakeClock: true });

  test('takes the same toggle and the same stored state', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    const rail = page.locator('#donateSide');
    await expect(rail.locator('[data-donate]').first()).toBeVisible();
    await send(page, PHRASE);
    await runFor(page, SHOW_MS);
    await expect(rail.locator('.tp-ribbon')).toBeVisible();
    for (const b of await rail.locator('[data-donate]').all()) await expect(b).toBeHidden();
    expect(await page.evaluate(() => localStorage.getItem('str.testersPass'))).toBe('1');
    if (SHOTS) await page.screenshot({ path: `${SHOTS}/5-classic-ribbon.png` });
    await send(page, PHRASE);
    for (const b of await rail.locator('[data-donate]').all()) await expect(b).toBeVisible();
    await expect(rail.locator('.tp-ribbon')).toHaveCount(0);
  });
});
