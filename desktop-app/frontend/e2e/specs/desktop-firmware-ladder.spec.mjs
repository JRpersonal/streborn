// desktop-firmware-ladder: the step-by-step firmware update for a speaker on
// very old firmware (fwladder.js), driven in the speaker settings of a
// SoundTouch 20 that reports 5.2.0.
//
//   1. Screen A lists the five steps; Start stays off until the warning is
//      ticked.
//   2. Screen B checks the one stick, Prepare sends the right step and drive,
//      screen C follows, and "Done, check again" with the new version moves on
//      to the next step. 2b: a stick with other files gets a hint, no block.
//   3. An unchanged version first asks whether the update started (hand or
//      progress bar). "Yes" shows the "bar stayed empty" help and, on 7.x, the
//      smaller in-between steps. 3b: on a plan from a picked version, the plan
//      is built again from what the speaker reports, so no downgrade is offered.
//      3c: "No" shows the start checklist and Retry, never smaller steps.
//   4. A file that fails its fingerprint says so and stays on the stick screen.
//   5. The guide resumes on the same step after a reload.
//   6. "Can't find the speaker?" asks for the version and plans from it.
//   7. "Another model" plans without the detected model.
//   8. Each step goes over the network first (screen N): the step is sent to
//      the speaker's update page, the version read back moves the ladder on.
//      8b: an update page that does not answer sends the step to the stick,
//      with the reason, and back again. 8c: a speaker back on its old version
//      gets "check again" and the stick unfolded, never smaller steps.
//   9. The SoundTouch 10 ladder, tested in the field: no "untested" marks, the
//      time it takes before the start, the bytes and the time while it runs.
// The stick tests reach screen B through the folded "USB stick" under the
// network screen. The screen walk also checks the Portable's own screen C
// (power button, no unplugging).
//
// Nothing here downloads anything: every backend call is answered by the mock.
// With FWLADDER_SHOTS=<folder> the screens are also saved there, light and
// dark, for review.

import { mkdirSync } from 'node:fs';
import { join } from 'node:path';
import { test, expect } from '../fixtures.mjs';
import { en } from '../helpers/i18n.mjs';
import { SETTINGS } from '../../testkit/demo-data.mjs';

const ARCHIVE = 'https://archive.org/download/bose-soundtouch-software-and-firmware/Firmware/2013-2015_No_Bluetooth/Airplay-1_ST20-30-Portable/';
const step = (v, live, extra = {}) => ({
  id: `st-scm-${v}`, version: v, family: 'st-scm', source: 'archive', url: `${ARCHIVE}Airplay-1_ST20-30-Portable_${v}.zip`,
  fileName: `Airplay-1_ST20-30-Portable_${v}.zip`, innerSize: 93_000_000, liveVerified: live, networkOk: false, fallback: false, ...extra,
});
const BOSE = {
  id: 'st-scm-27.0.6', version: '27.0.6', family: 'st-scm', source: 'bose',
  url: 'https://downloads.bose.com/ced/soundtouch/downloads_stockholm/Update_ti_27.0.6.46330.5043500.scm.stu',
  fileName: 'Update_ti_27.0.6.46330.5043500.scm.stu', innerSize: 105_879_988, liveVerified: false, networkOk: true, fallback: false,
};
const S0602 = step('06.02.01', true);
const S0700 = step('07.00.37', true);
const S1400 = step('14.00.33', true);
// 16.00.09 replaced 15.00.20 (bosefw/ladder_data.go): its archive file is
// named after the inner Update.stu, not the bare version.
const S1600_ZIP = 'Airplay-1_ST20-30-Portable_Update_ti_16.00.09.37890.2412967.scm.stu.zip';
const S1600 = step('16.00.09', true, { url: `${ARCHIVE}${S1600_ZIP}`, fileName: S1600_ZIP, innerSize: 95_712_356 });
const plan = (current, steps, fallbacks = {}) => ({
  status: 'ladder', family: 'st-scm', model: 'SoundTouch 20', moduleType: 'scm', current, deviceId: 'device-id-here',
  versionFrom: 'lan', steps, oldStart: false, fallbacks,
});
const PLAN_5X = plan('5.2.0', [S0602, S0700, S1400, S1600, BOSE]);
const PLAN_6X = plan('6.2.1', [S0700, S1400, S1600, BOSE]);
const PLAN_7X = plan('7.0.37', [S1400, S1600, BOSE], {
  'st-scm-14.00.33': [step('09.00.41', false, { fallback: true }), step('12.00.09', false, { fallback: true }), S1400],
});
const STICK_OK = { ok: true, path: 'E:\\', filesystem: 'FAT32', totalBytes: 31043616768, isFat32: true, bigEnough: true, writable: true, reason: '', freeBytes: 30500000000, clusterBytes: 16384, tooLarge: false, clusterTooBig: false };

const OLD_SETTINGS = { ...SETTINGS, info: { ...SETTINGS.info, version: '5.2.0.11111.222', moduleType: '' } };

function scenario(extra = {}, ladder = PLAN_5X) {
  return {
    bindings: {
      BoxSettings: { value: OLD_SETTINGS },
      GetFirmwareLadder: { value: ladder },
      GetFirmwareLadderManual: { value: PLAN_6X },
      CheckStick: { value: STICK_OK },
      PrepareFirmwareStick: { value: { ok: true, ejected: true } },
      RecheckFirmware: { value: { found: true, version: '6.2.1', via: 'lan', model: 'SoundTouch 20', moduleType: '', deviceId: 'device-id-here' } },
      GetFirmwareGuide: { value: { model: 'SoundTouch 20', current: '15.0.20', required: '27.0.6', files: [{ name: BOSE.fileName, url: BOSE.url, generation: 'scm', deviceId: '0x0923', length: BOSE.innerSize, crc: 0x2d5a971e }], live: false } },
      ...extra,
    },
  };
}

async function openLadder(page) {
  await page.locator('.tab-btn[data-view="settings"]').click();
  await expect(page.locator('#settingsBody')).toBeVisible();
  await page.evaluate(() => {
    document.querySelectorAll('#view-settings .settings-group').forEach((d) => { d.open = true; });
  });
  const lad = page.locator('#view-settings .fw-ladder');
  await expect(lad).toBeVisible();
  return lad;
}

async function shot(lad, name) {
  const dir = process.env.FWLADDER_SHOTS;
  if (!dir) return;
  mkdirSync(dir, { recursive: true });
  await lad.scrollIntoViewIfNeeded();
  await lad.screenshot({ path: join(dir, `${name}.png`), animations: 'disabled' });
}

// startNet ticks the warning and starts: the step opens over the network.
async function startNet(lad) {
  await lad.locator('[data-ladder="ack"]').check();
  await lad.locator('[data-ladder="start"]').click();
  await expect(lad).toContainText(en('fwLadder.netTitle'));
}

// toStick takes the folded last way under the network screen: the stick.
async function toStick(lad) {
  await lad.locator('.fw-ladder-stickfold > summary').click();
  await lad.locator('[data-ladder="use-stick"]').click();
  await expect(lad).toContainText(en('fwLadder.prepTitle'));
}

async function startLadder(lad) {
  await startNet(lad);
  await toStick(lad);
}

test.describe('the firmware ladder', () => {
  test.use({ ui2: false, scenario: scenario() });

  test('1. screen A lists five steps and Start waits for the warning to be ticked', async ({ app, mock }) => {
    const lad = await openLadder(app.page);
    await expect(lad).toContainText(en('fwLadder.title', { n: 5 }));
    await expect(lad.locator('.fw-ladder-steps li')).toHaveCount(5);
    await expect(lad).toContainText(en('fwLadder.w1', { n: 5 }));
    await expect(lad).toContainText(en('fwLadder.stepBose', { version: '27.0.6' }));
    await expect(lad.locator('[data-ladder="start"]')).toBeDisabled();
    await lad.locator('[data-ladder="ack"]').check();
    await expect(lad.locator('[data-ladder="start"]')).toBeEnabled();
    await mock.expectCalled('GetFirmwareLadder', { pred: (c) => c.args[0] === 'demobox.local', times: 1 });
  });

  test('2. prepare the stick, install, check again: on to the next step', async ({ app, mock }) => {
    const lad = await openLadder(app.page);
    await startLadder(lad);
    await expect(lad).toContainText(en('fwLadder.stepTitle', { k: 1, n: 5, version: '06.02.01' }));
    await expect(lad).toContainText(en('fwLadder.stickOk'));
    await lad.locator('[data-ladder="prepare"]').click();
    await mock.expectCalled('PrepareFirmwareStick', { pred: (c) => c.args[0] === 'st-scm-06.02.01' && c.args[1] === 'E:\\', times: 1 });
    await expect(lad).toContainText(en('fwLadder.installTitle'));
    // Screen C opens by saying the stick is written: drive and update.
    await expect(lad.locator('[data-ladder-note="stick-ready"]')).toHaveText(en('fwLadder.stickReady', { drive: 'E:\\', version: '06.02.01' }));
    await expect(lad).toContainText(en('fwLadder.c3FourVol'));
    await expect(lad).toContainText(en('fwLadder.w2'));
    await lad.locator('[data-ladder="recheck"]').click();
    await mock.expectCalled('GetFirmwareLadderManual', { pred: (c) => c.args[2] === '6.2.1', times: 1 });
    await expect(lad).toContainText(en('fwLadder.reached', { version: '6.2.1' }));
    await expect(lad).toContainText(en('fwLadder.stepTitle', { k: 1, n: 4, version: '07.00.37' }));
    // The next step is offered over the network first again.
    await expect(lad).toContainText(en('fwLadder.netTitle'));
  });

  test('2b. a stick with other files gets a hint, and Prepare stays on', async ({ app, mock }) => {
    await mock.set('CheckStick', { value: { ...STICK_OK, otherFiles: true } });
    const lad = await openLadder(app.page);
    await startLadder(lad);
    await expect(lad).toContainText(en('fwLadder.prepIntro'));
    await expect(lad).toContainText(en('fwLadder.stickOk'));
    await expect(lad.locator('[data-ladder-note="other-files"]')).toHaveText(en('fwLadder.otherFiles'));
    await expect(lad.locator('[data-ladder="prepare"]')).toBeEnabled();
  });

  test('4. a file that fails its fingerprint is not written and says so', async ({ app, mock }) => {
    await mock.set('PrepareFirmwareStick', { value: { ok: false, code: 'fingerprint', detail: 'sha1 mismatch' } });
    const lad = await openLadder(app.page);
    await startLadder(lad);
    await expect(lad).toContainText(en('fwLadder.stickOk'));
    await lad.locator('[data-ladder="prepare"]').click();
    await expect(lad.locator('.fw-ladder-status')).toHaveText(en('fwLadder.w7'));
    await expect(lad).toContainText(en('fwLadder.prepTitle'));
  });

  test('5. the guide resumes on the same step after a reload', async ({ app }) => {
    const { page } = app;
    let lad = await openLadder(page);
    await startLadder(lad);
    await expect(lad).toContainText(en('fwLadder.stickOk'));
    await lad.locator('[data-ladder="prepare"]').click();
    await expect(lad).toContainText(en('fwLadder.installTitle'));
    await page.reload();
    await expect(page.locator('.tab-btn[data-view="settings"]')).toBeVisible();
    lad = await openLadder(page);
    await expect(lad).toContainText(en('fwLadder.installTitle'));
    await expect(lad).toContainText(en('fwLadder.stepTitle', { k: 1, n: 5, version: '06.02.01' }));
    // The drive the stick was written on comes back with the step.
    await expect(lad.locator('[data-ladder-note="stick-ready"]')).toHaveText(en('fwLadder.stickReady', { drive: 'E:\\', version: '06.02.01' }));
  });

  test('6. "Can\'t find the speaker?" asks for the version and plans from it', async ({ app, mock }) => {
    const lad = await openLadder(app.page);
    await lad.locator('[data-ladder="manual"]').click();
    await expect(lad).toContainText(en('fwLadder.manualHow'));
    await lad.locator('[data-ladder-field="version"]').selectOption('7-13');
    await lad.locator('[data-ladder="manual-go"]').click();
    await mock.expectCalled('GetFirmwareLadderManual', { pred: (c) => c.args[0] === 'SoundTouch 20' && c.args[2] === '7.0.37', times: 1 });
    await expect(lad).toContainText(en('fwLadder.title', { n: 4 }));
  });

  test('7. "Another model" never plans with the detected model\'s ladder', async ({ app, mock }) => {
    await mock.set('GetFirmwareLadderManual', { value: { status: 'unsupported', reason: 'model', family: '', model: '', moduleType: '', current: '7.0.37', steps: [], fallbacks: {} } });
    const lad = await openLadder(app.page);
    await lad.locator('[data-ladder="manual"]').click();
    await lad.locator('[data-ladder-field="model"]').selectOption('');
    await lad.locator('[data-ladder-field="version"]').selectOption('7-13');
    await lad.locator('[data-ladder="manual-go"]').click();
    await mock.expectCalled('GetFirmwareLadderManual', { pred: (c) => c.args[0] === '' && c.args[2] === '7.0.37', times: 1 });
    await expect(lad).toContainText(en('fwLadder.noPathModel'));
    await expect(lad).toContainText(en('fwLadder.noDirect'));
    await expect(lad.locator('.fw-ladder-steps')).toHaveCount(0);
    await expect(lad.locator('[data-fwflash], .fw-guide-download')).toHaveCount(0);
  });
});

// Over the network: FlashFirmwareStep sends the step to the speaker's update
// page; the mock answers like the backend. The speaker comes back on 6.2.1.
test.describe('each step over the network first', () => {
  test.use({
    ui2: false,
    scenario: scenario({
      FlashFirmwareStep: { value: { before: '5.2.0', after: '6.2.1', via: 'page' } },
    }),
  });

  test('8. the step goes to the update page, the version read back moves on to the next step', async ({ app, mock }) => {
    const { page } = app;
    const lad = await openLadder(page);
    // Screen A: Bose's app first, then the steps, the network marked untested.
    await expect(lad.locator('[data-fwroute="app"]')).toContainText(en('fwGuide.r1Title'));
    await expect(lad.locator('[data-ladder-note="net"]')).toContainText(en('fwLadder.netNote'));
    await expect(lad.locator('[data-ladder-note="net-untested"]')).toHaveText(en('fwLadder.netUntested'));
    await shot(lad, 'net-A-plan');
    await startNet(lad);
    await expect(lad).toContainText(en('fwLadder.stepTitle', { k: 1, n: 5, version: '06.02.01' }));
    await expect(lad.locator('.fw-ladder-stickfold')).not.toHaveAttribute('open', '');
    await expect(lad.locator('[data-ladder="use-stick"]')).toBeHidden();
    await shot(lad, 'net-N-step');
    await lad.locator('[data-ladder="net-go"]').click();
    await expect(page.locator('#warnModal .warn-title')).toContainText(en('fwGuide.autoConfirmTitle'));
    await page.locator('#warnConfirm').click();
    await mock.expectCalled('FlashFirmwareStep', { pred: (c) => c.args[0] === 'demobox.local' && c.args[1] === 'st-scm-06.02.01', times: 1 });
    await mock.expectCalled('RecheckFirmware', { pred: (c) => c.args[0] === 'demobox.local', times: 1 });
    await expect(lad).toContainText(en('fwLadder.reachedNet', { version: '6.2.1' }));
    await expect(lad).toContainText(en('fwLadder.stepTitle', { k: 1, n: 4, version: '07.00.37' }));
    await expect(lad).toContainText(en('fwLadder.netTitle'));
    await mock.expectCalled('PrepareFirmwareStick', { times: 0 });
  });
});

// The SoundTouch 10 ladder as a field report ran it (2026-12-12: 9.0.41 ->
// 14.0.33 -> 15.0.20 -> 27.0.6 over the network, about 24 minutes): the steps
// and the network route are marked tested, the screens say how long it takes,
// and a running step counts the bytes sent and the time since its start.
const ST10_STEP = (v, size, source = 'archive') => ({
  id: `st10-sm2-${v}`, version: v, family: 'st10-sm2', source, fileName: `${v}.zip`, innerSize: size,
  url: source === 'bose' ? 'https://downloads.bose.com/x.rhino.sm2.stu' : `${ARCHIVE}${v}.zip`,
  liveVerified: true, networkVerified: true, networkOk: source === 'bose', fallback: false,
});
const ST10_PLAN = {
  status: 'ladder', family: 'st10-sm2', model: 'SoundTouch 10', moduleType: 'sm2', current: '9.0.41', deviceId: 'device-id-here',
  versionFrom: 'lan', oldStart: false, fallbacks: {},
  steps: [ST10_STEP('14.00.33', 79_892_339), ST10_STEP('15.00.20', 91_956_244), ST10_STEP('27.0.6', 95_906_856, 'bose')],
};

test.describe('the SoundTouch 10 ladder, tested in the field', () => {
  test.use({
    ui2: false,
    scenario: scenario({
      FlashFirmwareStep: { value: { before: '9.0.41', after: '14.0.33', via: 'page' }, delayMs: 6000 },
      RecheckFirmware: { value: { found: true, version: '14.0.33', via: 'lan', model: 'SoundTouch 10', moduleType: 'sm2', deviceId: 'device-id-here' } },
      GetFirmwareLadderManual: { value: { ...ST10_PLAN, current: '14.0.33', steps: ST10_PLAN.steps.slice(1) } },
    }, ST10_PLAN),
  });

  test('9. says how long it takes, and counts the upload and the time while a step runs', async ({ app, mock }) => {
    const { page } = app;
    const lad = await openLadder(page);
    // Screen A: tested, the estimate from the file sizes, keep it powered.
    await expect(lad.locator('[data-ladder-note="net-tested"]')).toHaveText(en('fwLadder.netTested'));
    await expect(lad.locator('[data-ladder-note="net-untested"]')).toHaveCount(0);
    await expect(lad.locator('.fw-ladder-untested')).toHaveCount(0);
    await expect(lad.locator('[data-ladder-note="net-time"]')).toHaveText(en('fwLadder.netTime', { min: 20, max: 30 }));
    await expect(lad.locator('[data-ladder-note="keep-powered"]')).toHaveText(en('fwLadder.keepPowered'));
    await shot(lad, 'st10-A-plan');
    await startNet(lad);
    // Screen N: the step's own estimate with its size.
    await expect(lad.locator('[data-ladder-note="net-step-time"]')).toHaveText(en('fwLadder.netStepTime', { min: 6, max: 10, size: '80 MB' }));
    await expect(lad.locator('[data-ladder-note="net-tested"]')).toBeVisible();
    await shot(lad, 'st10-N-step');
    await lad.locator('[data-ladder="net-go"]').click();
    await expect(page.locator('#warnModal')).toContainText(en('fwLadder.netConfirmBodyTested', { version: '14.00.33' }));
    await page.locator('#warnConfirm').click();
    await mock.expectCalled('FlashFirmwareStep', { times: 1 });
    await expect(lad.locator('[data-ladder-note="elapsed"]')).toBeVisible();
    await expect(lad.locator('[data-ladder-note="elapsed"]')).toContainText(/\d:\d\d/);
    await mock.emit('fwladder:progress', { stepId: 'st10-sm2-14.00.33', phase: 'upload', pct: 40, done: 32_000_000, total: 79_892_339 });
    // The pace is not known yet in the first seconds: the slow end, 250 kB/s.
    await expect(lad.locator('.fw-ladder-status')).toHaveText(en('fwLadder.pUploadLeft', { pct: '40 %', done: '32 MB', total: '80 MB', min: 4 }));
    await shot(lad, 'st10-N-running');
    await expect(lad).toContainText(en('fwLadder.reachedNet', { version: '14.0.33' }), { timeout: 15_000 });
    await expect(lad.locator('[data-ladder-note="elapsed"]')).toHaveCount(0);
  });
});

test.describe('an update page that does not answer', () => {
  test.use({
    ui2: false,
    scenario: scenario({
      FlashFirmwareStep: { error: "FW_ERR:noPage: the speaker's update page does not answer (tried http://192.0.2.10:17008/update.html)" },
    }),
  });

  test('8b. sends the step to the stick, with the reason, and back again', async ({ app, mock }) => {
    const { page } = app;
    const lad = await openLadder(page);
    await startNet(lad);
    await lad.locator('[data-ladder="net-go"]').click();
    await page.locator('#warnConfirm').click();
    await mock.expectCalled('FlashFirmwareStep', { times: 1 });
    const why = lad.locator('[data-ladder-note="net-to-stick"]');
    await expect(why).toHaveText(en('fwLadder.netToStick', { error: en('fwGuide.err.noPage') }));
    await expect(lad).toContainText(en('fwLadder.prepTitle'));
    await expect(lad).toContainText(en('fwLadder.stickOk'));
    await shot(lad, 'net-B-fallback');
    await lad.locator('[data-ladder="net-retry"]').click();
    await expect(lad).toContainText(en('fwLadder.netTitle'));
    await expect(lad.locator('[data-ladder-note="net-to-stick"]')).toHaveCount(0);
  });
});

test.describe('a speaker back on its old version after the network step', () => {
  test.use({
    ui2: false,
    scenario: scenario({
      FlashFirmwareStep: { value: { before: '7.0.37', after: '7.0.37', via: 'page' } },
      RecheckFirmware: { value: { found: true, version: '7.0.37', via: 'lan', model: 'SoundTouch 20', moduleType: '', deviceId: 'device-id-here' } },
    }, PLAN_7X),
  });

  test('8c. gets "check again" and the stick unfolded, no smaller steps', async ({ app, mock }) => {
    const { page } = app;
    const lad = await openLadder(page);
    await startNet(lad);
    await lad.locator('[data-ladder="net-go"]').click();
    await page.locator('#warnConfirm').click();
    await expect(lad.locator('[data-ladder-note="net-same"]')).toHaveText(en('fwLadder.netSame', { version: '7.0.37' }));
    await expect(lad.locator('[data-ladder="net-recheck"]')).toBeVisible();
    await expect(lad.locator('.fw-ladder-stickfold')).toHaveAttribute('open', '');
    await expect(lad.locator('[data-ladder="smaller"]')).toHaveCount(0);
    await shot(lad, 'net-N-same');
    await lad.locator('[data-ladder="net-recheck"]').click();
    await mock.expectCalled('RecheckFirmware', { times: 2 });
    await lad.locator('[data-ladder="use-stick"]').click();
    await expect(lad).toContainText(en('fwLadder.prepTitle'));
  });
});

test.describe('a stall on a plan built from a picked version', () => {
  // The user picked "7 to 13"; the speaker really is on 12.x and stays there.
  // Smaller steps from 9.x would be a downgrade, so none are offered.
  test.use({
    ui2: false,
    scenario: scenario({
      RecheckFirmware: { value: { found: true, version: '12.0.9', via: 'lan', model: 'SoundTouch 20', moduleType: '', deviceId: 'device-id-here' } },
      GetFirmwareLadderManual: { value: plan('12.0.9', [S1400, S1600, BOSE]) },
    }, { ...PLAN_7X, versionFrom: 'manual' }),
  });

  test('3b. builds the plan again from the reported version and offers no downgrade', async ({ app, mock }) => {
    const lad = await openLadder(app.page);
    await startLadder(lad);
    await expect(lad).toContainText(en('fwLadder.stickOk'));
    await lad.locator('[data-ladder="prepare"]').click();
    await expect(lad).toContainText(en('fwLadder.installTitle'));
    await lad.locator('[data-ladder="recheck"]').click();
    await mock.expectCalled('GetFirmwareLadderManual', { pred: (c) => c.args[2] === '12.0.9', times: 1 });
    await expect(lad).toContainText(en('fwLadder.stalled', { version: '12.0.9' }));
    await lad.locator('[data-ladder="started-yes"]').click();
    await expect(lad.locator('[data-ladder="retry"]')).toBeVisible();
    await expect(lad.locator('[data-ladder="smaller"]')).toHaveCount(0);
  });
});

test.describe('a step that leaves the version unchanged', () => {
  test.use({
    ui2: false,
    scenario: scenario({
      RecheckFirmware: { value: { found: true, version: '7.0.37', via: 'lan', model: 'SoundTouch 20', moduleType: '', deviceId: 'device-id-here' } },
    }, PLAN_7X),
  });

  test('3. asks whether the update started, then shows the "bar stayed empty" help and offers smaller steps', async ({ app, mock }) => {
    const lad = await openLadder(app.page);
    await startLadder(lad);
    await expect(lad).toContainText(en('fwLadder.stickOk'));
    await lad.locator('[data-ladder="prepare"]').click();
    await expect(lad).toContainText(en('fwLadder.installTitle'));
    await lad.locator('[data-ladder="recheck"]').click();
    await expect(lad).toContainText(en('fwLadder.stalled', { version: '7.0.37' }));
    await expect(lad).toContainText(en('fwLadder.startedQ'));
    await expect(lad.locator('[data-ladder="smaller"]')).toHaveCount(0);
    await lad.locator('[data-ladder="started-yes"]').click();
    await expect(lad).toContainText(en('fwLadder.w6'));
    await lad.locator('[data-ladder="smaller"]').click();
    await expect(lad).toContainText(en('fwLadder.stepTitle', { k: 1, n: 5, version: '09.00.41' }));
    await toStick(lad);
    await expect(lad).toContainText(en('fwLadder.stickOk'));
    await lad.locator('[data-ladder="prepare"]').click();
    await mock.expectCalled('PrepareFirmwareStick', { pred: (c) => c.args[0] === 'st-scm-09.00.41', times: 1 });
  });

  test('3c. an update that never started gets the start checklist, not smaller steps', async ({ app }) => {
    const lad = await openLadder(app.page);
    await startLadder(lad);
    await expect(lad).toContainText(en('fwLadder.stickOk'));
    await lad.locator('[data-ladder="prepare"]').click();
    await expect(lad).toContainText(en('fwLadder.installTitle'));
    await lad.locator('[data-ladder="recheck"]').click();
    await lad.locator('[data-ladder="started-no"]').click();
    await expect(lad.locator('[data-ladder-note="not-started"]')).toBeVisible();
    await expect(lad).toContainText(en('fwLadder.notStarted'));
    await expect(lad).toContainText(en('fwLadder.nsKeys'));
    await expect(lad).toContainText(en('fwLadder.nsReset'));
    await expect(lad).not.toContainText(en('fwLadder.w6'));
    await expect(lad.locator('[data-ladder="smaller"]')).toHaveCount(0);
    await lad.locator('[data-ladder="retry"]').click();
    await expect(lad).toContainText(en('fwLadder.stepTitle', { k: 1, n: 3, version: '14.00.33' }));
    await expect(lad).toContainText(en('fwLadder.prepTitle'));
  });
});

// The screens for review, in both themes. The assertions keep the walk honest;
// the images are written only with FWLADDER_SHOTS set.
for (const theme of ['light', 'dark']) {
  test.describe(`screens, ${theme}`, () => {
    test.use({
      ui2: false,
      theme,
      scenario: scenario({
        RecheckFirmware: { value: { found: true, version: '7.0.37', via: 'lan', model: 'SoundTouch 20', moduleType: '', deviceId: 'device-id-here' } },
        PrepareFirmwareStick: { sequence: [{ never: true }] },
      }, PLAN_7X),
    });

    test(`A, B, C and the stall help (${theme})`, async ({ app, mock }) => {
      const { page } = app;
      const lad = await openLadder(page);
      await expect(lad).toContainText(en('fwLadder.title', { n: 3 }));
      await shot(lad, `${theme}-A-plan`);
      await startLadder(lad);
      await expect(lad).toContainText(en('fwLadder.stickOk'));
      await expect(lad.locator('[data-ladder-note="other-files"]')).toHaveCount(0);
      await shot(lad, `${theme}-B-stick`);
      await lad.locator('[data-ladder="prepare"]').click();
      await mock.expectCalled('PrepareFirmwareStick', { times: 1 });
      await mock.emit('fwladder:progress', { stepId: 'st-scm-14.00.33', phase: 'download', pct: 42, done: 1, total: 2 });
      await expect(lad.locator('.fw-ladder-status')).toHaveText('Downloading: 42 %');
      await shot(lad, `${theme}-B-progress`);
      await lad.locator('[data-ladder="cancel"]').click();
      await mock.expectCalled('CancelFirmwareStick', { times: 1 });
    });

    test(`B with other files on the stick (${theme})`, async ({ app, mock }) => {
      await mock.set('CheckStick', { value: { ...STICK_OK, otherFiles: true } });
      const lad = await openLadder(app.page);
      await startLadder(lad);
      await expect(lad.locator('[data-ladder-note="other-files"]')).toBeVisible();
      await shot(lad, `${theme}-B-stick-other-files`);
    });

    test(`C and the stall help (${theme})`, async ({ app, mock }) => {
      await mock.set('PrepareFirmwareStick', { value: { ok: true, ejected: true } });
      const lad = await openLadder(app.page);
      await startLadder(lad);
      await expect(lad).toContainText(en('fwLadder.stickOk'));
      await lad.locator('[data-ladder="prepare"]').click();
      await expect(lad).toContainText(en('fwLadder.installTitle'));
      await shot(lad, `${theme}-C-install`);
      await expect(lad).toContainText(en('fwLadder.w4Scm'));
      await lad.locator('[data-ladder="recheck"]').click();
      await expect(lad).toContainText(en('fwLadder.startedQ'));
      await shot(lad, `${theme}-C-started-question`);
      await lad.locator('[data-ladder="started-yes"]').click();
      await expect(lad).toContainText(en('fwLadder.w6'));
      await shot(lad, `${theme}-C-stalled`);
      await lad.locator('[data-ladder="recheck"]').click();
      await lad.locator('[data-ladder="started-no"]').click();
      await expect(lad.locator('[data-ladder-note="not-started"]')).toBeVisible();
      await shot(lad, `${theme}-C-not-started`);
    });

    test(`C on the battery Portable (${theme})`, async ({ app, mock }) => {
      await mock.set('GetFirmwareLadder', { value: { ...PLAN_7X, model: 'SoundTouch Portable' } });
      await mock.set('PrepareFirmwareStick', { value: { ok: true, ejected: true } });
      const lad = await openLadder(app.page);
      await startLadder(lad);
      await expect(lad).toContainText(en('fwLadder.stickOk'));
      await lad.locator('[data-ladder="prepare"]').click();
      await expect(lad).toContainText(en('fwLadder.installTitle'));
      // The Portable's battery cannot be removed: no "unplug", the power
      // button instead, and the button combination marked as unconfirmed.
      await expect(lad).toContainText(en('fwLadder.c1Battery'));
      await expect(lad).toContainText(en('fwLadder.c3Battery'));
      await expect(lad).toContainText(en('fwLadder.c3Unconfirmed'));
      await expect(lad).toContainText(en('fwLadder.w2Battery'));
      await expect(lad).not.toContainText(en('fwLadder.c1'));
      await shot(lad, `${theme}-C-install-portable`);
    });

    test(`the version picker and the last step D (${theme})`, async ({ app, mock }) => {
      const lad = await openLadder(app.page);
      await lad.locator('[data-ladder="manual"]').click();
      await expect(lad).toContainText(en('fwLadder.manualHow'));
      await shot(lad, `${theme}-A-version-picker`);
      await mock.set('GetFirmwareLadderManual', { value: { ...plan('15.0.20', [BOSE]), status: 'final' } });
      await lad.locator('[data-ladder-field="version"]').selectOption('15');
      await lad.locator('[data-ladder="manual-go"]').click();
      await expect(lad).toContainText(en('fwLadder.finalTitle'));
      await expect(lad.locator('.fw-guide[data-fwguide]')).toBeVisible();
      // Bose's app first, then the one-click network update the normal guide
      // offers, and the stick folded last: the ladder's own stick preparation.
      await expect(lad.locator('[data-fwroute="app"]')).toBeVisible();
      await expect(lad.locator('[data-fwflash]')).toBeVisible();
      await expect(lad.locator('[data-ladder="final-stick"]')).toBeHidden();
      await lad.locator('.fw-guide-stick > summary').click();
      await expect(lad.locator('[data-ladder="final-stick"]')).toBeVisible();
      await shot(lad, `${theme}-D-final`);
    });
  });
}
