// The sleep timer in the app (views/settings/sleeptimer.js, shell2/sleepmore.js):
// right under the alarm clock on a speaker's Keys and alarms tab, and in the
// player's More menu. The timer runs on the speaker (GET/POST /api/box/sleep,
// answered by testkit/agent-routes.mjs like the agent does): the app starts
// it, shows how long it still runs and cancels it. "Whole group" shows while
// the speaker plays in a group. The last tests check an agent without the
// timer and the classic layout.
//
//   E2E_PORT=4199 npx playwright test specs/desktop-ui2-sleep-timer.spec.mjs --project=desktop
//   E2E_SHOTS=<dir> also saves the card and the More menu in both themes.

import AxeBuilder from '@axe-core/playwright';
import { test, expect } from '../fixtures.mjs';
import { en } from '../helpers/i18n.mjs';
import { KILL_ANIM, WCAG_TAGS } from '../helpers/a11y.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';
import { mergeScenario, speakersScenario } from '../../testkit/scenario.mjs';

const SHOTS = process.env.E2E_SHOTS || '';
const LR = ROSTER.livingRoom;
const BR = ROSTER.bedroom;
const NAME = LR.friendlyName;
const LR_BR_GROUP = {
  master: LR.deviceID,
  senderIP: LR.host,
  members: [{ deviceID: LR.deviceID, ip: LR.host }, { deviceID: BR.deviceID, ip: BR.host }],
};

const nav = (page, view) => page.locator(`#ui2Tabs .ui2-nav-item[data-view="${view}"]`);
const card = (page) => page.locator('#sleepTimerSection');
const more = (page) => page.locator('#ui2MoreSleep');
const sleepCalls = (api) => api.calls.filter((c) => c.url.includes('/api/box/sleep'));

async function openKeys(page) {
  await nav(page, 'speakers').click();
  await page.locator('#ui2SpkAll').click();
  await page.locator(`#view-speakers .spl-open[data-host="${LR.host}"]`).click();
  await expect(page.locator('#ui2SpkPageName')).toHaveText(NAME);
  await page.locator('#ui2SpkTab-keys').click();
  await expect(card(page)).toBeVisible();
}

async function openMore(page) {
  await page.locator('#ui2MoreBtn').click();
  await expect(page.locator('#ui2MorePop')).toBeVisible();
  await expect(more(page)).toBeVisible();
}

test.describe('UI 2.0 sleep timer', () => {
  test.use({ ui2: true, scenario: speakersScenario() });

  test('1. sits right under the alarm clock, starts, says how long it runs, and cancels', async ({ app }) => {
    const { page, api } = app;
    await openKeys(page);
    // Next to the alarms, on the same tab.
    expect(await page.locator('#alarmsSection').evaluate((el) => el.nextElementSibling && el.nextElementSibling.id)).toBe('sleepTimerSection');
    await expect(card(page).getByRole('heading', { name: en('sleepTimer.heading') })).toBeVisible();
    await expect(page.locator('#sleepTimerSum')).toHaveText(en('sleepTimer.idle'));
    await expect(card(page)).toContainText(en('sleepTimer.help'));
    // The minutes on offer, 30 picked to start; one speaker, no group box.
    const choices = card(page).locator('[data-sleep-min]');
    await expect(choices).toHaveText(['15', '30', '45', '60', '90'].map((n) => en('sleepTimer.min', { n })));
    await expect(card(page).locator('[data-sleep-min="30"]')).toHaveAttribute('aria-pressed', 'true');
    await expect(page.locator('#sleepTimerGroupRow')).toBeHidden();
    await expect(page.locator('#sleepTimerCancel')).toBeHidden();

    await card(page).locator('[data-sleep-min="45"]').click();
    await expect(card(page).locator('[data-sleep-min="45"]')).toHaveAttribute('aria-pressed', 'true');
    await expect(card(page).locator('[data-sleep-min="30"]')).toHaveAttribute('aria-pressed', 'false');
    // Choosing alone sends nothing; Start does.
    expect(sleepCalls(api).filter((c) => c.method === 'POST')).toHaveLength(0);
    await page.locator('#sleepTimerStart').click();
    await expect(page.locator('#sleepTimerSum')).toHaveText(en('sleepTimer.left', { n: 45 }));
    expect(api.sleepState(LR.host)).toMatchObject({ active: true, minutes: 45, group: false });
    await expect(page.locator('#sleepTimerCancel')).toBeVisible();
    await expect(page.locator('#sleepTimerStart')).toHaveText(en('sleepTimer.restart'));

    await page.locator('#sleepTimerCancel').click();
    await expect(page.locator('#sleepTimerSum')).toHaveText(en('sleepTimer.idle'));
    expect(api.sleepState(LR.host)).toEqual({ active: false });
    await expect(page.locator('#sleepTimerCancel')).toBeHidden();
    // A read when the card was drawn (each time Speaker settings draws it, as
    // the alarms do), then only the two presses: nothing reads it on a timer.
    const methods = sleepCalls(api).map((c) => c.method);
    expect(methods.slice(methods.indexOf('POST'))).toEqual(['POST', 'POST']);
    expect(methods.filter((m) => m === 'GET').length).toBeLessThanOrEqual(2);
  });

  test.describe('with a timer already running', () => {
    test.use({ scenario: mergeScenario(speakersScenario(), { sleep: { livingRoom: { remainingSec: 23 * 60 - 5, minutes: 30 } } }) });

    test('2. shows the time left the speaker reports, and the time it was set to', async ({ app }) => {
      const { page } = app;
      await openKeys(page);
      await expect(page.locator('#sleepTimerSum')).toHaveText(en('sleepTimer.left', { n: 23 }));
      await expect(card(page).locator('[data-sleep-min="30"]')).toHaveAttribute('aria-pressed', 'true');
      await expect(page.locator('#sleepTimerCancel')).toBeVisible();
    });
  });

  test('3. More in the player starts it with one press, and the card shows the same timer', async ({ app }) => {
    const { page, api } = app;
    await openMore(page);
    await expect(page.locator('#ui2MoreSleepLeft')).toHaveText(en('sleepTimer.off'));
    await expect(page.locator('#ui2MoreSleepCancel')).toBeHidden();
    // Below the queue and the inputs, which keep the first place.
    expect(await page.locator('#ui2MorePop').evaluate((pop) => {
      const kids = [...pop.children].map((el) => el.id || el.className);
      return kids.indexOf('ui2MoreBody') < kids.indexOf('ui2MoreSleep');
    })).toBe(true);

    await more(page).locator('[data-sleep-min="15"]').click();
    await expect(more(page).locator('[data-sleep-min="15"]')).toHaveAttribute('aria-pressed', 'true');
    await expect(page.locator('#ui2MoreSleepLeft')).toHaveText(en('sleepTimer.left', { n: 15 }));
    expect(api.sleepState(LR.host)).toMatchObject({ active: true, minutes: 15, group: false });

    // The card on the speaker page knows it already.
    await page.keyboard.press('Escape');
    await openKeys(page);
    await expect(page.locator('#sleepTimerSum')).toHaveText(en('sleepTimer.left', { n: 15 }));

    await openMore(page);
    await page.locator('#ui2MoreSleepCancel').click();
    await expect(page.locator('#ui2MoreSleepLeft')).toHaveText(en('sleepTimer.off'));
    await expect(more(page).locator('[aria-pressed="true"]')).toHaveCount(0);
    expect(api.sleepState(LR.host)).toEqual({ active: false });
    // The card under it follows at once.
    await expect(page.locator('#sleepTimerSum')).toHaveText(en('sleepTimer.idle'));
  });

  test.describe('in a group', () => {
    test.use({
      scenario: mergeScenario(speakersScenario(), {
        zones: { livingRoom: LR_BR_GROUP, bedroom: LR_BR_GROUP },
        playing: { livingRoom: 'PLAY_STATE', bedroom: 'PLAY_STATE' },
      }),
    });

    test('4. offers "Whole group" and switches the group off', async ({ app }) => {
      const { page, api } = app;
      await openMore(page);
      const box = page.locator('#ui2MoreSleepGroup');
      await expect(box).toBeVisible();
      await box.check();
      await more(page).locator('[data-sleep-min="60"]').click();
      await expect(page.locator('#ui2MoreSleepLeft')).toHaveText(en('sleepTimer.leftGroup', { n: 60 }));
      expect(api.sleepState(LR.host)).toMatchObject({ active: true, minutes: 60, group: true });

      await page.keyboard.press('Escape');
      await openKeys(page);
      await expect(page.locator('#sleepTimerGroupRow')).toBeVisible();
      await expect(page.locator('#sleepTimerGroup')).toBeChecked();
      await expect(page.locator('#sleepTimerSum')).toHaveText(en('sleepTimer.leftGroup', { n: 60 }));
    });
  });

  test.describe('an agent without the timer', () => {
    test.use({ scenario: mergeScenario(speakersScenario(), { routes: { '/api/box/sleep': { body: '<!doctype html><title>STR</title>', contentType: 'text/html' } } }) });

    test('5. says to update, offers nothing to press, and keeps More as it was', async ({ app }) => {
      const { page } = app;
      await openKeys(page);
      await expect(page.locator('#sleepTimerSum')).toHaveText(en('sleepTimer.unsupported'));
      await expect(page.locator('#sleepTimerStart')).toBeHidden();
      await expect(card(page).locator('[data-sleep-min="30"]')).toBeDisabled();
      await page.locator('#ui2MoreBtn').click();
      await expect(page.locator('#ui2MorePop')).toBeVisible();
      await expect(more(page)).toBeHidden();
    });
  });

  for (const theme of ['dark', 'light']) {
    test.describe(`${theme} theme`, () => {
      test.use({ theme, scenario: mergeScenario(speakersScenario(), { sleep: { livingRoom: { remainingSec: 23 * 60 - 5, minutes: 30 } } }) });

      test(`6. the card and More pass the WCAG scan (${theme})`, async ({ app }) => {
        const { page } = app;
        await openKeys(page);
        await expect(page.locator('#sleepTimerSum')).toHaveText(en('sleepTimer.left', { n: 23 }));
        await page.addStyleTag({ content: KILL_ANIM });
        let res = await new AxeBuilder({ page }).withTags(WCAG_TAGS).include('#sleepTimerSection').analyze();
        expect(res.violations.map((v) => `${v.id}: ${v.nodes.map((x) => x.target.join(' ')).join(', ')}`)).toEqual([]);
        if (SHOTS) {
          await page.mouse.move(0, 0);
          await card(page).scrollIntoViewIfNeeded();
          await card(page).screenshot({ path: `${SHOTS}/ui2-sleep-timer-${theme}.png`, animations: 'disabled', style: '#toast { display: none !important; }' });
        }
        await openMore(page);
        await expect(page.locator('#ui2MoreSleepLeft')).toHaveText(en('sleepTimer.left', { n: 23 }));
        res = await new AxeBuilder({ page }).withTags(WCAG_TAGS).include('#ui2MorePop').analyze();
        expect(res.violations.map((v) => `${v.id}: ${v.nodes.map((x) => x.target.join(' ')).join(', ')}`)).toEqual([]);
        if (SHOTS) {
          await page.evaluate(() => document.activeElement && document.activeElement.blur());
          await page.locator('#ui2MorePop').screenshot({ path: `${SHOTS}/ui2-sleep-timer-more-${theme}.png`, animations: 'disabled' });
        }
      });
    });
  }
});

test.describe('the classic layout', () => {
  test.use({ ui2: false });

  test('7. has the sleep timer in the alarm clock group, under the alarms', async ({ app }) => {
    const { page, api } = app;
    await page.locator('.tab-btn[data-view="settings"]').click();
    const group = page.locator('#settingsBody details.settings-group', { has: page.locator('#alarmsSection') });
    await group.locator('summary').click();
    await expect(group.locator('#sleepTimerSection')).toBeVisible();
    await group.locator('[data-sleep-min="60"]').click();
    await group.locator('#sleepTimerStart').click();
    await expect(page.locator('#sleepTimerSum')).toHaveText(en('sleepTimer.left', { n: 60 }));
    expect(api.sleepState(LR.host)).toMatchObject({ active: true, minutes: 60 });
  });
});
