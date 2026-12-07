// helpers/keyactions.mjs: the "More key actions" menu by the keys
// (src/views/music/keysmenu.js). Transfer and Print stickers are its entries
// since discussion #2272. The classic layout keeps it under the Radio keys;
// the UI 2.0 preview has it beside the keys' heading on Speakers > Keys and
// alarms since discussion #2350 (src/shell2/speakers/keyeditor.js).

import { expect } from '@playwright/test';

export const keyActionsBtn = (page) => page.locator('#keyActionsBtn');
export const keyActionsMenu = (page) => page.locator('#keyActionsMenu');

// openUi2KeysTab opens Speakers > Keys and alarms on the speaker you control,
// where the preview shows the menu.
export async function openUi2KeysTab(page) {
  await page.locator('#ui2Tabs .ui2-nav-item[data-view="speakers"]').click();
  await page.locator('#ui2SpkTab-keys').click();
  await expect(page.locator('#ui2KeyEditor #kaeKeyActions #keyActionsBtn')).toBeVisible();
}

// reachKeyActions brings the menu button on screen: nothing to do in the
// classic layout, Speakers > Keys and alarms in the preview.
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

// chooseKeyAction opens the menu and chooses one entry by its id
// ('presetTransferBtn', 'stickerPrintBtn').
export async function chooseKeyAction(page, id) {
  await openKeyActions(page);
  await page.locator(`#keyActionsMenu #${id}`).click();
}
