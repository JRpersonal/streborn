// One action, one icon (discussion #2796), measured on the drawn page in both
// layouts: every button wears the drawing of glyphs.js that belongs to what it
// does, at a size that can be read. glyphs.test.js guards the source text; a
// swapped pair, a wrong mode or a rule that hides an icon shows only here.
//
//   E2E_PORT=4190 npx playwright test specs/desktop-action-icons.spec.mjs

import { test, expect } from '../fixtures.mjs';
import { settle } from '../helpers/clock.mjs';
import { en } from '../helpers/i18n.mjs';
import { expectIcon } from '../helpers/icons.mjs';
import { openUi2View } from '../helpers/ui2nav.mjs';
import { openTopList } from '../helpers/ui2radio.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';

const LR = ROSTER.livingRoom;
const DR = ROSTER.dining;
const BR = ROSTER.bedroom;
const GROUP = { master: LR.deviceID, senderIP: LR.host, members: [LR, DR].map((b) => ({ deviceID: b.deviceID, ip: b.host })) };
const QUEUE = {
  active: true, shuffle: true, repeat: 'all', pos: 0,
  items: [1, 2].map((n) => ({ url: `http://192.0.2.60/${n}.flac`, title: `Track ${n}`, artist: 'Ada Demo Trio' })),
};
const SCENARIO = {
  boxes: ['livingRoom', 'dining', 'bedroom'],
  playing: { livingRoom: 'PLAY_STATE', dining: 'PLAY_STATE', bedroom: 'PAUSE_STATE' },
  zones: { livingRoom: GROUP, dining: GROUP },
  bindings: { GetQueue: { value: QUEUE } },
  routes: { '/api/box/mute': { status: 200, body: { ok: true, muted: true } } },
};

// expectSize: the icon is drawn min to max px large on both sides. Read from
// the drawing's own scale (its box is 24 units), so it holds inside another
// drawing (the remote) too.
async function expectSize(loc, min, max) {
  const svg = loc.locator('svg').first();
  await expect(svg).toBeVisible();
  const sides = await svg.evaluate((el) => { const m = el.getScreenCTM(); return [m.a * 24, m.d * 24]; });
  for (const side of sides) {
    expect(side, String(loc)).toBeGreaterThanOrEqual(min - 0.1);
    expect(side, String(loc)).toBeLessThanOrEqual(max);
  }
}

for (const ui2 of [false, true]) {
  test.describe(`the icon of every action, ${ui2 ? 'UI 2.0' : 'classic'}`, () => {
    test.use({ ui2, fakeClock: true, scenario: SCENARIO });

    const openMore = async (page) => {
      if (ui2 && (await page.locator('#ui2MoreBtn').getAttribute('aria-expanded')) !== 'true') await page.locator('#ui2MoreBtn').click();
    };

    test('the player', async ({ app, mock }) => {
      const { page } = app;
      const id = (x) => page.locator(`#${x}`);
      await settle(page, 10_000);
      await expectIcon(id('pauseBtn'), 'PAUSE');
      await expectIcon(id('stopBtn'), 'STOP');
      await expectIcon(id('trackPrevBtn'), 'PREV');
      await expectIcon(id('trackNextBtn'), 'NEXT');
      await expectIcon(id('saveSongBtn'), 'THUMB');
      await expectIcon(id('powerBtn'), 'POWER');
      await expectSize(id('pauseBtn'), ui2 ? 24 : 13, ui2 ? 28 : 20);
      await expectSize(id('stopBtn'), ui2 ? 20 : 13, ui2 ? 24 : 20);
      await expectSize(id('powerBtn'), 13, 20);

      await openMore(page);
      await expectIcon(id('queuePrevBtn'), 'PREV');
      await expectIcon(id('queueNextBtn'), 'NEXT');
      await expectIcon(id('queueShuffleBtn'), 'SHUFFLE');
      await expectSize(id('queueShuffleBtn'), 17, 22);

      // The three repeat modes: the loop, and a 1 tall enough to read in "one".
      const rep = id('queueRepeatBtn');
      await expectIcon(rep, 'REPEAT');
      await expect(rep).toHaveAccessibleName(en('ui2.library.repeatAll'));
      await expectSize(rep, 17, 22);
      const loopAll = await rep.locator('svg').boundingBox();
      await mock.set('GetQueue', { value: { ...QUEUE, repeat: 'one' } });
      await page.clock.runFor(10_000);
      await expectIcon(rep, 'REPEAT 1');
      await expect(rep).toHaveAccessibleName(en('ui2.library.repeatOne'));
      const one = rep.locator('.rep1');
      await expect(one).toBeVisible();
      expect(await one.evaluate((el) => parseFloat(getComputedStyle(el).fontSize))).toBeGreaterThanOrEqual(11);
      // Beside the loop, not over it, and inside the button; the loop stays put.
      const [loop, badge, btn] = [await rep.locator('svg').boundingBox(), await one.boundingBox(), await rep.boundingBox()];
      expect(badge.x).toBeGreaterThanOrEqual(loop.x + loop.width - 0.5);
      expect(badge.x + badge.width).toBeLessThanOrEqual(btn.x + btn.width);
      expect(badge.y).toBeGreaterThanOrEqual(btn.y);
      expect(Math.abs(loop.y - loopAll.y)).toBeLessThanOrEqual(0.5);
      await mock.set('GetQueue', { value: { ...QUEUE, repeat: 'off' } });
      await page.clock.runFor(10_000);
      await expectIcon(rep, 'REPEAT');
      await expect(rep).toHaveAccessibleName(en('ui2.library.repeatOff'));

      await mock.set('GetQueue', { value: {} });
      await page.evaluate((h) => { window.__strMock.state.playing[h] = 'PAUSE_STATE'; }, LR.host);
      await page.clock.runFor(10_000);
      await expectIcon(id('pauseBtn'), 'PLAY');
      await expectSize(id('pauseBtn'), ui2 ? 24 : 13, ui2 ? 28 : 20);
    });

    test('mute, of the player and of each speaker in the group', async ({ app }) => {
      const { page } = app;
      await settle(page, 10_000);
      const members = page.locator('.group-member-vol button.vol-mute');
      if (ui2) await page.locator('#ui2LevelsBtn').click();
      await expect(members).toHaveCount(2);
      const mutes = page.locator('button.vol-mute:visible');
      expect(await mutes.count()).toBeGreaterThanOrEqual(3);
      for (const btn of await mutes.all()) {
        await expectIcon(btn, 'VOLUME');
        await expectSize(btn, ui2 ? 20 : 13, 24);
      }
      await members.first().click();
      await expectIcon(members.first(), 'MUTED');
      await expectSize(members.first(), ui2 ? 20 : 13, 24);
      await expectIcon(members.last(), 'VOLUME');
    });

    test('search again and save to key', async ({ app }) => {
      const { page } = app;
      await settle(page, 10_000);
      const again = page.locator(ui2 ? '#ui2SpkRescan' : '#refreshBtn');
      await expectIcon(again, 'REFRESH');
      await expectSize(again, 13, 24);
      await openTopList(page);
      if (ui2) {
        const row = page.locator('.ui2-st-actions').first();
        await expectIcon(row.locator('[data-act="play"]'), 'PLAY');
        await expectIcon(row.locator('[data-act="key"]'), 'PLUS');
      } else {
        const row = page.locator('.result-actions').first();
        await expectIcon(row.locator('.play-now'), 'PLAY');
        await expectIcon(row.locator('.pick'), 'PLUS');
      }
    });

    test('the Library folder bar', async ({ app, mock }) => {
      const { page } = app;
      await mock.set('GetQueue', { value: {} });
      await settle(page, 10_000);
      const v = page.locator('#view-library');
      if (ui2) await openUi2View(page, 'library');
      else await page.locator('.tab-btn[data-view="library"]').click();
      const folder = ui2 ? '.lib2-folder' : '.library-row-folder';
      await v.locator(folder, { hasText: 'File Index' }).click();
      await v.locator(folder, { hasText: 'Ada Demo Trio' }).click();
      const [play, key, shuffle, repeat] = (ui2
        ? ['.lib2-play-folder', '.lib2-key-folder', '.lib2-shuffle', '.lib2-repeat']
        : ['.lib-play-folder-btn', '.lib-save-folder-btn', '.lib-queue-shuffle', '.lib-queue-repeat']).map((s) => v.locator(s));
      await expectIcon(play, 'PLAY');
      await expectIcon(key, 'PLUS');
      await expectIcon(shuffle, 'SHUFFLE');
      if (!ui2) await expectIcon(page.locator('#libRefreshBtn'), 'REFRESH');
      // Each press draws the next mode in place; a new order draws the whole
      // folder again.
      for (const [mode, ...icon] of [['All', 'REPEAT'], ['One', 'REPEAT 1'], ['Off', 'REPEAT'], ['All', 'REPEAT'], ['One', 'REPEAT 1']]) {
        if (await repeat.getAttribute('title') !== en(`ui2.library.repeat${mode}`)) await repeat.click();
        await expectIcon(repeat, ...icon);
        await expect(repeat).toHaveAccessibleName(en(`ui2.library.repeat${mode}`));
        await expect(repeat).toHaveAttribute('title', en(`ui2.library.repeat${mode}`));
      }
      await v.locator('#libSort').selectOption('az');
      await expectIcon(repeat, 'REPEAT 1');
      await expect(repeat).toHaveAccessibleName(en('ui2.library.repeatOne'));
    });
  });
}

test.describe('the icon of every action', () => {
  test.use({ ui2: true, fakeClock: true, scenario: SCENARIO });

  test('the sidebar offers Pause on what plays and Play on what does not', async ({ app }) => {
    const { page } = app;
    await settle(page, 10_000);
    const row = (b) => page.locator('#ui2SpkLists .ui2-spk-row', { has: page.locator(`.ui2-spk-pick[data-host="${b.host}"]`) });
    for (const [b, icon] of [[LR, 'PAUSE'], [BR, 'PLAY']]) {
      const tp = page.locator(`#ui2SpkLists .ui2-spk-tp[data-host="${b.host}"]`);
      await expectIcon(tp, icon);
      await expectSize(tp, 16, 20);
      // Exactly over the middle of the drawing it stands for.
      const mid = async (loc) => { const r = await loc.boundingBox(); return r.y + r.height / 2; };
      const off = await mid(tp.locator('svg')) - await mid(row(b).locator('.spk-icons'));
      expect(Math.abs(off), `${b.friendlyName}: ${off}`).toBeLessThanOrEqual(0.6);
    }
  });
});

test.describe('the icon of every action, on the remote in Settings', () => {
  test('each key, thumbs up and turned over', async ({ app }) => {
    const { page } = app;
    await page.locator('.tab-btn[data-view="settings"]').click();
    await page.evaluate(() => document.querySelectorAll('#settingsBody details').forEach((d) => { d.open = true; }));
    const key = (k) => page.locator(`.rc-keyg[data-key="${k}"]`);
    await expect(key('playPause')).toBeVisible();
    for (const [k, ...icons] of [['playPause', 'PLAY', 'PAUSE'], ['prev', 'PREV'], ['next', 'NEXT'], ['volUp', 'VOLUME'], ['volDown', 'VOLUME'],
      ['thumbsUp', 'THUMB'], ['thumbsDown', 'THUMB_DOWN']]) {
      await expectIcon(key(k), ...icons);
      await expectSize(key(k), 12, 24);
    }
    // The down key is the same thumb turned half round, not a second drawing.
    const thumb = (k) => key(k).locator('svg path').first();
    expect(await thumb('thumbsDown').getAttribute('d')).toBe(await thumb('thumbsUp').getAttribute('d'));
    expect(await thumb('thumbsDown').evaluate((p) => { const m = p.getScreenCTM(); return [Math.sign(m.a), Math.sign(m.d)]; })).toEqual([-1, -1]);
  });
});
