// desktop-footer-dots (discussion #1587): "Version 1.23.0", its arrow and "Save
// diagnostic logs" at the foot of the UI 2.0 sidebar ran together without the
// dot that stands between the entries of the classic footer. Both now have a
// dot between two neighbours of a line, and none where a line starts or ends,
// in long languages, right to left and with the largest text.
//
//   E2E_PORT=4191 npx playwright test specs/desktop-footer-dots.spec.mjs

import { test, expect } from '../fixtures.mjs';

const SIZES = [[1000, 536], [1240, 740], [1700, 900]];

// For every entry: does it share a line with the one before it, and is its dot
// on screen (inside the row's clip, between the two), and is it cut in full
// where the entry starts a line?
function readDots({ row, items }) {
  const box = document.querySelector(row);
  const rtl = getComputedStyle(box).direction === 'rtl';
  const zoom = Number(getComputedStyle(document.body).zoom) || 1;
  // [start, end] in reading direction, so both directions compare alike.
  const span = (r) => (rtl ? [-r.right, -r.left] : [r.left, r.right]);
  const clip = getComputedStyle(box).clipPath.match(/^inset\((-?[\d.]+)px(?: (-?[\d.]+)px)?\)$/);
  const clipX = Number(clip[2] ?? clip[1]) * zoom;
  const edge = span(box.getBoundingClientRect())[0] + clipX;
  const els = [...document.querySelectorAll(items)];
  return els.slice(1).map((el, i) => {
    const r = el.getBoundingClientRect();
    const prev = els[i].getBoundingClientRect();
    const dot = getComputedStyle(el, '::before');
    // The dot stands in the middle of its box, which the sidebar makes as
    // wide as the space it splits.
    const width = parseFloat(dot.width) * zoom;
    const boxEnd = span(r)[0] + r.width - parseFloat(dot.insetInlineEnd) * zoom;
    const half = Math.min(width, 5 * zoom) / 2;
    const start = boxEnd - width / 2 - half;
    const end = boxEnd - width / 2 + half;
    // Space from the arrow's end (or the text before) to the dot, and from
    // the dot to the first letter.
    const arrow = getComputedStyle(els[i], '::after');
    const before = arrow.position === 'absolute' ? span(prev)[1] - parseFloat(arrow.insetInlineEnd) * zoom : null;
    const letter = span(r)[0] + parseFloat(getComputedStyle(el).paddingInlineStart) * zoom;
    return {
      text: el.textContent,
      isDot: dot.content.startsWith('"\u00b7"') && dot.position === 'absolute' && parseFloat(dot.width) > 0,
      sameLine: r.top < prev.bottom - 2,
      between: start >= span(prev)[1] - 0.5 && start >= edge,
      cut: end <= edge + 0.5,
      sides: before === null ? null : [start - before, letter - end].map((v) => v / zoom),
    };
  });
}

function expectDots(dots) {
  expect(dots.length).toBeGreaterThan(0);
  for (const d of dots) {
    expect(d.isDot, d.text).toBe(true);
    expect(d.sameLine ? d.between : d.cut, `${d.text}, ${d.sameLine ? 'inside a line' : 'at a line start'}`).toBe(true);
  }
}

const SIDEBAR = { row: '#ui2Version', items: '#ui2AppVer, #ui2SaveLogs' };
const LINKS = { row: '.footer-right', items: '.footer-right > span' };
const ABOUT = { row: '.footer-left .footer-dots', items: '.footer-left .footer-dots > span' };

for (const appLocale of ['en', 'de', 'fr', 'fi', 'ar']) {
  for (const scale of ['1', '3']) {
    test.describe(`${appLocale}, text size ${scale}`, () => {
      test.use({ appLocale, scale });

      test.describe('UI 2.0', () => {
        test.use({ ui2: true });
        test('a dot between the version and Save diagnostic logs', async ({ app }) => {
          for (const [width, height] of SIZES) {
            await app.page.setViewportSize({ width, height });
            await expect(app.page.locator('#ui2AppVer')).toHaveText(/\d/);
            const dots = await app.page.evaluate(readDots, SIDEBAR);
            expectDots(dots);
            // The same space on both sides, and enough of it (#1587).
            const [left, right] = dots[0].sides;
            if (dots[0].sameLine) expect(left).toBeGreaterThanOrEqual(4);
            if (dots[0].sameLine) expect(Math.abs(left - right)).toBeLessThanOrEqual(1);
            // One line in English, whatever the system font: a second one
            // costs the speakers' list a row. Whether a longer language wraps
            // depends on the font.
            if (appLocale === 'en' && scale === '1') expect(dots[0].sameLine).toBe(true);
            if (process.env.SHOOT_DIR) await app.page.locator('#ui2Version').screenshot({ path: `${process.env.SHOOT_DIR}/sidebar-${appLocale}-${scale}-${width}.png` });
          }
        });
      });

      test('the classic footer has a dot between two links of a line only', async ({ app }) => {
        for (const [width, height] of SIZES) {
          await app.page.setViewportSize({ width, height });
          await expect(app.page.locator('#footerShare')).toBeVisible();
          expectDots(await app.page.evaluate(readDots, LINKS));
          expectDots(await app.page.evaluate(readDots, ABOUT));
          if (process.env.SHOOT_DIR) await app.page.locator('#appFooter').screenshot({ path: `${process.env.SHOOT_DIR}/classic-${appLocale}-${scale}-${width}.png` });
        }
      });
    });
  }
}
