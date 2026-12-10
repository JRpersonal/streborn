// A calmer Radio page (discussion #2272), and Transfer easy to find:
//   - Transfer is a small button of its own next to the "More key actions"
//     menu (src/views/music/keysmenu.js), which holds Print stickers, where
//     space is tight: under the keys in the classic layout, at the end of the
//     keys' head line on Radio in the UI 2.0 preview (Radio's own Transfer
//     there). The menu keeps the menu button pattern: aria-haspopup,
//     aria-expanded, role=menu/menuitem, arrow keys, Escape back to the
//     button, a click outside closes it. Transfer without another speaker is
//     off by aria-disabled, and the keyboard still reaches it;
//   - Speakers > Keys and alarms in the preview has room: Transfer and Print
//     stickers are two buttons by its heading, no menu (#2350);
//   - Radio's own Transfer runs the same flow, its review and result line
//     under the head line;
//   - the line on how the keys work left the Radio page for Help and info,
//     and stays the keys' description for a screen reader;
//   - with half of a stereo pair chosen before the first zone round, the
//     heading over the keys turns into the pair's name once the round lands.
//
//   E2E_PORT=4186 npx playwright test specs/desktop-key-actions-menu.spec.mjs

import { test, expect } from '../fixtures.mjs';
import { en } from '../helpers/i18n.mjs';
import {
  editorStickerBtn, keyActionsBtn, keyActionsMenu, openKeyActions, openUi2KeysTab, radioTransferBtn, reachKeyActions, reachTransfer,
} from '../helpers/keyactions.mjs';
import { speakersScenario, mergeScenario } from '../../testkit/scenario.mjs';
import { SPEAKERS3, ROSTER } from '../../testkit/demo-data.mjs';

const classicTransfer = (page) => page.locator('#presetTransferBtn');
const stickers = (page) => page.locator('#stickerPrintBtn');
const items = (page) => keyActionsMenu(page).getByRole('menuitem');

// The stickers of the living room were saved with other keys on them: the
// out-of-date dot is on from the first read of its keys.
const STALE_STICKERS = { seed: { extraStorage: { 'str.stickerPrinted': JSON.stringify({ [ROSTER.livingRoom.deviceID]: 'an-older-sheet' }) } } };

for (const ui2 of [false, true]) {
  test.describe(ui2 ? 'UI 2.0 preview' : 'classic layout', () => {
    test.use({ ui2 });
    // The Transfer beside the menu: the classic one under the keys, Radio's
    // own in the preview's head line.
    const transfer = ui2 ? radioTransferBtn : classicTransfer;

    test('1. Transfer is a button next to the menu, which holds Print stickers', async ({ app }) => {
      const { page } = app;
      await reachKeyActions(page);
      const btn = keyActionsBtn(page);
      await expect(btn).toBeVisible();
      await expect(btn).toHaveAccessibleName(en('presets.keyActions'));
      await expect(btn).toHaveAttribute('aria-haspopup', 'menu');
      await expect(btn).toHaveAttribute('aria-expanded', 'false');
      const box = await btn.boundingBox();
      expect(box.width).toBeGreaterThanOrEqual(40);
      expect(box.height).toBeGreaterThanOrEqual(40);
      // Transfer is on the page with the menu closed, left of the menu button
      // and on its line; Print stickers is not.
      await expect(keyActionsMenu(page)).toBeHidden();
      await expect(transfer(page)).toBeVisible();
      await expect(stickers(page)).toBeHidden();
      await expect(transfer(page)).not.toHaveAttribute('role', /.*/);
      const tb = await transfer(page).boundingBox();
      expect(tb.x + tb.width).toBeLessThanOrEqual(box.x);
      expect(box.x - (tb.x + tb.width)).toBeLessThanOrEqual(24);
      expect(Math.abs((tb.y + tb.height / 2) - (box.y + box.height / 2))).toBeLessThanOrEqual(4);
      expect(tb.height).toBeGreaterThanOrEqual(40);
      // Named by the words it shows (WCAG 2.5.3); what it does is its
      // tooltip and description.
      await expect(transfer(page)).toHaveAccessibleName(en('presets.transferBtn'));
      await expect(transfer(page)).toHaveAccessibleDescription(en('presets.transferTooltip'));

      await btn.click();
      await expect(btn).toHaveAttribute('aria-expanded', 'true');
      await expect(keyActionsMenu(page)).toHaveAttribute('role', 'menu');
      await expect(keyActionsMenu(page)).toHaveAccessibleName(en('presets.keyActions'));
      await expect(items(page)).toHaveCount(1);
      await expect(items(page).nth(0)).toHaveText(en('stickers.btn'));
      await expect(keyActionsMenu(page).locator('#presetTransferBtn')).toHaveCount(0);
      await expect(stickers(page)).toHaveAccessibleName(en('stickers.btn'));
      expect((await stickers(page).boundingBox()).height).toBeGreaterThanOrEqual(40);
      // A second click closes it.
      await btn.click();
      await expect(keyActionsMenu(page)).toBeHidden();
      await expect(btn).toHaveAttribute('aria-expanded', 'false');
    });

    test('2. the keyboard opens the menu on Print stickers and Escape goes back', async ({ app }) => {
      const { page } = app;
      await reachKeyActions(page);
      const btn = keyActionsBtn(page);
      // Transfer comes right before the menu button in the Tab order.
      await transfer(page).focus();
      await page.keyboard.press('Tab');
      await expect(btn).toBeFocused();
      await page.keyboard.press('Enter');
      await expect(keyActionsMenu(page)).toBeVisible();
      await expect(stickers(page)).toBeFocused();
      // One entry: the arrows, Home and End stay on it.
      for (const key of ['ArrowDown', 'ArrowUp', 'Home', 'End']) {
        await page.keyboard.press(key);
        await expect(stickers(page)).toBeFocused();
      }
      await page.keyboard.press('Escape');
      await expect(keyActionsMenu(page)).toBeHidden();
      await expect(btn).toHaveAttribute('aria-expanded', 'false');
      await expect(btn).toBeFocused();
      // Arrow Up and Arrow Down open it on its entry.
      await page.keyboard.press('ArrowUp');
      await expect(stickers(page)).toBeFocused();
      await page.keyboard.press('Escape');
      await page.keyboard.press('ArrowDown');
      await expect(stickers(page)).toBeFocused();
      // Tab leaves the menu and closes it.
      await page.keyboard.press('Tab');
      await expect(keyActionsMenu(page)).toBeHidden();
      await expect(btn).toHaveAttribute('aria-expanded', 'false');
    });

    test('3. a click outside closes the menu, and Transfer opens its dialog', async ({ app }) => {
      const { page } = app;
      await openKeyActions(page);
      await page.locator(ui2 ? '#ui2KeysTitle' : '.topbar-title').click();
      await expect(keyActionsMenu(page)).toBeHidden();
      // Transfer opens the same dialog it always did, with one click.
      await transfer(page).click();
      await expect(page.locator('#presetXferTarget')).toBeVisible();
    });

    test.describe('with no other speaker to copy to', () => {
      test.use({ scenario: { boxes: ['livingRoom', 'kitchen'] } });

      test('4. Transfer is off, the keyboard still reaches it, and it does nothing', async ({ app }) => {
        const { page } = app;
        // Radio in the preview shows no Transfer then (5d); the one that is
        // off sits on Speakers > Keys and alarms.
        if (ui2) await expect(radioTransferBtn(page)).toBeHidden();
        await reachTransfer(page);
        const off = classicTransfer(page);
        await off.focus();
        await expect(off).toBeFocused();
        await expect(off).toHaveAttribute('aria-disabled', 'true');
        await expect(off).toBeDisabled();
        await expect(off).not.toHaveAttribute('disabled', /.*/);
        await expect(off).toHaveAttribute('title', en('presets.transferNoTargets'));
        await expect(off).toHaveAccessibleDescription(en('presets.transferNoTargets'));
        await page.keyboard.press('Enter');
        // force: Playwright itself waits for an aria-disabled button to turn on.
        await off.click({ force: true });
        await expect(page.locator('#presetXferTarget')).toHaveCount(0);
        // Print stickers in the menu works; on Radio in the preview the menu
        // alone ends the keys' head line.
        await reachKeyActions(page);
        if (ui2) {
          const head = await page.locator('#view-box .ui2-keys-head').boundingBox();
          const mb = await keyActionsBtn(page).boundingBox();
          expect(head.x + head.width - (mb.x + mb.width)).toBeLessThanOrEqual(2);
        }
        await keyActionsBtn(page).focus();
        await page.keyboard.press('Enter');
        await expect(stickers(page)).toBeFocused();
        await expect(stickers(page)).not.toHaveAttribute('aria-disabled', /.*/);
      });
    });
  });
}

test.describe('UI 2.0 Radio, calmer', () => {
  test.use({ ui2: true });

  test('5. Radio has no classic row and no hint line; the keys still say how they work', async ({ app }) => {
    const { page } = app;
    await expect(page.locator('#ui2KeysTitle')).toBeVisible();
    // The classic row is gone from Radio: its menu sits in the keys' head
    // line, after Radio's own Transfer (5e); its Transfer on Speakers > Keys
    // and alarms (#2350).
    await expect(page.locator('#view-box .preset-copy-row')).toBeHidden();
    await expect(page.locator('#view-box .preset-copy-row #keyActionsBtn')).toHaveCount(0);
    await expect(page.locator('#keyActionsBtn')).toHaveCount(1);
    // No visible line on how the keys work; the keys keep it as their
    // description for a screen reader.
    for (const k of ['ui2.radio.keysHint', 'ui2.radio.keysEditHint']) {
      await expect(page.locator('#view-box').getByText(en(k), { exact: false })).toHaveCount(1);
    }
    expect((await page.locator('#ui2KeysHint').boundingBox()).width).toBeLessThanOrEqual(1);
    const body = page.locator('#presets .preset-body[role="button"]').first();
    await expect(body).toHaveAccessibleDescription(`${en('ui2.radio.keysHint')} ${en('ui2.radio.keysEditHint')}`);
  });

  test('5b. Transfer and Print stickers are two buttons right beside the one heading of Speakers > Keys and alarms', async ({ app }) => {
    const { page } = app;
    await openUi2KeysTab(page);
    const own = editorStickerBtn(page);
    await expect(page.locator('#ui2KeyEditor .kae-keys-head #presetTransferBtn')).toBeVisible();
    await expect(page.locator('#ui2KeyEditor .kae-keys-head #kaeStickerBtn')).toBeVisible();
    // No menu here: there is room for both.
    await expect(page.locator('#ui2KeyEditor #keyActionsBtn')).toHaveCount(0);
    await expect(keyActionsBtn(page)).toBeHidden();
    await expect(own).toHaveAccessibleName(en('stickers.btn'));
    await expect(own).not.toHaveAttribute('role', /.*/);
    await expect(own.locator('.sticker-stale-dot')).toBeHidden();
    const title = await page.locator('#kaeTitle').boundingBox();
    const tb = await page.locator('#presetTransferBtn').boundingBox();
    const sb = await own.boundingBox();
    expect(tb.x).toBeGreaterThan(title.x + title.width);
    expect(tb.x - (title.x + title.width)).toBeLessThanOrEqual(32);
    expect(sb.x).toBeGreaterThan(tb.x + tb.width);
    expect(sb.x - (tb.x + tb.width)).toBeLessThanOrEqual(24);
    expect(sb.height).toBeGreaterThanOrEqual(40);
    for (const b of [tb, sb]) expect(Math.abs((b.y + b.height / 2) - (title.y + title.height / 2))).toBeLessThanOrEqual(8);
    // "Keys of ..." no longer repeats the heading on screen; it still names
    // the keys' group for a screen reader.
    await expect(page.locator('#kaeKeysLabel')).toHaveClass(/\bu-sr-only\b/);
    // They stay there across the page's repaints and a trip to another tab.
    await page.locator('#ui2SpkTab-sound').click();
    await page.locator('#ui2SpkTab-keys').click();
    await expect(page.locator('#ui2KeyEditor .kae-keys-head #presetTransferBtn')).toBeVisible();
    await expect(page.locator('#ui2KeyEditor .kae-keys-head #kaeStickerBtn')).toBeVisible();
    // One click opens the sheet; Escape gives the keyboard back to the button.
    await own.click();
    await expect(page.locator('#stickerModal')).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.locator('#stickerModal')).toBeHidden();
    await expect(own).toBeFocused();
  });

  test('5e. the "More key actions" menu ends Radio\'s head line after Transfer and opens Print stickers', async ({ app }) => {
    const { page } = app;
    const radioBtn = radioTransferBtn(page);
    const btn = keyActionsBtn(page);
    await expect(radioBtn).toBeVisible();
    await expect(page.locator('#view-box .ui2-keys-head #keyActionsBtn')).toBeVisible();
    await expect(btn).toHaveAccessibleName(en('presets.keyActions'));
    // Right after Transfer, on its line, at the end of the head line.
    const head = await page.locator('#view-box .ui2-keys-head').boundingBox();
    const rb = await radioBtn.boundingBox();
    const mb = await btn.boundingBox();
    expect(mb.x).toBeGreaterThan(rb.x + rb.width);
    expect(mb.x - (rb.x + rb.width)).toBeLessThanOrEqual(24);
    expect(Math.abs((rb.y + rb.height / 2) - (mb.y + mb.height / 2))).toBeLessThanOrEqual(4);
    expect(head.x + head.width - (mb.x + mb.width)).toBeLessThanOrEqual(2);
    expect(mb.width).toBeGreaterThanOrEqual(40);
    expect(mb.height).toBeGreaterThanOrEqual(40);
    // Transfer, then the menu button, in the Tab order.
    await radioBtn.focus();
    await page.keyboard.press('Tab');
    await expect(btn).toBeFocused();
    // The keyboard opens it on Print stickers; Escape goes back.
    await page.keyboard.press('Enter');
    await expect(keyActionsMenu(page)).toBeVisible();
    await expect(stickers(page)).toBeFocused();
    await expect(items(page)).toHaveCount(1);
    // The list opens under the button and stays inside the window.
    const list = await keyActionsMenu(page).boundingBox();
    expect(list.y).toBeGreaterThanOrEqual(mb.y + mb.height);
    expect(list.x + list.width).toBeLessThanOrEqual(page.viewportSize().width);
    await page.keyboard.press('Escape');
    await expect(keyActionsMenu(page)).toBeHidden();
    await expect(btn).toBeFocused();
    // Print stickers opens the sheet; Escape gives the keyboard back to the
    // menu button.
    await openKeyActions(page);
    await stickers(page).click();
    await expect(page.locator('#stickerModal')).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.locator('#stickerModal')).toBeHidden();
    await expect(keyActionsMenu(page)).toBeHidden();
    await expect(btn).toBeFocused();
  });

  test.describe('with stickers that are out of date', () => {
    test.use({ scenario: STALE_STICKERS });

    test('5f. the yellow dot is on Radio\'s menu button, on its Print stickers and on the key editor\'s button', async ({ app }) => {
      const { page } = app;
      // On the closed menu's button, without opening it.
      await expect(page.locator('#view-box .ui2-keys-head #keyActionsStaleDot')).toBeVisible();
      await openKeyActions(page);
      await expect(page.locator('#stickerStaleDot')).toBeVisible();
      await expect(stickers(page)).toHaveAccessibleName(new RegExp(en('stickers.stale')));
      await page.keyboard.press('Escape');
      // Speakers > Keys and alarms: on its own Print stickers button.
      await openUi2KeysTab(page);
      await expect(page.locator('#kaeStickerStaleDot')).toBeVisible();
      await expect(editorStickerBtn(page)).toHaveAccessibleName(new RegExp(en('stickers.stale')));
      await expect(editorStickerBtn(page)).toHaveAttribute('title', en('stickers.stale'));
    });
  });

  test('5c. Radio\'s own Transfer ends the keys\' head line and runs the same flow there', async ({ app, mock }) => {
    const { page } = app;
    const radioBtn = radioTransferBtn(page);
    await expect(radioBtn).toBeVisible();
    await expect(page.locator('#view-box .ui2-keys-head #ui2KeysTransferBtn')).toBeVisible();
    await expect(radioBtn).toHaveAccessibleName(en('presets.transferBtn'));
    await expect(radioBtn).toHaveAccessibleDescription(en('presets.transferTooltip'));
    const title = await page.locator('#ui2KeysTitle').boundingBox();
    const rb = await radioBtn.boundingBox();
    expect(rb.x).toBeGreaterThan(title.x + title.width);
    expect(Math.abs((rb.y + rb.height / 2) - (title.y + title.height / 2))).toBeLessThanOrEqual(8);
    expect(rb.height).toBeGreaterThanOrEqual(40);
    // The same dialog, and in the preview the same review, here under the
    // keys' head line of Radio.
    await mock.resetCalls();
    await radioBtn.click();
    await expect(page.locator('#presetXferKeys')).toBeVisible();
    await page.locator('#presetXferTarget').selectOption(`${ROSTER.bedroom.host}|${ROSTER.bedroom.port}`);
    await page.locator('#warnConfirm').click();
    await expect(page.locator('#view-box #ui2XferReview')).toBeVisible();
    await expect(radioBtn).toBeDisabled();
    await page.keyboard.press('Escape');
    await expect(page.locator('#ui2XferReview')).toHaveCount(0);
    await expect(page.locator('#view-box #ui2XferStatus')).toHaveText(en('ui2.keyReview.cancelled'));
    await expect(radioBtn).toBeEnabled();
    await expect(radioBtn).toBeFocused();
    expect(await mock.count('CopyPresetKeysAcrossBoxes')).toBe(0);
    expect(await mock.count('CopyPresetsAcrossBoxes')).toBe(0);
  });

  test.describe('with no other speaker to copy to', () => {
    test.use({ scenario: { boxes: ['livingRoom', 'kitchen'] } });

    test('5d. Radio shows no Transfer', async ({ app }) => {
      const { page } = app;
      await expect(page.locator('#ui2KeysTitle')).toBeVisible();
      await expect(radioTransferBtn(page)).toBeHidden();
    });
  });

  test('6. Help and info says how the keys work, and its Radio link goes there', async ({ app }) => {
    const { page } = app;
    await page.locator('#ui2Tabs .ui2-nav-item[data-view="help"]').click();
    const sec = page.locator('#view-help [data-section="keys"]');
    await expect(sec).toBeVisible();
    await expect(sec.getByRole('heading', { level: 3 })).toHaveText(en('ui2.help.keys'));
    const radio = en('ui2.nav.radio');
    await expect(sec).toContainText(en('ui2.help.keysWhat', { radio }));
    await expect(sec).toContainText(en('ui2.help.keysHold', { radio }));
    await expect(sec).toContainText(en('ui2.help.keysEdit', { radio }));
    await sec.getByRole('button', { name: radio }).click();
    await expect(page.locator('#ui2KeysTitle')).toBeVisible();
  });

  test.describe('half of a stereo pair chosen before the first zone round', () => {
    const pair = SPEAKERS3.zones.terraceLeft.stereo;
    test.use({
      scenario: mergeScenario(speakersScenario(), {
        current: 'terraceLeft',
        bindings: { GetZoneState: { delayMs: 2500 } },
      }),
    });

    test('7. the keys name the pair once the round lands', async ({ app }) => {
      const { page } = app;
      const unit = `${pair.name} (stereo)`;
      // The heading is "Keys" alone (#2272); the keys themselves name the pair.
      await expect(page.locator('#ui2KeysTitle')).toHaveText('Keys');
      const body = page.locator('#presets .preset-body[role="button"]').first();
      if (await body.count()) await expect(body).toHaveAttribute('aria-label', new RegExp(`^Key 1 on ${unit.replace(/[()]/g, '\\$&')}`), { timeout: 15_000 });
      const tabs = page.locator('#presetRowTabs');
      if (await tabs.isVisible()) await expect(tabs).toHaveAttribute('aria-label', `Keys on ${unit}`);
      // The sidebar names the pair too; on screen its two drawn halves say
      // "stereo", so the words leave it out (#2280).
      await expect(page.locator('#ui2SpkLists .ui2-spk-row.is-pair .ui2-spk-name')).toHaveText(pair.name);
    });
  });
});
