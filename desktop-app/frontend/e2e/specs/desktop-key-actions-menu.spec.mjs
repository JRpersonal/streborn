// A calmer Radio page (discussion #2272):
//   - Transfer and Print stickers are entries of one "More key actions" menu
//     by the keys (src/views/music/keysmenu.js), in both layouts (in the UI 2.0
//     preview by the keys on Speakers > Keys and alarms, #2350), with the
//     menu button pattern: aria-haspopup, aria-expanded, role=menu/menuitem,
//     arrow keys, Escape back to the button, a click outside closes it, and
//     Transfer off as a disabled entry the keyboard still reaches;
//   - the line on how the keys work left the Radio page for Help and info,
//     and stays the keys' description for a screen reader;
//   - with half of a stereo pair chosen before the first zone round, the
//     heading over the keys turns into the pair's name once the round lands.
//
//   E2E_PORT=4186 npx playwright test specs/desktop-key-actions-menu.spec.mjs

import { test, expect } from '../fixtures.mjs';
import { en } from '../helpers/i18n.mjs';
import { keyActionsBtn, keyActionsMenu, openKeyActions, reachKeyActions } from '../helpers/keyactions.mjs';
import { speakersScenario, mergeScenario } from '../../testkit/scenario.mjs';
import { SPEAKERS3 } from '../../testkit/demo-data.mjs';

const transfer = (page) => page.locator('#presetTransferBtn');
const stickers = (page) => page.locator('#stickerPrintBtn');
const items = (page) => keyActionsMenu(page).getByRole('menuitem');

for (const ui2 of [false, true]) {
  test.describe(ui2 ? 'UI 2.0 preview' : 'classic layout', () => {
    test.use({ ui2 });

    test('1. one menu button, 40 px to hit, holds Transfer and Print stickers', async ({ app }) => {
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
      // Neither entry is on the page before the menu opens.
      await expect(keyActionsMenu(page)).toBeHidden();
      await expect(transfer(page)).toBeHidden();
      await expect(stickers(page)).toBeHidden();

      await btn.click();
      await expect(btn).toHaveAttribute('aria-expanded', 'true');
      await expect(keyActionsMenu(page)).toHaveAttribute('role', 'menu');
      await expect(keyActionsMenu(page)).toHaveAccessibleName(en('presets.keyActions'));
      await expect(items(page)).toHaveCount(2);
      await expect(items(page).nth(0)).toHaveText(en('presets.transferBtn'));
      await expect(items(page).nth(1)).toHaveText(en('stickers.btn'));
      // Each entry is named by the words it shows (WCAG 2.5.3); what Transfer
      // does is its tooltip and description.
      await expect(transfer(page)).toHaveAccessibleName(en('presets.transferBtn'));
      await expect(transfer(page)).toHaveAccessibleDescription(en('settingsView.copyPresetsHeading'));
      await expect(stickers(page)).toHaveAccessibleName(en('stickers.btn'));
      for (const el of [transfer(page), stickers(page)]) {
        const b = await el.boundingBox();
        expect(b.height).toBeGreaterThanOrEqual(40);
      }
      // A second click closes it.
      await btn.click();
      await expect(keyActionsMenu(page)).toBeHidden();
      await expect(btn).toHaveAttribute('aria-expanded', 'false');
    });

    test('2. the keyboard opens it, walks it with the arrows and Escape goes back', async ({ app }) => {
      const { page } = app;
      await reachKeyActions(page);
      const btn = keyActionsBtn(page);
      await btn.focus();
      await page.keyboard.press('Enter');
      await expect(keyActionsMenu(page)).toBeVisible();
      await expect(transfer(page)).toBeFocused();
      await page.keyboard.press('ArrowDown');
      await expect(stickers(page)).toBeFocused();
      await page.keyboard.press('ArrowDown');
      await expect(transfer(page)).toBeFocused();
      await page.keyboard.press('ArrowUp');
      await expect(stickers(page)).toBeFocused();
      await page.keyboard.press('Home');
      await expect(transfer(page)).toBeFocused();
      await page.keyboard.press('End');
      await expect(stickers(page)).toBeFocused();
      await page.keyboard.press('Escape');
      await expect(keyActionsMenu(page)).toBeHidden();
      await expect(btn).toHaveAttribute('aria-expanded', 'false');
      await expect(btn).toBeFocused();
      // Arrow Up opens it on the last entry, Arrow Down on the first.
      await page.keyboard.press('ArrowUp');
      await expect(stickers(page)).toBeFocused();
      await page.keyboard.press('Escape');
      await page.keyboard.press('ArrowDown');
      await expect(transfer(page)).toBeFocused();
      // Tab leaves the menu and closes it.
      await page.keyboard.press('Tab');
      await expect(keyActionsMenu(page)).toBeHidden();
      await expect(btn).toHaveAttribute('aria-expanded', 'false');
    });

    test('3. a click outside closes it, and an entry keeps its old action', async ({ app }) => {
      const { page } = app;
      await openKeyActions(page);
      await page.locator(ui2 ? '#kaeKeysLabel' : '.topbar-title').click();
      await expect(keyActionsMenu(page)).toBeHidden();
      // Transfer opens the same dialog it always did, and the menu is closed.
      await openKeyActions(page);
      await transfer(page).click();
      await expect(keyActionsMenu(page)).toBeHidden();
      await expect(page.locator('#presetXferTarget')).toBeVisible();
    });

    test.describe('with no other speaker to copy to', () => {
      test.use({ scenario: { boxes: ['livingRoom', 'kitchen'] } });

      test('4. Transfer is a disabled entry the keyboard still reaches, and does nothing', async ({ app }) => {
        const { page } = app;
        await reachKeyActions(page);
        await keyActionsBtn(page).focus();
        await page.keyboard.press('Enter');
        await expect(transfer(page)).toBeFocused();
        await expect(transfer(page)).toHaveAttribute('aria-disabled', 'true');
        await expect(transfer(page)).toBeDisabled();
        await expect(transfer(page)).not.toHaveAttribute('disabled', /.*/);
        await expect(transfer(page)).toHaveAttribute('title', en('presets.transferNoTargets'));
        await expect(transfer(page)).toHaveAccessibleDescription(en('presets.transferNoTargets'));
        await page.keyboard.press('Enter');
        // force: Playwright itself waits for an aria-disabled entry to turn on.
        await transfer(page).click({ force: true });
        await expect(page.locator('#presetXferTarget')).toHaveCount(0);
        await expect(keyActionsMenu(page)).toBeVisible();
        // Print stickers next to it works.
        await page.keyboard.press('ArrowDown');
        await expect(stickers(page)).toBeFocused();
        await expect(stickers(page)).not.toHaveAttribute('aria-disabled', /.*/);
      });
    });
  });
}

test.describe('UI 2.0 Radio, calmer', () => {
  test.use({ ui2: true });

  test('5. Radio has no menu and no hint line; the keys still say how they work', async ({ app }) => {
    const { page } = app;
    await expect(page.locator('#ui2KeysTitle')).toBeVisible();
    // Transfer and Print stickers moved to Speakers > Keys and alarms (#2350).
    await expect(page.locator('#view-box #keyActionsBtn')).toBeHidden();
    await expect(page.locator('#view-box .preset-copy-row')).toBeHidden();
    // No visible line on how the keys work; the keys keep it as their
    // description for a screen reader.
    for (const k of ['ui2.radio.keysHint', 'ui2.radio.keysEditHint']) {
      await expect(page.locator('#view-box').getByText(en(k), { exact: false })).toHaveCount(1);
    }
    expect((await page.locator('#ui2KeysHint').boundingBox()).width).toBeLessThanOrEqual(1);
    const body = page.locator('#presets .preset-body[role="button"]').first();
    await expect(body).toHaveAccessibleDescription(`${en('ui2.radio.keysHint')} ${en('ui2.radio.keysEditHint')}`);
  });

  test('5b. the menu sits right beside the keys heading of Speakers > Keys and alarms', async ({ app }) => {
    const { page } = app;
    await reachKeyActions(page);
    await expect(page.locator('#ui2KeyEditor .kae-keys-head #keyActionsBtn')).toBeVisible();
    const title = await page.locator('#kaeKeysLabel').boundingBox();
    const btn = await keyActionsBtn(page).boundingBox();
    expect(btn.x).toBeGreaterThan(title.x + title.width);
    expect(btn.x - (title.x + title.width)).toBeLessThanOrEqual(32);
    expect(Math.abs((btn.y + btn.height / 2) - (title.y + title.height / 2))).toBeLessThanOrEqual(8);
    // It stays there across the page's repaints and a trip to another tab.
    await page.locator('#ui2SpkTab-sound').click();
    await page.locator('#ui2SpkTab-keys').click();
    await expect(page.locator('#ui2KeyEditor .kae-keys-head #keyActionsBtn')).toBeVisible();
    await openKeyActions(page);
    await expect(page.locator('#presetTransferBtn')).toBeVisible();
    await expect(page.locator('#stickerPrintBtn')).toBeVisible();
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
