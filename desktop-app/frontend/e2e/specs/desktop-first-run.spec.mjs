// The first run, from no speaker to a speaker on STR, as a newcomer sees it in
// the default window: what stands on screen without scrolling, and that no
// text says something that is not true of this speaker.
//
//   E2E_SHOTS=<dir> E2E_PORT=4190 npx playwright test specs/desktop-first-run.spec.mjs

import { test, expect } from '../fixtures.mjs';
import { en } from '../helpers/i18n.mjs';
import { ROSTER, SETTINGS } from '../../testkit/demo-data.mjs';
import { installOutcome } from '../../testkit/scenario.mjs';
import { settled } from '../helpers/press.mjs';

const KITCHEN = ROSTER.kitchen;
const ONLY_KITCHEN = { boxes: ['kitchen'], current: null, playing: {}, installFlow: true, seed: { cachedBoxes: false } };
const ON_CABLE = {
  ...SETTINGS,
  network: {
    interfaces: [
      { type: 'WIFI_INTERFACE', state: 'NETWORK_WIFI_DISCONNECTED' },
      { type: 'ETHERNET_INTERFACE', state: 'NETWORK_ETHERNET_CONNECTED', ipAddress: KITCHEN.host },
    ],
  },
};
const MAC_UA = 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko)';

const W = (key, vars) => en(`ui2.setup.wizard.${key}`, vars);
const foot = (page, act) => page.locator(`#w2Foot .w2-act[data-act="${act}"]`);
const install = (page) => page.locator('#setupHeroInstall');
const SIZES = { default: [1240, 740], narrow: [1000, 536], wide: [1920, 1000] };

// shot: with E2E_SHOTS, the window as it stands at each size in this theme,
// then the whole page; the default size comes back at the end.
async function shot(page, name, theme) {
  if (!process.env.E2E_SHOTS) return;
  for (const [size, [width, height]] of Object.entries(SIZES)) {
    await page.setViewportSize({ width, height });
    await page.screenshot({ path: `${process.env.E2E_SHOTS}/${name}-${size}-${theme}.png` });
  }
  await page.setViewportSize({ width: 1240, height: 2200 });
  await page.screenshot({ path: `${process.env.E2E_SHOTS}/${name}-page-${theme}.png` });
  await page.setViewportSize({ width: 1240, height: 740 });
}

async function openAdd(page) {
  await page.locator('#ui2Tabs .ui2-nav-item[data-view="speakers"]').click();
  await page.locator('#ui2SpkSubnav .spa-sub[data-route="add"]').click();
}

async function toInstall(page) {
  await openAdd(page);
  await page.locator(`#w2FindList input.w2-radio[value="${KITCHEN.host}"]`).check();
  await settled(page);
  await foot(page, 'next').click();
  await expect(foot(page, 'install')).not.toHaveAttribute('aria-disabled', 'true');
  await settled(page);
  await foot(page, 'install').click();
  await expect(page.locator('#w2PanelInstall')).toBeVisible();
}

// pressed clicks the way a hand does: where the button is on screen now.
// Playwright's own click would scroll it into view first.
async function pressed(page, loc) {
  await settled(page);
  await expect(loc).toBeInViewport({ ratio: 1 });
  const b = await loc.boundingBox();
  await page.mouse.click(b.x + b.width / 2, b.y + b.height / 2);
}

for (const theme of ['light', 'dark']) {
  test.describe(`first run, ${theme}`, () => {
    test.use({ ui2: true, theme, scenario: ONLY_KITCHEN });

    test('1. a found speaker is not called "no speaker"', async ({ app }) => {
      const { page } = app;
      const card = page.locator('#ui2RadioStateCard');
      await expect(card.locator('.u-state-title')).toHaveText(en('speaker.stockConfirmTitle'));
      await expect(card.locator('.u-state-word')).toHaveText(en('ui2.state.word.noStr'));
      await shot(page, '1-found', theme);
    });

    test('2. Install is in sight at once, and so is the result', async ({ app, mock }) => {
      const { page } = app;
      await toInstall(page);
      await expect(install(page)).toBeInViewport({ ratio: 1 });
      await shot(page, '2-install-form', theme);
      // The keyboard meets it after the form, next to Back.
      await foot(page, 'back').focus();
      await page.keyboard.press('Tab');
      await expect(install(page)).toBeFocused();
      await pressed(page, install(page));
      await mock.expectCalled('InstallSpeaker', { times: 1 });
      await expect(page.locator('#w2Title')).toHaveText(W('title.done', { name: KITCHEN.friendlyName }));
      await expect(page.locator('#installGoMusic')).toHaveText('Go to Radio');
      // On Wi-Fi: nobody asks for a Wi-Fi.
      await expect(page.locator('#setupResult .setup-unplug')).toHaveCount(0);
      await expect(page.locator('#setupResult')).not.toContainText(en('setup.unplugNoWifi'));
      await shot(page, '4-done', theme);
    });

    test('5. a speaker without Wi-Fi: the note fits the theme', async ({ app }) => {
      const { page } = app;
      await openAdd(page);
      await page.locator('#w2FindList input.w2-radio[value="__factory"]').check();
      const warn = page.locator('#w2Onboard .setup-ap-push-warn').first();
      await expect(warn).toBeVisible();
      const light = await warn.evaluate((el) => {
        const [r, g, b] = getComputedStyle(el).backgroundColor.match(/\d+/g).map(Number);
        return (r + g + b) / 3 > 128;
      });
      expect(light).toBe(theme === 'light');
      await shot(page, '5-no-wifi', theme);
    });
  });

  test.describe(`while the install runs, ${theme}`, () => {
    test.use({ ui2: true, theme, scenario: { ...ONLY_KITCHEN, bindings: { InstallSpeaker: { never: true } } } });

    test('3. the progress is in sight, and nothing is said about a stick', async ({ app }) => {
      const { page } = app;
      await toInstall(page);
      // The name of this computer's Wi-Fi is filled in, its password is not.
      await expect(page.locator('#netWlanSsid')).toHaveValue('HomeWiFi');
      await expect(page.locator('#netWlanPass')).toHaveValue('');
      await pressed(page, install(page));
      const line = page.locator('#setupResult .setup-keeps-wifi');
      await expect(line).toHaveText(en('setup.netInstallKeepsWifi'));
      await expect(page.locator('#setupResult')).not.toContainText(/stick/i);
      await expect(page.locator('#setupResult .setup-warn')).toHaveCount(0);
      await expect(page.locator('#w2Title')).toBeFocused();
      await expect(page.locator('#w2Title')).toBeInViewport({ ratio: 1 });
      await expect(line).toBeInViewport({ ratio: 1 });
      // The step that runs now, not only the heading above the steps.
      await expect(page.locator('#setupResult').getByText(en('setup.phase.access'))).toBeInViewport({ ratio: 1 });
      await shot(page, '3-installing', theme);
      await page.setViewportSize({ width: 1000, height: 536 });
      await page.locator('#w2Title').evaluate((el) => el.scrollIntoView());
      await expect(line).toBeInViewport({ ratio: 1 });
    });
  });

  test.describe(`a failed install, ${theme}`, () => {
    test.use({ ui2: true, theme, scenario: { ...ONLY_KITCHEN, bindings: { InstallSpeaker: { delayMs: 300, value: installOutcome({ step: 'ssh', code: 'not-reachable', ok: false, message: 'no answer', log: '', firmware: '27.0.6', model: 'SoundTouch 10' }) } } } });

    test('6. says so in sight, with the form and Install back', async ({ app }) => {
      const { page } = app;
      await toInstall(page);
      await pressed(page, install(page));
      await expect(page.locator('#w2InstallNote [role="alert"]')).toBeInViewport({ ratio: 1 });
      await expect(install(page)).toBeInViewport({ ratio: 1 });
      await expect(install(page)).toBeEnabled();
      await expect(page.locator('#netBoxName')).toBeVisible();
      await shot(page, '6-failed', theme);
    });
  });

  test.describe(`a speaker on a network cable, ${theme}`, () => {
    test.use({ ui2: true, theme, scenario: { ...ONLY_KITCHEN, routes: { '/api/box/settings': { body: ON_CABLE } } } });

    test('7. is told to add the Wi-Fi before the cable goes', async ({ app }) => {
      const { page } = app;
      await toInstall(page);
      await pressed(page, install(page));
      await expect(page.locator('#setupResult .setup-unplug')).toHaveText(en('setup.unplugNoWifi'));
      await shot(page, '7-done-cable', theme);
    });
  });

  test.describe(`a speaker on a firmware far too old, ${theme}`, () => {
    test.use({ ui2: true, theme, scenario: { ...ONLY_KITCHEN, boxPatches: { kitchen: { firmwareTooOld: true } } } });

    test('8. is not "Ready for STR"', async ({ app }) => {
      const { page } = app;
      await expect(page.locator('#ui2Shell')).toContainText(en('speaker.needsFirmwareBadge'));
      await openAdd(page);
      const row = page.locator(`#w2FindList .w2-row[data-host="${KITCHEN.host}"]`);
      await expect(row).toContainText(en('speaker.needsFirmwareBadge'));
      await expect(page.locator('body')).not.toContainText(en('speaker.needsInstallBadge'));
      await shot(page, '8-old-firmware', theme);
    });
  });

  test.describe(`no speaker found on a Mac, ${theme}`, () => {
    test.use({ ui2: true, theme, userAgent: MAC_UA, scenario: { ...ONLY_KITCHEN, boxes: [] } });

    test('9. names the Local Network permission', async ({ app }) => {
      const { page } = app;
      await expect(page.locator('#ui2RadioStateCard')).toContainText(en('ui2.state.noneMac'));
      await expect(page.locator('#ui2SpkState')).not.toContainText(en('ui2.state.noneMac'));
      await shot(page, '9-none-mac', theme);
      await openAdd(page);
      await expect(page.locator('#w2FindList')).toContainText(en('ui2.state.noneMac'));
      await shot(page, '9-none-mac-add', theme);
    });
  });
}

test.describe('a speaker on Wi-Fi', () => {
  test.use({ ui2: true, scenario: { ...ONLY_KITCHEN, routes: { '/api/box/settings': { body: SETTINGS } } } });

  test('11. is asked, and not told to add a Wi-Fi', async ({ app }) => {
    const { page, api } = app;
    await toInstall(page);
    await pressed(page, install(page));
    // The finished page: everything it has to say stands there.
    await expect(page.locator('#installGoMusic')).toBeVisible();
    await expect(page.locator('#setupResult')).not.toContainText(en('setup.unplugNoWifi'));
    await expect(page.locator('#setupResult .setup-unplug')).toHaveCount(0);
    expect(api.calls.some((c) => new URL(c.url).pathname === '/api/box/settings' && new URL(c.url).hostname === KITCHEN.host)).toBe(true);
  });
});

test.describe('no speaker found on another system', () => {
  test.use({ ui2: true, scenario: { ...ONLY_KITCHEN, boxes: [] } });

  test('10. does not mention a Mac', async ({ app }) => {
    await expect(app.page.locator('#ui2RadioStateCard .u-state-title')).toHaveText(en('ui2.side.empty'));
    await expect(app.page.locator('body')).not.toContainText(en('ui2.state.noneMac'));
  });
});
