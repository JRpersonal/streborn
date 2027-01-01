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
//      compositor runs without repainting the page;
//   4. an idle window comes to rest on every view: once the few passes of the
//      decoration are over nothing is animated any more, shown or hidden, and
//      the page is laid out about once a second (the playing time) and no more.

import { test, expect } from '../fixtures.mjs';
import { settle, runFor } from '../helpers/clock.mjs';
import { NEXT_STATUS } from '../helpers/statuspoll.mjs';
import { openUi2View } from '../helpers/ui2nav.mjs';

const SETTLE_MS = 30_000;
const IDLE_MS = 120_000;

// The idle check: every view with a tab, how long each is watched, and what a
// window at rest may cost.
const VIEWS = ['box', 'recent', 'library', 'spotify', 'multiroom', 'settings', 'setup'];
const IDLE_SAMPLE_MS = 3_000;
const MAX_LAYOUTS_PER_S = 5;
const MAX_STYLES_PER_S = 25;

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

// runningDecor lists the CSS animations that are running and rendered, by
// animation name: the decoration, which runs a few passes and then rests, and
// anything that runs forever.
function runningDecor(page) {
  return page.evaluate(() => document.getAnimations()
    .filter((a) => a.playState === 'running')
    .filter((a) => a.effect && (a.effect.getComputedTiming().iterations === Infinity || ['track-marquee', 'navDotPulse'].includes(a.animationName)))
    .filter((a) => { const t = a.effect.target; return t && t.getClientRects().length > 0; })
    .map((a) => a.animationName || String(a.id || 'anim')));
}

// finishDecor jumps every animation that ends by itself to its end and lists
// what is left running.
function finishDecor(page) {
  return page.evaluate(() => {
    for (const a of document.getAnimations()) {
      if (a.effect.getComputedTiming().iterations !== Infinity) a.finish();
    }
    return document.getAnimations().filter((a) => a.playState === 'running').map((a) => a.animationName || 'transition');
  });
}

// idleCost watches the page do nothing for a while and says how often it was
// laid out and styled: "low", or the number per second. An animation the main
// thread has to run costs 60 a second and more.
async function idleCost(page, cdp) {
  const counts = async () => {
    const { metrics } = await cdp.send('Performance.getMetrics');
    return Object.fromEntries(metrics.map((m) => [m.name, m.value]));
  };
  const [before, from] = [await counts(), Date.now()];
  // Watched from outside: nothing in the page runs for the measurement.
  await expect.poll(() => Date.now() - from, { timeout: IDLE_SAMPLE_MS * 2, intervals: [250] }).toBeGreaterThan(IDLE_SAMPLE_MS);
  const [after, sec] = [await counts(), (Date.now() - from) / 1000];
  const rate = (name, max) => {
    const perSec = (after[name] - before[name]) / sec;
    return perSec < max ? 'low' : perSec;
  };
  return {
    layouts: rate('LayoutCount', MAX_LAYOUTS_PER_S),
    styles: rate('RecalcStyleCount', MAX_STYLES_PER_S),
    animations: await page.evaluate(() => document.getAnimations().filter((a) => a.playState === 'running').map((a) => a.animationName || 'transition')),
  };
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
        // Back and front once: both start over, however long the boot took.
        await page.evaluate(() => window.dispatchEvent(new Event('blur')));
        await page.evaluate(() => window.dispatchEvent(new Event('focus')));
        await expect.poll(() => runningDecor(page)).toEqual(expect.arrayContaining(['navDotPulse', 'track-marquee']));

        // The window goes to the background: nothing decorative keeps running.
        await page.evaluate(() => window.dispatchEvent(new Event('blur')));
        await expect.poll(() => runningDecor(page)).toEqual([]);
        // The title then shows its start, not a frame from mid-scroll.
        expect(await page.locator('.status-bar .track-inner').evaluate((el) => getComputedStyle(el).left)).toBe('0px');

        // Back in front, it all runs again.
        await page.evaluate(() => window.dispatchEvent(new Event('focus')));
        await expect.poll(() => runningDecor(page)).toEqual(expect.arrayContaining(['navDotPulse', 'track-marquee']));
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
        expect(await runningDecor(page)).not.toContain('track-marquee');
      });

      test('a pause parks the scrolling title at once, and a resume keeps it parked', async ({ app }) => {
        const { page } = app;
        const inner = page.locator('.status-bar .track-inner');
        await expect(inner).toHaveClass(/scrolling/, { timeout: 10_000 });
        await page.locator('#pauseBtn').click();
        await expect(page.locator('.status-bar')).toHaveClass(/status-idle/, { timeout: 15_000 });
        await expect(inner).toHaveClass(/parked/);
        await expect(inner).not.toHaveClass(/scrolling/);
        expect(await runningDecor(page)).not.toContain('track-marquee');
        // The full title stays the line's tooltip.
        await expect(page.locator('.status-bar .now')).toHaveAttribute('title', new RegExp(LONG_TITLE.slice(0, 20)));
        await page.locator('#pauseBtn').click();
        await expect(page.locator('.status-bar')).toHaveClass(/status-play/, { timeout: 15_000 });
        await expect(inner).toHaveClass(/parked/);
        expect(await runningDecor(page)).not.toContain('track-marquee');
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
        await expect(page.locator('.status-bar .now')).toHaveAttribute('title', /Another Station/, NEXT_STATUS);
        await expect(inner).toHaveClass(/parked/);
        await expect(inner).not.toHaveClass(/scrolling/);
        await page.locator('#pauseBtn').click();
        await expect(page.locator('.status-bar')).toHaveClass(/status-play/, { timeout: 15_000 });
        await expect(inner).toHaveClass(/scrolling/);
      });

      test('the new-feature dot pulses on the compositor only', async ({ app }) => {
        const { page } = app;
        await expect(page.locator('.nav-newdot:visible').first()).toBeVisible();
        await page.evaluate(() => window.dispatchEvent(new Event('blur')));
        await page.evaluate(() => window.dispatchEvent(new Event('focus')));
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

    test.describe('an idle window comes to rest', () => {
      test.use({
        ui2,
        reducedMotion: 'no-preference',
        scenario: {
          playing: { livingRoom: 'PLAY_STATE', bedroom: 'PLAY_STATE' },
          banners: { appUpdate: true },
          bindings: { StreamTitleInfo: { value: { title: LONG_TITLE, swapped: false } } },
        },
      });

      test('on every view: no animation left, next to no layout', async ({ app }) => {
        test.setTimeout(120_000);
        const { page } = app;
        // The update notice (8 s after boot) brings its sheen, the line its title.
        await expect(page.locator('.app-update-btn:visible').first()).toBeVisible({ timeout: 15_000 });
        await expect(page.locator('.status-bar .track-inner')).toHaveClass(/scrolling|parked/, { timeout: 10_000 });
        const cdp = await page.context().newCDPSession(page);
        await cdp.send('Performance.enable');
        for (const view of VIEWS) {
          await (ui2 ? openUi2View(page, view) : page.locator(`.tab-btn[data-view="${view}"]`).click());
          await expect(page.locator(`#view-${view}`)).toBeVisible();
          // Nothing endless, shown or hidden. The rest ends by itself: jump there.
          await expect.poll(() => finishDecor(page), { message: `${view}: animations at rest` }).toEqual([]);
          // A view that has just opened still loads; one that loops never gets
          // below the limits, however often it is watched.
          await expect.poll(() => idleCost(page, cdp), { message: `${view}: idle cost`, timeout: 20_000, intervals: [0] })
            .toEqual({ layouts: 'low', styles: 'low', animations: [] });
        }
      });
    });
  });
}

test.describe('the bars on the library track that plays', () => {
  test.use({ ui2: true, reducedMotion: 'no-preference', scenario: { playing: { livingRoom: 'PLAY_STATE' } } });

  test('move on the compositor only, and stand still after a few seconds', async ({ app }) => {
    const { page } = app;
    await openUi2View(page, 'library');
    const lib = page.locator('#view-library');
    await lib.locator('.lib2-folder', { hasText: 'Music' }).click();
    await lib.locator('.lib2-folder', { hasText: 'Evening Sessions' }).click();
    await lib.locator('.lib2-track .lib2-play').first().click();
    await expect(lib.locator('.lib2-track.is-now')).toHaveCount(1, { timeout: 15_000 });
    const bars = await lib.locator('.lib2-track.is-now .lib2-icon').evaluate((el) => el.getAnimations({ subtree: true }).map((a) => ({
      name: a.animationName,
      seconds: a.effect.getComputedTiming().activeDuration / 1000,
      props: [...new Set(a.effect.getKeyframes().flatMap((kf) => Object.keys(kf)))].filter((k) => !['offset', 'computedOffset', 'easing', 'composite'].includes(k)),
    })));
    expect(bars.map((b) => b.name).sort()).toEqual(['lib2-now-bar', 'lib2-now-bars']);
    for (const b of bars) {
      expect(b.props).toEqual(['transform']);
      expect(b.seconds).toBeLessThan(15);
    }
  });
});

test.describe('on a sharp screen (Windows at 200 % and up)', () => {
  test.use({
    ui2: true,
    deviceScaleFactor: 3,
    reducedMotion: 'no-preference',
    scenario: { bindings: { StreamTitleInfo: { value: { title: LONG_TITLE, swapped: false } } } },
  });

  test('the title scrolls with transform, without laying the page out', async ({ app }) => {
    const { page } = app;
    await expect(page.locator('html')).not.toHaveClass(/platform-mac/);
    const inner = page.locator('.status-bar .track-inner');
    await expect(inner).toHaveClass(/scrolling/, { timeout: 10_000 });
    const props = await inner.evaluate((el) => {
      const a = el.getAnimations().find((x) => x.animationName === 'track-marquee');
      return [...new Set(a.effect.getKeyframes().flatMap((kf) => Object.keys(kf)))]
        .filter((k) => !['offset', 'computedOffset', 'easing', 'composite'].includes(k));
    });
    expect(props).toEqual(['transform']);
  });
});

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
    await expect.poll(() => runningDecor(page)).toEqual([]);
    expect(await inner.evaluate((el) => getComputedStyle(el).transform)).toBe('none');
    await page.evaluate(() => window.dispatchEvent(new Event('focus')));
    await expect.poll(() => runningDecor(page)).toContain('track-marquee');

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
