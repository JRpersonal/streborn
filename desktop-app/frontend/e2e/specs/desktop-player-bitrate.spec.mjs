// The bitrate on the line under the title in the UI 2.0 player (#2513): with
// STR's Spotify playing from a key, the line reads "playing", "Key 6",
// "156 kbit/s", the time with its bar and the link to the music services.
// Between the smallest window and about 1160px the bitrate showed as
// "156 kbit/…": the words' columns shrank to fit and the longest word lost
// its tail first. A cut number says nothing, so the bitrate is either whole
// or not shown at all, at every window width.
//
// v1.20.4 still showed "320 kbi…" on a Mac at some widths: the fit compared
// whole pixels (scrollWidth against clientWidth), and a column 0.3px short of
// the words reads the same as one that fits, while the browser still draws
// the ellipsis. So this spec measures in fractions of a pixel, the words'
// own width against the room the bitrate is given, and walks the widths in
// 2px steps instead of a few samples.
//
//   E2E_PORT=4188 npx playwright test specs/desktop-player-bitrate.spec.mjs --project=desktop

import { test, expect } from '../fixtures.mjs';
import { settle, runFor } from '../helpers/clock.mjs';
import { KILL_ANIM } from '../helpers/a11y.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';

const LR = ROSTER.livingRoom;
const SPOTIFY = { source: 'UPNP', location: `http://${LR.host}:8888/spotify/stream.ogg`, name: 'Playlist: "Gypsy Soul, New Flamenco" · Chuscales - Gloria Bendita', art: '' };

test.use({ ui2: true, fakeClock: true });

// Every second width from the smallest window to past the app's default.
const WIDTHS = Array.from({ length: 151 }, (_, i) => 1000 + 2 * i);
const WIDE = 1240;

// shown: the bitrate is on screen. words: the width its words need, measured
// on a copy outside the line in the same font. room: the width the line gives
// it. A shown bitrate with less room than its words ends in an ellipsis.
function measureBitrate(el) {
  const cs = getComputedStyle(el);
  if (cs.display === 'none' || el.getClientRects().length === 0) return { shown: false, cut: false };
  const copy = document.createElement('span');
  copy.textContent = el.textContent;
  for (const k of ['fontFamily', 'fontSize', 'fontWeight', 'fontStyle', 'fontStretch', 'fontVariant', 'fontFeatureSettings', 'letterSpacing', 'wordSpacing', 'textTransform', 'paddingLeft', 'paddingRight', 'borderLeftWidth', 'borderRightWidth', 'borderLeftStyle', 'borderRightStyle', 'boxSizing']) copy.style[k] = cs[k];
  Object.assign(copy.style, { position: 'absolute', left: '0', top: '0', visibility: 'hidden', whiteSpace: 'nowrap', width: 'max-content' });
  document.body.appendChild(copy);
  const words = copy.getBoundingClientRect().width;
  copy.remove();
  const room = el.getBoundingClientRect().width;
  return { shown: true, text: el.textContent, words, room, cut: words > room + 0.01 };
}

test('the bitrate is whole or hidden at every window width, never cut', async ({ app, mock }) => {
  test.setTimeout(180_000);
  const { page } = app;
  await page.setViewportSize({ width: WIDE, height: 740 });
  await mock.set('TrackPosition', { value: { positionSec: 132, durationSec: 571, seekable: false, clock: 'spotify' } });
  await settle(page, 9_000);
  await page.addStyleTag({ content: KILL_ANIM });
  await page.evaluate(([h, it]) => {
    window.__strMock.state.playing[h] = 'PLAY_STATE';
    window.__strMock.state.item[h] = it;
  }, [LR.host, SPOTIFY]);
  await runFor(page, 8_000);
  await expect(page.locator('#ui2Player #trackProgress')).toBeVisible();
  // The line as the field sees it: the state word, the key and the bitrate.
  await page.evaluate(() => {
    const main = document.querySelector('#ui2Player .status-main');
    main.querySelectorAll('small').forEach((s) => s.remove());
    main.insertAdjacentHTML('beforeend', ' <small class="now-state is-spare">playing</small> <small class="now-key">Key 6</small> <small class="now-bitrate">320 kbit/s</small>');
  });
  const bitrate = page.locator('#ui2Player .status-main > small.now-bitrate');
  const seen = [];
  for (const width of WIDTHS) {
    await page.setViewportSize({ width, height: 740 });
    await runFor(page, 100);
    // The fit runs in the animation frame after the browser reports the
    // zone's new size, and that report follows a real frame, not the fake
    // clock: it can land after the first runFor. Advance the clock a few
    // more times so the pending fit runs; a bitrate that stays cut after
    // that is a real cut.
    let br = await bitrate.evaluate(measureBitrate);
    for (let i = 0; i < 10 && br.cut; i++) {
      await runFor(page, 50);
      br = await bitrate.evaluate(measureBitrate);
    }
    seen.push({ width, ...br });
    expect(br.cut, `the bitrate is cut at ${width}px: ${JSON.stringify(br)}`).toBe(false);
    if (br.shown) expect(br.text).toBe('320 kbit/s');
    // The key keeps its words whole beside it.
    expect(await page.locator('#ui2Player .status-main > small.now-key').evaluate((el) => el.scrollWidth <= el.clientWidth + 0.5), `the key is cut at ${width}px`).toBe(true);
  }
  // In the smallest window it steps aside; at the app's default window it
  // is there to read, in full.
  const narrow = seen.find((s) => !s.shown);
  expect(narrow, 'the bitrate is never hidden, even in the smallest window').toBeTruthy();
  const wide = seen.find((s) => s.width === WIDE);
  expect(wide.shown, JSON.stringify(wide)).toBe(true);
  expect(wide.room).toBeGreaterThanOrEqual(wide.words - 0.01);
  if (process.env.E2E_SHOTS) {
    for (const width of [narrow.width, WIDE]) {
      await page.setViewportSize({ width, height: 740 });
      await runFor(page, 300);
      await page.locator('#ui2Player').screenshot({ path: `${process.env.E2E_SHOTS}/ui2-player-bitrate-${width}.png` });
    }
  }
});

// The state word (#1587): it showed as "pla..." beside "Key 11", a song's time
// and the link. Like the bitrate it is whole or not on screen at all, in every
// language, and the bitrate steps aside for it. "Stream starting" is news that
// no glyph tells, so it always stays, and the key steps aside for it too.
// It ends in an ellipsis only where it is too long even alone (German).
for (const [locale, ps] of [['en', 'PLAY_STATE'], ['de', 'PLAY_STATE'], ['it', 'PLAY_STATE'], ['de', 'BUFFERING_STATE']]) {
  test.describe(`state word, ${locale}, ${ps}`, () => {
    test.use({ appLocale: locale });
    test('is whole, or gone when a glyph says it too, at every window width', async ({ app, mock }) => {
      test.setTimeout(120_000);
      const { page } = app;
      await mock.set('TrackPosition', { value: { positionSec: 255, durationSec: 414, seekable: false, clock: 'spotify' } });
      await settle(page, 9_000);
      await page.addStyleTag({ content: KILL_ANIM });
      await page.evaluate(([h, it, st]) => {
        window.__strMock.state.playing[h] = st;
        window.__strMock.state.item[h] = it;
      }, [LR.host, SPOTIFY, ps]);
      await runFor(page, 8_000);
      const word = page.locator('#ui2Player .status-main > .now + small');
      await expect(word).toHaveCount(1);
      // A second-row key, as in the report, and a wider font for the words,
      // as a Mac has: the line is short on room at more widths.
      await page.evaluate(() => {
        const main = document.querySelector('#ui2Player .status-main');
        main.querySelectorAll('.now-key, .now-bitrate').forEach((s) => s.remove());
        main.insertAdjacentHTML('beforeend', ' <small class="now-key">Key 11</small> <small class="now-bitrate">320 kbit/s</small>');
      });
      await page.addStyleTag({ content: '#ui2Player .status-bar small { letter-spacing: 1px; }' });
      const read = () => page.evaluate((fn) => {
        const measure = new Function(`return (${fn})`)();
        const of = (el) => ({ ...measure(el), shown: el.getBoundingClientRect().width > 1 });
        return { word: of(document.querySelector('#ui2Player .status-main > .now + small')), rate: of(document.querySelector('#ui2Player .status-main > .now-bitrate')), key: of(document.querySelector('#ui2Player .status-main > .now-key')) };
      }, measureBitrate.toString());
      const seen = [];
      for (let width = 1000; width <= 1300; width += 6) {
        await page.setViewportSize({ width, height: 740 });
        await runFor(page, 100);
        let now = await read();
        for (let i = 0; i < 10 && now.word.shown && now.word.cut; i++) {
          await runFor(page, 50);
          now = await read();
        }
        seen.push({ width, word: now.word.shown, rate: now.rate.shown });
        const alone = ps === 'BUFFERING_STATE' && !now.key.shown && !now.rate.shown;
        expect(now.word.shown && now.word.cut && !alone, `the word is cut at ${width}px: ${JSON.stringify(now)}`).toBe(false);
        expect(now.rate.shown && !now.word.shown, `the bitrate stands where the word had to go at ${width}px`).toBe(false);
      }
      expect(seen.some((s) => s.word), JSON.stringify(seen)).toBe(true);
      if (ps === 'BUFFERING_STATE') expect(seen.every((s) => s.word), JSON.stringify(seen)).toBe(true);
      // Hidden or not, a screen reader finds the word on the line.
      if (ps === 'PLAY_STATE' && locale === 'it') {
        const gone = seen.find((s) => !s.word && s.width > 1040);
        expect(gone, JSON.stringify(seen)).toBeTruthy();
        await page.setViewportSize({ width: gone.width, height: 740 });
        await runFor(page, 300);
        await expect(page.locator('#statusMain')).toMatchAriaSnapshot('- status: /in riproduzione/');
      }
    });
  });
}
