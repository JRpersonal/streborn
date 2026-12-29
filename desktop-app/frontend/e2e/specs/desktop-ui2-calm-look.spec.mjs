// The calm look of UI 2.0 (discussion #1278): one notice per update, the keys
// above a speaker's tabs, and a budget that keeps weights and colours down.
import { test, expect } from '../fixtures.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';
import { speakersScenario } from '../../testkit/scenario.mjs';

const L = ROSTER.livingRoom;
const nav = (page, view) => page.locator(`#ui2Tabs .ui2-nav-item[data-view="${view}"]`).click();
async function openSpeaker(page) {
  await nav(page, 'speakers');
  await page.locator('#ui2SpkAll').click();
  await page.locator(`#view-speakers .spl-open[data-host="${L.host}"]`).click();
  await expect(page.locator('#ui2SpkPageName')).toHaveText(L.friendlyName);
}

test.describe('UI 2.0 calm look', () => {
  test.use({ ui2: true, scenario: speakersScenario(), viewport: { width: 1280, height: 860 } });

  test('1. an update is announced once, and the count comes back after Later', async ({ app }) => {
    const { page } = app;
    await openSpeaker(page);
    await expect(page.locator('#speakerUpdateCard')).toBeVisible();
    await expect(page.locator('#ui2SpkUpdAll')).toBeHidden();
    await expect(page.locator('#ui2SpeakersBadge')).toBeHidden();
    await page.locator('#sucLater').click();
    await expect(page.locator('#ui2SpkUpdAll')).toBeVisible();
    await expect(page.locator('#ui2SpeakersBadge')).toBeHidden();
    await nav(page, 'box');
    await expect(page.locator('#ui2SpeakersBadge')).toBeVisible();
  });

  test('2. the keys stand above the tabs and a press plays the key', async ({ app, mock }) => {
    const { page } = app;
    await openSpeaker(page);
    const keys = page.locator('#ui2SpkKeys .sps-key');
    await expect(keys).toHaveCount(6);
    await expect(page.locator('#ui2SpkKeys .is-on')).toHaveCount(1);
    const y = async (sel) => (await page.locator(sel).boundingBox()).y;
    expect(await y('#ui2SpkKeys')).toBeLessThan(await y('#ui2SpkTabs'));
    await keys.nth(3).click();
    await expect(page.locator('#ui2SpkKeys .is-on')).toHaveAttribute('data-slot', '4');
    expect((await mock.calls('PlaySlot')).map((c) => c.args[2])).toEqual([4]);
  });

  for (const view of ['box', 'library', 'recent', 'spotify', 'speakers']) {
    test(`3. ${view}: at most 35 % of the texts are bold, in at most eight colours`, async ({ app }) => {
      const { page } = app;
      await nav(page, view);
      await expect(page.locator('#ui2Player, .ui2-player').first()).toBeVisible();
      const m = await page.evaluate(() => {
        const own = (e) => [...e.childNodes].some((n) => n.nodeType === 3 && n.textContent.trim());
        const texts = [...document.querySelectorAll('body *')].filter((e) => {
          const r = e.getBoundingClientRect();
          // The donate buttons keep their providers' colours on purpose.
          return own(e) && e.checkVisibility() && r.width > 1 && r.height > 1 && r.top < innerHeight && !e.closest('[data-donate]');
        });
        return {
          bold: texts.filter((e) => +getComputedStyle(e).fontWeight >= 600).length / texts.length,
          colours: [...new Set(texts.map((e) => getComputedStyle(e).color))],
        };
      });
      expect(m.bold).toBeLessThanOrEqual(0.35);
      expect(m.colours.length, m.colours.join(' ')).toBeLessThanOrEqual(8);
    });
  }
});
