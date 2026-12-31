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

test.describe('now playing in a group, Ukrainian, Extra large text', () => {
  const LR = ROSTER.livingRoom;
  const members = [LR, ROSTER.bedroom].map((b) => ({ deviceID: b.deviceID, ip: b.host }));
  const group = { master: LR.deviceID, senderIP: LR.host, members };
  test.use({
    ui2: true, fakeClock: true, appLocale: 'uk', scale: '3', viewport: { width: 1000, height: 536 },
    scenario: { playing: { livingRoom: 'PLAY_STATE', bedroom: 'PLAY_STATE' }, zones: { livingRoom: group, bedroom: group } },
  });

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
