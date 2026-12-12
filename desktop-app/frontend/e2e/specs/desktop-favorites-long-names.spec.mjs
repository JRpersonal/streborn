// desktop-favorites-long-names: in the UI 2.0 Favorites list every row is as
// tall as the others (discussion #2478). A long station name stays on one
// line and ends in an ellipsis instead of wrapping onto up to five lines; the
// whole name is its title (hover), stays the text a screen reader reads, and
// unfolds when the row's details are open.
//
//   E2E_PORT=4202 npx playwright test specs/desktop-favorites-long-names.spec.mjs
//   E2E_SHOTS=../../../docs/screenshots ... writes the screenshot

import { test, expect } from '../fixtures.mjs';

const LONG = '- TOP 100 - DJ Charts - / - REMIX DEEJAY RADIO - CLUB RADIO - HOUSE - EDM - TECHHOUSE - TECHNO - DANCE - TOP100 - TOP40 - RNB - BLACKMUSIC - HIPHOP - URBAN - REGGEATON - MIXTAPE RADIO - RAVE MUSIC - LIVE DEEJAY RADIO - LIVE EVENTS';
const NAMES = ['Sergey Rachmaninov Radio', 'Hello, My Name Is: Greatest Hits', LONG, 'Gypsy Passion: New Flamenco', 'FIP'];
const FAVORITES = NAMES.map((name, i) => ({
  stationuuid: `u-${i + 1}`, name, url: `http://example.com/${i + 1}`, bitrate: 128, tags: i % 2 ? 'rock,pop' : '', starredAt: i + 1,
}));
const SEED = { seed: { extraStorage: { 'str.favStations': JSON.stringify(FAVORITES) } } };

const shot = (loc, name) => (process.env.E2E_SHOTS ? loc.screenshot({ path: `${process.env.E2E_SHOTS}/${name}` }) : null);
const rows = (page) => page.locator('#searchResults .ui2-st');
const names = (page) => page.locator('#searchResults .ui2-st .ui2-st-name');

const measure = (page) => page.evaluate(() => [...document.querySelectorAll('#searchResults .ui2-st')].map((li) => {
  const n = li.querySelector('.ui2-st-name');
  return {
    h: Math.round(li.querySelector('.ui2-st-main').getBoundingClientRect().height),
    cut: n.scrollWidth > n.clientWidth + 1,
  };
}));

test.describe('UI 2.0 Favorites, long names', () => {
  test.use({ ui2: true, scenario: SEED });

  for (const width of [1240, 1000]) {
    test(`every row is as tall as the others at ${width}px`, async ({ app }) => {
      const { page } = app;
      await page.setViewportSize({ width, height: 740 });
      await page.locator('#favModeBtn').click();
      await expect(names(page)).toHaveText(NAMES);
      const m = await measure(page);
      expect(new Set(m.map((r) => r.h)).size, JSON.stringify(m)).toBe(1);
      expect(m[2].cut, 'the long name ends in an ellipsis').toBe(true);
      // The whole name: its title on hover, and the text a screen reader reads.
      await expect(names(page).nth(2)).toHaveAttribute('title', LONG);
      await expect(names(page).nth(2)).toHaveText(LONG);
      await expect(rows(page).nth(2).locator('[data-act="play"]')).toHaveAccessibleName(new RegExp(`^Play ${LONG.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')} on `));
      if (width === 1240) await shot(page.locator('#searchResults'), 'ui2-favorites-one-line.png');
    });
  }

  test('the details button unfolds the whole name, and closing it folds it again', async ({ app }) => {
    const { page } = app;
    await page.locator('#favModeBtn').click();
    await expect(names(page)).toHaveText(NAMES);
    const closed = await names(page).nth(2).boundingBox();
    await rows(page).nth(2).locator('[data-act="details"]').click();
    await expect(rows(page).nth(2)).toHaveClass(/is-open/);
    const open = await names(page).nth(2).boundingBox();
    expect(open.height).toBeGreaterThan(closed.height * 1.8);
    expect(await names(page).nth(2).evaluate((n) => n.scrollWidth > n.clientWidth + 1)).toBe(false);
    await rows(page).nth(2).locator('[data-act="details"]').click();
    await expect(rows(page).nth(2)).not.toHaveClass(/is-open/);
    expect((await names(page).nth(2).boundingBox()).height).toBeCloseTo(closed.height, 0);
  });
});
