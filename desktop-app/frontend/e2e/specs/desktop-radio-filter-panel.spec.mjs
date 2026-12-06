// The radio search keeps only its field; the filters open from a button next
// to it (discussion #1587). On a 13" or 14" laptop (1280 x 800 points, the
// dock at the bottom, the app's window 1240 x 720) or at a larger text size,
// the filters and the genre chips shown inline pushed the end of the Radio
// page under the player bar. Now:
//  - a funnel button right of the field opens one panel under the search row
//    with country, language, sort, bitrate, the two checkboxes and the genres;
//  - the button says how many filters are set, in a badge and in its name
//    ("Search filters, 2 active"), and "Reset filters" in the panel puts them
//    back;
//  - it is a disclosure for the keyboard: aria-expanded and aria-controls, the
//    keyboard goes to the first filter, Escape closes and gives it back;
//  - the same selects and chips with the same handlers, so a filter changes
//    the list exactly as before;
//  - the Radio page at 1240 x 720 ends higher, so it scrolls less.
//
//   E2E_PORT=4185 npx playwright test specs/desktop-radio-filter-panel.spec.mjs --project=desktop
//   E2E_SHOTS=../../docs/screenshots ... for the screenshots in the PR

import AxeBuilder from '@axe-core/playwright';
import { test, expect } from '../fixtures.mjs';
import { KILL_ANIM, WCAG_TAGS } from '../helpers/a11y.mjs';
import { en } from '../helpers/i18n.mjs';
import { openTopList } from '../helpers/ui2radio.mjs';
import { STATIONS } from '../../testkit/demo-data.mjs';

const btn = (page) => page.locator('#searchFilterBtn');
const panel = (page) => page.locator('#searchFilterPanel');
const reset = (page) => page.locator('#searchFilterReset');
const badge = (page) => page.locator('#searchFilterCount');
const rows = (page) => page.locator('#searchResults .ui2-st');
const LABEL = en('search.filters');
const active = (n) => en('search.filtersActive', { n });

// startClean resets what the app may have set on its own (the language of the
// app's locale), so the counts below start at zero.
async function startClean(page) {
  await expect(btn(page)).toBeVisible();
  if ((await btn(page).getAttribute('aria-label')) !== LABEL) {
    await btn(page).click();
    await reset(page).click();
    await btn(page).click();
  }
  await expect(btn(page)).toHaveAccessibleName(LABEL);
  await expect(panel(page)).toBeHidden();
}

async function shot(page, locator, name) {
  if (!process.env.E2E_SHOTS) return;
  await page.mouse.move(0, 0);
  await page.addStyleTag({ content: KILL_ANIM });
  const path = `${process.env.E2E_SHOTS}/${name}.png`;
  if (locator === page) { await page.screenshot({ path }); return; }
  // A margin around the bar, so the badge over the button's corner shows whole.
  await locator.evaluate((el) => el.scrollIntoView({ block: 'center' }));
  const b = await locator.boundingBox();
  await page.screenshot({ path, clip: { x: b.x - 12, y: b.y - 12, width: b.width + 24, height: b.height + 24 } });
}

// pageFit measures how far the Radio page reaches past the window: what the
// main pane scrolls, and where the last line of the page ("Station missing?")
// ends against the pane's bottom edge (the player bar starts there).
async function pageFit(page) {
  return page.evaluate(() => {
    const main = document.querySelector('#ui2Main');
    const add = document.querySelector('#addStationBox').getBoundingClientRect();
    const row = document.querySelector('.ui2-radio-bar .search-input-row').getBoundingClientRect();
    return {
      scroll: main.scrollHeight - main.clientHeight,
      lastBottom: Math.round(add.bottom),
      paneBottom: Math.round(main.getBoundingClientRect().bottom),
      rowToLast: Math.round(add.top - row.bottom),
    };
  });
}

test.describe('UI 2.0 Radio: the filters behind a button', () => {
  test.use({ ui2: true, theme: 'light' });

  test('1. the search row keeps the field; the button right of it opens the panel with every filter and the genres', async ({ app }) => {
    const { page } = app;
    await expect(btn(page)).toBeVisible();
    await expect(btn(page)).toHaveAttribute('aria-expanded', 'false');
    await expect(btn(page)).toHaveAttribute('aria-controls', 'searchFilterPanel');
    for (const sel of ['#searchCountry', '#searchLang', '#searchOrder', '#searchBitrate', '#searchOnlyOK', '#searchOnlyBose', '#genreChips']) {
      await expect(page.locator(sel), sel).toBeHidden();
    }
    // Right of the field, before Search.
    const q = await page.locator('#searchQ').boundingBox();
    const b = await btn(page).boundingBox();
    const s = await page.locator('#searchBtn').boundingBox();
    expect(b.x).toBeGreaterThan(q.x + q.width - 1);
    expect(b.x + b.width).toBeLessThan(s.x + 1);
    expect(b.height).toBeGreaterThanOrEqual(40);
    expect(b.width).toBeGreaterThanOrEqual(40);
    await btn(page).click();
    await expect(btn(page)).toHaveAttribute('aria-expanded', 'true');
    await expect(panel(page)).toBeVisible();
    await expect(panel(page)).toHaveAccessibleName(LABEL);
    for (const sel of ['#searchCountry', '#searchLang', '#searchOrder', '#searchBitrate', '#searchOnlyOK', '#searchOnlyBose', '#genreChips', '#searchFilterReset']) {
      await expect(page.locator(sel), sel).toBeVisible();
    }
    await expect(page.locator('#genreChips')).toHaveAccessibleName(en('search.genres'));
    await btn(page).click();
    await expect(panel(page)).toBeHidden();
    await expect(btn(page)).toHaveAttribute('aria-expanded', 'false');
  });

  test('2. the keyboard: Enter opens on the first filter, Escape closes back on the button', async ({ app }) => {
    const { page } = app;
    await btn(page).focus();
    await page.keyboard.press('Enter');
    await expect(panel(page)).toBeVisible();
    await expect(page.locator('#searchCountry')).toBeFocused();
    // Escape from deeper in the panel too.
    await page.locator('#searchOnlyBose').focus();
    await page.keyboard.press('Escape');
    await expect(panel(page)).toBeHidden();
    await expect(btn(page)).toBeFocused();
    await expect(btn(page)).toHaveAttribute('aria-expanded', 'false');
    // Space opens it again, Escape on the button closes it.
    await page.keyboard.press('Space');
    await expect(panel(page)).toBeVisible();
    await btn(page).focus();
    await page.keyboard.press('Escape');
    await expect(panel(page)).toBeHidden();
    await expect(btn(page)).toBeFocused();
  });

  test('3. the button counts the set filters in its badge and its name; Reset puts them back', async ({ app }) => {
    // Many steps, each waiting for the list: slow on a busy runner.
    test.slow();
    const { page } = app;
    await startClean(page);
    await openTopList(page);
    await expect(rows(page)).toHaveCount(STATIONS.length);
    await expect(badge(page)).toBeHidden();
    await expect(btn(page)).not.toHaveClass(/\bis-active\b/);

    await btn(page).click();
    await expect(reset(page)).toHaveAttribute('aria-disabled', 'true');
    // A minimum bitrate filters the list exactly as before.
    await page.locator('#searchBitrate').selectOption('192');
    const fast = STATIONS.filter((st) => !st.bitrate || st.bitrate >= 192).length;
    await expect(rows(page)).toHaveCount(fast);
    await expect(btn(page)).toHaveAccessibleName(active(1));
    await expect(btn(page)).toHaveAttribute('title', active(1));
    await expect(badge(page)).toHaveText('1');
    await expect(btn(page)).toHaveClass(/\bis-active\b/);
    await page.locator('#searchOnlyOK').uncheck();
    await expect(btn(page)).toHaveAccessibleName(active(2));
    // A genre is a filter too.
    await page.locator('#genreChips .chip[data-tag]:not([data-tag=""])').first().click();
    await expect(btn(page)).toHaveAccessibleName(active(3));
    await expect(badge(page)).toHaveText('3');
    // Sort hides nothing: not counted.
    const orders = await page.locator('#searchOrder option').evaluateAll((os) => os.map((o) => o.value));
    await page.locator('#searchOrder').selectOption(orders[orders.length - 1]);
    await expect(btn(page)).toHaveAccessibleName(active(3));
    await expect(reset(page)).toHaveAttribute('aria-disabled', 'false');
    await shot(page, page.locator('.ui2-radio-bar'), 'ui2-radio-filter-button-open-light');
    // Closed, the button keeps the count.
    await btn(page).click();
    await expect(panel(page)).toBeHidden();
    await expect(badge(page)).toHaveText('3');
    await shot(page, page.locator('.ui2-radio-bar'), 'ui2-radio-filter-button-closed-light');
    await btn(page).click();
    await expect(panel(page)).toBeVisible();

    await reset(page).click();
    await expect(btn(page)).toHaveAccessibleName(LABEL);
    await expect(badge(page)).toBeHidden();
    await expect(btn(page)).not.toHaveClass(/\bis-active\b/);
    await expect(page.locator('#searchBitrate')).toHaveValue('0');
    await expect(page.locator('#searchOnlyOK')).toBeChecked();
    await expect(page.locator('#searchOnlyBose')).toBeChecked();
    await expect(page.locator('#searchCountry')).toHaveValue('');
    await expect(page.locator('#searchLang')).toHaveValue('');
    await expect(page.locator('#genreChips .chip.active')).toHaveAttribute('data-tag', '');
    // Sort is kept, and the list is asked again with every station back.
    await expect(page.locator('#searchOrder')).toHaveValue(orders[orders.length - 1]);
    await expect(rows(page)).toHaveCount(STATIONS.length);
    // Reset keeps the keyboard and says it has nothing more to do.
    await expect(reset(page)).toBeFocused();
    await expect(reset(page)).toHaveAttribute('aria-disabled', 'true');
    await expect(panel(page)).toBeVisible();
  });

  test('4. Reset with no list open opens none', async ({ app, mock }) => {
    const { page } = app;
    await btn(page).click();
    await page.locator('#searchBitrate').selectOption('192');
    await expect(btn(page)).toHaveClass(/\bis-active\b/);
    // A filter change asks the directory, as it always did; close that list.
    await openTopList(page);
    await page.locator('#topBtn').click();
    await expect(page.locator('#topBtn')).toHaveAttribute('aria-pressed', 'false');
    await mock.resetCalls();
    await reset(page).click();
    await expect(btn(page)).toHaveAccessibleName(LABEL);
    await expect(rows(page)).toHaveCount(0);
    expect(await mock.count('RadioSearchDetailed')).toBe(0);
  });

  test('5. Favorites closes the panel; the filters do not apply to it', async ({ app }) => {
    const { page } = app;
    await openTopList(page);
    await btn(page).click();
    await expect(panel(page)).toBeVisible();
    await page.locator('#favModeBtn').click();
    await expect(page.locator('#favModeBtn')).toHaveAttribute('aria-pressed', 'true');
    await expect(panel(page)).toBeHidden();
    await expect(btn(page)).toHaveAttribute('aria-expanded', 'false');
    // The button stays in its place, so Favorites does not move under the pointer.
    await expect(btn(page)).toBeVisible();
  });

  test('6. the open panel has no WCAG findings', async ({ app }) => {
    const { page } = app;
    await btn(page).click();
    await page.locator('#searchBitrate').selectOption('192');
    await page.addStyleTag({ content: KILL_ANIM });
    const results = await new AxeBuilder({ page }).withTags(WCAG_TAGS).include('.ui2-radio-bar').analyze();
    expect(results.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`)).toEqual([]);
  });

  test.describe('dark theme', () => {
    test.use({ theme: 'dark' });

    test('7. the open panel with a filter set has no WCAG findings (dark)', async ({ app }) => {
      const { page } = app;
      await btn(page).click();
      await page.locator('#searchBitrate').selectOption('192');
      await page.addStyleTag({ content: KILL_ANIM });
      const results = await new AxeBuilder({ page }).withTags(WCAG_TAGS).include('.ui2-radio-bar').analyze();
      expect(results.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`)).toEqual([]);
    });
  });

  // The window shorty310's MacBook opens (1280 x 800 points, the dock at the
  // bottom). Before this change, measured in the same Chromium: the page
  // scrolled 0 / 39 / 160 px at text size 1 / 2 / 3, and "Station missing?"
  // stood 98 / 141 / 159 px under the search row, behind the Stream source
  // and Filters row and the genre chips.
  for (const [scale, before] of [['1', 0], ['2', 39], ['3', 160]]) {
    test.describe(`1240 x 720, text size ${scale}`, () => {
      test.use({ viewport: { width: 1240, height: 720 }, scale });

      test(`8. the Radio page scrolls less than before (text size ${scale})`, async ({ app }) => {
        const { page } = app;
        await expect(btn(page)).toBeVisible();
        await page.addStyleTag({ content: KILL_ANIM });
        const fit = await pageFit(page);
        test.info().annotations.push({ type: 'fit', description: JSON.stringify({ scale, before, after: fit }) });
        // Nothing of the filters stands between the row and the page's last line.
        expect(fit.rowToLast, JSON.stringify(fit)).toBeLessThanOrEqual(32);
        if (before === 0) {
          expect(fit.scroll, JSON.stringify(fit)).toBeLessThanOrEqual(0);
          expect(fit.lastBottom, JSON.stringify(fit)).toBeLessThanOrEqual(fit.paneBottom);
        } else {
          expect(fit.scroll, JSON.stringify(fit)).toBeLessThan(before);
        }
        if (scale === '1') await shot(page, page, 'ui2-radio-filter-button-1240x720-light');
      });
    });
  }
});

test.describe('current layout: the same button and panel', () => {
  test.use({ theme: 'light' });

  test('9. the filters and genres sit in the panel; the button opens it and Escape closes it', async ({ app }) => {
    const { page } = app;
    await expect(page.locator('html')).not.toHaveClass(/ui2/);
    await expect(btn(page)).toBeVisible();
    await expect(page.locator('#searchCountry')).toBeHidden();
    await expect(page.locator('#genreChips')).toBeHidden();
    await btn(page).click();
    await expect(page.locator('#searchCountry')).toBeFocused();
    await expect(page.locator('#genreChips')).toBeVisible();
    await page.locator('#searchBitrate').selectOption('128');
    await expect(btn(page)).toHaveAccessibleName(new RegExp(`^${LABEL}, \\d+ active$`));
    await expect(badge(page)).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(panel(page)).toBeHidden();
    await expect(btn(page)).toBeFocused();
  });
});
