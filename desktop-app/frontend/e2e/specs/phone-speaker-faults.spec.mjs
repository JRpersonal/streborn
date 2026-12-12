// phone-speaker-faults: the phone remote shows a card for each fault of the
// speaker itself its agent reports in speakerFaults (internal/webui/
// speakerfaults.go): a Portable whose battery no longer answers can stay
// silent while its display works, and a speaker in a group that keeps losing
// the group's sound (#2300). In both layouts, in the phone's language,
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

// A speaker in a group that keeps losing the group's sound (#2300), in both
// layouts; beside the battery both cards' words are said.
for (const [label, ui2] of [['current layout', false], ['preview', true]]) {
  test.describe(`a speaker that keeps losing the group's sound, ${label}`, () => {
    test.use({ phoneOverrides: withFaults('group-audio-lost') });

    test('the card says what happens and the usual cause', async ({ phone }) => {
      const { page } = phone;
      if (ui2) await preview(page);
      await bootDone(page);
      const T = await page.evaluate(() => ({ title: window.T.faultGroupAudioTitle, text: window.T.faultGroupAudioText }));
      expect(T.title).toBe('This speaker keeps losing the group\'s sound');
      expect(T.text).toBe('The music reaches it from the group\'s main speaker over your network, and that path keeps breaking. '
        + 'This often happens when the path between the two speakers runs over a mesh node or repeater, also when one of them is on a cable. '
        + 'Connect both to the same access point, or connect the mesh node or repeater to your router by cable.');
      const card = page.locator('#faultCard');
      await expect(card).toBeVisible();
      await expect(card.locator('.label')).toHaveText(T.title);
      await expect(card).toContainText(T.text);
      if (process.env.E2E_SHOTS && !ui2) {
        await card.scrollIntoViewIfNeeded();
        await card.screenshot({ path: `${process.env.E2E_SHOTS}/phone-speaker-fault-group-audio.png` });
      }
    });
  });
}

test.describe('both faults at once', () => {
  test.use({ phoneOverrides: withFaults('group-audio-lost,battery-no-answer') });

  test('one title and sentence each, in the agent\'s order', async ({ phone }) => {
    const { page } = phone;
    await bootDone(page);
    const labels = page.locator('#faultCard .label');
    await expect(labels).toHaveCount(2);
    await expect(labels.nth(0)).toHaveText('This speaker keeps losing the group\'s sound');
    await expect(labels.nth(1)).toHaveText('Check the battery');
  });
});

test.describe('German, a speaker that keeps losing the group\'s sound', () => {
  test.use({ phoneLang: 'de', phoneOverrides: withFaults('group-audio-lost') });

  test('says du, with real umlauts', async ({ phone }) => {
    const { page } = phone;
    await bootDone(page);
    const card = page.locator('#faultCard');
    await expect(card.locator('.label')).toHaveText('Dieser Lautsprecher verliert immer wieder den Ton der Gruppe');
    await expect(card).toContainText('über dein Netzwerk');
  });
});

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
