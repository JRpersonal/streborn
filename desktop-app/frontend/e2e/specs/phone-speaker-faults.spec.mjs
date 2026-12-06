// phone-speaker-faults: the phone remote shows a card for each fault of the
// speaker itself its agent reports in speakerFaults (internal/webui/
// speakerfaults.go): a Portable whose battery no longer answers can stay
// silent while its display works. In both layouts, in the phone's language,
// and never for a code the page does not know.
//
//   E2E_SHOTS=<dir> also saves a screenshot of the card.

import { test, expect } from '../fixtures.mjs';
import { PHONE } from '../../testkit/demo-data.mjs';

const withFaults = (codes) => ({ '/api/agent/version': { status: 200, body: { ...PHONE.VERSION, speakerFaults: codes } } });

async function bootDone(page) {
  await expect(page.locator('#presets .preset').first()).toBeVisible();
}

async function preview(page) {
  await page.addInitScript(() => { try { localStorage.setItem('str.ui2Preview', '1'); } catch (e) { /* none */ } });
  await page.reload();
  await expect(page.locator('html')).toHaveClass(/(^|\s)ui2(\s|$)/);
}

for (const [label, ui2] of [['current layout', false], ['preview', true]]) {
  test.describe(`a battery that does not answer, ${label}`, () => {
    test.use({ phoneOverrides: withFaults('battery-no-answer') });

    test('the card says what is wrong and what to try', async ({ phone }) => {
      const { page } = phone;
      if (ui2) await preview(page);
      await bootDone(page);
      const T = await page.evaluate(() => ({ title: window.T.faultBatteryTitle, text: window.T.faultBatteryText }));
      expect(T.title).toBe('Check the battery');
      const card = page.locator('#faultCard');
      await expect(card).toBeVisible();
      await expect(card.locator('.label')).toHaveText(T.title);
      await expect(card).toContainText(T.text);
      expect(T.text).toContain('Try Bluetooth from your phone');
      if (process.env.E2E_SHOTS && !ui2) {
        await card.scrollIntoViewIfNeeded();
        await card.screenshot({ path: `${process.env.E2E_SHOTS}/phone-speaker-fault-battery.png` });
      }
    });
  });
}

test.describe('German', () => {
  test.use({ phoneLang: 'de', phoneOverrides: withFaults('battery-no-answer') });

  test('says du, with real umlauts', async ({ phone }) => {
    const { page } = phone;
    await bootDone(page);
    const card = page.locator('#faultCard');
    await expect(card.locator('.label')).toHaveText('Prüf den Akku');
    await expect(card).toContainText('Probier Bluetooth von deinem Handy aus');
  });
});

test.describe('no fault, or one the page does not know', () => {
  for (const codes of ['', 'some-future-fault', 'toString']) {
    test(`speakerFaults "${codes}": no card`, async ({ phone }) => {
      const { page, handler } = phone;
      handler.options.overrides = withFaults(codes);
      await bootDone(page);
      await page.evaluate(() => window.refreshWedge());
      await expect(page.locator('#faultCard')).toBeHidden();
      await expect(page.locator('body')).not.toContainText('some-future-fault');
    });
  }

  test('the card goes away when the fault clears', async ({ phone }) => {
    const { page, handler } = phone;
    handler.options.overrides = withFaults('battery-no-answer');
    await bootDone(page);
    await page.evaluate(() => window.refreshWedge());
    await expect(page.locator('#faultCard')).toBeVisible();
    handler.options.overrides = {};
    await page.evaluate(() => window.refreshWedge());
    await expect(page.locator('#faultCard')).toBeHidden();
  });
});
