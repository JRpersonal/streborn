// Layout geometry of the desktop app, in the default window (project desktop,
// 1240 x 740) and the smallest one it allows (desktop-min, 1000 x 600).
//
// Matrix: text size (1 normal, 2 large, 3 extra large) x layout (classic,
// UI 2.0 preview). For every cell:
//   - the Music view (box) and Settings never scroll sideways, neither the
//     window nor, in the shell, the main pane that scrolls in its place;
//   - in the shell the persistent player (#ui2Player) lies fully inside the
//     viewport and never overlaps the main pane (#ui2Main), solo and grouped;
//   - in the shell every control is a 40 x 40 target (shell2.css --u-target):
//     the tabs, More, Levels (grouped scenario only: it exists
//     only while the controlled speaker leads a group), every visible sidebar
//     row's pick button and "+"/"-" action, the mute button and the
//     title-swap label the shell moved into the player;
//   - in the shell every tab of the row above the page lies inside the window
//     and takes a click (the row wraps at a large text size, never cuts off);
//   - in the shell the player's title has a line of its own across the Now
//     Playing column, with the words after it ("playing", the key, the
//     bitrate, the time) and the go-to-source button on the line under it:
//     both windows here are under the 1300px where that starts (#1587). A
//     wide window (1440, solo and grouped, normal text size) keeps the one
//     line: title, words and button side by side, the player no taller.
//
// The sidebar lists every speaker (no room switcher, no Output popover any
// more); group volume and Levels live in the player.
//
// Every measurement runs under the fake clock, settled past the start-up
// timers, with KILL_ANIM injected so nothing is measured mid-transition.

import { test, expect } from '../fixtures.mjs';
import { settle } from '../helpers/clock.mjs';
import { KILL_ANIM } from '../helpers/a11y.mjs';
import { disjoint, inside, minSize, noHorizontalOverflow } from '../helpers/layout.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';
import { openUi2View } from '../helpers/ui2nav.mjs';

const SCALES = ['1', '2', '3'];

// Living room leads, Bedroom follows, both playing: the player shows Levels.
const GROUP = {
  master: ROSTER.livingRoom.deviceID,
  senderIP: ROSTER.livingRoom.host,
  members: [
    { deviceID: ROSTER.livingRoom.deviceID, ip: ROSTER.livingRoom.host },
    { deviceID: ROSTER.bedroom.deviceID, ip: ROSTER.bedroom.host },
  ],
};

// A proxied station (the demo plays /stream/2) with a two-part ICY title, so
// the title-swap switch is offered (titleswap.js) and its label is on screen.
const TITLE = { bindings: { StreamTitleInfo: { value: { title: 'Sultans of swing - Dire Straits', swapped: false } } } };

const SCENARIOS = {
  solo: { ...TITLE },
  grouped: {
    ...TITLE,
    playing: { livingRoom: 'PLAY_STATE', bedroom: 'PLAY_STATE' },
    zones: { livingRoom: GROUP, bedroom: GROUP },
  },
};

const LOADED = {
  box: '#view-box:not(.hidden) #presets .preset-body',
  settings: '#view-settings:not(.hidden) .settings-section',
};

async function prepare(page) {
  await settle(page, 9_000);
  await page.addStyleTag({ content: KILL_ANIM });
}

async function openView(page, ui2, view) {
  if (view !== 'box') {
    // The preview reaches settings through Speakers (phase 3).
    if (ui2) await openUi2View(page, view, { tick: () => page.clock.runFor(2_000) });
    else await page.locator(`.tab-btn[data-view="${view}"]`).first().click();
    await page.clock.runFor(2_000);
  }
  await expect(page.locator(LOADED[view]).first()).toBeVisible();
}

// The shell keeps the window still and scrolls #ui2Main instead, so a page
// that only checked the document would miss a main pane that scrolls sideways.
async function mainFitsX(page) {
  const m = await page.locator('#ui2Main').evaluate((el) => ({ scroll: el.scrollWidth, client: el.clientWidth }));
  expect(m.scroll, `#ui2Main scrolls sideways (${m.scroll} > ${m.client})`).toBeLessThanOrEqual(m.client + 1);
}

async function playerGeometry(page) {
  const viewport = page.viewportSize();
  const player = page.locator('#ui2Player');
  await expect(player).toBeVisible();
  const pBox = await player.boundingBox();
  const mBox = await page.locator('#ui2Main').boundingBox();
  expect(inside(viewport, pBox), `#ui2Player ${JSON.stringify(pBox)} leaves the ${viewport.width}x${viewport.height} viewport`).toBe(true);
  expect(mBox, '#ui2Main is rendered').not.toBeNull();
  expect(disjoint([pBox, mBox]), `#ui2Player ${JSON.stringify(pBox)} overlaps #ui2Main ${JSON.stringify(mBox)}`).toEqual([]);
}

// nowPlayingParts: the boxes of the player's Now Playing column, its title,
// the words after the title and the go-to-source button.
async function nowPlayingParts(page) {
  const box = (sel) => page.locator(sel).boundingBox();
  await expect(page.locator('#ui2Player #ui2GoSource')).toBeVisible();
  return {
    col: await box('#ui2Player .ui2-player-now .ui2-now-row'),
    bar: await box('#ui2Player #statusBar'),
    title: await box('#ui2Player #statusBar .now'),
    words: await box('#ui2Player #statusBar .status-main > small >> nth=0'),
    go: await box('#ui2Player #ui2GoSource'),
  };
}

// titleOwnLine: under 1300px the title spans (nearly) the whole Now Playing
// column, and the words and the button sit on the line under it, side by side.
async function titleOwnLine(page) {
  const p = await nowPlayingParts(page);
  const msg = JSON.stringify(p);
  expect(p.title.width, `the title line is narrower than 90% of the Now Playing column: ${msg}`).toBeGreaterThanOrEqual(0.9 * p.col.width);
  const titleBottom = p.title.y + p.title.height;
  expect(p.words.y, `the words after the title are not under it: ${msg}`).toBeGreaterThanOrEqual(titleBottom - 1);
  expect(p.go.y, `the go-to-source button is not under the title: ${msg}`).toBeGreaterThanOrEqual(titleBottom - 1);
  expect(p.go.x, `the button is not after the words: ${msg}`).toBeGreaterThan(p.words.x + p.words.width);
  expect(p.go.x + p.go.width, `the button leaves the Now Playing column: ${msg}`).toBeLessThanOrEqual(p.col.x + p.col.width + 1);
  // "Key 2" stays on one line (nowrap): no taller than the title's line.
  const key = await page.locator('#ui2Player #statusBar .now-key').boundingBox();
  expect(key.height, `"Key 2" wraps: ${JSON.stringify(key)}`).toBeLessThanOrEqual(p.title.height + 1);
}

// tabsReachable: every tab of the row above the page lies inside the window
// and is the element a click at its centre lands on; the row is never cut
// off (it wraps at a large text size instead). The sidebar holds no
// navigation any more, so nothing there can be drawn over an entry.
async function tabsReachable(page) {
  const bad = await page.locator('#ui2Tabs').evaluate((row) => {
    const out = [];
    const items = row.querySelectorAll('.ui2-nav-item');
    if (items.length !== 7) out.push(`${items.length} tabs`);
    for (const it of items) {
      const b = it.getBoundingClientRect();
      if (b.left < -0.5 || b.right > window.innerWidth + 0.5 || b.top < -0.5 || b.bottom > window.innerHeight + 0.5) {
        out.push(`${it.dataset.view}: outside the window`);
        continue;
      }
      const hit = document.elementFromPoint(b.left + b.width / 2, b.top + b.height / 2);
      if (!hit || !it.contains(hit)) out.push(`${it.dataset.view}: ${hit ? hit.className || hit.tagName : 'nothing'}`);
    }
    if (row.scrollWidth > row.clientWidth + 1) out.push('the row is cut off sideways');
    return out;
  });
  expect(bad, 'tabs cut off or covered by something else').toEqual([]);
}

// waitForTitleSwap runs the page clock until the live-title poll
// (live.js scheduleLiveTitle, first read 1.2 s after a status poll sees a
// proxied station, then every 2 s) has fetched the two-part title and the
// player offers the swap switch.
async function waitForTitleSwap(page) {
  const swap = page.locator('#ui2Player #titleSwapRow');
  for (let i = 0; i < 30 && !(await swap.isVisible()); i++) await page.clock.runFor(2_000);
  await expect(swap).toBeVisible();
  return swap;
}

for (const scale of SCALES) {
  test.describe(`text size ${scale}, classic layout`, () => {
    test.use({ ui2: false, scale, fakeClock: true, scenario: SCENARIOS.solo });

    for (const view of ['box', 'settings']) {
      test(`${view}: no horizontal overflow`, async ({ app }) => {
        const { page } = app;
        await prepare(page);
        await openView(page, false, view);
        await noHorizontalOverflow(page);
      });
    }
  });

  for (const [scName, sc] of Object.entries(SCENARIOS)) {
    test.describe(`text size ${scale}, UI 2.0 preview, ${scName}`, () => {
      test.use({ ui2: true, scale, fakeClock: true, scenario: sc });

      for (const view of ['box', 'settings']) {
        test(`${view}: no horizontal overflow, the player inside the viewport and clear of the main pane`, async ({ app }) => {
          const { page } = app;
          await prepare(page);
          // The player at its tallest: the title-swap row is on screen too.
          await waitForTitleSwap(page);
          await openView(page, true, view);
          await expect(page.locator('html')).toHaveClass(/\bui2\b/);
          await noHorizontalOverflow(page);
          await mainFitsX(page);
          await playerGeometry(page);
          await tabsReachable(page);
          await titleOwnLine(page);
        });
      }

      test('every shell target is at least 40 x 40', async ({ app }) => {
        const { page } = app;
        await prepare(page);
        await openView(page, true, 'box');
        const swap = await waitForTitleSwap(page);
        // The frame has no room switcher and no Output popover any more.
        await expect(page.locator('#ui2RoomBtn')).toHaveCount(0);
        await expect(page.locator('#ui2OutputBtn')).toHaveCount(0);

        const nav = page.locator('#ui2Tabs .ui2-nav-item');
        expect(await nav.count()).toBeGreaterThan(0);
        await minSize(nav, 40);

        await expect(page.locator('#ui2MoreBtn')).toBeVisible();
        await minSize(page.locator('#ui2MoreBtn'), 40);

        const levels = page.locator('#ui2LevelsBtn');
        if (scName === 'grouped') {
          await expect(page.locator('#ui2Player')).toHaveClass(/\bis-grouped\b/);
          await expect(levels).toBeVisible();
          await minSize(levels, 40);
        } else {
          await expect(levels).toBeHidden();
        }

        // Every speaker in the roster gets a row; "+" needs the first
        // every-speaker poll, which settle has run.
        const picks = page.locator('#ui2SpkLists .ui2-spk-pick');
        await expect(picks.first()).toBeVisible();
        expect(await picks.count()).toBeGreaterThanOrEqual(2);
        await minSize(picks, 40);
        const acts = page.locator('#ui2SpkLists .ui2-spk-act');
        await expect(acts.first()).toBeVisible();
        await minSize(acts, 40);

        const mute = page.locator('#ui2Player #volMute');
        await expect(mute).toBeVisible();
        await minSize(mute, 40);

        await minSize(swap, 40);
      });
    });
  }
}

// The wide window: what the player looked like before the two-line layout,
// and still does from 1300px on. Title, words and button on one line, the
// title only as wide as the room they leave, the player at its usual height.
for (const [scName, sc] of Object.entries(SCENARIOS)) {
  test.describe(`wide window (1440), UI 2.0 preview, ${scName}`, () => {
    test.use({ ui2: true, scale: '1', fakeClock: true, scenario: sc });

    test('the title shares one line with its words and the go-to-source button', async ({ app }) => {
      const { page } = app;
      test.skip(test.info().project.name !== 'desktop', 'the viewport is set here: one project is enough');
      await page.setViewportSize({ width: 1440, height: 740 });
      await prepare(page);
      await waitForTitleSwap(page);
      await playerGeometry(page);
      const p = await nowPlayingParts(page);
      const msg = JSON.stringify(p);
      const mid = (b) => b.y + b.height / 2;
      // One line: the bar is no taller than the 40px button it sits beside.
      expect(p.bar.height, `the status bar wraps: ${msg}`).toBeLessThanOrEqual(p.go.height + 1);
      expect(Math.abs(mid(p.title) - mid(p.go)), `the title and the button are on different lines: ${msg}`).toBeLessThan(p.go.height / 2);
      expect(Math.abs(mid(p.words) - mid(p.title)), `the words are not beside the title: ${msg}`).toBeLessThan(p.title.height);
      expect(p.words.x, `the words do not follow the title: ${msg}`).toBeGreaterThanOrEqual(p.title.x + p.title.width - 1);
      expect(p.go.x, `the button does not follow the words: ${msg}`).toBeGreaterThan(p.words.x + p.words.width);
      // "Key 2" stays on one line (nowrap): no taller than the line it is on.
      const key = await page.locator('#ui2Player #statusBar .now-key').boundingBox();
      expect(key.height, `"Key 2" wraps: ${JSON.stringify(key)}`).toBeLessThanOrEqual(p.title.height + 1);
    });
  });
}
