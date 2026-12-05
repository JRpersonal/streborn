// helpers/keyactions.mjs: the "More key actions" menu by the keys
// (src/views/music/keysmenu.js), in both layouts. Transfer and Print stickers
// are its entries since discussion #2272.

import { expect } from '@playwright/test';

export const keyActionsBtn = (page) => page.locator('#keyActionsBtn');
export const keyActionsMenu = (page) => page.locator('#keyActionsMenu');

// openKeyActions opens the menu with a click, the way a mouse user does.
export async function openKeyActions(page) {
  if ((await keyActionsBtn(page).getAttribute('aria-expanded')) !== 'true') await keyActionsBtn(page).click();
  await expect(keyActionsMenu(page)).toBeVisible();
}

// chooseKeyAction opens the menu and chooses one entry by its id
// ('presetTransferBtn', 'stickerPrintBtn').
export async function chooseKeyAction(page, id) {
  await openKeyActions(page);
  await page.locator(`#keyActionsMenu #${id}`).click();
}
