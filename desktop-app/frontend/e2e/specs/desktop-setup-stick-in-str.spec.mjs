// Setting up from a stick while every speaker runs STR (#2734).
//
// An owner put the stick into a speaker that ran STR. The window said "still
// looking for your speaker" for five minutes and then turned red, although that
// speaker was found at once and reported the stick. The wait now names it after
// the first search, without red and without a countdown that ends in an error.
//
//   E2E_PORT=4591 npx playwright test specs/desktop-setup-stick-in-str.spec.mjs --project=desktop
//   E2E_SHOTS=<dir> adds pictures of the whole window.

import { test, expect } from '../fixtures.mjs';
import { runFor, settle } from '../helpers/clock.mjs';
import { noHorizontalOverflow } from '../helpers/layout.mjs';
import { bundle, en } from '../helpers/i18n.mjs';
import { ROSTER, STOCK_BOX } from '../../testkit/demo-data.mjs';

const SHOTS = process.env.E2E_SHOTS;
const LR = ROSTER.livingRoom;
const BR = ROSTER.bedroom;
const NOW = { version: 'v1.28.1', build: '2026-12-30' };
const OLD = { version: 'v1.27.0', build: '2026-12-20' };
const STR = { kind: 'str' };
const UP = '90000';
const agent = (usbStick, more = {}) => ({ value: { ...NOW, usbStick, stickRead: 'false', uptimeSec: UP, ...more } });
const scenarioOf = ({ bedroom = agent('present'), patch = NOW } = {}) => ({
  appInfo: NOW,
  boxes: ['livingRoom', 'bedroom'],
  boxPatches: { livingRoom: { ...NOW, ...STR }, bedroom: { ...patch, ...STR } },
  current: 'livingRoom',
  bindings: {
    StickInstallFirmwareGate: { value: { blocked: false } },
    WriteStickFiles: { value: ['run.sh'] },
    BoxAgentVersion: { byHost: { [LR.host]: agent('absent'), [BR.host]: bedroom } },
    ListDrives: { value: [{ path: '/Volumes/STICK', label: 'STICK', totalBytes: 16e9, freeBytes: 15e9, filesystem: 'FAT32', removable: true, hasStick: true }] },
  },
});

test.setTimeout(60_000);

const status = (page) => page.locator('#setupAwaitStatus');
const name = (b) => b.friendlyName;

// prepare writes the stick and lands on the wait for the speaker.
async function prepare(page, ui2 = true) {
  await settle(page, 10_000);
  if (ui2) {
    await page.locator('#ui2Tabs .ui2-nav-item[data-view="speakers"]').click();
    await page.locator('#ui2SpkSubnav .spa-sub[data-route="add"]').click();
    await page.locator('#w2FindList input.w2-radio[value="__factory"]').check();
    await runFor(page, 1_000);
    await page.locator('#w2Foot .w2-act[data-act="stick"]').click();
  } else {
    await page.locator('.tab-btn[data-view="setup"]').click();
    await page.locator('.setup-target-card[data-kind="factory-reset"]').click();
    const details = page.locator('#setupStickDetails');
    if (await details.getAttribute('open') === null) await details.locator('> summary').click();
  }
  await runFor(page, 1_000);
  await page.locator('#drivesList .drive-row').first().click();
  await page.locator('#wlanPass').fill('example-pass');
  await page.locator('#setupGo').click();
  await expect(page.locator('#setupSpeakerReady')).toBeDisabled();
  await runFor(page, 500);
}

// longWait jumps over minutes: every timer due fires once, then the wait runs on.
async function longWait(page, minutes) {
  await page.clock.fastForward(minutes * 60_000);
  await runFor(page, 35_000);
}

const red = (page) => status(page).locator('.setup-warn, .setup-err');

for (const ui2 of [true, false]) {
  test.describe(ui2 ? 'UI 2.0' : 'classic', () => {
    test.use({ ui2, fakeClock: true, scenario: scenarioOf() });

    test('1. names the speaker at once, never turns red, and sees its restart', async ({ app, mock }) => {
      const { page } = app;
      await prepare(page, ui2);
      const words = [
        en('setup.awaitStrStick', { name: name(BR), version: NOW.version }),
        en('setup.awaitStrStickCurrent'), en('setup.awaitStrStickRestart'), en('setup.awaitStrStickOther'),
      ];
      for (const w of words) await expect(status(page)).toContainText(w);
      await expect(status(page)).not.toContainText(name(LR));
      await expect(status(page).locator('a')).toHaveCount(0);
      await expect(red(page)).toHaveCount(0);
      // Well past the six minutes the wait used to have.
      const before = await mock.count('BoxAgentVersion', (c) => c.args[0] === BR.host);
      await longWait(page, 8);
      for (const w of words) await expect(status(page)).toContainText(w);
      await expect(red(page)).toHaveCount(0);
      await expect(page.locator('#setupSpeakerReady')).toHaveText(en('setup.awaitConfirmWaiting'));
      expect(await mock.count('BoxAgentVersion', (c) => c.args[0] === BR.host) - before).toBeLessThan(5);

      // Unplugged and plugged back in.
      const list = await page.evaluate(() => window.go.main.App.DiscoverBoxes());
      await mock.set('DiscoverBoxes', { value: list.map((b) => (b.host === BR.host ? { ...b, unreachable: true } : b)) });
      await runFor(page, 50_000);
      await expect(status(page)).toHaveText(en('setup.awaitStrRestarting', { name: name(BR) }));
      await expect(red(page)).toHaveCount(0);
      await mock.set('BoxAgentVersion', { byHost: {
        [LR.host]: agent('absent'), [BR.host]: agent('present', { ...OLD, stickRead: 'true', uptimeSec: '60' }),
      } });
      await mock.set('DiscoverBoxes', { value: list.map((b) => (b.host === BR.host ? { ...b, ...OLD } : b)) });
      await runFor(page, 20_000);
      await expect(status(page).locator('.setup-ok')).toHaveText(
        en('setup.awaitStickOnStrChanged', { name: name(BR), before: NOW.version, now: OLD.version }));
      await expect(page.locator('#setupSpeakerReady')).toBeEnabled();
    });
  });
}

for (const ui2 of [true, false]) {
  test.describe(`an update is due, ${ui2 ? 'UI 2.0' : 'classic'}`, () => {
    test.use({ ui2, fakeClock: true, scenario: scenarioOf({ bedroom: agent('present', OLD), patch: OLD }) });
    test('2. the link goes to that speaker\'s update and starts none', async ({ app, mock }) => {
      const { page } = app;
      await prepare(page, ui2);
      await expect(status(page)).toContainText(en('setup.awaitStrStick', { name: name(BR), version: OLD.version }));
      await expect(status(page)).not.toContainText(en('setup.awaitStrStickCurrent'));
      const link = status(page).locator('a.setup-await-update');
      await expect(link).toHaveText(en('ui2.side.lock.toUpdate'));
      // The link is not redrawn under the keyboard.
      await link.focus();
      await runFor(page, 20_000);
      await expect(link).toBeFocused();
      await page.keyboard.press('Enter');
      await runFor(page, 3_000);
      await expect(page.locator('#view-settings #stickInfoUpdateBtn')).toBeVisible();
      if (ui2) await expect(page.locator('#ui2SpkPageName')).toHaveText(name(BR));
      expect(await mock.count('RunSpeakerUpdate')).toBe(0);
    });
  });
}

test.describe('no stick in any speaker', () => {
  test.use({ ui2: true, fakeClock: true, scenario: scenarioOf({ bedroom: agent('absent') }) });
  test('3. is said after the first search, and a new speaker is still found', async ({ app, mock }) => {
    const { page } = app;
    await prepare(page);
    for (const k of ['awaitOnlyStr', 'awaitOnlyStrNoStick', 'awaitOnlyStrNew']) await expect(status(page)).toContainText(en(`setup.${k}`));
    await longWait(page, 8);
    await expect(red(page)).toHaveCount(0);
    await expect(status(page)).toContainText(en('setup.awaitOnlyStr'));
    const list = await page.evaluate(() => window.go.main.App.DiscoverBoxes());
    await mock.set('BoxInstallReachable', { value: true });
    await mock.set('DiscoverBoxes', { value: [...list, STOCK_BOX] });
    await runFor(page, 20_000);
    await expect(page.locator('#setupSpeakerReady')).toHaveText(en('setup.awaitConfirmBtn'));
    await expect(page.locator('#setupSpeakerReady')).toBeEnabled();
  });

  test('4. with the page left, the wait ends by itself and not in red', async ({ app }) => {
    const { page } = app;
    await prepare(page);
    await page.locator('#ui2Tabs .ui2-nav-item[data-view="box"]').click();
    await longWait(page, 7);
    await expect(page.locator('#setupSpeakerReady')).toHaveText(en('setup.awaitSearchAgain'));
    await expect(status(page)).toHaveText(en('setup.awaitTimeoutOnlyStr'));
    await expect(red(page)).toHaveCount(0);
  });
});

test.describe('the last start read the stick', () => {
  test.use({ ui2: true, fakeClock: true, scenario: scenarioOf({ bedroom: agent('present', { stickRead: 'true' }) }) });
  test('5. says so and to take it out, not to restart', async ({ app }) => {
    const { page } = app;
    await prepare(page);
    await expect(status(page)).toContainText(en('setup.awaitStickOnStrSame', { name: name(BR), now: NOW.version }));
    await expect(status(page)).toContainText(en('setup.awaitStickOnStrTakeOut'));
    await expect(status(page)).not.toContainText(en('setup.awaitStrStickRestart'));
  });
});

// The whole window, as people see it.
for (const appLocale of ['en', 'de', 'ar']) {
  for (const theme of ['dark', 'light']) {
    for (const [width, height] of [[1000, 536], [1240, 740]]) {
      for (const [kind, sc] of [
        ['update', scenarioOf({ bedroom: agent('present', OLD), patch: OLD })],
        ['current', scenarioOf()],
        ['nostick', scenarioOf({ bedroom: agent('absent') })],
      ]) {
        test.describe(`look ${appLocale} ${theme} ${width} ${kind}`, () => {
          test.use({ ui2: true, fakeClock: true, theme, appLocale, viewport: { width, height }, scenario: sc });
          test('6. the hint fits the window', async ({ app }) => {
            const { page } = app;
            await prepare(page);
            const hint = status(page).locator('.setup-await-hint');
            await expect(hint).toContainText(bundle(appLocale)[kind === 'nostick' ? 'setup.awaitOnlyStr' : 'setup.awaitStrStickRestart']);
            await noHorizontalOverflow(page);
            await page.locator('#setupSpeakerReady').scrollIntoViewIfNeeded();
            await expect(hint).toBeInViewport({ ratio: 0.9 });
            if (SHOTS) await page.screenshot({ path: `${SHOTS}/${appLocale}-${theme}-${width}-${kind}.png` });
          });
        });
      }
    }
  }
}
