// The now-playing area at large text sizes and in small windows (#1587): the
// link to the music services read "Musi…", the pause button lay on the title,
// the time and the link, and "stream starting" was cut. Nothing on it overlaps,
// runs out of its box or ends in an ellipsis but the title, which scrolls.
//
// Only the tight combinations run here. The words get the wider letters of a
// Mac's font, and the key the longest name it can have.
//
//   E2E_PORT=4193 npx playwright test specs/desktop-now-playing-fit.spec.mjs --project=desktop
//   E2E_SHOTS=<dir> also saves every combination.

import { test, expect } from '../fixtures.mjs';
import { settle, runFor } from '../helpers/clock.mjs';
import { KILL_ANIM } from '../helpers/a11y.mjs';
import { bundle } from '../helpers/i18n.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';
import { NOW, PANDORA_READY, auditNow, fromKey, play } from '../helpers/nowplaying.mjs';

const SHOTS = process.env.E2E_SHOTS || '';
const SMALL = [1000, 536];
const NAMED = /spotify|pandora|radio|tunein|library/;

const CASES = [
  { ui2: true, locale: 'en', scale: '1', sizes: [SMALL, [1000, 740], [1240, 740]], play: ['spotify playing', 'spotify starting', 'spotify paused'] },
  { ui2: true, locale: 'en', scale: '3', sizes: [SMALL, [1000, 740], [1240, 740]], play: ['spotify playing', 'spotify starting', 'pandora playing', 'radio playing', 'bluetooth'] },
  { ui2: true, locale: 'lv', scale: '1', sizes: [SMALL], play: ['spotify playing', 'spotify starting', 'library server gone'] },
  { ui2: true, locale: 'uk', scale: '3', sizes: [SMALL], play: ['spotify playing', 'library playing', 'library server gone'] },
  { ui2: true, locale: 'ar', scale: '3', sizes: [SMALL], play: ['spotify playing', 'spotify starting'] },
  { ui2: false, locale: 'en', scale: '1', sizes: [[1000, 740]], play: ['spotify playing', 'radio playing'] },
  { ui2: false, locale: 'de', scale: '3', sizes: [[1000, 740], [1240, 740]], play: ['spotify playing', 'spotify starting'] },
];

for (const c of CASES) {
  const layout = c.ui2 ? 'UI 2.0' : 'classic';
  test.describe(`now playing, ${layout}, ${c.locale}, text size ${c.scale}`, () => {
    test.use({ ui2: c.ui2, fakeClock: true, appLocale: c.locale, scale: c.scale, scenario: { bindings: PANDORA_READY } });

    test('nothing overlaps, is cut or leaves its box', async ({ app }) => {
      test.setTimeout(90_000);
      const { page } = app;
      const root = c.ui2 ? '#ui2Player' : '#boxControls';
      await settle(page, 9_000);
      await page.addStyleTag({ content: `${KILL_ANIM} ${root} :is(small, .ui2-go-source-text, .track-time) { letter-spacing: .6px; }` });
      const bad = [];
      for (const what of c.play) {
        expect(NOW[what], what).toBeTruthy();
        await play(page, what);
        // The slowest status poll, plus the answer it asks for.
        await runFor(page, 33_000);
        if (NAMED.test(what)) await fromKey(page, bundle(c.locale)['preset.key'].replace('{{n}}', '11'));
        for (const [width, height] of c.sizes) {
          await page.setViewportSize({ width, height });
          // The fit runs in the frame after the browser reported the new size,
          // which follows a real frame, not the page clock.
          let a;
          for (let i = 0; i < 12; i++) {
            await runFor(page, 50);
            a = await page.evaluate(auditNow, root);
            if (i > 1 && !a.overlap.length && !a.cut.length && !a.outside.length) break;
          }
          for (const k of ['overlap', 'cut', 'outside']) if (a[k].length) bad.push(`${what} ${width}x${height} ${k}: ${a[k].join(', ')}`);
          if (SHOTS) await page.locator(root).screenshot({ path: `${SHOTS}/now-fit-${layout}-${c.locale}-${c.scale}-${what}-${width}x${height}.png`.replace(/ /g, '-') });
        }
      }
      expect(bad).toEqual([]);
    });
  });
}

// The line moves over the buttons once and stays there: a pause must not move
// the pause button from under the pointer.
test.describe('now playing over the whole width', () => {
  test.use({ ui2: true, fakeClock: true, scale: '3', viewport: { width: 1000, height: 536 } });

  test('stays there while the music is paused, and goes back when the window grows', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    await page.addStyleTag({ content: KILL_ANIM });
    await play(page, 'spotify playing');
    await runFor(page, 33_000);
    const player = page.locator('#ui2Player');
    await expect(player).toHaveClass(/\bis-stacked\b/);
    const before = await page.locator('#pauseBtn').boundingBox();
    await play(page, 'spotify paused');
    await runFor(page, 33_000);
    await expect(page.locator('#trackProgress')).toBeHidden();
    expect(await page.locator('#pauseBtn').boundingBox()).toEqual(before);
    await page.setViewportSize({ width: 1500, height: 800 });
    await expect.poll(async () => { await runFor(page, 50); return player.getAttribute('class'); }).not.toContain('is-stacked');
  });
});

const LR = ROSTER.livingRoom;
const members = [LR, ROSTER.bedroom].map((b) => ({ deviceID: b.deviceID, ip: b.host }));
const group = { master: LR.deviceID, senderIP: LR.host, members };
const GROUP = { playing: { livingRoom: 'PLAY_STATE', bedroom: 'PLAY_STATE' }, zones: { livingRoom: group, bedroom: group } };

// A press must not move the button it was made on: at 1000px, in a group, the
// bar moved over the buttons on a pause and stayed there, and the group's mute
// came to stand under the pointer. From the first press on play as well, when
// there is no time on the line yet. The group once more in a much wider font:
// the name of its slider was whole on Windows only (Linux: "115 of 136px").
const WIDE = '#ui2Player * { letter-spacing: 1.5px !important; }';
for (const [scale, scenario, places, font] of [
  ['1', GROUP, [['de', 1000], ['es', 1000], ['ar', 1000], ['es', 1040], ['de', 1101]], WIDE],
  ['1', GROUP, [['en', 1000], ['de', 1000], ['es', 1000], ['pl', 1000], ['lv', 1000], ['ar', 1000], ['es', 1040], ['lv', 1040], ['ar', 1040]]],
  ['2', {}, [['en', 1000], ['de', 1000], ['ar', 1000]]],
]) {
  for (const [locale, width] of places) {
    test.describe(`play and pause, ${scale === '1' ? 'in a group' : 'one speaker, text size 2'}${font ? ', wide font' : ''}, ${locale}, ${width}px`, () => {
      test.use({ ui2: true, fakeClock: true, appLocale: locale, scale, viewport: { width, height: 536 }, scenario });

      test('the pause button stays where it is', async ({ app }) => {
        test.setTimeout(90_000);
        const { page } = app;
        await settle(page, 9_000);
        await page.addStyleTag({ content: KILL_ANIM + (font || '') });
        // One speaker's line is only too long with a key and a Mac's wider
        // letters, and only while it has the time on it.
        const long = scale !== '1';
        if (long) await page.addStyleTag({ content: '#ui2Player :is(small, .ui2-go-source-text, .track-time) { letter-spacing: .6px; }' });
        const at = [];
        for (const what of long ? ['paused', 'playing', 'paused'] : ['paused', 'playing', 'paused', 'starting', 'playing']) {
          await play(page, `spotify ${what}`);
          // Second by second: a place it only passes through counts too.
          for (let i = 0; i < 33; i++) {
            await runFor(page, 1_000);
            if (long) await fromKey(page, bundle(locale)['preset.key'].replace('{{n}}', '11'));
            at.push(await page.locator('#pauseBtn').evaluate((el) => Math.round(el.getBoundingClientRect().left)));
          }
          // The first line drawn is still the one before.
          if (at.length === 33) at.splice(0, 32);
        }
        expect([...new Set(at)]).toHaveLength(1);
        const a = await page.evaluate(auditNow, '#ui2Player');
        expect([a.overlap, a.cut, a.outside]).toEqual([[], [], []]);
      });
    });
  }
}

// One digit more in the time, in window widths where the line just fits.
test.describe('the time passes ten minutes', () => {
  test.use({ ui2: true, fakeClock: true, scale: '2', viewport: { width: 1240, height: 640 } });

  test('the pause button stays where it is', async ({ app }) => {
    test.setTimeout(150_000);
    const { page } = app;
    await settle(page, 9_000);
    await page.addStyleTag({ content: KILL_ANIM });
    await play(page, 'spotify playing');
    const time = (positionSec) => page.evaluate((s) => window.__strMock.set('TrackPosition', { value: { positionSec: s, durationSec: 640, seekable: false, clock: 'spotify' } }), positionSec);
    const words = bundle('en')['preset.key'].replace('{{n}}', '11');
    const at = async () => {
      await fromKey(page, words);
      await runFor(page, 60);
      return page.evaluate(() => [document.querySelector('#trackElapsed').textContent.length, Math.round(document.querySelector('#pauseBtn').getBoundingClientRect().left)]);
    };
    // Through when the page has told its observers about the new size.
    const resize = async (width) => {
      await page.setViewportSize({ width, height: 640 });
      await page.evaluate(() => new Promise((done) => {
        new ResizeObserver((_, o) => { o.disconnect(); done(); }).observe(document.querySelector('#ui2Player'));
      }));
    };
    // Where the line moves from above the buttons to beside them depends on the
    // font, so the narrowest width beside them is looked for first.
    const aside = async (width) => {
      await resize(1600);
      await runFor(page, 60);
      await resize(width);
      return (await at())[1] >= 200;
    };
    await time(560);
    await runFor(page, 6_000);
    let [above, beside] = [1000, 1600];
    expect([await aside(above), await aside(beside)]).toEqual([false, true]);
    while (beside - above > 4) {
      const mid = (above + beside) >> 1;
      if (await aside(mid)) beside = mid;
      else above = mid;
    }
    const moved = [];
    const places = new Set();
    for (let width = above - 16; width <= above + 24; width += 4) {
      await time(560);
      await runFor(page, 6_000);
      await resize(1600);
      await runFor(page, 60);
      await resize(width);
      const [short, before] = await at();
      await time(605);
      await runFor(page, 6_500);
      const [long, after] = await at();
      expect([short, long]).toEqual([4, 5]);
      places.add(before < 200 ? 'above the buttons' : 'beside them');
      if (before !== after) moved.push(`${width}: ${before} -> ${after}`);
    }
    expect(moved).toEqual([]);
    expect([...places], 'the widths cover the change').toHaveLength(2);
  });
});

test.describe('the time on the line', () => {
  test.use({ ui2: true, fakeClock: true });

  test('goes together with the music, and a station is measured without a bar', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    const time = page.locator('#trackProgress');
    for (const [what, bar] of [['spotify', 'block'], ['radio', 'none']]) {
      await play(page, `${what} playing`);
      await runFor(page, 33_000);
      await expect(time).toBeVisible();
      await play(page, `${what} paused`);
      const word = page.locator('#statusMain .now-state');
      const playing = await word.textContent();
      for (let i = 0; i < 200 && await word.textContent() === playing; i++) await runFor(page, 100);
      expect(await word.textContent()).not.toBe(playing);
      await expect(time).toBeHidden({ timeout: 1 });
      const shown = await page.evaluate(() => {
        const player = document.querySelector('#ui2Player');
        player.classList.add('is-fitting');
        const d = getComputedStyle(document.querySelector('#trackBar')).display;
        player.classList.remove('is-fitting');
        return d;
      });
      expect(shown, what).toBe(bar);
    }
  });
});

test.describe('the words for a state', () => {
  test.use({ ui2: true, fakeClock: true });

  test('say which of them may give way', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    const word = page.locator('#statusMain .now-state');
    for (const [what, cls] of [['spotify playing', 'now-state is-spare'], ['spotify starting', 'now-state is-brief'], ['spotify paused', 'now-state is-spare'], ['library server gone', 'now-state']]) {
      await play(page, what);
      await runFor(page, 33_000);
      expect((await word.getAttribute('class')).replace(/ is-cut/, ''), what).toBe(cls);
    }
  });
});

test.describe('now playing in a group, 760 x 620, Extra large text', () => {
  test.use({ ui2: true, fakeClock: true, scale: '3', viewport: { width: 760, height: 620 }, scenario: GROUP });

  test('the pause button is clear of the name of the group slider', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    await page.addStyleTag({ content: KILL_ANIM });
    await play(page, 'spotify playing');
    await runFor(page, 33_000);
    await fromKey(page, 'Key 11');
    await runFor(page, 100);
    const a = await page.evaluate(auditNow, '#ui2Player');
    expect(a.stacked).toBe(true);
    expect(a.pieces['group-name']).toBeTruthy();
    expect([a.overlap, a.cut, a.outside]).toEqual([[], [], []]);
  });
});

test.describe('now playing in a group, Ukrainian, Extra large text', () => {
  test.use({ ui2: true, fakeClock: true, appLocale: 'uk', scale: '3', viewport: { width: 1000, height: 536 }, scenario: GROUP });

  test('the group slider keeps its whole name', async ({ app }) => {
    const { page } = app;
    await settle(page, 20_000);
    await page.addStyleTag({ content: KILL_ANIM });
    await play(page, 'radio playing');
    await runFor(page, 33_000);
    await expect(page.locator('#ui2Player')).toHaveClass(/\bis-grouped\b/);
    const a = await page.evaluate(auditNow, '#ui2Player');
    expect([a.overlap, a.cut, a.outside]).toEqual([[], [], []]);
  });
});
