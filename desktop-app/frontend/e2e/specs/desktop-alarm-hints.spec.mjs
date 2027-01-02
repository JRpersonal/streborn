// The alarm editor says what people miss (discussion #3074): an alarm louder
// than the speaker's max volume stops there, and an alarm in a group rings on
// its own speaker only. Each line shows only where it applies.

import { test, expect } from '../fixtures.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';
import { mergeScenario, speakersScenario } from '../../testkit/scenario.mjs';
import { openUi2View } from '../helpers/ui2nav.mjs';

const LR = ROSTER.livingRoom;
const BR = ROSTER.bedroom;
const GROUP = {
  master: LR.deviceID, senderIP: LR.host,
  members: [{ deviceID: LR.deviceID, ip: LR.host }, { deviceID: BR.deviceID, ip: BR.host }],
};
const ALARM = { id: 'a1', enabled: true, hour: 6, minute: 45, days: [1, 2, 3, 4, 5], slot: 2, volume: 20, autoOff: 60, snooze: 9 };
const scenario = ({ max = 30, grouped = true } = {}) => mergeScenario(speakersScenario(), {
  zones: grouped ? { livingRoom: GROUP, bedroom: GROUP } : {},
  bindings: {
    GetMaxVolume: { value: max === null ? { supported: false } : { supported: true, volume: max } },
  },
});

async function alarms(page) {
  const puts = [];
  const doc = { zone: 'Europe/Berlin', alarms: [ALARM], skipDates: [], rev: 1, status: { clockTrusted: true } };
  await page.route('**/api/alarms', (route) => {
    if (route.request().method() === 'PUT') {
      puts.push(new URL(route.request().url()).hostname);
      doc.rev += 1;
    }
    return route.fulfill({ json: doc });
  });
  return puts;
}

async function openEditor(page) {
  await openUi2View(page, 'settings');
  await page.locator('#ui2SpkTabs [data-tab="keys"]').click();
  await page.locator('#alarmsSection [data-alarm-edit="0"]').click();
  return page.locator('#alarmsSection');
}

test.describe('in a group, max volume 30', () => {
  test.use({ ui2: true, appLocale: 'en', scenario: scenario() });

  test('the max volume is said at the volume, with the way to it', async ({ app: { page } }) => {
    await alarms(page);
    const sec = await openEditor(page);
    const hint = sec.locator('#alarmsMaxHint');
    await expect(hint).toBeHidden();
    await sec.locator('#alarmsVol').fill('30');
    await expect(hint).toBeHidden();
    await sec.locator('#alarmsVol').fill('45');
    await expect(hint).toContainText("This speaker's max volume is 30. The alarm gets no louder than that.");
    await hint.getByRole('button', { name: 'Max volume' }).click();
    await expect(page.locator('#boxMaxVolOn')).toBeVisible();
    await expect(page.locator('#boxMaxVolOn')).toBeFocused();
    // Switched off there, the line is gone and the editor still as it was.
    await page.locator('#boxMaxVolOn').uncheck();
    await page.locator('#ui2SpkTabs [data-tab="keys"]').click();
    await expect(sec.locator('#alarmsVol')).toHaveValue('45');
    await expect(hint).toBeHidden();
  });

  test('the group line says the alarm rings here only, and saving writes only here', async ({ app: { page } }) => {
    const puts = await alarms(page);
    const sec = await openEditor(page);
    await expect(sec.locator('#alarmsGroupHint')).toHaveText('The alarm rings only on this speaker, not in the whole group. The other speakers need an alarm of their own.');
    await expect(sec.locator('#alarmsGroupHint button')).toHaveCount(0);
    await sec.locator('#alarmsSave').click();
    await expect(sec.locator('#alarmsGroupHint')).toHaveCount(0);
    expect(puts).toEqual([LR.host]);
  });
});

test.describe('alone, on a speaker without the max volume setting', () => {
  test.use({ ui2: true, appLocale: 'en', scenario: scenario({ max: null, grouped: false }) });
  test('neither line shows', async ({ app: { page } }) => {
    await alarms(page);
    const sec = await openEditor(page);
    await sec.locator('#alarmsVol').fill('100');
    await expect(sec.locator('#alarmsMaxHint')).toBeHidden();
    await expect(sec.locator('#alarmsGroupHint')).toBeHidden();
  });
});

for (const lang of ['de', 'fr', 'ar']) {
  for (const theme of ['light', 'dark']) {
    test.describe(`${lang} ${theme}`, () => {
      test.use({ ui2: true, appLocale: lang, theme, scenario: scenario() });
      test('the lines fit at every width', async ({ app: { page } }) => {
        await alarms(page);
        const sec = await openEditor(page);
        await sec.locator('#alarmsVol').fill('45');
        for (const [w, h] of [[1000, 1300], [1240, 1300], [1800, 1300]]) {
          await page.setViewportSize({ width: w, height: h });
          await sec.locator('#alarmsSave').scrollIntoViewIfNeeded();
          for (const id of ['#alarmsMaxHint', '#alarmsGroupHint']) {
            await expect(sec.locator(id)).toBeVisible();
            expect(await sec.locator(id).evaluate((e) => e.scrollWidth <= e.clientWidth + 1)).toBe(true);
          }
          if (process.env.E2E_SHOTS) await page.screenshot({ path: `${process.env.E2E_SHOTS}/app-${lang}-${theme}-${w}.png`, animations: 'disabled' });
        }
      });
    });
  }
}
