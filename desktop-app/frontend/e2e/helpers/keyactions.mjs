// helpers/keyactions.mjs: Transfer and the "More key actions" menu by the
// keys (src/views/music/keysmenu.js). Transfer is a button of its own next to
// the menu; the menu holds Print stickers (discussion #2272, Transfer out of
// the menu afterwards so people find it). The classic layout keeps both under
// the Radio keys; the UI 2.0 preview has them beside the keys' heading on
// Speakers > Keys and alarms since discussion #2350
// (src/shell2/speakers/keyeditor.js), and Radio in the preview has a Transfer
// of its own in the keys' head line (#ui2KeysTransferBtn).

import { expect } from '@playwright/test';

export const keyActionsBtn = (page) => page.locator('#keyActionsBtn');
export const keyActionsMenu = (page) => page.locator('#keyActionsMenu');
export const transferBtn = (page) => page.locator('#presetTransferBtn');
export const radioTransferBtn = (page) => page.locator('#ui2KeysTransferBtn');

// openUi2KeysTab opens Speakers > Keys and alarms on the speaker you control,
// where the preview shows Transfer and the menu.
export async function openUi2KeysTab(page) {
  await page.locator('#ui2Tabs .ui2-nav-item[data-view="speakers"]').click();
  await page.locator('#ui2SpkTab-keys').click();
  await expect(page.locator('#ui2KeyEditor #kaeKeyActions #keyActionsBtn')).toBeVisible();
}

// reachKeyActions brings Transfer and the menu button on screen: nothing to
// do in the classic layout, Speakers > Keys and alarms in the preview.
export async function reachKeyActions(page) {
  if (await keyActionsBtn(page).isVisible()) return;
  if (await page.locator('html.ui2').count()) await openUi2KeysTab(page);
  await expect(keyActionsBtn(page)).toBeVisible();
}

// openKeyActions opens the menu with a click, the way a mouse user does.
export async function openKeyActions(page) {
  await reachKeyActions(page);
  if ((await keyActionsBtn(page).getAttribute('aria-expanded')) !== 'true') await keyActionsBtn(page).click();
  await expect(keyActionsMenu(page)).toBeVisible();
}

// pressTransfer presses Transfer next to the menu (in the preview on Speakers
// > Keys and alarms), the way a mouse user does.
export async function pressTransfer(page) {
  await reachKeyActions(page);
  await transferBtn(page).click();
}

// chooseKeyAction opens the menu and chooses one entry by its id
// ('stickerPrintBtn'). Transfer is no menu entry: pressTransfer.
export async function chooseKeyAction(page, id) {
  await openKeyActions(page);
  await page.locator(`#keyActionsMenu #${id}`).click();
}
