// The phone page's alarm editor says what people miss (discussion #3074), each
// line only where it applies: the speaker's max volume stops a louder alarm, and
// an alarm in a group rings on this speaker only.

import { test, expect } from '../fixtures.mjs';
import { PHONE } from '../../testkit/demo-data.mjs';

const MAX_30 = { '/api/box/max-volume': { body: { supported: true, volume: 30 } } };

const setVolume = (page, v) => page.locator('#alarmVol').evaluate((e, x) => { e.value = x; e.dispatchEvent(new Event('input', { bubbles: true })); }, v);

async function openEditor(page, vol) {
  await page.locator('#alarmList [data-alarm-edit="0"]').click();
  if (vol) await setVolume(page, vol);
}

test.describe('in a group, max volume 30', () => {
  test.use({ phoneGrouped: true, phoneOverrides: MAX_30 });
  test('both lines, and the way to the max volume', async ({ phone: { page } }) => {
    await openEditor(page);
    const hint = page.locator('#alarmMaxHint');
    await expect(page.locator('#alarmGroupHint')).toContainText('The alarm rings only on this speaker');
    await expect(hint).toBeHidden();
    await setVolume(page, '45');
    await expect(hint).toContainText("This speaker's max volume is 30. The alarm gets no louder than that.");
    await hint.getByRole('button', { name: 'Max volume' }).click();
    await expect(page.locator('#maxVol')).toBeInViewport();
    await expect(page.locator('#maxVol')).toBeFocused();
    await page.locator('#maxVol').evaluate((e) => { e.value = '60'; e.dispatchEvent(new Event('change', { bubbles: true })); });
    await expect(hint).toBeHidden({ timeout: 5000 });
    await page.locator('#tabPlay').click();
    await expect(page.locator('#alarmVol')).toHaveValue('45');
    await expect(hint).toBeHidden();
  });
});

test.describe('a permanent group that is not playing', () => {
  test.use({ phoneOverrides: { '/api/box/zone': { body: { ...PHONE.zoneDoc(false), permanent: true } } } });
  test('the group line shows', async ({ phone: { page } }) => {
    await openEditor(page, '100');
    await expect(page.locator('#alarmGroupHint')).toBeVisible();
    await expect(page.locator('#alarmMaxHint')).toBeHidden();
  });
});

test('alone and without a max volume neither line shows', async ({ phone: { page } }) => {
  await openEditor(page, '100');
  await expect(page.locator('#alarmVolVal')).toHaveText('100');
  await expect(page.locator('#alarmMaxHint')).toBeHidden();
  await expect(page.locator('#alarmGroupHint')).toBeHidden();
});

for (const lang of ['de', 'fr', 'ar']) {
  for (const theme of ['light', 'dark']) {
    test.describe(`${lang} ${theme}`, () => {
      test.use({ phoneLang: lang, phoneGrouped: true, phoneOverrides: MAX_30 });
      test('the lines fit at every width', async ({ phone: { page } }) => {
        await page.evaluate((th) => { localStorage.setItem('a11yTheme', th); localStorage.setItem('str.ui2Preview', '1'); }, theme);
        await page.reload();
        await openEditor(page, '45');
        for (const w of [320, 390, 768, 1200]) {
          await page.setViewportSize({ width: w, height: 1100 });
          await page.locator('#alarmBtns').scrollIntoViewIfNeeded();
          await expect(page.locator('#alarmMaxHint')).toBeVisible();
          await expect(page.locator('#alarmGroupHint')).toBeVisible();
          expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
          if (process.env.E2E_SHOTS) {
            await page.locator('#alarmVol').evaluate((e) => e.scrollIntoView({ block: 'center' }));
            await page.screenshot({ path: `${process.env.E2E_SHOTS}/phone-${lang}-${theme}-${w}.png`, animations: 'disabled' });
          }
        }
      });
    });
  }
}
