// desktop-key-share: every key with something on it has a Share button. It
// opens one overview of all speakers and their keys; the user picks target
// keys on several speakers (one per speaker, or a whole column), sees what
// the share does on each, and only Share writes, one speaker after another.
// Speakers that cannot take a key (the source itself, offline, Bose
// originals) are shown with the reason and cannot be picked.
//
//   E2E_PORT=4191 npx playwright test specs/desktop-key-share.spec.mjs --project=desktop

import { test, expect } from '../fixtures.mjs';
import { en } from '../helpers/i18n.mjs';
import { PRESETS, ROSTER } from '../../testkit/demo-data.mjs';

const SHOTS = process.env.E2E_SHOTS || '';
const LR = ROSTER.livingRoom;
const BR = ROSTER.bedroom;
const HALL = ROSTER.hall;
const DINING = ROSTER.dining;
const JAZZ = PRESETS[3]; // Living Room's key 4
const KEPT = PRESETS.filter((p) => p.slot !== 6); // Living Room with key 6 empty

// Bedroom: another station on key 1. Hall keeps the keys pressed twice.
// Dining room already holds Jazz24 on its key 2.
const SCENARIO = {
  boxes: ['livingRoom', 'bedroom', 'hall', 'dining', 'office', 'kitchen'],
  boxPatches: { hall: { presetRows: '2' } },
  presets: {
    bedroom: [{ slot: 1, name: 'Old Station', stream_url: 'http://example.com/old', type: 'radio' }],
    hall: [{ slot: 2, name: 'Radio X', stream_url: 'http://example.com/x', type: 'radio' }],
    dining: [{ ...JAZZ, slot: 2 }],
  },
  bindings: { ShareKey: { delayMs: 80 } },
};

const tile = (page, slot) => page.locator(`#presets .preset[data-slot="${slot}"]`);
const modal = (page) => page.locator('#keyShareModal');
const cell = (page, host, slot) => modal(page).locator(`.keyshare-cell[data-host="${host}"][data-slot="${slot}"]`);
const col = (page, slot) => modal(page).locator(`.keyshare-col[data-col="${slot}"]`);

// openCopy opens a key's Copy to other keys through its actions menu.
async function openCopy(page, slot) {
  await tile(page, slot).locator('.key-more').click();
  await page.locator('#keyMenu [data-act="copy"]').click();
  await expect(modal(page)).toBeVisible();
}

// menuClip is the area of a key and its open menu, for a screenshot.
async function menuClip(page, t) {
  const a = await t.boundingBox();
  const b = await page.locator('#keyMenu').boundingBox();
  const x = Math.min(a.x, b.x) - 8;
  const y = Math.min(a.y, b.y) - 8;
  return { x, y, width: Math.max(a.x + a.width, b.x + b.width) - x + 8, height: Math.max(a.y + a.height, b.y + b.height) - y + 8 };
}

for (const ui2 of [true, false]) {
  test.describe(ui2 ? 'UI 2.0' : 'current layout', () => {
    test.use({ ui2, scenario: SCENARIO });

    // #1587: at rest a key shows its number, picture and name. Its actions sit
    // in one menu behind a "more" button that shows on hover or keyboard
    // focus, in its own place, so the key number stays put.
    test('0. the actions button shows on hover or focus only, and its menu is worked by keyboard', async ({ app, mock }) => {
      const { page } = app;
      const t4 = tile(page, 4);
      const more = t4.locator('.key-more');
      const opacity = () => more.evaluate((e) => getComputedStyle(e).opacity);
      const numInTile = () => t4.evaluate((el) => {
        const a = el.getBoundingClientRect();
        const b = el.querySelector('.num').getBoundingClientRect();
        return { x: b.left - a.left, y: b.top - a.top, w: b.width, h: b.height };
      });
      await expect(t4.locator(':is(.share, .ren, .del)')).toHaveCount(0);
      await expect(more).toHaveAttribute('aria-haspopup', 'menu');
      await expect(more).toHaveAttribute('aria-expanded', 'false');
      await expect(more).toHaveAttribute('aria-label', ui2
        ? en('keyMenu.actionsOn', { key: en('preset.key', { n: 4 }), speaker: LR.friendlyName })
        : en('keyMenu.actions', { key: en('preset.key', { n: 4 }) }));
      await page.mouse.move(1, 1);
      await expect.poll(opacity).toBe('0');
      const atRest = await numInTile();
      if (SHOTS) await t4.screenshot({ path: `${SHOTS}/key-menu-at-rest-${ui2 ? 'ui2' : 'classic'}.png` });
      await t4.hover();
      await expect.poll(opacity).toBe('1');
      expect(await numInTile()).toEqual(atRest);
      if (SHOTS) await t4.screenshot({ path: `${SHOTS}/key-menu-hover-${ui2 ? 'ui2' : 'classic'}.png` });
      const box = await more.boundingBox();
      expect(box.width).toBeGreaterThanOrEqual(24);
      expect(box.height).toBeGreaterThanOrEqual(24);
      await page.mouse.move(1, 1);
      await expect.poll(opacity).toBe('0');

      // Keyboard: focus shows the button; Enter opens the menu on its first item.
      await mock.resetCalls();
      await more.focus();
      await expect.poll(opacity).toBe('1');
      await page.keyboard.press('Enter');
      const menu = page.locator('#keyMenu');
      await expect(menu).toBeVisible();
      await expect(menu).toHaveAttribute('role', 'menu');
      await expect(more).toHaveAttribute('aria-expanded', 'true');
      const items = menu.locator('[role="menuitem"]');
      await expect(items).toHaveText([en('keyMenu.copy'), en('keyMenu.rename'), en('keyMenu.clear')]);
      await expect(items.nth(0)).toBeFocused();
      await expect(menu.locator('[role="separator"]')).toHaveCount(1);
      if (SHOTS) await page.screenshot({ path: `${SHOTS}/key-menu-open-${ui2 ? 'ui2' : 'classic'}.png`, clip: await menuClip(page, t4) });
      // Arrows move, End and Home jump, Escape closes back onto the button.
      await page.keyboard.press('ArrowDown');
      await expect(items.nth(1)).toBeFocused();
      await page.keyboard.press('End');
      await expect(items.nth(2)).toBeFocused();
      await page.keyboard.press('ArrowDown');
      await expect(items.nth(0)).toBeFocused();
      await page.keyboard.press('Escape');
      await expect(menu).toBeHidden();
      await expect(more).toBeFocused();
      await expect(more).toHaveAttribute('aria-expanded', 'false');
      // Arrow Up opens on the last item; nothing played meanwhile.
      await page.keyboard.press('ArrowUp');
      await expect(items.nth(2)).toBeFocused();
      await page.keyboard.press('Escape');
      expect(await mock.count('PlaySlot')).toBe(0);

      // A press outside closes it, a press on the button never plays the key.
      await more.click();
      await expect(menu).toBeVisible();
      await page.mouse.click(2, 2);
      await expect(menu).toBeHidden();
      expect(await mock.count('PlaySlot')).toBe(0);

      // Rename from the menu opens the key's rename dialog.
      await more.click();
      await menu.locator('[data-act="rename"]').click();
      await expect(page.locator('#presetRenameInput')).toBeFocused();
      await page.locator('#warnCancel').click();
      // Clear key asks first.
      await more.click();
      await menu.locator('[data-act="clear"]').click();
      await expect(page.locator('#warnModal')).toBeVisible();
      await page.locator('#warnCancel').click();
      expect(await mock.count('DeletePreset')).toBe(0);
      expect(await mock.count('PlaySlot')).toBe(0);
    });

    test('0b. a screen without hover always shows the actions button', async ({ app }) => {
      const { page } = app;
      // The button is hidden at rest only inside @media (hover: hover), so a
      // touch screen, which answers (hover: none), always shows it.
      const has = await page.evaluate(() => [...document.styleSheets].some((sh) => {
        try { return [...sh.cssRules].some((r) => r.media && /\(hover:\s*hover\)/.test(r.media.mediaText) && /key-more/.test(r.cssText)); } catch { return false; }
      }));
      expect(has).toBe(true);
    });

    test('1. a key shares to chosen keys of several speakers, after a review', async ({ app, mock }) => {
      const { page } = app;
      await openCopy(page, 4);
      await expect(modal(page)).toBeVisible();
      await expect(page.locator('#keyShareTitle')).toHaveText(en('keyShare.title', { key: en('preset.key', { n: 4 }), name: JAZZ.name }));
      await expect(page.locator('#keyShareStatus')).toHaveText(en('keyShare.noneChosen'));

      // Rows: the source first, then the list; the ones that cannot take a key say why.
      const rows = modal(page).locator('tbody tr');
      await expect(rows).toHaveCount(6);
      await expect(rows.nth(0)).toContainText(LR.friendlyName);
      await expect(rows.nth(0)).toContainText(en('keyShare.rowSource'));
      await expect(modal(page).locator(`tr[data-host="${ROSTER.office.host}"]`)).toContainText(en('keyShare.rowOffline'));
      await expect(modal(page).locator(`tr[data-host="${ROSTER.kitchen.host}"]`)).toContainText(en('keyShare.rowStock'));
      await expect(cell(page, LR.host, 4)).toHaveClass(/is-source/);
      await expect(cell(page, LR.host, 4)).toBeDisabled();
      await expect(cell(page, ROSTER.office.host, 1)).toHaveCount(0);
      // Twelve keys only where the speaker keeps them.
      await expect(cell(page, HALL.host, 8)).toBeEnabled();
      await expect(cell(page, BR.host, 8)).toHaveCount(0);

      // A column picks that key everywhere it can, and lets go again.
      await col(page, 6).click();
      for (const h of [BR.host, HALL.host, DINING.host]) await expect(cell(page, h, 6)).toHaveAttribute('aria-pressed', 'true');
      await expect(page.locator('#keyShareStatus')).toHaveText(en('keyShare.chosen', { count: 3 }));
      await col(page, 6).click();
      await expect(page.locator('#keyShareStatus')).toHaveText(en('keyShare.noneChosen'));

      // One key per speaker: a second pick in a row moves the choice.
      await cell(page, BR.host, 3).click();
      await cell(page, BR.host, 1).click();
      await expect(cell(page, BR.host, 3)).toHaveAttribute('aria-pressed', 'false');
      await expect(cell(page, BR.host, 1)).toHaveAttribute('aria-pressed', 'true');
      await cell(page, HALL.host, 8).click();
      await cell(page, DINING.host, 5).click();
      await expect(page.locator('#keyShareStatus')).toHaveText(en('keyShare.chosen', { count: 3 }));
      if (SHOTS && ui2) {
        await page.evaluate(() => { document.getElementById('keyShareBody').scrollLeft = 0; });
        await page.locator('#keyShareModal .modal-content').screenshot({ path: `${SHOTS}/key-share-overview.png` });
      }

      // The review: nothing written yet.
      await page.locator('#keyShareNext').click();
      const review = modal(page).locator('.keyshare-review');
      await expect(review).toHaveCount(3);
      await expect(review.nth(0)).toContainText(en('ui2.keyReview.replace', { key: en('preset.key', { n: 1 }), name: JAZZ.name, old: 'Old Station' }));
      // The overview's order: the speaker list sorts by name.
      await expect(review.nth(1)).toContainText(en('ui2.keyReview.onOtherKey', { key: en('preset.key', { n: 5 }), name: JAZZ.name, n: 2 }));
      await expect(review.nth(2)).toContainText(en('ui2.keyReview.copy', { key: en('preset.row2.key', { num: 8, n: 2 }), name: JAZZ.name }));
      expect(await mock.count('ShareKey')).toBe(0);
      expect((await mock.last('PreviewKeyShare')).args).toEqual([LR.host, LR.port, 4, [
        { host: BR.host, port: BR.port, slot: 1 },
        { host: DINING.host, port: DINING.port, slot: 5 },
        { host: HALL.host, port: HALL.port, slot: 8 },
      ]]);

      // Back keeps the choice.
      await page.locator('#keyShareBack').click();
      await expect(cell(page, HALL.host, 8)).toHaveAttribute('aria-pressed', 'true');
      await page.locator('#keyShareNext').click();
      await expect(review).toHaveCount(3);

      // Share: one speaker after another, then a line per speaker.
      await page.locator('#keyShareGo').click();
      const results = modal(page).locator('.keyshare-results li');
      await expect(results).toHaveCount(3);
      await expect(results.nth(0)).toHaveText(en('presets.keyCopyCopied', { target: BR.friendlyName, keys: en('preset.key', { n: 1 }) }));
      await expect(results.nth(1)).toHaveText(en('presets.keyCopyOnOtherKey', { target: DINING.friendlyName, key: en('preset.key', { n: 5 }), name: JAZZ.name, n: 2 }));
      await expect(results.nth(2)).toHaveText(en('presets.keyCopyCopied', { target: HALL.friendlyName, keys: en('preset.row2.key', { num: 8, n: 2 }) }));
      expect(await mock.count('ShareKey')).toBe(3);
      expect(await mock.maxOpen('ShareKey')).toBe(1);
      const st = (await mock.state()).presets;
      expect(st[BR.host].find((p) => p.slot === 1).name).toBe(JAZZ.name);
      expect(st[HALL.host].find((p) => p.slot === 8).name).toBe(JAZZ.name);
      expect(st[DINING.host].map((p) => p.slot)).toEqual([2]);
      await expect(page.locator('#keyShareClose')).toHaveText(en('common.close'));
      if (SHOTS && ui2) await page.locator('#keyShareModal .modal-content').screenshot({ path: `${SHOTS}/key-share-result.png` });
      await page.locator('#keyShareClose').click();
      await expect(modal(page)).toBeHidden();
    });

    test('2. Cancel and Escape write nothing', async ({ app, mock }) => {
      const { page } = app;
      await openCopy(page, 2);
      await cell(page, BR.host, 4).click();
      await page.keyboard.press('Escape');
      await expect(modal(page)).toBeHidden();
      await openCopy(page, 2);
      await expect(cell(page, BR.host, 4)).toHaveAttribute('aria-pressed', 'false');
      await page.locator('#keyShareClose').click();
      expect(await mock.count('ShareKey')).toBe(0);
    });
  });
}

test.describe('a single STR speaker', () => {
  test.use({ ui2: true, scenario: { boxes: ['livingRoom', 'kitchen'], presets: { livingRoom: KEPT } } });

  // Jens, 2026-12-26: moving a key on its own speaker goes through the same
  // menu entry and dialog.
  test('3. a key trades places with a taken key, and moves onto an empty one', async ({ app, mock }) => {
    const { page } = app;
    const st = async () => (await mock.state()).presets[LR.host];
    const at = async (slot) => ((await st()).find((p) => p.slot === slot) || {}).name;
    const other = await at(2);
    await openCopy(page, 4);
    await expect(page.locator('#keyShareIntro')).toHaveText(en('keyMove.hint'));
    await expect(cell(page, LR.host, 4)).toBeDisabled();
    await cell(page, LR.host, 2).click();
    if (SHOTS) await page.locator('#keyShareModal .modal-content').screenshot({ path: `${SHOTS}/key-move-choose.png` });
    await page.locator('#keyShareNext').click();
    await expect(modal(page).locator('.keyshare-review')).toContainText(en('keyMove.reviewSwap', { name: other, key: en('preset.key', { n: 2 }) }));
    await expect(page.locator('#keyShareGo')).toHaveText(en('preset.moveButton', { n: 2 }));
    expect(await mock.count('SwapPresets')).toBe(0);
    if (SHOTS) await page.locator('#keyShareModal .modal-content').screenshot({ path: `${SHOTS}/key-move-review.png` });
    await page.locator('#keyShareGo').click();
    await expect(modal(page).locator('.keyshare-results li')).toHaveText([en('keyMove.swapped', { a: 4, b: 2 })]);
    expect((await mock.last('SwapPresets')).args).toEqual([LR.host, LR.port, 4, 2]);
    expect([await at(2), await at(4)]).toEqual([JAZZ.name, other]);
    expect(await mock.count('ShareKey')).toBe(0);
    expect(await mock.count('MovePreset')).toBe(0);
    await page.locator('#keyShareClose').click();
    await expect(tile(page, 2).locator('.name')).toContainText(JAZZ.name);

    const free = 6;
    await openCopy(page, 2);
    await cell(page, LR.host, free).click();
    await page.locator('#keyShareNext').click();
    await page.locator('#keyShareGo').click();
    await expect(modal(page).locator('.keyshare-results li')).toHaveText([en('preset.movedToKey', { n: free, from: 2 })]);
    expect((await mock.last('MovePreset')).args).toEqual([LR.host, LR.port, 2, free]);
    await page.locator('#keyShareClose').click();
    await expect(tile(page, free).locator('.name')).toContainText(JAZZ.name);
  });
});
