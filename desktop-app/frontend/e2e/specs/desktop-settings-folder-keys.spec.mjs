// Library keys always start at track 1 (#2488): one On/Off switch in Speaker
// settings, off by default. Classic layout: next to resume on power-on in
// Sound & display. UI 2.0: on the speaker page's Keys and alarms tab. A
// press writes the switch for that speaker only.
//
//   E2E_PORT=4185 npx playwright test specs/desktop-settings-folder-keys.spec.mjs
//   SHOOT_DIR=<dir> also saves a picture of the switch in both layouts.

import { test, expect } from '../fixtures.mjs';
import { en, twice } from '../helpers/i18n.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';
import { speakersScenario } from '../../testkit/scenario.mjs';

const LR = ROSTER.livingRoom;
const SHOOT = process.env.SHOOT_DIR || '';

test.describe('classic layout: library keys from track 1', () => {
  test.use({ ui2: false });

  test('the switch is off, sits after resume on power-on, and On writes it', async ({ app, mock }) => {
    const { page } = app;
    await page.locator('.tab-btn[data-view="settings"]').click();
    await page.evaluate(() => document.querySelectorAll('#settingsBody details').forEach((d) => { d.open = true; }));
    const sec = page.locator('#folderKeysFromTopSection');
    await expect(sec).toBeVisible();
    await expect(sec.locator('h3')).toHaveText('Library keys always start at track 1');
    await expect(sec).toContainText('Otherwise a folder or playlist key continues at the track where it stopped.');
    await expect(page.locator('#folderKeysFromTopOff')).toHaveClass(/active/);
    await expect(page.locator('#folderKeysFromTopOn')).not.toHaveClass(/active/);
    // Right after the other playback switch.
    const after = await sec.evaluate((el) => el.previousElementSibling && el.previousElementSibling.id);
    expect(after).toBe('resumeOnPowerSection');

    await page.locator('#folderKeysFromTopOn').click();
    await mock.expectCalled('SetFolderKeysFromTop', { pred: (c) => c.args[2] === true, times: 1 });
    await expect(page.locator('#folderKeysFromTopOn')).toHaveClass(/active/);
    const [call] = await mock.calls('SetFolderKeysFromTop');
    expect(call.args[0]).toBe((await mock.calls('GetFolderKeysFromTop'))[0].args[0]);
    if (SHOOT) await sec.screenshot({ path: `${SHOOT}/folder-keys-from-top-classic.png`, animations: 'disabled' });
  });
});

// A stream address the speaker already has on another key: the note every other
// save shows, with the key's name (slot 11 is key 5 pressed twice, #3042).
test.describe('classic layout: a stream address on a key', () => {
  test.use({ ui2: false, scenario: { bindings: { SetPreset: { error: 'status 409: {"code":"already-on-slot","slot":11,"name":"Jazz24"}' } } } });

  test('a refused save names key 5 (twice), not slot 11', async ({ app }) => {
    const { page } = app;
    await page.locator('.tab-btn[data-view="settings"]').click();
    await page.evaluate(() => document.querySelectorAll('#settingsBody details').forEach((d) => { d.open = true; }));
    await page.locator('#urlPresetSlot').selectOption('2');
    await page.locator('#urlPresetUrl').fill('http://example.com/stream');
    await page.locator('#urlPresetSaveBtn').click();
    await expect(page.locator('#errorText')).toBeVisible();
    await expect(page.locator('#errorText')).toHaveValue(en('preset.alreadyOnKeyNamed', { name: 'Jazz24', n: twice(5) }));
  });
});

test.describe('UI 2.0: library keys from track 1', () => {
  test.use({ ui2: true, scenario: speakersScenario() });

  test('the switch is on the Keys and alarms tab and writes this speaker', async ({ app, mock }) => {
    const { page } = app;
    await page.locator('#ui2Tabs .ui2-nav-item[data-view="speakers"]').click();
    await page.locator('#ui2SpkAll').click();
    await page.locator(`#view-speakers .spl-open[data-host="${LR.host}"]`).click();
    await expect(page.locator('#ui2SpkPageName')).toHaveText(LR.friendlyName);
    await page.locator('#ui2SpkTab-keys').click();
    const panel = page.getByRole('tabpanel', { name: 'Keys and alarms' });
    const sec = panel.locator('#folderKeysFromTopSection');
    await expect(sec).toBeVisible();
    await expect(sec).toContainText('Library keys always start at track 1');
    await expect(page.locator('#folderKeysFromTopOff')).toHaveClass(/active/);

    await page.locator('#folderKeysFromTopOn').click();
    await mock.expectCalled('SetFolderKeysFromTop', { pred: (c) => c.args[0] === LR.host && c.args[2] === true, times: 1 });
    await expect(page.locator('#folderKeysFromTopOn')).toHaveClass(/active/);
    if (SHOOT) await sec.screenshot({ path: `${SHOOT}/folder-keys-from-top-ui2.png`, animations: 'disabled' });
  });
});
