// The coffee cup in the donate card (src/donatecup.js): five taps on it fold
// the card into one small line (the cup in colour and the card's words), ONE
// tap on that line after a pause brings the card back, while a sixth or
// seventh tap of the folding burst keeps it folded (Jens, 2026-12-19 and
// 2026-12-20). Clicks, Enter and Space count; the donate buttons
// never do. Each look survives a restart, a WebView that lost its storage gets
// it back from the app's own settings (GetDonateCard), and a card an older
// build folded ("1", "line") stays folded as the line. The run
// is without motion (playwright.config.mjs), so the looks switch at once; one
// test turns motion on for the tip, the spill and the refill.
//
//   E2E_PORT=4198 npx playwright test specs/desktop-donate-cup.spec.mjs --project=desktop
//   E2E_SHOTS=<dir> also saves the card, the tipping cup and both looks.

import { test, expect, OLD_READY } from '../fixtures.mjs';
import { settle, runFor } from '../helpers/clock.mjs';
import { en } from '../helpers/i18n.mjs';
import { SPEAKERS3 } from '../../testkit/demo-data.mjs';

const SHOTS = process.env.E2E_SHOTS || '';
const NET = { boxes: SPEAKERS3.boxes, playing: SPEAKERS3.playing, zones: SPEAKERS3.zones };
const KEY = 'str.testersPass';
// The tip and the drain, and the refill and the fill (donatecup.js), with room.
const FOLD_MS = 1500;
const REFILL_MS = 1400;

const stored = (page) => page.evaluate((k) => localStorage.getItem(k), KEY);
const goLook = async (mock) => (await mock.state()).donateCard;

async function tap(cup, n = 5) {
  for (let i = 0; i < n; i++) await cup.click();
}

// pause waits out the tap gap (donatecup.js TAP_GAP_MS, 1.5 s), so the next
// tap on the folded line opens it instead of counting as the same burst.
async function pause(page) {
  await runFor(page, 1_600);
}

async function press(cup, key, n = 5) {
  await cup.focus();
  for (let i = 0; i < n; i++) await cup.press(key);
}

async function reloadUi2(page) {
  await page.reload();
  await expect(page.locator('html.ui2 #ui2Shell')).toBeVisible();
}

test.describe('UI 2.0 donate card', () => {
  test.use({ ui2: true, fakeClock: true, scenario: NET });

  test('folds into the small line on five taps, stays folded on a sixth, opens again on one after a pause, and keeps each look', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 9_000);
    const card = page.locator('#ui2Support');
    const cardCup = card.locator('.ui2-support-cup');
    await expect(card.locator('[data-donate]')).toHaveCount(3);
    await expect(cardCup).toHaveAttribute('tabindex', '0');
    await expect(cardCup).toHaveAccessibleName(en('donateCup.cup'));
    if (SHOTS) await page.locator('#ui2Sidebar').screenshot({ path: `${SHOTS}/1-card-dark.png` });

    // The donate buttons never count, four taps on the cup do not switch.
    for (const b of await card.locator('[data-donate]').all()) await b.click();
    await tap(cardCup, 4);
    await expect(card.locator('.dc-quiet')).toHaveCount(0);
    for (const b of await card.locator('[data-donate]').all()) await expect(b).toBeVisible();

    // The fifth folds it straight into one small line: the cup in colour and
    // the card's words, no buttons, no frame.
    await tap(cardCup, 1);
    const lone = card.locator('.dc-quiet .dc-cup');
    await expect(lone).toBeVisible();
    await expect(lone).toHaveAccessibleName(en('donateCup.cup'));
    expect((await card.locator('.dc-quiet').innerText()).replace(/\s+/g, ' ').trim()).toBe(`\u2615 ${en('footer.donateSlogan')}`);
    expect(await lone.evaluate((el) => getComputedStyle(el).filter)).toBe('none');
    for (const b of await card.locator('[data-donate]').all()) await expect(b).toBeHidden();
    await expect(card.locator('.ui2-support-head')).toBeHidden();
    expect(await card.evaluate((el) => el.getBoundingClientRect().height)).toBeLessThan(60);
    // A sixth and a seventh click of the same burst keep it folded.
    await tap(lone, 2);
    await expect(lone).toBeVisible();
    for (const b of await card.locator('[data-donate]').all()) await expect(b).toBeHidden();
    // No frame and no ground: the sidebar shows through.
    const look = await card.evaluate((el) => { const s = getComputedStyle(el); return { bg: s.backgroundColor, border: s.borderTopWidth, shadow: s.boxShadow }; });
    expect(look).toEqual({ bg: 'rgba(0, 0, 0, 0)', border: '0px', shadow: 'none' });
    expect(await stored(page)).toBe('cup');
    await expect.poll(() => goLook(mock)).toBe('cup');
    if (SHOTS) await page.locator('#ui2Sidebar').screenshot({ path: `${SHOTS}/3-cup-dark.png` });

    // A restart keeps it, and so does a WebView that lost its storage.
    await reloadUi2(page);
    await expect(page.locator('#ui2Support .dc-quiet .dc-cup')).toBeVisible();
    await page.evaluate((k) => localStorage.removeItem(k), KEY);
    await reloadUi2(page);
    await expect(page.locator('#ui2Support .dc-quiet .dc-cup')).toBeVisible();
    await expect(page.locator('#ui2Support [data-donate]').first()).toBeHidden();
    await expect.poll(() => stored(page)).toBe('cup');

    // One Enter on the lone cup: the card is back, focus on its cup.
    await press(page.locator('#ui2Support .dc-quiet .dc-cup'), 'Enter', 1);
    await expect(page.locator('#ui2Support .dc-quiet')).toHaveCount(0);
    for (const b of await page.locator('#ui2Support [data-donate]').all()) await expect(b).toBeVisible();
    await expect(page.locator('#ui2Support .ui2-support-cup')).toBeFocused();
    expect(await stored(page)).toBe(null);
    await expect.poll(() => goLook(mock)).toBe('card');

    // Folded again, one Space after a pause opens it, and one click on the
    // words does too.
    await pause(page);
    await press(page.locator('#ui2Support .ui2-support-cup'), 'Space');
    await expect(page.locator('#ui2Support .dc-quiet .dc-cup')).toBeFocused();
    await pause(page);
    await press(page.locator('#ui2Support .dc-quiet .dc-cup'), 'Space', 1);
    await expect(page.locator('#ui2Support .dc-quiet')).toHaveCount(0);
    await pause(page);
    await tap(page.locator('#ui2Support .ui2-support-cup'));
    await pause(page);
    await tap(page.locator('#ui2Support .dc-quiet .dc-quiet-text'), 1);
    for (const b of await page.locator('#ui2Support [data-donate]').all()) await expect(b).toBeVisible();
    expect(await stored(page)).toBe(null);
    // The search is a search again: nothing in it touches the card.
    expect(await mock.count('RadioSearchDetailed')).toBe(0);
  });

  test('a pause between taps starts the count again', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    const cup = page.locator('#ui2Support .ui2-support-cup');
    await tap(cup, 4);
    await runFor(page, 2_000);
    await tap(cup, 4);
    await expect(page.locator('#ui2Support .dc-quiet')).toHaveCount(0);
    await tap(cup, 1);
    await expect(page.locator('#ui2Support .dc-quiet')).toBeVisible();
  });
});

test.describe('UI 2.0 donate card, folded by an older build', () => {
  test.use({ ui2: true, fakeClock: true, scenario: NET, preInit: `localStorage.setItem('${KEY}', 'line')` });

  test('stays folded as the lone cup and opens on one tap', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    const lone = page.locator('#ui2Support .dc-quiet .dc-cup');
    await expect(lone).toBeVisible();
    await expect(page.locator('#ui2Support [data-donate]').first()).toBeHidden();
    await tap(lone, 1);
    for (const b of await page.locator('#ui2Support [data-donate]').all()) await expect(b).toBeVisible();
  });
});

test.describe('UI 2.0 donate card, light', () => {
  test.use({ ui2: true, fakeClock: true, scenario: NET, theme: 'light' });

  test('folds into the light sidebar\'s own colours', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    if (SHOTS) await page.locator('#ui2Sidebar').screenshot({ path: `${SHOTS}/1-card-light.png` });
    await tap(page.locator('#ui2Support .ui2-support-cup'));
    const quiet = page.locator('#ui2Support .dc-quiet');
    await expect(quiet).toBeVisible();
    // The muted text colour of the sidebar, not the card's.
    const [text, muted] = await quiet.evaluate((el) => {
      const probe = document.createElement('span');
      probe.style.color = 'var(--u-muted)';
      el.parentElement.appendChild(probe);
      const m = getComputedStyle(probe).color;
      probe.remove();
      return [getComputedStyle(el).color, m];
    });
    expect(text).toBe(muted);
    // The cup keeps its colour (Jens, 2026-12-20).
    expect(await quiet.locator('.dc-cup').evaluate((el) => getComputedStyle(el).filter)).toBe('none');
    if (SHOTS) await page.locator('#ui2Sidebar').screenshot({ path: `${SHOTS}/3-cup-light.png` });
  });
});

test.describe('UI 2.0 donate card, with motion', () => {
  test.use({ ui2: true, fakeClock: true, scenario: NET, reducedMotion: 'no-preference' });

  test('the cup wobbles more, tips over and spills, and refills on one tap', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    const card = page.locator('#ui2Support');
    const cup = card.locator('.ui2-support-cup');
    await tap(cup, 2);
    await expect(cup).toHaveClass(/dc-wob1/);
    await tap(cup, 1);
    await expect(cup).toHaveClass(/dc-wob2/);
    await tap(cup, 1);
    await expect(cup).toHaveClass(/dc-wob3/);
    await tap(cup, 1);
    // The tip and the spill, over the card that is still there.
    await expect(cup).toHaveClass(/dc-tip/);
    await expect(card.locator('.dc-spill--spill i')).toHaveCount(5);
    await expect(card.locator('[data-donate]').first()).toBeVisible();
    if (SHOTS) {
      // Freeze the scene a little after the tip, with drops on their way.
      await page.evaluate(() => document.getElementById('ui2Support').getAnimations({ subtree: true }).forEach((a) => { a.pause(); a.currentTime = 820; }));
      await page.locator('#ui2Sidebar').screenshot({ path: `${SHOTS}/2-tipping-dark.png` });
      await page.evaluate(() => document.getElementById('ui2Support').getAnimations({ subtree: true }).forEach((a) => a.finish()));
    }
    await runFor(page, FOLD_MS);
    await expect(card.locator('.dc-quiet .dc-cup')).toBeVisible();
    await pause(page);
    await expect(card.locator('.dc-spill')).toHaveCount(0);

    const lone = card.locator('.dc-quiet .dc-cup');
    await tap(lone, 1);
    await expect(lone).toHaveClass(/dc-refill/);
    await expect(card.locator('.dc-spill--drip i')).toHaveCount(5);
    if (SHOTS) {
      await page.evaluate(() => document.getElementById('ui2Support').getAnimations({ subtree: true }).forEach((a) => { a.pause(); a.currentTime = 380; }));
      await page.locator('#ui2Sidebar').screenshot({ path: `${SHOTS}/4-refill-dark.png` });
      await page.evaluate(() => document.getElementById('ui2Support').getAnimations({ subtree: true }).forEach((a) => a.finish()));
    }
    await runFor(page, REFILL_MS);
    await expect(card.locator('.dc-quiet')).toHaveCount(0);
    for (const b of await card.locator('[data-donate]').all()) await expect(b).toBeVisible();
  });
});

test.describe('classic layout donate rail', () => {
  test.use({ ui2: false, fakeClock: true });

  test('takes the same taps and the same stored look', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 9_000);
    const rail = page.locator('#donateSide');
    const cup = rail.locator('.donate-icon');
    await expect(rail.locator('[data-donate]').first()).toBeVisible();
    await expect(cup).toHaveAttribute('tabindex', '0');
    await tap(cup);
    await expect(rail.locator('.dc-quiet .dc-cup')).toBeVisible();
    for (const b of await rail.locator('[data-donate]').all()) await expect(b).toBeHidden();
    expect(await stored(page)).toBe('cup');
    await expect.poll(() => goLook(mock)).toBe('cup');
    if (SHOTS) await page.screenshot({ path: `${SHOTS}/5-classic-cup.png` });
    await page.reload();
    await expect(page.locator(OLD_READY).first()).toBeVisible();
    await expect(page.locator('#donateSide .dc-quiet .dc-cup')).toBeVisible();
    await tap(page.locator('#donateSide .dc-quiet .dc-cup'), 1);
    for (const b of await page.locator('#donateSide [data-donate]').all()) await expect(b).toBeVisible();
    await expect(page.locator('#donateSide .dc-quiet')).toHaveCount(0);
    expect(await stored(page)).toBe(null);
  });
});
