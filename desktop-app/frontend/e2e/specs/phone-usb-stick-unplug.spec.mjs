// The phone remote's line about the USB stick in the speaker (#1136) follows
// the stick. Discussion #2734: an ST Reborn install stick was plugged in, the
// Find tab said so, and the line stayed after the stick was pulled, even after
// leaving the tab and coming back. The page read the server list (which
// carries the stick's line) once at page load; it now reads it again each time
// the Find tab opens and when the page comes back to the foreground.
//
//   E2E_PORT=4186 npx playwright test specs/phone-usb-stick-unplug.spec.mjs

import { test, expect } from '../fixtures.mjs';
import { PHONE } from '../../testkit/demo-data.mjs';

const SRV = PHONE.LIB_SERVERS[0];
const INSTALL_STICK = { name: 'USB stick', kind: 'usb', refusal: 'install-stick', speaker: 'Demo Kitchen' };
const INSTALL_LINE = 'The USB stick in this speaker is an ST Reborn install stick. You can take it out, STR runs without it. Use a separate stick for music.';

const withStick = { body: [{ udn: SRV.udn, name: SRV.friendlyName }, INSTALL_STICK] };
const withoutStick = { body: [{ udn: SRV.udn, name: SRV.friendlyName }] };

async function openFind(page) {
  await page.locator('#tabBrowse').click();
  await expect(page.locator('#panelBrowse')).toBeVisible();
  await expect(page.locator('#browseSrv button')).toHaveCount(1);
}

test.describe('phone, USB stick line', () => {
  test.use({ phoneOverrides: { '/api/library/servers': withStick } });

  test('1. goes away when the stick is pulled and the Find tab is opened again', async ({ phone }) => {
    const { page, handler } = phone;
    await openFind(page);
    await expect(page.locator('#browseUsbMsg')).toBeVisible();
    await expect(page.locator('#browseUsbMsg')).toHaveText(INSTALL_LINE);

    // The stick is pulled: the agent's list no longer carries its line.
    handler.options.overrides['/api/library/servers'] = withoutStick;
    await page.locator('#tabPlay').click();
    await openFind(page);
    await expect(page.locator('#browseUsbMsg')).toBeHidden();
    await expect(page.locator('#browseUsbMsg')).toHaveText('');
    // The server buttons are rebuilt, not doubled.
    await expect(page.locator('#browseSrv button')).toHaveText([SRV.friendlyName]);

    // Plugged in again, it comes back the same way.
    handler.options.overrides['/api/library/servers'] = withStick;
    await page.locator('#tabMore').click();
    await openFind(page);
    await expect(page.locator('#browseUsbMsg')).toHaveText(INSTALL_LINE);
  });

  test('2. goes away when the page comes back to the foreground', async ({ phone }) => {
    const { page, handler } = phone;
    await openFind(page);
    await expect(page.locator('#browseUsbMsg')).toHaveText(INSTALL_LINE);

    handler.options.overrides['/api/library/servers'] = withoutStick;
    await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
    await expect(page.locator('#browseUsbMsg')).toBeHidden();
  });
});
