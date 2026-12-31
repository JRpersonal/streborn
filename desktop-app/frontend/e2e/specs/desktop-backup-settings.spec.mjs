// The backup card's restore dialog (views/settings/backup.js, backupmodel.js):
// a backup now carries every speaker's settings, each speaker gets its own
// back by default, and one speaker's settings can go onto another speaker
// (a replacement). OpenBackup and RestoreBackup are the Go side; here they
// answer canned data, and the spec checks what the dialog sends and shows.
//
//   E2E_PORT=4186 npx playwright test specs/desktop-backup-settings.spec.mjs
//
// BACKUP_SHOTS=<dir> also writes the screenshots the PR shows.

import { test, expect } from '../fixtures.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';
import { mergeScenario, speakersScenario } from '../../testkit/scenario.mjs';

const LR = ROSTER.livingRoom;
const BR = ROSTER.bedroom;
const HALL = ROSTER.oldAgent;
const SHOTS = process.env.BACKUP_SHOTS || '';

const boxView = (b) => ({ host: b.host, port: b.port, name: b.friendlyName, model: b.model, deviceId: b.deviceID, offline: !!b.offline });

const PREVIEW = {
  createdAt: '2026-12-01T18:30:00Z',
  appVersion: '1.17.0',
  favCount: 2,
  favorites: JSON.stringify([
    { name: 'Backup Radio One', url: 'http://example.com/backup-one' },
    { name: 'Backup Radio Two', url: 'http://example.com/backup-two' },
  ]),
  speakers: [
    {
      index: 0, name: LR.friendlyName, model: LR.model, deviceId: LR.deviceID, presets: 8,
      settings: ['name', 'region', 'language', 'bass', 'maxVolume', 'startVolume', 'standbyClock', 'resumeOnPowerOn',
        'displayTrack', 'displayClock', 'displayMessages', 'spotifyQuality', 'webhooks', 'alarms'],
      match: boxView(LR),
    },
    {
      // The speaker this one replaces is gone; the user moves its settings.
      index: 1, name: 'Kitchen (old)', model: 'SoundTouch 30', deviceId: 'AABBCCDDEE01', presets: 6,
      settings: ['name', 'region', 'bass', 'startVolume', 'standbyClock', 'batteryWarnTone', 'alarms', 'permanentGroup'],
    },
    {
      index: 2, name: BR.friendlyName, model: BR.model, deviceId: BR.deviceID, presets: 6,
      settings: ['name', 'region', 'startVolume', 'standbyClock'],
      match: boxView(BR),
    },
  ],
  boxes: [LR, BR, HALL, ROSTER.office].map(boxView),
};

const RESULTS = {
  results: [
    {
      source: LR.friendlyName, target: LR.friendlyName, transfer: false, presetsWritten: 8,
      settings: [
        { key: 'name', status: 'unchanged' }, { key: 'region', status: 'unchanged' },
        { key: 'language', status: 'applied' }, { key: 'bass', status: 'applied' },
        { key: 'maxVolume', status: 'applied' }, { key: 'startVolume', status: 'applied' },
        { key: 'standbyClock', status: 'applied' }, { key: 'resumeOnPowerOn', status: 'applied' },
        { key: 'displayTrack', status: 'applied' }, { key: 'displayClock', status: 'applied' },
        { key: 'displayMessages', status: 'applied' }, { key: 'spotifyQuality', status: 'applied' },
        { key: 'webhooks', status: 'applied' }, { key: 'alarms', status: 'applied' },
      ],
    },
    {
      source: 'Kitchen (old)', target: HALL.friendlyName, transfer: true, modelDiffers: true, presetsWritten: 6,
      settings: [
        { key: 'region', status: 'applied' }, { key: 'startVolume', status: 'applied' },
        { key: 'standbyClock', status: 'applied' }, { key: 'alarms', status: 'applied' },
        { key: 'bass', status: 'skipped', reason: 'outOfRange', detail: '-5 (-9..-6)' },
        { key: 'batteryWarnTone', status: 'skipped', reason: 'unsupported' },
        { key: 'permanentGroup', status: 'skipped', reason: 'missingSpeakers', detail: 'Bath' },
      ],
    },
  ],
};

const nav = (page, view) => page.locator(`#ui2Tabs .ui2-nav-item[data-view="${view}"]`);

async function openBackupCard(page) {
  // The screenshots want the whole card above the player bar.
  if (SHOTS) await page.setViewportSize({ width: 1240, height: 1300 });
  await nav(page, 'speakers').click();
  await page.locator('#ui2SpkAll').click();
  await page.locator(`#view-speakers .spl-open[data-host="${LR.host}"]`).click();
  await expect(page.locator('#ui2SpkPageName')).toHaveText(LR.friendlyName);
  await page.locator('#ui2SpkTab-maintenance').click();
  const card = page.locator('#backupSection');
  await card.scrollIntoViewIfNeeded();
  await expect(card).toBeVisible();
  return card;
}

const shot = async (loc, name) => {
  if (SHOTS) await loc.screenshot({ path: `${SHOTS}/${name}.png` });
};

for (const theme of ['dark', 'light']) {
  test.describe(`backup restore dialog (${theme})`, () => {
    test.use({
      ui2: true,
      theme,
      scenario: mergeScenario(speakersScenario(), {
        bindings: { OpenBackup: { value: PREVIEW }, RestoreBackup: { value: RESULTS } },
      }),
    });

    test('own speakers by default, a replacement picked by hand, and the result per speaker', async ({ app, mock }) => {
      const { page } = app;
      const card = await openBackupCard(page);
      await expect(card).toContainText('the settings of every speaker');
      if (theme === 'dark') await shot(card, 'backup-settings-card');

      await card.locator('#backupImportBtn').click();
      const plan = card.locator('#backupPlan');
      await expect(plan).toBeVisible();
      // Own speakers go back onto themselves, name included.
      await expect(plan.locator('[data-bk-target="0"]')).toHaveValue(LR.host);
      await expect(plan.locator('[data-bk-name="0"]')).toBeChecked();
      await expect(plan.locator('[data-bk-target="2"]')).toHaveValue(BR.host);
      // The speaker that is gone waits for a choice.
      await expect(plan.locator('[data-bk-target="1"]')).toHaveValue('');
      await expect(plan.locator('[data-bk-settings="1"]')).toBeDisabled();

      // Move the old kitchen speaker onto the Hallway speaker.
      await plan.locator('[data-bk-target="1"]').selectOption(HALL.host);
      await expect(plan.locator('[data-bk-model-warn="1"]')).toContainText('SoundTouch 30 → SoundTouch 20');
      await expect(plan.locator('[data-bk-transfer="1"]')).toBeVisible();
      await expect(plan.locator('[data-bk-name="1"]')).not.toBeChecked();
      await expect(plan.locator('[data-bk-settings="1"]')).toBeChecked();
      // Bedroom stays as it is this time.
      await plan.locator('[data-bk-target="2"]').selectOption('');
      await shot(card, `backup-settings-restore-plan-${theme}`);

      await mock.resetCalls();
      await plan.locator('#backupRestoreGo').click();
      await mock.expectCalled('RestoreBackup', { times: 1 });
      const [call] = await mock.calls('RestoreBackup');
      expect(JSON.parse(call.args[0])).toEqual([
        { index: 0, host: LR.host, deviceId: LR.deviceID, presets: true, settings: true, name: true },
        { index: 1, host: HALL.host, deviceId: HALL.deviceID, presets: true, settings: true, name: false },
      ]);

      const res = card.locator('#backupResults');
      await expect(res).toBeVisible();
      await expect(res).toContainText('Kitchen (old) → Hallway');
      await expect(res.locator('[data-bk-skipped]')).toContainText('Low-battery tone (this speaker does not have it)');
      await expect(res).toContainText('Permanent group (speakers not found: Bath)');
      await shot(card, `backup-settings-restore-result-${theme}`);
    });
  });
}

test.describe('backup restore dialog in German', () => {
  test.use({
    ui2: true,
    theme: 'dark',
    appLocale: 'de',
    scenario: mergeScenario(speakersScenario(), {
      bindings: { OpenBackup: { value: PREVIEW }, RestoreBackup: { value: RESULTS } },
    }),
  });

  test('the card and the dialog speak German', async ({ app }) => {
    const { page } = app;
    const card = await openBackupCard(page);
    await expect(card).toContainText('die Einstellungen aller Lautsprecher');
    await card.locator('#backupImportBtn').click();
    await card.locator('[data-bk-target="1"]').selectOption(HALL.host);
    await expect(card.locator('[data-bk-model-warn="1"]')).toContainText('Anderes Modell');
    await shot(card, 'backup-settings-restore-plan-de');
  });
});
