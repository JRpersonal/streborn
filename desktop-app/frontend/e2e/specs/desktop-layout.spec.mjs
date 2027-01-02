// Layout geometry of the desktop app, in the default window (project desktop,
// 1240 x 740) and the smallest one it allows (desktop-min, 1000 x 536, #2513).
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
//     bitrate, the time) and the go-to-source link on the line under it
//     (#1587), at every width.
//
// Wide windows (normal text size, the desktop project only): at 1440 and
// 1920 the title keeps its own line and the link stays in the Now Playing
// zone right after the time; at 1920 the transport sits in the middle of the
// player (solo and grouped) and the volume slider keeps its 120 to 180px
// travel. The six Radio keys stay two rows of three at 1280, 1440 and 1920,
// and stop at 1120px in the wider column.
//
// Default and smallest window (normal text size, solo and grouped): the
// volume slider keeps 120px, its level is whole and keeps room for "100",
// minus and plus are even around it, and the Radio page's last line is never
// cut by the player (#1587).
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

// titleOwnLine: the title spans (nearly) the whole Now Playing column, and
// the words and the go-to-source link sit on the line under it, side by side,
// inside the Now Playing zone (never next to the transport). In a small window
// with large text the zone is one line of its own above the buttons instead.
async function titleOwnLine(page) {
  const p = await nowPlayingParts(page);
  const msg = JSON.stringify(p);
  const titleBottom = p.title.y + p.title.height;
  if (await page.locator('#ui2Player.is-stacked').count()) {
    // One line over the full width above the buttons (bitratefit.js): the title
    // is whole there, and the words and the link follow it on the same line.
    const cut = await page.locator('#ui2Player #statusBar .now').evaluate((el) => el.scrollWidth - el.clientWidth);
    expect(cut, `the title is cut in the line above the buttons: ${msg}`).toBeLessThanOrEqual(1);
    expect(p.words.x, `the words are not after the title: ${msg}`).toBeGreaterThanOrEqual(p.title.x + p.title.width - 1);
    expect(p.words.y, `the words are not on the title's line: ${msg}`).toBeLessThan(titleBottom);
  } else {
    expect(p.title.width, `the title line is narrower than 90% of the Now Playing column: ${msg}`).toBeGreaterThanOrEqual(0.9 * p.col.width);
    expect(p.words.y, `the words after the title are not under it: ${msg}`).toBeGreaterThanOrEqual(titleBottom - 1);
    expect(p.go.y, `the go-to-source link is not under the title: ${msg}`).toBeGreaterThanOrEqual(titleBottom - 1);
  }
  expect(p.go.x, `the link is not after the words: ${msg}`).toBeGreaterThan(p.words.x + p.words.width);
  expect(p.go.x + p.go.width, `the link leaves the Now Playing column: ${msg}`).toBeLessThanOrEqual(p.col.x + p.col.width + 1);
  await expect(page.locator('#ui2Player .ui2-player-now #ui2GoSource')).toHaveCount(1);
  const zone = await page.locator('#ui2Player .ui2-player-now').boundingBox();
  const within = p.go.x >= zone.x - 0.5 && p.go.y >= zone.y - 0.5
    && p.go.x + p.go.width <= zone.x + zone.width + 0.5 && p.go.y + p.go.height <= zone.y + zone.height + 0.5;
  expect(within, `the link is not inside the Now Playing zone ${JSON.stringify(zone)}: ${msg}`).toBe(true);
  // The key stays on one line: its cap is a little higher than the letters of
  // some fonts, never two lines high.
  const key = await page.locator('#ui2Player #statusBar .now-key .kcaps').boundingBox();
  expect(key.height, `the key takes more than one line: ${JSON.stringify(key)}`).toBeLessThan(p.title.height * 1.5);
}

// tabsReachable: every tab of the row above the page lies inside the window
// and is the element a click at its centre lands on; the row is never cut
// off (it wraps at a large text size instead). The sidebar holds no
// navigation any more, so nothing there can be drawn over an entry.
async function tabsReachable(page) {
  const bad = await page.locator('#ui2Tabs').evaluate((row) => {
    const out = [];
    // The mobile app tab (mobileapp.js) waits hidden until its beta opens.
    const items = row.querySelectorAll('.ui2-nav-item:not([hidden])');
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

  // Chinese and Japanese may break between any two characters, so a squeezed
  // classic tab row used to stack each label in two-character lines instead
  // of overflowing into tabfit.js's compact and wrapping steps.
  for (const appLocale of ['zh-Hans', 'zh-Hant', 'ja']) {
    test.describe(`text size ${scale}, classic layout, ${appLocale}`, () => {
      test.use({ ui2: false, scale, appLocale, fakeClock: true, scenario: SCENARIOS.solo });

      test('every tab name stays on one line', async ({ app }) => {
        const { page } = app;
        await prepare(page);
        const lines = await page.locator('.tabs .tab-btn:not([hidden])').evaluateAll((btns) => btns.map((b) => {
          const r = document.createRange();
          r.selectNodeContents(b.firstChild);
          const tops = new Set([...r.getClientRects()].map((x) => Math.round(x.top)));
          return `${b.dataset.view}: ${tops.size}`;
        }));
        expect(lines.length).toBe(8);
        expect(lines.filter((l) => !l.endsWith(': 1')), 'tab names on more than one line').toEqual([]);
        await noHorizontalOverflow(page);
      });
    });
  }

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

        const nav = page.locator('#ui2Tabs .ui2-nav-item:not([hidden])');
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

// Wide windows. The title keeps its own line, the link stays beside the
// time. At 1920 (a maximised window on a full-HD screen) the transport is
// in the middle of the player whatever the title's length, the volume
// slider no longer stretches across the room the bar has, and the six keys
// stay two rows of three, as at every width.
const centreX = (b) => b.x + b.width / 2;

// keyRows: the distinct rows the six Radio keys occupy, top to bottom, each
// with the number of tiles in it.
async function keyRows(page) {
  const tiles = page.locator('#view-box #presets > .preset');
  await expect(tiles).toHaveCount(6);
  const tops = await tiles.evaluateAll((els) => els.map((e) => Math.round(e.getBoundingClientRect().top)));
  const rows = new Map();
  for (const y of tops) rows.set(y, (rows.get(y) || 0) + 1);
  return [...rows.entries()].sort((a, b) => a[0] - b[0]).map(([, n]) => n);
}

for (const [scName, sc] of Object.entries(SCENARIOS)) {
  test.describe(`wide window, UI 2.0 preview, ${scName}`, () => {
    test.use({ ui2: true, scale: '1', fakeClock: true, scenario: sc });

    for (const width of [1440, 1920]) {
      test(`${width}: the title has its own line, the link is in the Now Playing zone`, async ({ app }) => {
        const { page } = app;
        test.skip(test.info().project.name !== 'desktop', 'the viewport is set here: one project is enough');
        await page.setViewportSize({ width, height: width === 1920 ? 1032 : 740 });
        await prepare(page);
        await waitForTitleSwap(page);
        await noHorizontalOverflow(page);
        await mainFitsX(page);
        await playerGeometry(page);
        await titleOwnLine(page);
      });
    }

    test('1920: the transport is centred and the volume slider keeps its travel', async ({ app }) => {
      const { page } = app;
      test.skip(test.info().project.name !== 'desktop', 'the viewport is set here: one project is enough');
      await page.setViewportSize({ width: 1920, height: 1032 });
      await prepare(page);
      await waitForTitleSwap(page);
      const player = await page.locator('#ui2Player').boundingBox();
      const transport = await page.locator('#ui2Player .ui2-player-transport').boundingBox();
      const pause = await page.locator('#ui2Player #pauseBtn').boundingBox();
      const msg = JSON.stringify({ player, transport, pause });
      expect(Math.abs(centreX(transport) - centreX(player)), `the transport is off the player's centre: ${msg}`).toBeLessThanOrEqual(4);
      // Centred against the transport's round buttons, not top-aligned.
      const now = await page.locator('#ui2Player .ui2-player-now').boundingBox();
      expect(Math.abs((now.y + now.height / 2) - (pause.y + pause.height / 2)), `the Now Playing zone is not centred on the transport: ${JSON.stringify(now)}`).toBeLessThanOrEqual(2);
      // The right zone ends at the player's right edge.
      const side = await page.locator('#ui2Player .ui2-player-side').boundingBox();
      expect(player.x + player.width - (side.x + side.width), `the right zone does not reach the right edge: ${JSON.stringify(side)}`).toBeLessThanOrEqual(24);
      const slider = page.locator(scName === 'grouped' ? '#ui2Player #ui2GroupVolSlot input[type="range"]' : '#ui2Player #musicVolume');
      await expect(slider).toBeVisible();
      const s = await slider.boundingBox();
      expect(s.width, `the volume slider stretches: ${JSON.stringify(s)}`).toBeLessThanOrEqual(200);
      expect(s.width, `the volume slider is squeezed: ${JSON.stringify(s)}`).toBeGreaterThanOrEqual(120);
    });
  });
}

test.describe('wide window, UI 2.0 preview, the Radio keys', () => {
  test.use({ ui2: true, scale: '1', fakeClock: true });

  const rows = [3, 3];
  for (const [width, height] of [[1920, 1032], [1440, 900], [1280, 800]]) {
    test(`${width}: two rows of three`, async ({ app }) => {
      const { page } = app;
      test.skip(test.info().project.name !== 'desktop', 'the viewport is set here: one project is enough');
      await page.setViewportSize({ width, height });
      await prepare(page);
      await expect(page.locator(LOADED.box).first()).toBeVisible();
      expect(await keyRows(page)).toEqual(rows);
      await mainFitsX(page);
      // The grid is as wide as the search row under it: both take the content
      // column, which fills the window (until 2026-12-06 the keys stopped at
      // 1120px and the search row went on past them; until 2026-12-20 the
      // column stopped at 1480px and left a strip empty on the right).
      const grid = await page.locator('#view-box #presets').boundingBox();
      const bar = await page.locator('#view-box .ui2-radio-bar .search-input-row').boundingBox();
      expect(Math.abs(grid.width - bar.width), `the key grid and the search row differ: ${JSON.stringify({ grid, bar })}`).toBeLessThanOrEqual(2);
      expect(grid.x + grid.width, `the key grid leaves the window's right side empty: ${JSON.stringify(grid)}`).toBeGreaterThanOrEqual(width - 60);
      // The second tab (keys pressed twice) follows the same rule.
      const twice = page.locator('#presetRowTabs [role="tab"]').nth(1);
      await expect(twice).toBeVisible();
      await twice.click();
      await expect(twice).toHaveAttribute('aria-selected', 'true');
      await page.clock.runFor(1_000);
      expect(await keyRows(page)).toEqual(rows);
    });
  }
});

// The app's default window (desktop, 1240 x 740) and its smallest one
// (desktop-min, 1000 x 536), #1587: the volume stays usable (the slider
// keeps at least 120px, so 80px of track beyond even a large thumb), its
// level is never cut and keeps room for "100" so nothing beside it moves,
// minus and plus sit at the same distance from the slider, and the Radio
// page's last line ("Station missing? Add it yourself") is never cut by the
// player: in the default window it shows whole without scrolling, in the
// smallest once the page is scrolled to its end.
const right = (b) => b.x + b.width;

for (const [scName, sc] of Object.entries(SCENARIOS)) {
  test.describe(`default and smallest window, UI 2.0 preview, ${scName}`, () => {
    test.use({ ui2: true, scale: '1', fakeClock: true, scenario: sc });

    test('the volume slider keeps its track, the level is whole, minus and plus are even', async ({ app }) => {
      const { page } = app;
      await prepare(page);
      await waitForTitleSwap(page);
      const player = await page.locator('#ui2Player').boundingBox();
      const slider = page.locator(scName === 'grouped' ? '#ui2Player #ui2GroupVolSlot input[type="range"]' : '#ui2Player #musicVolume');
      await expect(slider).toBeVisible();
      const s = await slider.boundingBox();
      expect(s.width, `the volume slider is squeezed: ${JSON.stringify(s)}`).toBeGreaterThanOrEqual(120);
      expect(right(s), `the volume slider leaves the player: ${JSON.stringify(s)}`).toBeLessThanOrEqual(right(player) + 0.5);
      if (scName === 'grouped') return; // grouped, the speaker's own level, minus and plus live in Levels
      const val = page.locator('#ui2Player #musicVolumeVal');
      const parts = async () => ({
        down: await page.locator('#ui2Player #volDown').boundingBox(),
        slider: await slider.boundingBox(),
        up: await page.locator('#ui2Player #volUp').boundingBox(),
        val: await val.boundingBox(),
        fits: await val.evaluate((el) => el.scrollWidth <= el.clientWidth + 0.5),
      });
      const p = await parts();
      const msg = JSON.stringify(p);
      expect(p.fits, `the level is cut: ${msg}`).toBe(true);
      expect(right(p.val), `the level leaves the player: ${msg}`).toBeLessThanOrEqual(right(player) + 0.5);
      const before = p.slider.x - right(p.down);
      const after = p.up.x - right(p.slider);
      expect(Math.abs(before - after), `minus and plus are not even around the slider: ${msg}`).toBeLessThanOrEqual(1);
      // "100" takes no more room than the level shown now: nothing moves.
      await val.evaluate((el) => { el.textContent = '100'; });
      const q = await parts();
      expect(q.fits, `"100" is cut: ${JSON.stringify(q)}`).toBe(true);
      for (const k of ['down', 'slider', 'up', 'val']) {
        expect(Math.abs(q[k].x - p[k].x), `${k} moves when the level reads 100: ${JSON.stringify({ p, q })}`).toBeLessThanOrEqual(0.5);
      }
    });

    test('"Station missing? Add it yourself" is never cut by the player', async ({ app }) => {
      const { page } = app;
      await prepare(page);
      await waitForTitleSwap(page);
      const line = page.locator('#view-box #addStationBox > summary');
      await expect(line).toBeVisible();
      const whole = async () => {
        const l = await line.boundingBox();
        const m = await page.locator('#ui2Main').boundingBox();
        const pl = await page.locator('#ui2Player').boundingBox();
        return { ok: l.y >= m.y - 0.5 && l.y + l.height <= m.y + m.height + 0.5 && l.y + l.height <= pl.y + 0.5, l, m, pl };
      };
      if (test.info().project.name === 'desktop') {
        const w = await whole();
        expect(w.ok, `the line is cut in the default window, unscrolled: ${JSON.stringify(w)}`).toBe(true);
      }
      await page.locator('#ui2Main').evaluate((el) => { el.scrollTop = el.scrollHeight; });
      const w = await whole();
      expect(w.ok, `the line is cut at the end of the page: ${JSON.stringify(w)}`).toBe(true);
    });
  });
}
