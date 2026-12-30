// A speaker that announces itself on the network while none of its ports
// answers (discovery_silent.go serves it as offline): shown as not answering,
// without a set-up button, and ready by itself once a refresh of the known
// speakers reaches it. Its check says what frees one that hangs since an
// install or update.
//
//   E2E_PORT=4193 npx playwright test specs/desktop-setup-silent-speaker.spec.mjs --project=desktop
//
// With SILENT_SHOTS=<folder> the views are also saved there for review, in
// German and in three window sizes.

import { mkdirSync } from 'node:fs';
import { join } from 'node:path';
import { test, expect } from '../fixtures.mjs';
import { en } from '../helpers/i18n.mjs';
import { settle, runFor } from '../helpers/clock.mjs';
import { ROSTER, STOCK_BOX } from '../../testkit/demo-data.mjs';
import { mergeScenario, speakersScenario } from '../../testkit/scenario.mjs';

const KITCHEN = ROSTER.kitchen;
const TERRACE = { ...STOCK_BOX, name: 'Terrasse', friendlyName: 'Terrasse', model: 'SoundTouch Portable', host: '192.0.2.61', deviceID: 'A1A2A3A4A5B7' };
const SILENT = { ...TERRACE, offline: true, unreachable: true };
const HUNG = { host: TERRACE.host, model: TERRACE.model, verdict: 'restart-hung', pcNetworks: '192.0.2.0/24 on WLAN', summary: '' };
const scenario = { boxes: ['livingRoom', 'kitchen', SILENT], bindings: { CheckSpeaker: { value: HUNG } } };

const card = (page, host) => page.locator(`#view-speakers .spl-item[data-host="${host}"]`);
const radio = (page, host) => page.locator(`#w2FindList input.w2-radio[value="${host}"]`);
const target = (page, host) => page.locator(`.setup-target-card[data-kind="stock"][data-host="${host}"]`);

async function openList(page) {
  await page.locator('#ui2Tabs .ui2-nav-item[data-view="speakers"]').click();
  await page.locator('#ui2SpkAll').click();
  await expect(page.locator('#ui2MainInner > #view-speakers')).toBeVisible();
}

async function openFind(page) {
  await page.locator('#ui2Tabs .ui2-nav-item[data-view="speakers"]').click();
  await page.locator('#ui2SpkSubnav .spa-sub[data-route="add"]').click();
  await expect(page.locator('#ui2SetupWizard')).toBeVisible();
}

// The speaker's port answers: what the refresh of the known speakers returns.
const answers = (mock) => mock.set('RefreshKnownBoxes', { value: [ROSTER.livingRoom, KITCHEN, TERRACE] });

test.describe('UI 2.0', () => {
  test.use({ ui2: true, fakeClock: true, scenario });

  test('is not offered for setup, and becomes ready by itself once it answers', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 10_000);
    await openFind(page);
    await expect(radio(page, TERRACE.host)).toBeDisabled();
    await expect(page.locator(`#w2FindList .w2-row[data-host="${TERRACE.host}"]`))
      .toContainText(en('ui2.setup.wizard.find.offlineNote', { name: 'Terrasse' }));
    // The healthy Bose original next to it stays ready.
    await expect(radio(page, KITCHEN.host)).toBeEnabled();
    await openList(page);
    await expect(card(page, KITCHEN.host).locator('.spl-act[data-act="setup"]')).toBeVisible();
    await expect(card(page, TERRACE.host).locator('.spl-act[data-act="setup"]')).toHaveCount(0);
    await expect(card(page, TERRACE.host).locator('.u-pill')).toHaveText('Offline');

    await answers(mock);
    await runFor(page, 61_000);
    await expect(card(page, TERRACE.host).locator('.spl-act[data-act="setup"]')).toBeVisible();
    await expect(card(page, TERRACE.host).locator('.u-pill')).toHaveText(await card(page, KITCHEN.host).locator('.u-pill').innerText());
    await openFind(page);
    await expect(radio(page, TERRACE.host)).toBeEnabled();
  });

  test('its check says it takes a night without power, and offers no install', async ({ app }) => {
    const { page } = app;
    await settle(page, 10_000);
    await openList(page);
    await card(page, TERRACE.host).locator('.spl-act[data-act="check"]').click();
    const c = card(page, TERRACE.host);
    await expect(c).toContainText(en('speakerCheck.lead.restartHung', { name: 'Terrasse' }));
    for (const k of ['restartPortableFirst', 'powerOffLongPortable', 'powerBackOn']) await expect(c).toContainText(en(`speakerCheck.step.${k}`));
    await expect(c.locator('.spl-act[data-act="setup"]')).toHaveCount(0);
  });
});

test.describe('classic layout', () => {
  test.use({ ui2: false, fakeClock: true, scenario });

  test('the install card holds its button until the speaker answers', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 10_000);
    await page.locator('.tab-btn[data-view="setup"]').click();
    await expect(target(page, TERRACE.host).locator('.stc-badge')).toHaveText('Offline');
    // The healthy one is the default.
    await expect(target(page, KITCHEN.host)).toHaveAttribute('aria-checked', 'true');
    await expect(page.locator('#setupHeroInstall')).toBeEnabled();
    await target(page, TERRACE.host).click();
    await expect(page.locator('#setupHeroInstall')).toBeDisabled();
    await expect(page.locator('#setupHeroHold')).toHaveText(en('ui2.setup.wizard.find.offlineNote', { name: 'Terrasse' }));
    // What the owner typed survives the change.
    await page.locator('#netWlanSsid').fill('my-network');

    await answers(mock);
    await runFor(page, 61_000);
    await expect(page.locator('#setupHeroInstall')).toBeEnabled();
    await expect(page.locator('#setupHeroHold')).toBeHidden();
    await expect(target(page, TERRACE.host).locator('.stc-badge')).not.toHaveText('Offline');
    await expect(page.locator('#netWlanSsid')).toHaveValue('my-network');
  });
});

const DIR = process.env.SILENT_SHOTS;
if (DIR) {
  const full = speakersScenario();
  const shots = mergeScenario(full, { boxes: [...full.boxes, SILENT], bindings: { CheckSpeaker: { value: HUNG } } });
  const SIZES = { narrow: [1000, 640], medium: [1366, 768], wide: [1920, 1080] };
  for (const [size, [width, height]] of Object.entries(SIZES)) {
    const save = async (page, name) => {
      mkdirSync(DIR, { recursive: true });
      await page.screenshot({ path: join(DIR, `${name}-${size}.png`), animations: 'disabled' });
    };
    test.describe(`shots ${size}`, () => {
      test.describe('ui2', () => {
        test.use({ ui2: true, appLocale: 'de', viewport: { width, height }, scenario: shots });
        test('find and list', async ({ app }) => {
          const { page } = app;
          await openFind(page);
          await page.locator(`#w2FindList .w2-row[data-host="${TERRACE.host}"]`).scrollIntoViewIfNeeded();
          await save(page, 'find');
          await openList(page);
          await card(page, TERRACE.host).locator('.spl-act[data-act="check"]').click();
          await expect(card(page, TERRACE.host)).toContainText('mindestens über Nacht');
          await card(page, TERRACE.host).evaluate((el) => el.scrollIntoView({ block: 'center' }));
          await save(page, 'check');
        });
      });
      test.describe('classic', () => {
        test.use({ ui2: false, appLocale: 'de', viewport: { width, height }, scenario: shots });
        test('setup', async ({ app }) => {
          const { page } = app;
          await page.locator('.tab-btn[data-view="setup"]').click();
          await target(page, TERRACE.host).click();
          await expect(page.locator('#setupHeroInstall')).toBeDisabled();
          await page.locator('#setupHeroHold').evaluate((el) => el.scrollIntoView({ block: 'center' }));
          await save(page, 'classic');
        });
      });
    });
  }
}
