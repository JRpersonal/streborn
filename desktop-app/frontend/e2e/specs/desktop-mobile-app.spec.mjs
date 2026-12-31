// The ST Reborn mobile app beta (mobileapp.js, discussion #1123): its own tab
// in both layouts and a one-time card on the Radio screen, all hidden until the
// website's switch (binding MobileBeta) opens the beta.
//
//   E2E_PORT=4187 npx playwright test specs/desktop-mobile-app.spec.mjs
//   E2E_SHOTS=<dir> adds pictures of the tab and the card.

import { test, expect, UI2_READY } from '../fixtures.mjs';
import { en } from '../helpers/i18n.mjs';

const SHOTS = process.env.E2E_SHOTS;
const BETA = {
  state: 'beta',
  ios: 'https://testflight.apple.com/join/AbCdEf12',
  androidGroup: 'https://groups.google.com/g/st-reborn-beta',
  androidOptIn: 'https://play.google.com/apps/testing/de.streborn.app',
  feedback: 'https://github.com/JRpersonal/streborn/discussions/9999',
};
const open = (cfg) => ({ scenario: { bindings: { MobileBeta: { value: cfg } } } });
const card = (page) => page.locator('#mobileAppCard');

test.describe('while the beta is not open', () => {
  test.use({ ui2: true });

  test('shows no tab and no card', async ({ app }) => {
    const { page } = app;
    await expect(page.locator(UI2_READY)).toBeVisible();
    await expect(page.locator('#ui2NavMobileApp')).toBeHidden();
    await expect(card(page)).toBeHidden();
  });
});

test.describe('UI 2.0, the beta open', () => {
  test.use({ ui2: true, ...open(BETA) });

  test('the tab shows both ways in, each with a code, and the card leads to it once', async ({ app }) => {
    const { page } = app;
    const tab = page.locator('#ui2NavMobileApp');
    await expect(tab).toBeVisible();
    await expect(tab).toContainText(en('mobileApp.tab'));
    await expect(tab.locator('.nav-newdot')).toHaveCount(1);
    await expect(card(page)).toBeVisible();
    await expect(card(page)).toContainText(en('mobileApp.cardBeta'));
    if (SHOTS) await page.screenshot({ path: `${SHOTS}/ui2-mobile-app-card.png` });

    await card(page).getByRole('button', { name: en('mobileApp.cardOpen') }).click();
    const view = page.locator('#view-mobileapp');
    await expect(view).toBeVisible();
    await expect(view).toContainText(en('mobileApp.intro'));
    await expect(view).toContainText(en('mobileApp.androidStay'));
    await expect(view.locator('.mapp-qr svg')).toHaveCount(4);
    await expect(tab.locator('.nav-newdot')).toHaveCount(0);
    // The first codes of both cards sit side by side, every step has one button.
    const tops = await view.locator('.mapp-sec .mapp-step:first-child .mapp-qr').evaluateAll((els) => els.map((e) => Math.round(e.getBoundingClientRect().top)));
    expect(Math.abs(tops[0] - tops[1])).toBeLessThanOrEqual(1);
    await expect(view.locator('.mapp-btn')).toHaveCount(4);
    if (SHOTS) await page.setViewportSize({ width: 1600, height: 900 });
    if (SHOTS) await page.screenshot({ path: `${SHOTS}/ui2-mobile-app-tab.png` });

    // Closed once, the card stays away, on the Radio screen too.
    await page.locator('.ui2-nav-item[data-view="box"]').click();
    await expect(card(page)).toBeHidden();
    await page.reload();
    await expect(page.locator(UI2_READY)).toBeVisible();
    await expect(page.locator('#ui2NavMobileApp')).toBeVisible();
    await expect(card(page)).toBeHidden();
  });

  test('a button opens its link in the browser', async ({ app, mock }) => {
    const { page } = app;
    await page.locator('#ui2NavMobileApp').click();
    await page.locator('#view-mobileapp').getByRole('button', { name: en('mobileApp.iphoneBtn').replace(/^\d+\. /, '') }).click();
    await expect.poll(async () => (await mock.calls('runtime.BrowserOpenURL')).map((c) => c.args[0])).toContain(BETA.ios);
  });
});

for (const scale of ['1', '3']) {
  test.describe(`text size ${scale}, the beta open`, () => {
    test.use({ ui2: true, scale, ...open(BETA) });

    test('the extra tab fits the smallest and the default window', async ({ app }) => {
      const { page } = app;
      await expect(page.locator('#ui2NavMobileApp')).toBeVisible();
      for (const [w, h] of [[1000, 536], [1240, 740]]) {
        await page.setViewportSize({ width: w, height: h });
        const bad = await page.locator('#ui2Tabs').evaluate((row) => {
          const out = [];
          for (const it of row.querySelectorAll('.ui2-nav-item:not([hidden])')) {
            const b = it.getBoundingClientRect();
            const hit = document.elementFromPoint(b.left + b.width / 2, b.top + b.height / 2);
            if (b.right > window.innerWidth + 0.5 || !hit || !it.contains(hit)) out.push(it.dataset.view);
          }
          if (row.scrollWidth > row.clientWidth + 1) out.push('the row is cut off sideways');
          return out;
        });
        expect(bad, `${w}x${h}`).toEqual([]);
      }
    });
  });
}

test.describe('the current layout, the beta open', () => {
  test.use({ ui2: false, ...open(BETA) });

  test('has the tab too', async ({ app }) => {
    const { page } = app;
    const tab = page.locator('.tab-btn[data-view="mobileapp"]');
    await expect(tab).toBeVisible();
    await tab.click();
    await expect(page.locator('#view-mobileapp')).toContainText(en('mobileApp.title'));
    if (SHOTS) await page.screenshot({ path: `${SHOTS}/classic-mobile-app-tab.png` });
  });
});

test.describe('the iPhone app in the App Store, Android still in beta', () => {
  test.use({ ui2: true, ...open({ ...BETA, iosStore: 'https://apps.apple.com/app/id6851684276' }) });

  test('a closed beta card gives way to the store news once, the tab shows one way per phone', async ({ app, mock }) => {
    const { page } = app;
    await page.evaluate(() => localStorage.setItem('str.mobileAppCardClosed.beta', '1'));
    await page.reload();
    await expect(page.locator(UI2_READY)).toBeVisible();
    await expect(card(page)).toContainText(`${en('mobileApp.iosStoreNow')} ${en('mobileApp.alsoAndroidBeta')}`);
    if (SHOTS) await page.screenshot({ path: `${SHOTS}/mixed-desktop-card.png` });
    const tab = page.locator('#ui2NavMobileApp');
    await expect(tab).toContainText(en('mobileApp.tabStore'));

    await card(page).getByRole('button', { name: en('mobileApp.cardOpenStore') }).click();
    const view = page.locator('#view-mobileapp');
    const ios = view.locator('.mapp-ios'), android = view.locator('.mapp-android');
    await expect(view.locator('.mapp-lead')).toHaveText(['iosStoreNow', 'alsoAndroidBeta', 'whatItDoes'].map((k) => en(`mobileApp.${k}`)).join(' '));
    await expect(ios).toContainText('iOS 15+');
    await expect(ios).toContainText(en('mobileApp.storeIphoneSteps'));
    await expect(ios.locator('.mapp-btn')).toHaveCount(1);
    await expect(ios.locator('.mapp-qr svg')).toHaveCount(1);
    await expect(view).not.toContainText('TestFlight');
    await expect(android).toContainText(en('mobileApp.androidStay'));
    await expect(android.locator('.mapp-qr svg')).toHaveCount(2);
    if (SHOTS) {
      for (const [w, h] of [[1000, 700], [1240, 740], [1600, 900]]) {
        await page.setViewportSize({ width: w, height: h });
        await page.screenshot({ path: `${SHOTS}/mixed-desktop-tab-${w}.png` });
      }
    }
    await ios.getByRole('button', { name: en('mobileApp.appStoreBtn') }).click();
    await expect.poll(async () => (await mock.calls('runtime.BrowserOpenURL')).map((c) => c.args[0])).toContain('https://apps.apple.com/app/id6851684276');

    await page.reload();
    await expect(page.locator(UI2_READY)).toBeVisible();
    await expect(tab).toBeVisible();
    await expect(card(page)).toBeHidden();
  });
});

test.describe('in the stores', () => {
  test.use({ ui2: true, ...open({ state: 'store', iosStore: 'https://apps.apple.com/app/id123456789', androidStore: 'https://play.google.com/store/apps/details?id=de.streborn.app' }) });

  test('the tab says Get the app and nothing about a beta', async ({ app }) => {
    const { page } = app;
    const tab = page.locator('#ui2NavMobileApp');
    await expect(tab).toContainText(en('mobileApp.tabStore'));
    await tab.click();
    const view = page.locator('#view-mobileapp');
    await expect(view).toContainText(en('mobileApp.storeIntro'));
    await expect(view).not.toContainText('TestFlight');
    await expect(view.locator('.mapp-qr svg')).toHaveCount(2);
  });
});
