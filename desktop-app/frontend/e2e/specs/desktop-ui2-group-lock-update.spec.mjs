// UI 2.0 sidebar: the lock of a group whose main speaker runs STR software from
// before the lock could be pressed (shell2/grouplock.js). It used to be a plain
// mark that looked like a broken button. A press now says that the speaker
// needs an update first and leads to it; nothing is sent and no update starts.
//
//   E2E_PORT=4491 npx playwright test specs/desktop-ui2-group-lock-update.spec.mjs --project=desktop
//   E2E_SHOTS=<dir> adds pictures of the whole window.

import { test, expect } from '../fixtures.mjs';
import { settle, runFor } from '../helpers/clock.mjs';
import { noHorizontalOverflow } from '../helpers/layout.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';
import { bundle, en } from '../helpers/i18n.mjs';

const SHOTS = process.env.E2E_SHOTS;
const LR = ROSTER.livingRoom;
const BR = ROSTER.bedroom;
const DR = ROSTER.dining;
const NOW = { version: 'v1.28.1', build: '2026-12-30' };
const OLD = { version: 'v1.27.0', build: '2026-12-20' };

// The Living room leads; you control the Bedroom, a member of its group.
const scenarioOf = (permanent, patch = OLD, more = {}) => {
  const z = {
    master: LR.deviceID, senderIP: LR.host, permanent,
    members: [LR, BR, DR].map((b) => ({ deviceID: b.deviceID, ip: b.host })),
  };
  return {
    appInfo: NOW,
    boxes: ['livingRoom', 'kitchen', 'bedroom', 'dining', 'hall', 'office'],
    boxPatches: { livingRoom: patch, bedroom: NOW, dining: NOW, hall: NOW, office: NOW },
    current: 'bedroom',
    playing: { livingRoom: 'PLAY_STATE', bedroom: 'PLAY_STATE', dining: 'PLAY_STATE' },
    zones: { livingRoom: z, bedroom: z, dining: z },
    ...more,
  };
};

const pinned = (page) => page.locator('#ui2SpkLists .ui2-spk-pinned');
const lock = (page) => pinned(page).locator('.ui2-spk-lock');
const note = (page) => pinned(page).locator('.ui2-spk-locknote');
const go = (page) => note(page).locator('.ui2-spk-lockupd');
async function untouched(mock) {
  for (const b of ['SetGroupPermanent', 'RunSpeakerUpdate', 'FormZone', 'DissolveZone', 'ForgetPermanentGroup', 'WakeBox', 'Pause', 'Stop', 'PlayURL']) expect(await mock.count(b), b).toBe(0);
}

for (const fixed of [true, false]) {
  test.describe(fixed ? 'a fixed group' : 'a group for now', () => {
    test.use({ ui2: true, fakeClock: true, scenario: scenarioOf(fixed) });
    test('1. a press explains, its button opens the update and starts none', async ({ app, mock }) => {
      const { page } = app;
      await settle(page, 10_000);
      await expect(lock(page)).toHaveText(en(fixed ? 'ui2.speakers.groups.pillFixed' : 'ui2.side.lock.group'));
      const words = en(fixed ? 'ui2.side.lock.oldFixed' : 'ui2.side.lock.oldGroup', { name: LR.friendlyName });
      await expect(lock(page)).toHaveAccessibleName(words);
      await expect(lock(page)).toHaveAttribute('title', words);
      await expect(lock(page)).toHaveAttribute('aria-expanded', 'false');
      // A double click is one press.
      await lock(page).dblclick();
      await expect(note(page)).toContainText(en('ui2.side.lock.failOld', { name: LR.friendlyName }));
      await expect(lock(page)).toHaveAttribute('aria-expanded', 'true');
      await runFor(page, 700);
      // A second press takes it away.
      await lock(page).click();
      await expect(note(page)).toHaveCount(0);
      await runFor(page, 700);

      // The page was last left on another tab.
      await page.locator('#ui2Tabs .ui2-nav-item[data-view="speakers"]').click();
      await page.locator('#ui2SpkTabs .sps-tab[data-tab="network"]').click();
      await lock(page).focus();
      await page.keyboard.press('Enter');
      await runFor(page, 700);
      await go(page).focus();
      await page.keyboard.press('Enter');
      await runFor(page, 3_000);
      await expect(page.locator('#ui2SpkPageName')).toHaveText(LR.friendlyName);
      const card = page.locator('#view-settings .update-banner');
      await expect(card).toBeInViewport({ ratio: 1 });
      await expect(card).toBeFocused();
      await expect(card.locator('#stickInfoUpdateBtn')).toBeEnabled();
      // The speaker you control is still the other one.
      await expect(page.locator('#ui2SpkLists .ui2-spk-pick[aria-current="true"]')).toHaveAttribute('data-host', BR.host);
      await untouched(mock);
      // The note leaves by itself.
      await page.mouse.move(0, 0);
      await runFor(page, 13_000);
      await expect(note(page)).toHaveCount(0);
    });
  });
}

// The lock could first be pressed in v1.28.1: the release before it is too old.
for (const fixed of [true, false]) {
  test.describe(`v1.28.0, ${fixed ? 'a fixed group' : 'a group for now'}`, () => {
    test.use({ ui2: true, fakeClock: true, scenario: scenarioOf(fixed, { version: 'v1.28.0', build: '2026-12-28' }) });
    test('1b. gets the same note', async ({ app, mock }) => {
      const { page } = app;
      await settle(page, 10_000);
      await expect(lock(page)).toHaveAccessibleName(en(fixed ? 'ui2.side.lock.oldFixed' : 'ui2.side.lock.oldGroup', { name: LR.friendlyName }));
      await lock(page).click();
      await expect(note(page)).toContainText(en('ui2.side.lock.failOld', { name: LR.friendlyName }));
      await expect(go(page)).toBeVisible();
      await untouched(mock);
    });
  });
}

for (const [name, patch] of [
  ['current', NOW],
  ['of an unknown version', { version: '', build: '' }],
  ['not reachable', { ...OLD, offline: true }],
]) {
  test.describe(`a main speaker ${name}`, () => {
    test.use({ ui2: true, fakeClock: true, scenario: scenarioOf(true, patch) });
    test('2. is never called too old', async ({ app }) => {
      const { page } = app;
      await settle(page, 10_000);
      await expect(pinned(page)).toBeVisible();
      await expect(lock(page)).toHaveCount(0);
      await expect(note(page)).toHaveCount(0);
    });
  });
}

// The whole window, as people see it.
for (const appLocale of ['en', 'de', 'ar']) {
  for (const theme of ['dark', 'light']) {
    for (const [width, height] of [[1000, 536], [1240, 740]]) {
      test.describe(`look ${appLocale} ${theme} ${width}`, () => {
        test.use({ ui2: true, fakeClock: true, theme, appLocale, viewport: { width, height }, scenario: scenarioOf(true) });
        test('3. the note and its button fit, and so does the update', async ({ app }) => {
          const { page } = app;
          const shot = (n) => (SHOTS ? page.screenshot({ path: `${SHOTS}/${appLocale}-${theme}-${width}-${n}.png` }) : null);
          await settle(page, 10_000);
          await shot('1-lock');
          await lock(page).click();
          await expect(go(page)).toHaveText(bundle(appLocale)['ui2.side.lock.toUpdate']);
          await expect(go(page)).toBeInViewport({ ratio: 1 });
          await noHorizontalOverflow(page);
          expect(await pinned(page).evaluate((el) => {
            const p = el.getBoundingClientRect();
            return [...el.querySelectorAll('.ui2-spk-lock, .ui2-spk-locknote p, .ui2-spk-lockupd')]
              .every((x) => { const r = x.getBoundingClientRect(); return r.left >= p.left - 1 && r.right <= p.right + 1 && (x.matches('button') || x.scrollWidth <= x.clientWidth + 1); });
          })).toBe(true);
          await shot('2-note');
          await runFor(page, 700);
          await go(page).click();
          await runFor(page, 3_000);
          await expect(page.locator('#view-settings #stickInfoUpdateBtn')).toBeInViewport({ ratio: 1 });
          await shot('3-update');
        });
      });
    }
  }
}
