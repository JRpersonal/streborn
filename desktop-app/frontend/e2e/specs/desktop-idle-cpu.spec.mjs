// desktop-idle-cpu: an app that sits open and idle must leave the webview
// idle too (#2227: macOS showed the WebKit GPU process at 24 % and the page at
// 14 % with nothing happening on the keys view).
//
// What was measured in this harness (Chromium, 20 s idle, the probe's numbers
// are in the PR): the "new feature" dots on the tabs pulsed a box-shadow
// forever, so the page painted and committed a frame 60 times a second for as
// long as one of those tabs had not been visited; the now-playing marquee
// animated `left` and laid the page out every frame. The status polls
// themselves cost next to nothing.
//
// Pinned here:
//   1. the key grid is not rebuilt by the polls while nothing changes;
//   2. no infinite animation runs while the window is in the background
//      (blurred or hidden), spinners excepted;
//   2b. the title marquee runs three loops and then parks, it never loops on;
//   2c. it only scrolls while the speaker plays: a pause parks it at once and
//       a resume of the same title keeps it parked; a title that arrived
//       while paused gets its loops when the music starts;
//   2d. it moves with left in whole-pixel steps, except on a Mac, where it
//       moves with transform and parks with no translation left over;
//   3. the "new" dot's pulse animates only transform and opacity, which the
//      compositor runs without repainting the page.

import { test, expect } from '../fixtures.mjs';
import { settle, runFor } from '../helpers/clock.mjs';

const SETTLE_MS = 30_000;
const IDLE_MS = 120_000;

// A long running title, so the now-playing line marquees.
const LONG_TITLE = 'A Very Long Artist Name Featuring Somebody Else - An Extremely Long Song Title (Extended Radio Edit Remastered)';

// observeGrid counts every DOM mutation inside the key grid from now on.
function observeGrid(page) {
  return page.evaluate(() => {
    const grid = document.getElementById('presets');
    window.__gridMut = [];
    new MutationObserver((recs) => {
      for (const r of recs) {
        const t = r.target.nodeType === 1 ? r.target : r.target.parentElement;
        window.__gridMut.push(`${r.type}${r.attributeName ? ':' + r.attributeName : ''} @ ${t ? t.className : '?'}`);
      }
    }).observe(grid, { subtree: true, childList: true, attributes: true, characterData: true });
  });
}

// runningInfinite lists the decorative CSS animations that are running and
// rendered, by animation name: the infinite ones, and the title marquee, which
// runs three loops (marquee.js) and then parks.
function runningInfinite(page) {
  return page.evaluate(() => document.getAnimations()
    .filter((a) => a.playState === 'running')
    .filter((a) => a.effect && (a.effect.getComputedTiming().iterations === Infinity || a.animationName === 'track-marquee'))
    .filter((a) => { const t = a.effect.target; return t && t.getClientRects().length > 0; })
    .map((a) => a.animationName || String(a.id || 'anim')));
}

for (const ui2 of [false, true]) {
  test.describe(`${ui2 ? 'UI 2.0' : 'classic'} layout`, () => {
    test.describe('polls leave the keys alone', () => {
      test.use({ ui2, fakeClock: true });

      test('two idle minutes of polls do not touch the key grid', async ({ app, mock }) => {
        const { page } = app;
        await settle(page, SETTLE_MS);
        await expect(page.locator('#presets .preset').first()).toBeVisible();
        await observeGrid(page);
        await mock.resetCalls();
        await runFor(page, IDLE_MS);
        // The polls did run (otherwise "no change" proves nothing).
        expect(await mock.count('Status')).toBeGreaterThan(4);
        expect(await page.evaluate(() => window.__gridMut)).toEqual([]);
      });
    });

    test.describe('background window', () => {
      test.use({
        ui2,
        reducedMotion: 'no-preference',
        scenario: { bindings: { StreamTitleInfo: { value: { title: LONG_TITLE, swapped: false } } } },
      });

      test('decorative animations run in front and stop in the background', async ({ app }) => {
        const { page } = app;
        // The dots of the tabs not yet visited pulse, the long title scrolls.
        await expect(page.locator('.nav-newdot:visible').first()).toBeVisible();
        await expect(page.locator('.status-bar .track-inner.scrolling')).toBeVisible({ timeout: 10_000 });
        await page.evaluate(() => window.dispatchEvent(new Event('focus')));
        await expect.poll(() => runningInfinite(page)).toEqual(expect.arrayContaining(['navDotPulse', 'track-marquee']));

        // The window goes to the background: nothing decorative keeps running.
        await page.evaluate(() => window.dispatchEvent(new Event('blur')));
        await expect.poll(() => runningInfinite(page)).toEqual([]);
        // The title then shows its start, not a frame from mid-scroll.
        expect(await page.locator('.status-bar .track-inner').evaluate((el) => getComputedStyle(el).left)).toBe('0px');

        // Back in front, it all runs again.
        await page.evaluate(() => window.dispatchEvent(new Event('focus')));
        await expect.poll(() => runningInfinite(page)).toEqual(expect.arrayContaining(['navDotPulse', 'track-marquee']));
      });

      test('the title marquee runs three loops at about 30 px/s, then parks with "…"', async ({ app }) => {
        const { page } = app;
        const inner = page.locator('.status-bar .track-inner');
        await expect(inner).toHaveClass(/scrolling/, { timeout: 10_000 });
        // The full title is the line's tooltip.
        await expect(page.locator('.status-bar .now')).toHaveAttribute('title', new RegExp(LONG_TITLE.slice(0, 20)));
        const timing = await inner.evaluate((el) => {
          const a = el.getAnimations().find((x) => x.animationName === 'track-marquee');
          const t = a.effect.getComputedTiming();
          const props = new Set();
          for (const kf of a.effect.getKeyframes()) {
            for (const k of Object.keys(kf)) {
              if (!['offset', 'computedOffset', 'easing', 'composite'].includes(k)) props.add(k);
            }
          }
          return { iterations: t.iterations, loopMs: t.duration, scroll: parseFloat(el.style.getPropertyValue('--track-scroll')), props: [...props].sort() };
        });
        // Off a Mac the line moves with left in whole-pixel steps, never with
        // transform (ClearType; the Mac path is pinned at the end of this file).
        await expect(page.locator('html')).not.toHaveClass(/platform-mac/);
        expect(timing.props).toEqual(['left']);
        expect(timing.iterations).toBe(3);
        // 2 s hold + the run at 30 px/s + 1.5 s hold.
        expect(timing.loopMs).toBeCloseTo((3.5 + timing.scroll / 30) * 1000, -2);
        // Jump to the end of the third loop: the line stands at its start with "…".
        await inner.evaluate((el) => {
          const a = el.getAnimations().find((x) => x.animationName === 'track-marquee');
          a.finish();
        });
        await expect(inner).toHaveClass(/parked/);
        await expect(inner).not.toHaveClass(/scrolling/);
        const parked = await inner.evaluate((el) => ({ left: getComputedStyle(el).left, ellipsis: getComputedStyle(el).textOverflow, cut: el.scrollWidth > el.clientWidth }));
        expect(parked).toEqual({ left: '0px', ellipsis: 'ellipsis', cut: true });
        expect(await runningInfinite(page)).not.toContain('track-marquee');
      });

      test('a pause parks the scrolling title at once, and a resume keeps it parked', async ({ app }) => {
        const { page } = app;
        const inner = page.locator('.status-bar .track-inner');
        await expect(inner).toHaveClass(/scrolling/, { timeout: 10_000 });
        await page.locator('#pauseBtn').click();
        await expect(page.locator('.status-bar')).toHaveClass(/status-idle/, { timeout: 15_000 });
        await expect(inner).toHaveClass(/parked/);
        await expect(inner).not.toHaveClass(/scrolling/);
        expect(await runningInfinite(page)).not.toContain('track-marquee');
        // The full title stays the line's tooltip.
        await expect(page.locator('.status-bar .now')).toHaveAttribute('title', new RegExp(LONG_TITLE.slice(0, 20)));
        await page.locator('#pauseBtn').click();
        await expect(page.locator('.status-bar')).toHaveClass(/status-play/, { timeout: 15_000 });
        await expect(inner).toHaveClass(/parked/);
        expect(await runningInfinite(page)).not.toContain('track-marquee');
      });

      test('a new title that arrives while paused stays parked, and gets its loops once the music plays', async ({ app }) => {
        const { page } = app;
        const inner = page.locator('.status-bar .track-inner');
        await expect(inner).toHaveClass(/scrolling/, { timeout: 10_000 });
        await page.locator('#pauseBtn').click();
        await expect(page.locator('.status-bar')).toHaveClass(/status-idle/, { timeout: 15_000 });
        await expect(inner).toHaveClass(/parked/);
        // While paused the speaker reports another station: a new line.
        await page.evaluate(() => {
          const st = window.__strMock.state;
          for (const h of Object.keys(st.playing)) {
            if (st.playing[h] === 'PAUSE_STATE') st.item[h] = { ...(st.item[h] || {}), name: 'Another Station With A Name' };
          }
        });
        await expect(page.locator('.status-bar .now')).toHaveAttribute('title', /Another Station/, { timeout: 15_000 });
        await expect(inner).toHaveClass(/parked/);
        await expect(inner).not.toHaveClass(/scrolling/);
        await page.locator('#pauseBtn').click();
        await expect(page.locator('.status-bar')).toHaveClass(/status-play/, { timeout: 15_000 });
        await expect(inner).toHaveClass(/scrolling/);
      });

      test('the new-feature dot pulses on the compositor only', async ({ app }) => {
        const { page } = app;
        await expect(page.locator('.nav-newdot:visible').first()).toBeVisible();
        const props = await page.evaluate(() => {
          const out = new Set();
          for (const a of document.getAnimations()) {
            if (a.animationName !== 'navDotPulse') continue;
            for (const kf of a.effect.getKeyframes()) {
              for (const k of Object.keys(kf)) {
                if (!['offset', 'computedOffset', 'easing', 'composite'].includes(k)) out.add(k);
              }
            }
          }
          return [...out].sort();
        });
        expect(props.length).toBeGreaterThan(0);
        for (const p of props) expect(['opacity', 'transform']).toContain(p);
      });
    });

  });
}

// On a Mac the marquee moves with transform, not left (marquee.js): macOS
// draws text without ClearType, so a transform keeps it sharp there and the
// compositor moves it without laying the page out. The rest of this file runs
// on the default (Windows/Linux) path; here the window says it is a Mac.
const MAC_UA = 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko)';

test.describe('on a Mac', () => {
  test.use({
    userAgent: MAC_UA,
    reducedMotion: 'no-preference',
    scenario: { bindings: { StreamTitleInfo: { value: { title: LONG_TITLE, swapped: false } } } },
  });

  test('the title scrolls with transform at the same pace, and parks at its start', async ({ app }) => {
    const { page } = app;
    await expect(page.locator('html')).toHaveClass(/platform-mac/);
    const inner = page.locator('.status-bar .track-inner');
    await expect(inner).toHaveClass(/scrolling/, { timeout: 10_000 });
    const run = await inner.evaluate((el) => {
      const a = el.getAnimations().find((x) => x.animationName === 'track-marquee');
      const props = new Set();
      for (const kf of a.effect.getKeyframes()) {
        for (const k of Object.keys(kf)) {
          if (!['offset', 'computedOffset', 'easing', 'composite'].includes(k)) props.add(k);
        }
      }
      const t = a.effect.getComputedTiming();
      // Half way through the first loop's run (2 s hold, then 30 px/s).
      const scroll = parseFloat(el.style.getPropertyValue('--track-scroll'));
      a.pause();
      a.currentTime = 2000 + (scroll / 30) * 500;
      const cs = getComputedStyle(el);
      const mid = { left: cs.left, transform: cs.transform, willChange: cs.willChange };
      a.play();
      return { props: [...props].sort(), iterations: t.iterations, loopMs: t.duration, scroll, mid };
    });
    expect(run.props).toEqual(['transform']);
    expect(run.iterations).toBe(3);
    expect(run.loopMs).toBeCloseTo((3.5 + run.scroll / 30) * 1000, -2);
    // Mid-run the line is translated about half its overflow, left untouched.
    expect(run.mid.left).toBe('0px');
    expect(run.mid.willChange).toBe('auto');
    const tx = Number(run.mid.transform.replace(/^matrix\(/, '').split(',')[4]);
    expect(Math.abs(tx + run.scroll / 2)).toBeLessThan(2);

    // The background pause leaves no translation behind.
    await page.evaluate(() => window.dispatchEvent(new Event('blur')));
    await expect.poll(() => runningInfinite(page)).toEqual([]);
    expect(await inner.evaluate((el) => getComputedStyle(el).transform)).toBe('none');
    await page.evaluate(() => window.dispatchEvent(new Event('focus')));
    await expect.poll(() => runningInfinite(page)).toContain('track-marquee');

    // After the third loop it parks at its start with "…", nothing translated.
    await inner.evaluate((el) => el.getAnimations().find((x) => x.animationName === 'track-marquee').finish());
    await expect(inner).toHaveClass(/parked/);
    const parked = await inner.evaluate((el) => {
      const cs = getComputedStyle(el);
      return { left: cs.left, transform: cs.transform, willChange: cs.willChange, ellipsis: cs.textOverflow, cut: el.scrollWidth > el.clientWidth };
    });
    expect(parked).toEqual({ left: '0px', transform: 'none', willChange: 'auto', ellipsis: 'ellipsis', cut: true });
  });
});
