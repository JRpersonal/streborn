// The short window, discussion #2513: the app as a daily remote docked at the
// top of the screen, shrunk to the speaker list, the six keys and the player.
// windowsize.go lets the window go down to 568 px including its title bar,
// which leaves a page of 536 px (SHORT below). The tab row takes one line
// or two at 1000 px depending on the fonts (Windows and macOS one, the Linux
// CI two); both rows of keys show whole either way.
//
// At that height, in the UI 2.0 frame:
//   - both rows of keys show whole above the player, which keeps its place
//     at the foot of the window while anything else scrolls;
//   - the main pane scrolls on its own to the rest of Radio (the search,
//     "Station missing?"), the sidebar's speaker list on its own to the last
//     of fifteen speakers; neither runs under the player;
//   - Aa and the language stay at the foot of the sidebar, Support STR on
//     screen at every text size (outside the box around the speakers since
//     2026-12-19);
//   - at Extra large text nothing is cut off without a way to scroll to it;
//   - the classic layout scrolls the page as it always did.
//
//   E2E_PORT=4196 npx playwright test specs/desktop-ui2-short-window.spec.mjs --project=desktop
//   E2E_SHOTS=<dir> also saves the short window, scrolled and not.

import { test, expect } from '../fixtures.mjs';
import { settle } from '../helpers/clock.mjs';
import { KILL_ANIM } from '../helpers/a11y.mjs';
import { disjoint, inside, noHorizontalOverflow } from '../helpers/layout.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';

const SHOTS = process.env.E2E_SHOTS || '';
const SHORT = { width: 1000, height: 536 };

// Fifteen speakers, none grouped or paired (#2513: "15 ungrouped and unpaired
// SoundTouch devices"): Living room playing, fourteen more in standby.
const NAMES = ['Kitchen', 'Bathroom', 'Garage', 'Study', 'Attic', 'Porch', 'Cellar', 'Hall', 'Library', 'Gym', 'Studio', 'Loft', 'Pantry', 'Patio'];
const FIFTEEN = ['livingRoom', ...NAMES.map((name, i) => ({
  ...ROSTER.bedroom,
  name,
  friendlyName: name,
  host: `192.0.2.${101 + i}`,
  deviceID: `F0F1F2F3F4${(16 + i).toString(16).toUpperCase()}`,
}))];

async function prepare(page) {
  await settle(page, 9_000);
  await page.addStyleTag({ content: KILL_ANIM });
  await expect(page.locator('#view-box:not(.hidden) #presets .preset-body').first()).toBeVisible();
}

const box = (page, sel) => page.locator(sel).boundingBox();

// The six keys of the first two rows: the last one's bottom edge.
async function keysBottom(page) {
  return page.locator('#presets > *').evaluateAll((els) => Math.max(...els
    .filter((e) => e.offsetParent)
    .slice(0, 6)
    .map((e) => e.getBoundingClientRect().bottom)));
}

// fitsIn: el lies inside the visible part of its scroll box.
async function visibleIn(page, sel, scroller) {
  return page.evaluate(([s, c]) => {
    const el = document.querySelector(s);
    const sc = document.querySelector(c);
    if (!el || !sc) return false;
    const a = el.getBoundingClientRect();
    const b = sc.getBoundingClientRect();
    return a.height > 0 && a.top >= b.top - 0.5 && a.bottom <= b.bottom + 0.5;
  }, [sel, scroller]);
}

test.describe('the short window, UI 2.0', () => {
  test.use({ ui2: true, fakeClock: true, viewport: SHORT, scenario: { boxes: FIFTEEN, current: 'livingRoom' } });

  test('shows the speakers, both rows of keys and the player; each pane scrolls on its own', async ({ app }) => {
    const { page } = app;
    await prepare(page);
    await noHorizontalOverflow(page);

    const player = await box(page, '#ui2Player');
    expect(inside(SHORT, player), `player ${JSON.stringify(player)} inside the window`).toBe(true);
    expect(Math.round(player.y + player.height)).toBe(SHORT.height);
    const main = await box(page, '#ui2Main');
    const side = await box(page, '#ui2Sidebar');
    expect(disjoint([player, main]), 'the main pane stops above the player').toEqual([]);
    expect(disjoint([player, side]), 'the sidebar stops above the player').toEqual([]);

    // Keys 1 to 6 whole, above the player, without scrolling.
    expect(await page.locator('#ui2Main').evaluate((el) => el.scrollTop)).toBe(0);
    expect(await keysBottom(page)).toBeLessThanOrEqual(player.y);
    if (SHOTS) await page.screenshot({ path: `${SHOTS}/ui2-short-window-top.png` });

    // The main pane is the scroll box for the rest of Radio, which starts
    // below the keys and may now fit whole (the low frame of small windows).
    const m = await page.locator('#ui2Main').evaluate((el) => ({ oy: getComputedStyle(el).overflowY, sh: el.scrollHeight, ch: el.clientHeight }));
    expect(m.oy).toBe('auto');
    expect(m.sh).toBeGreaterThanOrEqual(m.ch);
    await page.locator('#addStationBox').scrollIntoViewIfNeeded();
    expect(await visibleIn(page, '#addStationBox > summary', '#ui2Main')).toBe(true);
    expect(await visibleIn(page, '#searchQ', '#ui2Main')).toBe(true);
    await page.locator('#addStationBox > summary').click();
    await expect(page.locator('#addStationOpenBtn')).toBeVisible();

    // The sidebar's speaker list scrolls on its own to the fifteenth speaker.
    const list = page.locator('#ui2SpkLists .ui2-spk-scroll');
    const l = await list.evaluate((el) => ({ oy: getComputedStyle(el).overflowY, sh: el.scrollHeight, ch: el.clientHeight }));
    expect(l.oy).toBe('auto');
    expect(l.sh).toBeGreaterThan(l.ch);
    const last = page.locator('#ui2SpkLists .ui2-spk-scroll .ui2-spk-row').last();
    await last.scrollIntoViewIfNeeded();
    await expect(last).toBeInViewport();
    const lastBox = await last.boundingBox();
    expect(lastBox.y + lastBox.height).toBeLessThanOrEqual(player.y);
    if (SHOTS) await page.screenshot({ path: `${SHOTS}/ui2-short-window-scrolled.png` });

    // The player has not moved while both panes scrolled.
    expect(await box(page, '#ui2Player')).toEqual(player);
    // The foot and Support STR stay on screen, inside the sidebar; at the
    // normal text size the box around the speakers and Support STR does not
    // need to scroll.
    const foot = await box(page, '.ui2-side-bottom');
    expect(foot.y + foot.height).toBeLessThanOrEqual(side.y + side.height + 0.5);
    await expect(page.locator('#ui2Support [data-donate]').first()).toBeInViewport();
    const body = await page.locator('#ui2SideBody').evaluate((el) => el.scrollHeight - el.clientHeight);
    expect(body).toBeLessThanOrEqual(1);
  });

  test.describe('at Extra large text', () => {
    test.use({ scale: '3' });

    test('cuts nothing off without a scroll box to reach it', async ({ app }) => {
      const { page } = app;
      await prepare(page);
      await noHorizontalOverflow(page);
      const player = await box(page, '#ui2Player');
      expect(inside(SHORT, player)).toBe(true);
      const side = await box(page, '#ui2Sidebar');
      expect(disjoint([player, side, await box(page, '#ui2Main')]), 'sidebar, main pane and player apart').toEqual([]);
      // The foot stays inside the sidebar; the speakers keep three rows'
      // height (the box around them scrolls); Support STR is on screen
      // without scrolling anything (Jens, 2026-12-19: the buttons had got
      // lost below the fold).
      const foot = await box(page, '.ui2-side-bottom');
      expect(foot.y + foot.height).toBeLessThanOrEqual(side.y + side.height + 0.5);
      const spk = await page.locator('#ui2Speakers').evaluate((el) => el.offsetHeight);
      expect(spk).toBeGreaterThanOrEqual(3 * 44);
      for (const b of await page.locator('#ui2Support [data-donate]').all()) await expect(b).toBeInViewport({ ratio: 1 });
      expect(await page.locator('#ui2SideBody #ui2Support').count()).toBe(0);
      const sup = await box(page, '#ui2Support');
      expect(sup.y + sup.height).toBeLessThanOrEqual(foot.y + 0.5);
      await page.locator('#addStationBox').scrollIntoViewIfNeeded();
      expect(await visibleIn(page, '#addStationBox > summary', '#ui2Main')).toBe(true);
      expect(await box(page, '#ui2Player')).toEqual(player);
    });
  });
});

test.describe('the short window, classic layout', () => {
  test.use({ fakeClock: true, viewport: SHORT });

  test('scrolls the page to the keys and the search as before', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    await page.addStyleTag({ content: KILL_ANIM });
    await noHorizontalOverflow(page);
    const doc = await page.evaluate(() => ({ sh: document.documentElement.scrollHeight, ih: window.innerHeight }));
    expect(doc.sh).toBeGreaterThan(doc.ih);
    for (const sel of ['#presets .preset-body >> nth=0', '#searchQ', '#addStationBox > summary']) {
      const el = page.locator(sel);
      await el.scrollIntoViewIfNeeded();
      await expect(el).toBeInViewport();
    }
  });
});
