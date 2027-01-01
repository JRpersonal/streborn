// The eye beside a Wi-Fi password field counts for what was on screen when it
// was pressed. A form that closes, opens again or has saved hides the field,
// and a password saved on the computer always arrives hidden, with the button
// back on "Show password". The icons are in desktop-action-icons-lists.spec.mjs.
//
//   E2E_PORT=4190 npx playwright test specs/desktop-show-password.spec.mjs
//   E2E_SHOTS=<dir> adds a picture of each form with a hidden password.

import { test, expect } from '../fixtures.mjs';
import { settle } from '../helpers/clock.mjs';
import { en } from '../helpers/i18n.mjs';
import { expectIcon } from '../helpers/icons.mjs';
import { openUi2View } from '../helpers/ui2nav.mjs';
import { ROSTER, STOCK_BOX } from '../../testkit/demo-data.mjs';
import { settled } from '../helpers/press.mjs';

const SHOTS = process.env.E2E_SHOTS;
const TYPED = 'example-typed';
const SAVED = 'example-saved';

const eye = (page, id) => page.locator(`#${id}`).locator('xpath=following-sibling::button');

async function expectState(page, id, shown) {
  await expect(page.locator(`#${id}`)).toHaveAttribute('type', shown ? 'text' : 'password');
  const btn = eye(page, id);
  const name = en(shown ? 'setup.hidePassword' : 'settingsView.wlanShowPass');
  await expectIcon(btn, shown ? 'EYE_OFF' : 'EYE');
  // The attribute: a button in a closed form has no accessible name to ask for.
  await expect(btn).toHaveAttribute('aria-label', name);
  await expect(btn).toHaveAttribute('title', name);
}

async function typeAndShow(page, id) {
  await page.locator(`#${id}`).fill(TYPED);
  await eye(page, id).click();
  await expectState(page, id, true);
}

for (const ui2 of [false, true]) {
  test.describe(`Wi-Fi settings of a speaker, ${ui2 ? 'UI 2.0' : 'classic'}`, () => {
    test.use({
      ui2, fakeClock: true,
      scenario: {
        boxPatches: { livingRoom: { wlanCredsMissing: true } },
        bindings: {
          TryWiFiPassword: { value: SAVED },
          KeepSpeakerWiFiCopy: { value: { stored: false, reason: 'no-password', note: true } },
          StoreSpeakerWiFiCopy: { value: { stored: true } },
        },
        routes: { '/api/box/wlan': { status: 200, body: { ok: true } } },
      },
    });

    async function openForm(page) {
      await settle(page, 10_000);
      if (ui2) {
        await openUi2View(page, 'settings');
        await settle(page, 1_000);
        await page.locator('#ui2SpkTab-network').click();
      } else {
        await page.locator('.tab-btn[data-view="settings"]').click();
        await page.evaluate(() => document.querySelectorAll('#settingsBody details').forEach((d) => { d.open = true; }));
      }
      await page.locator('#wlanSwitchToggle').click();
      await expect(page.locator('#wlanSwitchForm')).toBeVisible();
    }

    test('closing and opening the form hides the password', async ({ app }) => {
      const { page } = app;
      await openForm(page);
      await typeAndShow(page, 'boxWlanPass');
      await page.locator('#wlanSwitchToggle').click();
      await expect(page.locator('#wlanSwitchForm')).toBeHidden();
      await expectState(page, 'boxWlanPass', false);
      await page.locator('#wlanSwitchToggle').click();
      await expectState(page, 'boxWlanPass', false);
      await expect(page.locator('#boxWlanPass')).toHaveValue(TYPED);
    });

    // The page keeps the old form while the speaker does not answer.
    test('leaving the settings hides the password, also when the speaker is silent on return', async ({ app, mock }) => {
      const { page } = app;
      await openForm(page);
      await typeAndShow(page, 'boxWlanPass');
      await mock.set('BoxSettings', { error: 'timeout' });
      await page.locator(ui2 ? '#ui2Tabs .ui2-nav-item[data-view="recent"]' : '.tab-btn[data-view="recent"]').click();
      await expectState(page, 'boxWlanPass', false);
      if (ui2) {
        await openUi2View(page, 'settings');
        await settle(page, 500);
        await page.locator('#ui2SpkTab-network').click();
      } else await page.locator('.tab-btn[data-view="settings"]').click();
      await settle(page, 6_000);
      await expect(page.locator('#boxWlanPass')).toBeVisible();
      await expect(page.locator('#boxWlanPass')).toHaveValue(TYPED);
      await expectState(page, 'boxWlanPass', false);
    });

    test(ui2 ? 'another tab of the speaker hides the password' : 'folding the Network group hides the password', async ({ app }) => {
      const { page } = app;
      await openForm(page);
      await typeAndShow(page, 'boxWlanPass');
      const network = page.locator(ui2 ? '#ui2SpkTab-network' : 'details[data-group="network"] > summary');
      if (ui2) {
        // The tab that is already open is no other place.
        await network.click();
        await expectState(page, 'boxWlanPass', true);
        await page.locator('#ui2SpkTab-sound').click();
      } else {
        // Nor is another group.
        await page.locator('details[data-group="sound"] > summary').click();
        await settle(page, 200);
        await expectState(page, 'boxWlanPass', true);
        await network.click();
      }
      await expect(page.locator('#boxWlanPass')).toBeHidden();
      await expectState(page, 'boxWlanPass', false);
      await network.click();
      await expect(page.locator('#boxWlanPass')).toBeVisible();
      await expect(page.locator('#boxWlanPass')).toHaveValue(TYPED);
      await expectState(page, 'boxWlanPass', false);
    });

    test('a password saved on the computer arrives hidden', async ({ app }) => {
      const { page } = app;
      await openForm(page);
      await typeAndShow(page, 'boxWlanPass');
      await expect(page.locator('#boxWlanSelect option[value="HomeWiFi"]')).toBeAttached();
      await page.locator('#boxWlanSelect').selectOption('HomeWiFi');
      await expect(page.locator('#boxWlanPass')).toHaveValue(SAVED);
      await expectState(page, 'boxWlanPass', false);
      if (SHOTS) await page.screenshot({ path: `${SHOTS}/password-settings-${ui2 ? 'ui2' : 'classic'}.png` });
    });

    test('a switch that went through leaves the field empty and hidden', async ({ app }) => {
      const { page } = app;
      await openForm(page);
      await page.locator('#boxWlanSSID').fill('HomeWiFi');
      await typeAndShow(page, 'boxWlanPass');
      await page.locator('#boxWlanSave').click();
      await page.locator('#warnConfirm').click();
      await expect(page.locator('#wlanSwitchForm')).toBeHidden();
      await expect(page.locator('#boxWlanPass')).toHaveValue('');
      await expectState(page, 'boxWlanPass', false);
    });

    test('a switch that failed keeps the password as it was, to look it over', async ({ app }) => {
      const { page } = app;
      await page.route('**/api/box/wlan', (r) => r.fulfill({ status: 500, body: 'no' }));
      await openForm(page);
      await page.locator('#boxWlanSSID').fill('HomeWiFi');
      await typeAndShow(page, 'boxWlanPass');
      await page.locator('#boxWlanSave').click();
      const put = page.waitForResponse('**/api/box/wlan');
      await page.locator('#warnConfirm').click();
      await put;
      await settle(page, 500);
      await expect(page.locator('#boxWlanPass')).toHaveValue(TYPED);
      await expectState(page, 'boxWlanPass', true);
    });

    test('the note about the missing copy opens the form hidden, and saving leaves it so', async ({ app, mock }) => {
      const { page } = app;
      await openForm(page);
      await typeAndShow(page, 'boxWlanPass');
      await mock.set('TryWiFiPassword', { value: '' });
      const note = page.locator('#wlanCopyNote').getByRole('button', { name: en('settingsView.wlanCopySaveBtn') });
      await note.click();
      await expect(page.locator('#wlanStoreHint')).toBeVisible();
      await expectState(page, 'boxWlanPass', false);
      await typeAndShow(page, 'boxWlanPass');
      await page.locator('#boxWlanSave').click();
      await mock.expectCalled('StoreSpeakerWiFiCopy', { times: 1 });
      await expect(page.locator('#boxWlanPass')).toHaveValue('');
      await expectState(page, 'boxWlanPass', false);
    });
  });
}

test.describe('Set up', () => {
  test.use({
    fakeClock: true,
    scenario: {
      boxes: ['livingRoom', STOCK_BOX],
      bindings: {
        TryWiFiPassword: { value: '' },
        InstallSpeaker: { hang: true },
        ListDrives: { value: [{ path: 'E:\\', label: 'STICK', totalBytes: 16e9, freeBytes: 15e9, filesystem: 'FAT32', hasStick: true, removable: true }] },
        WriteStickFiles: { value: ['a'] }, WriteRegionConfig: { value: null }, WriteLangConfig: { value: null }, WriteNameConfig: { value: null },
        WriteWLANConfig: { value: null }, EjectDrive: { value: null },
      },
    },
  });

  async function openSetup(page) {
    await settle(page, 10_000);
    await page.locator('.tab-btn[data-view="setup"]').click();
    await page.locator(`.setup-target-card[data-host="${STOCK_BOX.host}"]`).click();
    await page.evaluate(() => { document.getElementById('setupStickDetails').open = true; });
    await settle(page, 1_000);
  }

  for (const [form, select, pass] of [['the install card', 'netWlanSelect', 'netWlanPass'], ['the stick form', 'wlanSelect', 'wlanPass']]) {
    test(`${form}: a saved password arrives hidden, and so is the field when the view opens again`, async ({ app, mock }) => {
      const { page } = app;
      await openSetup(page);
      await typeAndShow(page, pass);
      await page.locator('.tab-btn[data-view="box"]').click();
      await page.locator('.tab-btn[data-view="setup"]').click();
      await expectState(page, pass, false);
      await expect(page.locator(`#${pass}`)).toHaveValue(TYPED);

      await settle(page, 1_000);
      await typeAndShow(page, pass);
      await mock.set('TryWiFiPassword', { value: SAVED });
      await page.locator(`#${select}`).selectOption('Guest-Net');
      await expect(page.locator(`#${pass}`)).toHaveValue(SAVED);
      await expectState(page, pass, false);
      if (SHOTS) await page.screenshot({ path: `${SHOTS}/password-${pass}.png` });
    });
  }

  test('the install card: hidden once the install has taken it', async ({ app }) => {
    const { page } = app;
    await openSetup(page);
    await page.locator('#netWlanSsid').fill('HomeWiFi');
    await typeAndShow(page, 'netWlanPass');
    await settled(page);
    await page.locator('#setupHeroInstall').click();
    await expectState(page, 'netWlanPass', false);
  });

  test('the stick form: a password read from the stick arrives hidden', async ({ app, mock }) => {
    const { page } = app;
    await openSetup(page);
    // Only an empty field is filled from the stick, so the eye is pressed on one.
    await expect(page.locator('#wlanPass')).toHaveValue('');
    await eye(page, 'wlanPass').click();
    await expectState(page, 'wlanPass', true);
    await mock.set('StickConfigs', { value: { wlanSSID: 'HomeWiFi', wlanPass: SAVED } });
    await page.locator('#drivesRefresh').click();
    await expect(page.locator('#wlanPass')).toHaveValue(SAVED);
    await expectState(page, 'wlanPass', false);
  });

  test('the stick form: hidden when it is folded and once the stick has it', async ({ app, mock }) => {
    const { page } = app;
    await openSetup(page);
    await typeAndShow(page, 'wlanPass');
    await page.locator('#setupStickDetails > summary').click();
    await expectState(page, 'wlanPass', false);
    await page.locator('#setupStickDetails > summary').click();
    await page.locator('#wlanSsid').fill('HomeWiFi');
    await typeAndShow(page, 'wlanPass');
    await page.locator('#setupGo').click();
    await mock.expectCalled('WriteWLANConfig', { times: 1 });
    await expect(page.locator('#wlanPass')).toHaveValue('');
    await expectState(page, 'wlanPass', false);
  });
});

test.describe('Add speaker, UI 2.0', () => {
  test.use({
    ui2: true,
    scenario: { boxes: ['livingRoom', 'bedroom', 'kitchen'], installFlow: true, bindings: { TryWiFiPassword: { value: '' } } },
  });

  test('Back from the install and forward again hides the password', async ({ app }) => {
    const { page } = app;
    const foot = (act) => page.locator(`#w2Foot .w2-act[data-act="${act}"]`);
    const toInstall = async () => {
      await expect(foot('install')).not.toHaveAttribute('aria-disabled', 'true');
      await settled(page);
      await foot('install').click();
      await expect(page.locator('#netWlanPass')).toBeVisible();
    };
    await openUi2View(page, 'setup');
    await page.locator(`#w2FindList input.w2-radio[value="${ROSTER.kitchen.host}"]`).check();
    await settled(page);
    await foot('next').click();
    await toInstall();
    await typeAndShow(page, 'netWlanPass');
    await settled(page);
    await foot('back').click();
    await expect(page.locator('#netWlanPass')).toBeHidden();
    await expectState(page, 'netWlanPass', false);
    await toInstall();
    await expect(page.locator('#netWlanPass')).toHaveValue(TYPED);
    await expectState(page, 'netWlanPass', false);
  });
});
