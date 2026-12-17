// The key tiles on the UI 2.0 preview's Radio page (ui2radio.css): the
// station's picture and name are sized for the tile (Jens, 2026-12-06: "the
// logo and the station's name should be bigger, a lot of room is lost on the
// tiles"), and the keys take the content column's whole width, the same as
// the search row under them, at every window size (in full screen the keys
// stopped at 1120px while the search row went on to 1432px). Checked in the
// smallest window, the default one and full screen, at text size 3, on the
// second row of keys, and with a station name too long for two lines.
//
//   E2E_PORT=4197 npx playwright test specs/desktop-ui2-key-tiles.spec.mjs --project=desktop
//   E2E_SHOTS=<dir> also saves the page at 1240 and 1920 in the dark and the light theme.

import { test, expect } from '../fixtures.mjs';
import { PRESETS, PRESETS_ROW2 } from '../../testkit/demo-data.mjs';

const SHOTS = process.env.E2E_SHOTS || '';
const LONG = 'Deutschlandfunk Kultur Klassik und Jazz am Abend mit sehr langem Sendernamen';
const KEYS = [...PRESETS.map((p) => (p.slot === 4 ? { ...p, name: LONG } : p)), ...PRESETS_ROW2];

test.use({ ui2: true, scenario: { presets: { livingRoom: KEYS } } });

const tiles = (page) => page.locator('#presets .preset');

// measure reads the boxes in CSS pixels of the page's own scale: the text
// size zooms the body, so every length is divided by that zoom.
async function measure(page) {
  return page.evaluate(() => {
    const zoom = parseFloat(getComputedStyle(document.body).zoom) || 1;
    const box = (el) => {
      const r = el.getBoundingClientRect();
      return { left: r.left / zoom, right: r.right / zoom, width: r.width / zoom, height: r.height / zoom };
    };
    const one = (sel) => document.querySelector(sel);
    const main = one('.ui2-main');
    const tileEls = [...document.querySelectorAll('#presets .preset')];
    return {
      grid: box(one('#presets')),
      bar: box(one('.ui2-radio-bar .search-input-row')),
      add: box(one('#addStationBox')),
      logos: [...document.querySelectorAll('#presets .preset-logo')].map((img) => {
        const b = box(img);
        return { w: Math.round(b.width), h: Math.round(b.height) };
      }),
      nameSize: parseFloat(getComputedStyle(one('#presets .preset .name')).fontSize),
      metaSize: parseFloat(getComputedStyle(one('#presets .preset .preset-state')).fontSize),
      numSize: parseFloat(getComputedStyle(one('#presets .preset .num')).fontSize),
      mainOverflow: main.scrollWidth - main.clientWidth,
      pageOverflow: document.documentElement.scrollWidth - document.documentElement.clientWidth,
      // A tile whose content runs out of it (it clips, so it would be cut).
      tileOverflow: tileEls.filter((t) => t.scrollWidth > t.clientWidth + 1).map((t) => t.dataset.slot),
      // Every key's words end inside its tile.
      textOut: tileEls.filter((t) => {
        const tr = t.getBoundingClientRect();
        return [...t.querySelectorAll('.name, .num')].some((e) => e.getBoundingClientRect().right > tr.right + 1);
      }).map((t) => t.dataset.slot),
      columns: getComputedStyle(one('#presets')).gridTemplateColumns.split(' ').length,
    };
  });
}

async function ready(page) {
  await expect(tiles(page)).toHaveCount(6);
  await expect(page.locator('.ui2-radio-bar .search-input-row')).toBeVisible();
}

function expectOneColumn(m) {
  // The keys, the search row and the "Station missing?" line share one width.
  expect(Math.abs(m.grid.width - m.bar.width), `grid ${m.grid.width} vs search row ${m.bar.width}`).toBeLessThanOrEqual(2);
  expect(Math.abs(m.grid.left - m.bar.left)).toBeLessThanOrEqual(2);
  expect(Math.abs(m.grid.right - m.add.right)).toBeLessThanOrEqual(2);
  // Three keys a row, as on the speaker, and nothing wider than the window.
  expect(m.columns).toBe(3);
  expect(m.mainOverflow).toBeLessThanOrEqual(0);
  expect(m.pageOverflow).toBeLessThanOrEqual(0);
  expect(m.tileOverflow).toEqual([]);
  expect(m.textOut).toEqual([]);
}

// The name is 14px and 16px from a 1440px window on (#2361); the picture
// still goes by the grid: 40px in the smallest window, so the name has room
// beside it, 48px from about 1060px, 56px in full screen.
const WINDOWS = [
  { width: 1000, height: 700, logo: 40, name: 14 },
  { width: 1240, height: 740, logo: 48, name: 14 },
  { width: 1439, height: 900, logo: 48, name: 14 },
  { width: 1440, height: 900, logo: 48, name: 16 },
  { width: 1920, height: 1080, logo: 56, name: 16 },
];

for (const win of WINDOWS) {
  test.describe(`${win.width} x ${win.height}`, () => {
    test.use({ viewport: { width: win.width, height: win.height } });

    test('the keys and the search row share the width, and the tiles show a bigger picture and name', async ({ app }) => {
      const { page } = app;
      await ready(page);
      const m = await measure(page);
      expectOneColumn(m);
      // Every key's picture is the same square (#2229), bigger than the old 32px.
      expect(new Set(m.logos.map((l) => `${l.w}x${l.h}`))).toEqual(new Set([`${win.logo}x${win.logo}`]));
      expect(m.nameSize).toBe(win.name);
      expect(m.metaSize).toBeGreaterThanOrEqual(12);
      // "Key n" stays the small label over the station.
      expect(m.numSize).toBeLessThan(m.nameSize);
      // The long name stops after two lines.
      const long = tiles(page).nth(3).locator('.name');
      await expect(long).toHaveText(LONG);
      const lines = await long.evaluate((el) => Math.round(el.clientHeight / parseFloat(getComputedStyle(el).lineHeight)));
      expect(lines).toBe(2);
    });

    test('the second row of keys looks the same', async ({ app }) => {
      const { page } = app;
      await ready(page);
      const once = await measure(page);
      await page.locator('#presetRowTab2').click();
      await expect(page.locator('#presetRowTab2')).toHaveAttribute('aria-selected', 'true');
      await expect(page.locator('#presets .preset.row2').first()).toBeVisible();
      const twice = await measure(page);
      expectOneColumn(twice);
      expect(twice.grid.width).toBeCloseTo(once.grid.width, 0);
      expect(twice.logos[0]).toEqual(once.logos[0]);
      expect(twice.nameSize).toBe(once.nameSize);
    });
  });
}

test.describe('text size 3', () => {
  test.use({ scale: '3' });

  for (const win of [{ width: 1000, height: 700 }, { width: 1240, height: 740 }, { width: 1920, height: 1080 }]) {
    test(`${win.width} x ${win.height}: one width, nothing clipped, no sideways scrolling`, async ({ app }) => {
      const { page } = app;
      await page.setViewportSize(win);
      await ready(page);
      const m = await measure(page);
      expectOneColumn(m);
      // A narrow grid keeps the picture smaller so the name has room beside it.
      expect(m.logos[0].w).toBeGreaterThanOrEqual(40);
      expect(m.logos[0].w).toBe(m.logos[0].h);
    });
  }
});

// #2361: a long name showed only 15 characters on its first line in the
// smallest window, 12 at a larger text size, and Extra large came out smaller
// than Large because the grid-width step fought the text size's zoom. Now the
// name's size steps by the window, so Normal < Large < Extra large on screen
// at every window, by the setting's own 1.15 and 1.30. The 20 characters at
// 1000px also hold on Linux (CI), whose Arial-wide font needs about 143px for
// "- TOP 100 - DJ Charts": the smallest window's narrow-grid step (40px
// picture, 8px gap) gives the name 153px there; with the 48px picture it had
// 141px and broke after "DJ", 15 characters.
const DJ = '- TOP 100 - DJ Charts - / - REMIX DEEJAY Radio';
const SCALES = [['Normal', ''], ['Large', 'a11y-scale-l'], ['Extra large', 'a11y-scale-xl']];

test.describe('the name at every text size (#2361)', () => {
  test.use({ scenario: { presets: { livingRoom: PRESETS.map((p) => (p.slot === 1 ? { ...p, name: DJ } : p)) } } });

  for (const win of [{ width: 1000, height: 700, line1: 20 }, { width: 1240, height: 740, line1: 30 }, { width: 1920, height: 1080, line1: 40 }]) {
    test(`${win.width} x ${win.height}: each size is larger on screen than the one before, and Normal shows more of the name`, async ({ app }) => {
      const { page } = app;
      await page.setViewportSize(win);
      await ready(page);
      const name = tiles(page).first().locator('.name');
      await expect(name).toHaveText(DJ);
      // The full name stays in the tooltip, first, before the key's details.
      await expect(name).toHaveAttribute('title', new RegExp('^' + DJ.replace(/[.*+?^${}()|[\]\\]/g, '\\$&') + '\\n'));
      const seen = [];
      for (const [label, cls] of SCALES) {
        await page.evaluate((c) => {
          const el = document.documentElement;
          el.classList.remove('a11y-scale-l', 'a11y-scale-xl');
          if (c) el.classList.add(c);
        }, cls);
        const m = await name.evaluate((el) => {
          const cs = getComputedStyle(el);
          const zoom = parseFloat(getComputedStyle(document.body).zoom) || 1;
          // Characters on the first line: where the first glyph below it starts.
          const tn = el.firstChild;
          const r = document.createRange();
          const topOf = (i) => { r.setStart(tn, i); r.setEnd(tn, i + 1); return r.getClientRects()[0].top; };
          const first = topOf(0);
          let line1 = tn.textContent.length;
          for (let i = 1; i < tn.textContent.length; i++) if (topOf(i) > first + 2) { line1 = i; break; }
          return { onScreen: parseFloat(cs.fontSize) * zoom, weight: cs.fontWeight, line1, lines: Math.round(el.clientHeight / parseFloat(cs.lineHeight)) };
        });
        expect(m.weight, label).toBe('600');
        expect(m.lines, label).toBeLessThanOrEqual(2);
        seen.push({ label, ...m });
      }
      const [normal, large, xl] = seen;
      expect(normal.line1, JSON.stringify(seen)).toBeGreaterThanOrEqual(win.line1);
      expect(large.onScreen / normal.onScreen).toBeCloseTo(1.15, 2);
      expect(xl.onScreen / normal.onScreen).toBeCloseTo(1.30, 2);
    });
  }
});

test.describe('the classic layout', () => {
  test.use({ ui2: false });

  test('keeps its 32px pictures and 14px names', async ({ app }) => {
    const { page } = app;
    await expect(tiles(page)).toHaveCount(6);
    const logo = await page.locator('#presets .preset-logo').first().boundingBox();
    expect(Math.round(logo.width)).toBe(32);
    await expect(page.locator('#presets .preset .name').first()).toHaveCSS('font-size', '14px');
  });
});

if (SHOTS) {
  for (const theme of ['dark', 'light']) {
    for (const vp of [{ width: 1240, height: 740 }, { width: 1920, height: 1080 }]) {
      test.describe(`shots ${theme} ${vp.width}`, () => {
        test.use({ theme, viewport: vp, scenario: { presets: { livingRoom: [...PRESETS, ...PRESETS_ROW2] } } });

        test(`saves the Radio page (${theme}, ${vp.width})`, async ({ app }) => {
          const { page } = app;
          await ready(page);
          await expect.poll(() => page.locator('#presets .preset-logo').evaluateAll((imgs) => imgs.every((i) => i.complete))).toBe(true);
          await page.evaluate(() => document.activeElement && document.activeElement.blur());
          await page.screenshot({ path: `${SHOTS}/ui2-key-tiles-${theme}-${vp.width}.png`, animations: 'disabled' });
        });
      });
    }
  }
}
