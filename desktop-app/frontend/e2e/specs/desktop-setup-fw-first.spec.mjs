// The network-install card of a speaker whose Bose firmware is too old for
// STR goes straight to the firmware update (views/setup/hero.js,
// installfwgate.js).
//
// Field bundle 2026-12-12: the card had read 9.0.41 from an ST10 and still
// started the install on every press, which stopped seven seconds later at
// firmware-too-old. The owner went through that nine times in a week.
//
//   1. The card shows why and the firmware ladder in place of the install
//      form; its button checks again and never starts the install while the
//      firmware is too old.
//   2. Once the speaker reports a new enough firmware, the form comes back and
//      Install STR runs the install.
//   3. A speaker the install may take gets the card as before.
//
//   E2E_PORT=4193 npx playwright test specs/desktop-setup-fw-first.spec.mjs --project=desktop
//
// With FWFIRST_SHOTS=<folder> the card is also saved there for review.

import { mkdirSync } from 'node:fs';
import { join } from 'node:path';
import { test, expect } from '../fixtures.mjs';
import { en } from '../helpers/i18n.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';
import { installOutcome } from '../../testkit/scenario.mjs';

const KITCHEN = ROSTER.kitchen;
const ARCHIVE = 'https://archive.org/download/bose-soundtouch-software-and-firmware/x/';
const st10 = (v, size, source = 'archive') => ({
  id: `st10-sm2-${v}`, version: v, family: 'st10-sm2', source, fileName: `${v}.zip`, innerSize: size,
  url: source === 'bose' ? 'https://downloads.bose.com/x.rhino.sm2.stu' : `${ARCHIVE}${v}.zip`,
  liveVerified: true, networkVerified: true, networkOk: source === 'bose', fallback: false,
});
const PLAN = {
  status: 'ladder', family: 'st10-sm2', model: 'SoundTouch 10', moduleType: 'sm2', current: '9.0.41', deviceId: 'device-id-here',
  versionFrom: 'lan', oldStart: false, fallbacks: {},
  steps: [st10('14.00.33', 79_892_339), st10('15.00.20', 91_956_244), st10('27.0.6', 95_906_856, 'bose')],
};
const GATE = { blocked: true, firmware: '9.0.41', model: 'SoundTouch 10', moduleType: 'sm2', variant: '', source: 'speaker' };
const INSTALLED = { step: 'done', code: '', ok: true, message: 'installed', log: '', firmware: '27.0.6', model: 'SoundTouch 10' };

async function shot(page, name) {
  const dir = process.env.FWFIRST_SHOTS;
  if (!dir) return;
  mkdirSync(dir, { recursive: true });
  const hero = page.locator('#setupPrimaryAction .setup-hero');
  await hero.scrollIntoViewIfNeeded();
  await hero.screenshot({ path: join(dir, `${name}.png`), animations: 'disabled' });
}

async function openKitchen(page) {
  await page.locator('.tab-btn[data-view="setup"]').click();
  await page.locator(`.setup-target-card[data-kind="stock"][data-host="${KITCHEN.host}"]`).click();
  await expect(page.locator('#setupHeroInstall')).toBeVisible();
}

test.describe('a speaker whose firmware is too old', () => {
  test.use({
    ui2: false,
    scenario: {
      boxes: ['livingRoom', 'kitchen'],
      bindings: {
        InstallFirmwareGate: { value: GATE },
        StickInstallFirmwareGate: { value: GATE },
        GetFirmwareLadder: { value: PLAN },
        InstallSpeaker: { value: installOutcome(INSTALLED) },
      },
    },
  });

  test('1. the card shows why and the firmware ladder, and never starts the install', async ({ app, mock }) => {
    const { page } = app;
    await openKitchen(page);
    const hero = page.locator('#setupPrimaryAction .setup-hero');
    await expect(hero.locator('[data-hero-gate="firmware-too-old"]'))
      .toHaveText(en('setup.heroFwTooOld', { name: KITCHEN.name, firmware: '9.0.41' }));
    const ladder = hero.locator('.fw-ladder');
    await expect(ladder).toContainText(en('fwLadder.title', { n: 3 }));
    // The ST10 steps went in over the network in the field: no "untested".
    await expect(ladder.locator('[data-ladder-note="net-tested"]')).toHaveText(en('fwLadder.netTested'));
    await expect(ladder.locator('[data-ladder-note="net-time"]')).toHaveText(en('fwLadder.netTime', { min: 20, max: 30 }));
    await expect(ladder.locator('[data-ladder-note="keep-powered"]')).toHaveText(en('fwLadder.keepPowered'));
    // The install form is out of the way; the button checks again.
    await expect(page.locator('#setupHeroForm')).toBeHidden();
    const btn = page.locator('#setupHeroInstall');
    await expect(btn).toHaveText(en('setup.heroFwRecheckBtn'));
    await shot(page, 'card-firmware-first');

    await btn.click();
    await expect(page.locator('#setupHeroFwNote')).toHaveText(en('setup.heroFwStill', { firmware: '9.0.41' }));
    await mock.expectCalled('InstallFirmwareGate', { pred: (c) => c.args[0] === KITCHEN.host, times: 2 });
    await mock.expectCalled('InstallSpeaker', { times: 0 });
    // The ladder was not drawn again under the owner.
    await expect(ladder).toContainText(en('fwLadder.title', { n: 3 }));
  });

  test('2. once the firmware is new enough, the form comes back and Install STR installs', async ({ app, mock }) => {
    const { page } = app;
    await openKitchen(page);
    await expect(page.locator('#setupPrimaryAction [data-hero-gate="firmware-too-old"]')).toBeVisible();
    await mock.set('InstallFirmwareGate', { value: { blocked: false } });
    const btn = page.locator('#setupHeroInstall');
    await btn.click();
    await expect(page.locator('#setupHeroFwNote')).toHaveText(en('setup.heroFwNowOk'));
    await expect(page.locator('#setupHeroForm')).toBeVisible();
    await expect(page.locator('#setupPrimaryAction .fw-ladder')).toHaveCount(0);
    await expect(btn).toHaveText(en('setup.netInstallBtn'));
    await mock.expectCalled('InstallSpeaker', { times: 0 });
    await shot(page, 'card-firmware-done');
    await btn.click();
    await mock.expectCalled('InstallSpeaker', { pred: (c) => c.args[0] === KITCHEN.host, times: 1 });
  });
});

test.describe('a speaker the install may take', () => {
  test.use({
    ui2: false,
    scenario: {
      boxes: ['livingRoom', 'kitchen'],
      bindings: {
        InstallFirmwareGate: { value: { blocked: false } },
        InstallSpeaker: { value: installOutcome(INSTALLED) },
      },
    },
  });

  test('3. gets the install card as before, and Install STR installs at once', async ({ app, mock }) => {
    const { page } = app;
    await openKitchen(page);
    await mock.expectCalled('InstallFirmwareGate', { times: 1 });
    await expect(page.locator('#setupHeroForm')).toBeVisible();
    await expect(page.locator('#setupPrimaryAction [data-hero-gate]')).toHaveCount(0);
    await page.locator('#setupHeroInstall').click();
    await mock.expectCalled('InstallSpeaker', { pred: (c) => c.args[0] === KITCHEN.host, times: 1 });
    // The answer from drawing the card stood for the press.
    await mock.expectCalled('InstallFirmwareGate', { times: 1 });
  });
});
