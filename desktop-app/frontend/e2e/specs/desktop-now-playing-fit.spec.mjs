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
import { LOCALES, bundle } from '../helpers/i18n.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';
import { NOW, PANDORA_READY, auditNow, fromKey, play } from '../helpers/nowplaying.mjs';

const SHOTS = process.env.E2E_SHOTS || '';
const { livingRoom: LR, bedroom: BR, hall: HL } = ROSTER;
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

// With the cover shown and no word left on the line, the time began behind the
// cover and its end lay under the link (#1587, v1.27.0: the smallest window,
// normal text size). Every width from the smallest window up, every text size,
// with and without the key's name.
const ART = 'https://img.example.com/cover.svg';
const ART_SVG = '<svg xmlns="http://www.w3.org/2000/svg" width="300" height="300"><rect width="300" height="300" fill="#b03060"/></svg>';
const LINK_WORDS = LOCALES.map((l) => [l, bundle(l)['nav.spotify']]);
for (const scale of ['1', '2', '3']) {
  for (const locale of ['en', 'de', 'lv', 'ar']) {
    test.describe(`the time beside the cover, ${locale}, text size ${scale}`, () => {
      test.use({ ui2: true, fakeClock: true, appLocale: locale, scale, viewport: { width: 1000, height: 600 } });

      test('the link never lies on the time, at any width', async ({ app }) => {
        test.setTimeout(120_000);
        const { page } = app;
        await page.route('https://img.example.com/**', (r) => r.fulfill({ contentType: 'image/svg+xml', body: ART_SVG }));
        await settle(page, 9_000);
        await page.addStyleTag({ content: KILL_ANIM });
        await play(page, 'spotify playing');
        await page.evaluate(([info, clock]) => {
          window.__strMock.set('SpotifyNowPlaying', { value: info });
          window.__strMock.set('TrackPosition', { value: clock });
        }, [{ ...NOW['spotify playing'].SpotifyNowPlaying, cover: ART }, { positionSec: 189, durationSec: 660, seekable: false, clock: 'spotify' }]);
        await runFor(page, 33_000);
        await expect(page.locator('#nowCover')).not.toHaveClass(/\bhidden\b/);
        await expect(page.locator('#trackTotal')).toHaveText('11:00');
        await expect(page.locator('#ui2GoSource')).toBeVisible();
        const bad = [];
        const check = async (what) => {
          let a;
          for (let i = 0; i < 12; i++) {
            await runFor(page, 50);
            a = await page.evaluate(auditNow, '#ui2Player');
            if (i > 1 && !a.overlap.length && !a.cut.length && !a.outside.length) break;
          }
          for (const k of ['overlap', 'cut', 'outside']) if (a[k].length) bad.push(`${what} ${k}: ${a[k].join(', ')}`);
          return a;
        };
        const shot = (name) => (SHOTS ? page.locator('#ui2Player').screenshot({ path: `${SHOTS}/now-cover-${locale}-${scale}-${name}.png` }) : null);
        for (const key of ['', '11']) {
          if (key) await fromKey(page, bundle(locale)['preset.key'].replace('{{n}}', key));
          for (let width = 1000; width <= 1400; width += 25) {
            await page.setViewportSize({ width, height: 600 });
            await check(`${width}px${key ? ', with the key' : ''}`);
            if (width === 1000) await shot(key ? '1000-key' : '1000');
          }
          // The link's words in every language, where the room is shortest.
          if (locale !== 'en' || key) continue;
          for (const width of [1000, 1100]) {
            await page.setViewportSize({ width, height: 600 });
            for (const [l, words] of LINK_WORDS) {
              await page.evaluate((w) => { document.querySelector('#ui2GoSource .ui2-go-source-text').textContent = w; }, words);
              await check(`${width}px, the link in ${l}`);
            }
          }
          await page.evaluate((w) => { document.querySelector('#ui2GoSource .ui2-go-source-text').textContent = w; }, bundle(locale)['nav.spotify']);
        }
        expect(bad).toEqual([]);
      });
    });
  }
}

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
  ['1', GROUP, [['en', 1000], ['de', 1000], ['es', 1000], ['pl', 1000], ['cs', 1000], ['lv', 1000], ['ar', 1000], ['es', 1040], ['lv', 1040], ['ar', 1040]]],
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

// How many more speakers play stands after the name, in the name's own
// direction, and a long name is cut before it.
for (const appLocale of ['en', 'ar']) {
  for (const [what, name, rtl, cut] of [
    ['a name in Latin letters', 'Living Room', false, false],
    ['an Arabic name', 'غرفة المعيشة', true, false],
    ['a long name', 'Living Room under the Roof by the Garden', false, true],
    ['a long Arabic name', 'غرفة المعيشة الكبيرة في الطابق العلوي', true, true],
  ]) {
    test.describe(`the Levels button, ${appLocale}, ${what}`, () => {
      const members = [LR, BR, HL].map((b) => ({ deviceID: b.deviceID, ip: b.host }));
      const zone = { master: LR.deviceID, senderIP: LR.host, permanent: true, members };
      test.use({
        ui2: true, fakeClock: true, appLocale, viewport: { width: 1280, height: 720 },
        scenario: { boxes: ['livingRoom', 'bedroom', 'hall'], boxPatches: { livingRoom: { friendlyName: name } }, zones: { livingRoom: zone, bedroom: zone, hall: zone }, playing: { livingRoom: 'PLAY_STATE' } },
      });
      test('reads name, then +2', async ({ app }) => {
        const { page } = app;
        await settle(page, 9_000);
        const line = page.locator('#ui2LevelsBtn .ui2-output-line');
        await expect(line).toHaveText(`${name} +2`);
        const at = await page.evaluate(() => {
          const more = document.getElementById('ui2LevelsMore');
          const text = document.getElementById('ui2LevelsText');
          const box = (node, from, to) => { const r = document.createRange(); r.setStart(node, from); r.setEnd(node, to); const b = r.getBoundingClientRect(); return { left: b.left, right: b.right }; };
          const own = (el) => { const b = el.getBoundingClientRect(); return { left: b.left, right: b.right }; };
          return {
            plus: box(more.firstChild, 0, 1), two: box(more.firstChild, 1, 2), more: own(more), name: own(text),
            button: own(document.getElementById('ui2LevelsBtn')), kicker: own(document.querySelector('#ui2LevelsBtn .ui2-output-kicker')),
            cut: text.scrollWidth > text.clientWidth, moreCut: more.scrollWidth > more.clientWidth,
          };
        });
        expect(at.plus.right, '+ stands left of 2').toBeLessThanOrEqual(at.two.left + 0.5);
        const gap = rtl ? at.name.left - at.more.right : at.more.left - at.name.right;
        expect(gap, 'the number follows the name').toBeGreaterThan(1);
        expect(gap).toBeLessThan(8);
        expect(at.cut).toBe(cut);
        expect(at.moreCut).toBe(false);
        expect(at.more.left).toBeGreaterThanOrEqual(at.button.left);
        expect(at.more.right).toBeLessThanOrEqual(at.button.right);
        // The line starts under the word above it, in either language.
        const start = appLocale === 'ar' ? Math.abs(Math.max(at.more.right, at.name.right) - at.kicker.right) : Math.abs(Math.min(at.more.left, at.name.left) - at.kicker.left);
        expect(start, 'under "Levels"').toBeLessThanOrEqual(1.5);
      });
    });
  }
}

// The colour before the thumb starts where the slider starts.
for (const appLocale of ['en', 'ar']) {
  for (const ui2 of [true, false]) {
    test.describe(`the filled part of a slider, ${appLocale}, ${ui2 ? 'UI 2.0' : 'classic'}`, () => {
      test.use({ ui2, fakeClock: true, appLocale });
      test('starts at its beginning', async ({ app }) => {
        const { page } = app;
        await settle(page, 9_000);
        const slider = page.locator('#musicVolume');
        await slider.evaluate((el) => { el.value = '50'; el.dispatchEvent(new Event('input', { bubbles: true })); });
        const png = (await slider.screenshot()).toString('base64');
        const [left, right, want] = await slider.evaluate(async (el, data) => {
          const img = await createImageBitmap(new Blob([Uint8Array.from(atob(data), (ch) => ch.charCodeAt(0))]));
          const c = new OffscreenCanvas(img.width, img.height).getContext('2d');
          c.drawImage(img, 0, 0);
          const px = (x) => [...c.getImageData(Math.round(img.width * x), Math.round(img.height / 2), 1, 1).data].slice(0, 3);
          const probe = document.createElement('i');
          probe.style.color = 'var(--range-fill)';
          el.parentElement.append(probe);
          const s = getComputedStyle(el).getPropertyValue('--range-fill');
          probe.style.color = s;
          const rgb = getComputedStyle(probe).color.match(/\d+/g).slice(0, 3).map(Number);
          probe.remove();
          return [px(0.2), px(0.8), rgb];
        }, png);
        const near = (a) => a.every((v, i) => Math.abs(v - want[i]) <= 3);
        expect({ left: near(left), right: near(right) }).toEqual(appLocale === 'ar' ? { left: false, right: true } : { left: true, right: false });
      });
    });
  }
}

test.describe('the title in the classic layout, Extra large text, 1000 x 740', () => {
  test.use({ ui2: false, fakeClock: true, scale: '3', viewport: { width: 1000, height: 740 } });
  test('has a line of its own when the words leave it too little', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    await play(page, 'spotify playing');
    await runFor(page, 33_000);
    const at = await page.evaluate(() => {
      const now = document.querySelector('.status-bar .now');
      const n = now.getBoundingClientRect();
      const words = [...document.querySelectorAll('.status-main > small')].filter((e) => e.getClientRects().length).map((e) => e.getBoundingClientRect().top);
      return { width: n.width, whole: now.scrollWidth, em: parseFloat(getComputedStyle(now).fontSize), middle: (n.top + n.bottom) / 2, words };
    });
    expect(at.words.length).toBeGreaterThan(0);
    for (const top of at.words) expect(top).toBeGreaterThan(at.middle);
    expect(at.width).toBeGreaterThanOrEqual(Math.min(at.whole, 14 * at.em) - 1);
  });
});

test.describe('a long title in the classic layout', () => {
  test.use({ ui2: false, fakeClock: true, viewport: { width: 1000, height: 740 } });
  // 14em are enough: a longer title is cut there and scrolls, next to its words.
  test('shares the line while 14em are left for it', async ({ app }) => {
    const { page } = app;
    await settle(page, 9_000);
    await play(page, 'spotify playing');
    await runFor(page, 33_000);
    // The width at which the word goes under the title depends on the font, so it
    // is searched, also with wider letters.
    for (const spacing of ['0', '3px']) {
      const at = await page.evaluate((letters) => {
        const main = document.querySelector('.status-main');
        const now = main.querySelector('.now');
        const em = parseFloat(getComputedStyle(now).fontSize);
        const words = [...main.querySelectorAll(':scope > small')].filter((e) => e.getClientRects().length);
        // The first word alone beside it, and a title of 40em.
        words.slice(1).forEach((e) => { e.style.display = 'none'; });
        words[0].style.letterSpacing = letters;
        now.replaceChildren(Object.assign(document.createElement('span'), { style: `display:inline-block;width:${40 * em}px`, textContent: 'x' }));
        main.style.flex = 'none';
        const look = (px) => {
          main.style.width = `${px}px`;
          const n = now.getBoundingClientRect();
          const w = words[0].getBoundingClientRect();
          return { below: w.top > (n.top + n.bottom) / 2, title: n.width / em, line: px / em };
        };
        let last = null;
        for (let px = 80 * em; px > 10 * em; px -= 2) {
          const here = look(px);
          if (here.below) return { last, first: here };
          last = here;
        }
        return { last, first: null };
      }, spacing);
      expect(at.last, 'beside it in a wide window').not.toBeNull();
      expect(at.first, 'under it in a narrow one').not.toBeNull();
      expect(at.last.title, 'the title just before the change').toBeGreaterThanOrEqual(13.95);
      expect(at.last.title).toBeLessThan(14.5);
      expect(at.first.title, 'the whole line just after it').toBeCloseTo(at.first.line, 0);
    }
  });
});
