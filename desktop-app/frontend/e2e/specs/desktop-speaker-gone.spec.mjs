// A speaker that is gone (#1587): unplugged while the app is open, its row turns
// from Standby to Offline with the refresh that says so; unplugged before the
// app started, it is listed as Offline after the first search and can be taken
// off the list. When Go says so is guarded there (discovery_offline_test.go,
// discovery_remembered_test.go).
//
//   E2E_PORT=4194 npx playwright test specs/desktop-speaker-gone.spec.mjs --project=desktop
//
// With GONE_SHOTS=<folder> the views are also saved there for review, in German
// and in three window sizes.

import { mkdirSync } from 'node:fs';
import { join } from 'node:path';
import { test, expect } from '../fixtures.mjs';
import { settle, runFor } from '../helpers/clock.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';
import { mergeScenario, speakersScenario } from '../../testkit/scenario.mjs';

const { livingRoom: LR, bedroom: BED, kitchen: KITCHEN } = ROSTER;
const row = (page, host) => page.locator('#ui2SpkLists .ui2-spk-row').filter({ has: page.locator(`.ui2-spk-pick[data-host="${host}"]`) });
const card = (page, host) => page.locator(`#view-speakers .spl-item[data-host="${host}"]`);
// As Go serves a remembered speaker: no "last seen" age, no version.
const REMEMBERED = { ...BED, version: '', build: '', offline: true, unreachable: true };

async function openList(page) {
  await page.locator('#ui2Tabs .ui2-nav-item[data-view="speakers"]').click();
  await page.locator('#ui2SpkAll').click();
  await expect(page.locator('#ui2MainInner > #view-speakers')).toBeVisible();
}

test.describe('unplugged while the app is open', () => {
  test.use({ ui2: true, fakeClock: true, scenario: { boxes: ['livingRoom', 'bedroom'] } });

  test('the row turns offline with the refresh that says so', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 10_000);
    await mock.set('RefreshKnownBoxes', { value: [LR, { ...BED, unreachable: true }] });
    await runFor(page, 61_000);
    await expect(row(page, BED.host)).not.toHaveClass(/is-offline/);
    await mock.set('RefreshKnownBoxes', { value: [LR, { ...REMEMBERED, offlineSinceSec: 120 }] });
    await runFor(page, 61_000);
    await expect(row(page, BED.host)).toHaveClass(/is-offline/);
    await expect(row(page, BED.host)).toContainText('Offline');
    await expect(row(page, BED.host)).not.toContainText('Standby');
  });
});

test.describe('unplugged before the app started', () => {
  test.use({ ui2: true, scenario: { boxes: ['livingRoom', REMEMBERED], bindings: { RemoveSpeakerFromList: { value: 'removed' } } } });

  test('it is listed offline, the other one stays selected, and it can be removed', async ({ app, mock }) => {
    const { page } = app;
    await expect(row(page, BED.host)).toContainText('Offline');
    await expect(page.locator('#ui2SpkLists .ui2-spk-pick[aria-current="true"]')).toHaveAttribute('data-host', LR.host);
    await openList(page);
    await expect(card(page, BED.host)).toContainText('Not reachable');
    await card(page, BED.host).locator('.spl-act[data-act="remove"]').click();
    await mock.expectCalled('RemoveSpeakerFromList', { times: 1 });
    await expect(card(page, BED.host)).toHaveCount(0);
  });
});

test.describe('a Bose original that is gone', () => {
  const gone = { ...KITCHEN, offline: true, unreachable: true };
  test.use({ ui2: true, fakeClock: true, scenario: { boxes: ['livingRoom', gone] } });

  test('it is asked for once a minute like every other one, not more often', async ({ app, mock }) => {
    const { page } = app;
    await settle(page, 10_000);
    await mock.resetCalls();
    await runFor(page, 180_000);
    expect(await mock.count('RefreshKnownBoxes')).toBe(3);
  });
});

const DIR = process.env.GONE_SHOTS;
if (DIR) {
  const full = speakersScenario();
  const shots = mergeScenario(full, { boxes: full.boxes.map((b) => (b === 'bedroom' ? REMEMBERED : b)) });
  const SIZES = { narrow: [1000, 640], medium: [1366, 768], wide: [1920, 1080] };
  for (const [size, [width, height]] of Object.entries(SIZES)) {
    const save = async (page, name) => {
      mkdirSync(DIR, { recursive: true });
      await page.screenshot({ path: join(DIR, `${name}-${size}.png`), animations: 'disabled' });
    };
    test.describe(`shots ${size}`, () => {
      test.describe('ui2', () => {
        test.use({ ui2: true, appLocale: 'de', viewport: { width, height }, scenario: shots });
        test('radio and list', async ({ app }) => {
          const { page } = app;
          await row(page, BED.host).scrollIntoViewIfNeeded();
          await save(page, 'radio');
          await openList(page);
          await card(page, BED.host).evaluate((el) => el.scrollIntoView({ block: 'center' }));
          await save(page, 'list');
        });
      });
      test.describe('classic', () => {
        test.use({ ui2: false, appLocale: 'de', viewport: { width, height }, scenario: shots });
        test('picker', async ({ app }) => {
          await expect(app.page.locator(`#boxSelect [data-host="${BED.host}"]`).first()).toBeVisible();
          await save(app.page, 'classic');
        });
      });
    });
  }
}
