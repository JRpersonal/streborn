// The ST Reborn mobile app beta on the phone page (#1123): a one-time note
// directly above the speaker list and the first card under More, with only
// this phone's way in, both hidden until the speaker says the beta is open
// (/api/mobile-beta) and never inside the app itself.
//
//   SHOOT_DIR=<dir> also saves pictures of the note and the card.

import { test, expect } from '../fixtures.mjs';
import { PHONE } from '../../testkit/demo-data.mjs';

const BETA = {
  state: 'beta',
  ios: 'https://testflight.apple.com/join/AbCdEf12',
  androidGroup: 'https://groups.google.com/g/st-reborn-beta',
  androidOptIn: 'https://play.google.com/apps/testing/de.streborn.app',
  feedback: 'https://github.com/JRpersonal/streborn/discussions/9999',
};

// The phone fixture boots before the test body, so the UI 2.0 preview is
// switched on the way a phone has it: stored, then the page (re)loaded.
async function preview(page) {
  await page.addInitScript(() => { try { localStorage.setItem('str.ui2Preview', '1'); } catch (e) { /* none */ } });
  await page.reload();
  await expect(page.locator('html')).toHaveClass(/(^|\s)ui2(\s|$)/);
}

// cardBelowNote names the visible card right under the note on screen, and
// the gap between the two in pixels.
const cardBelowNote = (page) => page.evaluate(() => {
  const note = document.getElementById('appBetaNote').getBoundingClientRect();
  let best = null;
  document.querySelectorAll('.card').forEach((c) => {
    if (c.id === 'appBetaNote') return;
    const r = c.getBoundingClientRect();
    if (!r.width || !r.height || r.top < note.bottom - 1) return;
    if (!best || r.top < best.top) best = { id: c.id, top: r.top };
  });
  return best && { id: best.id, gap: Math.round(best.top - note.bottom) };
});

async function expectNoteRightAboveList(page) {
  await expect(page.locator('#appBetaNote')).toBeVisible();
  await expect(page.locator('#peersCard')).toBeVisible();
  const below = await cardBelowNote(page);
  expect(below && below.id).toBe('peersCard');
  expect(below.gap).toBeLessThanOrEqual(24);
}

test.describe('phone: while the beta is not open', () => {
  test('shows neither the note nor the card', async ({ phone }) => {
    const { page } = phone;
    await expect(page.locator('#appBetaNote')).toBeHidden();
    await page.locator('#tabMore').click();
    await expect(page.locator('#appBetaCard')).toBeHidden();
    await expect(page.locator('#appBetaDot')).toHaveCount(0);
  });
});

test.describe('phone: the beta open, on an iPhone', () => {
  test.use({ phoneOverrides: { '/api/mobile-beta': { body: BETA } } });

  test('the note leads to the card, which shows only the iPhone way, once', async ({ phone }) => {
    const { page } = phone;
    const T = await page.evaluate(() => ({ note: window.T.abNoteBeta, open: window.T.abNoteOpen, ios: window.T.abIphoneBtn, testflight: window.T.abTestflightBtn, android: window.T.abGroupBtn }));
    const note = page.locator('#appBetaNote');
    await expect(note).toBeVisible();
    await expect(note).toContainText(T.note);
    await expect(page.locator('#appBetaDot')).toHaveCount(1);

    await note.getByRole('button', { name: T.open }).click();
    const card = page.locator('#appBetaCard');
    await expect(card).toBeVisible();
    // The oldest iPhone that can join (TestFlight needs iOS 16), #2796.
    await expect(card).toContainText('iPhone (iOS 16+)');
    await expect(card.getByRole('link', { name: T.ios })).toHaveAttribute('href', BETA.ios);
    await expect(card.getByRole('link', { name: T.testflight })).toHaveAttribute('href', 'https://apps.apple.com/app/testflight/id899247664');
    await expect(card.getByRole('link', { name: T.android })).toHaveCount(0);
    await expect(page.locator('#appBetaDot')).toHaveCount(0);
    if (process.env.SHOOT_DIR) await page.screenshot({ path: `${process.env.SHOOT_DIR}/phone-mobile-app-card.png`, animations: 'disabled' });

    await page.reload();
    await expect(page.locator('#appBetaNote')).toBeHidden();
    await expect(page.locator('#appBetaDot')).toHaveCount(0);
  });

  test('the current layout: the note sits right above the speaker list', async ({ phone }) => {
    const { page } = phone;
    await expect(page.locator('#appBetaNote')).toBeVisible();
    await page.locator('#tabSpeakers').click();
    await expect(page.locator('#panelSpeakers')).toBeVisible();
    await expectNoteRightAboveList(page);
  });

  test('UI 2.0: the note sits right above the speaker list under the speaker card', async ({ phone }) => {
    const { page } = phone;
    await preview(page);
    await expect(page.locator('#appBetaNote')).toBeVisible();
    await page.locator('#dev').click();
    await expect(page.locator('#u2List #peersCard')).toBeVisible();
    await expectNoteRightAboveList(page);
    // Closed once, it stays closed in this layout too.
    await page.locator('#appBetaNoteClose').click();
    await expect(page.locator('#appBetaNote')).toBeHidden();
    await page.reload();
    await expect(page.locator('html')).toHaveClass(/(^|\s)ui2(\s|$)/);
    await expect(page.locator('#u2List')).toBeAttached();
    await expect(page.locator('#appBetaNote')).toBeHidden();
  });

  test('UI 2.0 picture: the note above the open speaker list', async ({ phone }) => {
    test.skip(!process.env.SHOOT_DIR, 'pictures only');
    const { page } = phone;
    await preview(page);
    await expect(page.locator('#presets .preset.has-art')).toHaveCount(6);
    await page.locator('#dev').click();
    await expectNoteRightAboveList(page);
    await page.evaluate(() => window.scrollTo(0, 0));
    await page.screenshot({ path: `${process.env.SHOOT_DIR}/phone-mobile-app-note.png`, animations: 'disabled' });
  });
});

// One platform in its store, the other still in beta: a phone reads only about
// its own app, a computer about both. Somebody who closed the beta note sees
// the store news once.
const APP_STORE = 'https://apps.apple.com/app/id6851684276';
const PLAY = 'https://play.google.com/store/apps/details?id=de.streborn.app';
const ANDROID_UA = 'Mozilla/5.0 (Linux; Android 15; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36';
const COMPUTER_UA = 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36';
const IOS_OUT = { ...BETA, iosStore: APP_STORE };
const ANDROID_OUT = { ...BETA, androidStore: PLAY };
const TESTFLIGHT = 'https://apps.apple.com/app/testflight/id899247664';
for (const c of [
  { name: 'iphone', cfg: IOS_OUT, ua: PHONE.USER_AGENT, note: ['abIosStoreNow'], intro: ['abIosStoreNow', 'abWhat'], links: [APP_STORE], again: true, never: /beta|TestFlight|Android \(/i },
  { name: 'android', cfg: IOS_OUT, ua: ANDROID_UA, note: ['abAndroidBetaNow'], intro: ['abAndroidBetaNow', 'abWhat', 'abBugs'], links: [BETA.androidGroup, BETA.androidOptIn], again: false, never: /App Store|iPhone \(/ },
  { name: 'computer', cfg: IOS_OUT, ua: COMPUTER_UA, note: ['abIosStoreNow', 'abAlsoAndroidBeta'], intro: ['abIosStoreNow', 'abAlsoAndroidBeta', 'abWhat'], links: [APP_STORE, BETA.androidGroup, BETA.androidOptIn], again: true, never: /TestFlight/ },
  { name: 'iphone, Android out', cfg: ANDROID_OUT, ua: PHONE.USER_AGENT, note: ['abIosBetaNow'], intro: ['abIosBetaNow', 'abWhat', 'abBugs'], links: [TESTFLIGHT, BETA.ios], again: false, never: /Google Play|Android \(/ },
  { name: 'android, Android out', cfg: ANDROID_OUT, ua: ANDROID_UA, note: ['abAndroidStoreNow'], intro: ['abAndroidStoreNow', 'abWhat'], links: [PLAY], again: true, never: /beta|TestFlight|iPhone \(/i },
  { name: 'computer, Android out', cfg: ANDROID_OUT, ua: COMPUTER_UA, note: ['abAndroidStoreNow', 'abAlsoIosBeta'], intro: ['abAndroidStoreNow', 'abAlsoIosBeta', 'abWhat'], links: [TESTFLIGHT, BETA.ios, PLAY], again: true, never: /tester group/ },
]) {
  test.describe(`phone: one app in its store, on ${c.name}`, () => {
    test.use({ phoneOverrides: { '/api/mobile-beta': { body: c.cfg } }, userAgent: c.ua });

    test('note and card fit this device', async ({ phone }) => {
      const { page } = phone;
      const text = (keys) => page.evaluate((ks) => ks.map((k) => window.T[k]).join(' '), keys);
      const note = page.locator('#appBetaNote'), card = page.locator('#appBetaCard');
      await expect(page.locator('#appBetaNoteTxt')).toHaveText(await text(c.note));
      if (process.env.SHOOT_DIR) await page.screenshot({ path: `${process.env.SHOOT_DIR}/mixed-phone-${c.name.replace(/\W+/g, '-')}-note.png`, animations: 'disabled' });
      await page.locator('#appBetaNoteOpen').click();
      await expect(card).toBeVisible();
      await expect(page.locator('#appBetaIntro')).toHaveText(await text(c.intro));
      expect(await card.locator('#appBetaWays a').evaluateAll((as) => as.map((a) => a.href))).toEqual(c.links);
      await expect(card.locator('#appBetaIntro, #appBetaWays').filter({ hasText: c.never })).toHaveCount(0);
      if (process.env.SHOOT_DIR) await page.screenshot({ path: `${process.env.SHOOT_DIR}/mixed-phone-${c.name.replace(/\W+/g, '-')}-card.png`, animations: 'disabled' });
      await page.reload();
      await expect(page.locator('#appBetaCard')).toHaveJSProperty('hidden', false);
      await expect(note).toBeHidden();
      await expect(page.locator('#appBetaDot')).toHaveCount(0);

      // Closed for the beta before: only a device with store news hears again.
      await page.evaluate(() => {
        Object.keys(localStorage).filter((k) => k.startsWith('str.appBeta')).forEach((k) => localStorage.removeItem(k));
        localStorage.setItem('str.appBetaNoteClosed.beta', '1');
        localStorage.setItem('str.appBetaSeen.beta', '1');
      });
      await page.reload();
      await expect(page.locator('#appBetaCard')).toHaveJSProperty('hidden', false);
      await expect(note).toBeVisible({ visible: c.again });
      await expect(page.locator('#appBetaDot')).toHaveCount(c.again ? 1 : 0);
    });
  });
}

test.describe('phone: the beta open, inside the app', () => {
  test.use({
    phoneOverrides: { '/api/mobile-beta': { body: BETA } },
    userAgent: `${PHONE.USER_AGENT} STRebornApp/0.1.0`,
  });

  test('neither layout shows the note or the card', async ({ phone }) => {
    const { page } = phone;
    await expect(page.locator('html')).toHaveClass(/(^|\s)inapp(\s|$)/);
    await expect(page.locator('#presets .preset.has-art')).toHaveCount(6);
    await expect(page.locator('#appBetaNote')).toBeHidden();
    await preview(page);
    await expect(page.locator('#presets .preset.has-art')).toHaveCount(6);
    await page.locator('#dev').click();
    await expect(page.locator('#u2List #peersCard')).toBeVisible();
    await expect(page.locator('#appBetaNote')).toBeHidden();
    await page.locator('#tabMore').click();
    await expect(page.locator('#appBetaCard')).toBeHidden();
    await expect(page.locator('#appBetaDot')).toHaveCount(0);
  });
});
