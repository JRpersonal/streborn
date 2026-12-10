// helpers/keyactions.mjs: Transfer and the "More key actions" menu by the
// keys (src/views/music/keysmenu.js). Where they are:
//   - the classic layout: under the Radio keys, Transfer (#presetTransferBtn)
//     as a button of its own next to the menu, which holds Print stickers
//     (discussion #2272, Transfer out of the menu afterwards so people find
//     it);
//   - Radio in the UI 2.0 preview: the menu alone at the end of the keys' head
//     line, with two entries, Transfer (#ui2KeysTransferItem) and Print
//     stickers;
//   - Speakers > Keys and alarms in the preview (#2350,
//     src/shell2/speakers/keyeditor.js): Transfer (#presetTransferBtn) and
//     Print stickers (#kaeStickerBtn) as two buttons, no menu.

import { expect } from '@playwright/test';

export const keyActionsBtn = (page) => page.locator('#keyActionsBtn');
export const keyActionsMenu = (page) => page.locator('#keyActionsMenu');
export const transferBtn = (page) => page.locator('#presetTransferBtn');
export const radioTransferItem = (page) => page.locator('#ui2KeysTransferItem');
export const editorStickerBtn = (page) => page.locator('#kaeStickerBtn');

const isUi2 = async (page) => (await page.locator('html.ui2').count()) > 0;

// openUi2KeysTab opens Speakers > Keys and alarms on the speaker you control,
// where the preview shows Transfer and Print stickers as buttons.
export async function openUi2KeysTab(page) {
  await page.locator('#ui2Tabs .ui2-nav-item[data-view="speakers"]').click();
  await page.locator('#ui2SpkTab-keys').click();
  await expect(page.locator('#ui2KeyEditor #kaeKeyActions #presetTransferBtn')).toBeVisible();
  await expect(page.locator('#ui2KeyEditor #kaeKeyActions #kaeStickerBtn')).toBeVisible();
}

// reachKeyActions brings the menu button on screen: nothing to do in the
// classic layout, Radio in the preview.
export async function reachKeyActions(page) {
  if (await keyActionsBtn(page).isVisible()) return;
  if (await isUi2(page)) await page.locator('#ui2Tabs .ui2-nav-item[data-view="box"]').click();
  await expect(keyActionsBtn(page)).toBeVisible();
}

// reachTransfer brings Transfer (#presetTransferBtn) on screen: nothing to do
// in the classic layout, Speakers > Keys and alarms in the preview.
export async function reachTransfer(page) {
  if (await transferBtn(page).isVisible()) return;
  if (await isUi2(page)) await openUi2KeysTab(page);
  await expect(transferBtn(page)).toBeVisible();
}

// openKeyActions opens the menu with a click, the way a mouse user does.
export async function openKeyActions(page) {
  await reachKeyActions(page);
  if ((await keyActionsBtn(page).getAttribute('aria-expanded')) !== 'true') await keyActionsBtn(page).click();
  await expect(keyActionsMenu(page)).toBeVisible();
}

// pressTransfer presses Transfer (in the preview on Speakers > Keys and
// alarms), the way a mouse user does.
export async function pressTransfer(page) {
  await reachTransfer(page);
  await transferBtn(page).click();
}

// chooseKeyAction opens the menu and chooses one entry by its id
// ('stickerPrintBtn'; on Radio in the preview also 'ui2KeysTransferItem').
export async function chooseKeyAction(page, id) {
  await openKeyActions(page);
  await page.locator(`#keyActionsMenu #${id}`).click();
}
