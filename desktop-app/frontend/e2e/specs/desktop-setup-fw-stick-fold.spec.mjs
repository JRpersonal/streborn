// The classic setup for a speaker whose Bose firmware is too old for STR: the
// firmware ladder in #setupResult, the STR install stick section below it.
//
// Support mail 2026-12-10: an ST10 owner on 9.0.41 had prepared the ladder's
// stick and stood on its "install it on the speaker" card, with the "Prepare a
// USB stick instead" section open right under it. He took that section's
// Prepare button for the next step. The section now folds while the firmware
// guide is in use (views/setup/installhelp.js), and stays in place.
//
//   1. A network install that stops at firmware-too-old shows the ladder and
//      folds the section at once.
//   2. The stick's own Prepare, refused by the firmware gate, keeps the section
//      open for the note under its button; the first click in the ladder folds
//      it.
//
//   E2E_PORT=4192 npx playwright test specs/desktop-setup-fw-stick-fold.spec.mjs --project=desktop

import { test, expect } from '../fixtures.mjs';
import { en } from '../helpers/i18n.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';
import { installOutcome } from '../../testkit/scenario.mjs';

const KITCHEN = ROSTER.kitchen;
const ARCHIVE = 'https://archive.org/download/bose-soundtouch-software-and-firmware/x/';
const st10 = (v, source = 'archive') => ({
  id: `st10-sm2-${v}`, version: v, family: 'st10-sm2', source, fileName: `${v}.zip`, innerSize: 92_000_000,
  url: source === 'bose' ? 'https://downloads.bose.com/x.rhino.sm2.stu' : `${ARCHIVE}${v}.zip`,
  liveVerified: false, networkOk: source === 'bose', fallback: false,
});
const PLAN = {
  status: 'ladder', family: 'st10-sm2', model: 'SoundTouch 10', moduleType: 'sm2', current: '9.0.41', deviceId: 'device-id-here',
  versionFrom: 'lan', oldStart: false, fallbacks: {},
  steps: [st10('14.00.33'), st10('15.00.20'), st10('27.0.6', 'bose')],
};
const FW_TOO_OLD = {
  step: 'precheck', code: 'firmware-too-old', ok: false, message: 'firmware too old', log: '',
  firmware: '9.0.41', model: 'SoundTouch 10', moduleType: 'sm2', variant: '',
};
const GATE = { blocked: true, firmware: '9.0.41', model: 'SoundTouch 10', moduleType: 'sm2', variant: '', source: 'install' };

test.use({
  ui2: false,
  scenario: {
    boxes: ['livingRoom', 'kitchen'],
    bindings: {
      InstallSpeaker: { value: installOutcome(FW_TOO_OLD) },
      StickInstallFirmwareGate: { value: GATE },
      GetFirmwareLadder: { value: PLAN },
    },
  },
});

async function openKitchen(page) {
  await page.locator('.tab-btn[data-view="setup"]').click();
  await page.locator(`.setup-target-card[data-kind="stock"][data-host="${KITCHEN.host}"]`).click();
  await expect(page.locator('#setupHeroInstall')).toBeVisible();
}

async function openStickSection(page) {
  const details = page.locator('#setupStickDetails');
  await page.locator('#setupStickDetails > summary').click();
  await expect(details).toHaveAttribute('open', '');
  return details;
}

test('1. the network install stops at firmware-too-old: the ladder shows, the stick section folds', async ({ app }) => {
  const { page } = app;
  await openKitchen(page);
  const details = await openStickSection(page);
  await page.locator('#setupHeroInstall').click();
  const ladder = page.locator('#setupResult .fw-ladder');
  await expect(ladder).toBeVisible();
  await expect(ladder).toContainText(en('fwLadder.title', { n: 3 }));
  // The headline comes from the language bundle, with the version; the
  // install's own English message opens the install log.
  await expect(page.locator('#setupResult > .setup-err').first())
    .toHaveText(en('setup.installFailed', { msg: en('setup.fail.firmwareTooOld', { version: '9.0.41' }) }));
  await expect(page.locator('#setupResult .setup-log pre')).toHaveText('firmware too old');
  await expect(details).not.toHaveAttribute('open', '');
  // Folded, not gone.
  await expect(page.locator('#setupStickDetails > summary')).toBeVisible();
});

test('2. the stick\'s Prepare refused by the gate keeps the section for its note, the ladder folds it', async ({ app }) => {
  const { page } = app;
  await openKitchen(page);
  const details = await openStickSection(page);
  await page.locator('#drivesList .drive-row').first().click();
  await expect(page.locator('#setupGo')).toBeEnabled();
  await page.locator('#setupGo').click();
  await expect(page.locator('#setupResult [data-stick-gate="firmware-too-old"]')).toBeVisible();
  await expect(page.locator('#setupGoNote')).toContainText(en('setup.goNoteFirmware'));
  await expect(details).toHaveAttribute('open', '');
  const ladder = page.locator('#setupResult .fw-ladder');
  await expect(ladder.locator('[data-ladder="ack"]')).toBeVisible();
  await ladder.locator('[data-ladder="ack"]').check();
  await expect(details).not.toHaveAttribute('open', '');
  await expect(ladder.locator('[data-ladder="start"]')).toBeEnabled();
});
