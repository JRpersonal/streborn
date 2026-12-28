// desktop-update-all-text-size: every word on an "Update all speakers" button
// has the same text size (discussion #1587, app v1.22.0). In the UI 2.0
// Speakers head the button said "An update is running." large and bold and
// "3 need an update" beside it in a smaller size, which read like a mistake;
// the button in its first state ("Update all speakers" + the count) had the
// same split. The count may stay lighter, never smaller.
//
// The classic layout has no two-part button; its update buttons (the update
// card's and Speaker Settings' "Update all") are checked the same way so a
// smaller part cannot creep in there either.
//
//   E2E_PORT=4197 npx playwright test specs/desktop-update-all-text-size.spec.mjs --project=desktop

import { test, expect } from '../fixtures.mjs';
import { en } from '../helpers/i18n.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';

const OLD_HOST = ROSTER.oldAgent.host;

const OLD = { version: 'v1.0.10', build: '2026-09-30' };
const NO_STICK = { '/api/stick/status': { status: 200, body: { mounted: false } } };
const ROUTED = { mode: 'agent-restart', chassis: 'bco', agentVersion: 'v1.0.10', reason: 'updating over SSH and restarting only the agent' };
const nav = (page, view) => page.locator(`#ui2Tabs .ui2-nav-item[data-view="${view}"]`);

function twoBehind(ui2, theme) {
  return {
    ui2,
    ...(theme ? { theme } : {}),
    scenario: {
      boxes: ['livingRoom', 'bedroom', 'office', 'oldAgent'],
      boxPatches: { bedroom: OLD },
      routes: NO_STICK,
      bindings: { RunFleetUpdate: { never: true }, BoxRestartPlan: { value: ROUTED } },
    },
  };
}

// textSizes is the font size of the button and of every element in it that
// holds words of its own, with those words.
function textSizes(btn) {
  return btn.evaluate((el) => {
    const out = [{ text: '(button)', size: getComputedStyle(el).fontSize }];
    for (const n of el.querySelectorAll('*')) {
      const own = [...n.childNodes].filter((c) => c.nodeType === 3).map((c) => c.textContent).join('').trim();
      if (own) out.push({ text: own, size: getComputedStyle(n).fontSize });
    }
    return out;
  });
}

async function expectOneSize(btn) {
  const sizes = await textSizes(btn);
  const want = sizes[0].size;
  for (const s of sizes) expect(s.size, `"${s.text}"`).toBe(want);
  return sizes;
}

for (const theme of ['dark', 'light', 'contrast']) {
  test.describe(`UI 2.0 Speakers head, ${theme}`, () => {
    test.use(twoBehind(true, theme));

    test('Update all speakers and its count share one size, before and while an update runs', async ({ app, mock }) => {
      const { page } = app;
      await nav(page, 'speakers').click();
      // The notice says it first, the button follows after Later.
      await page.locator('#sucLater').click();
      const btn = page.locator('#ui2SpkArea #ui2SpkUpdAllBtn');
      const act = btn.locator('.ui2-upd-all-act');
      const due = btn.locator('.ui2-upd-all-due');
      await expect(act).toHaveText(en('updateAll.title'));
      await expect(due).toHaveText(en('ui2.updateAll.due.many', { n: 2 }));
      const before = await expectOneSize(btn);
      expect(before.map((s) => s.text)).toEqual(['(button)', en('updateAll.title'), en('ui2.updateAll.due.many', { n: 2 })]);
      const sizeOf = (loc) => loc.evaluate((el) => getComputedStyle(el).fontSize);
      expect(await sizeOf(due)).toBe(await sizeOf(act));

      // An update starts: the button says so, still in one size.
      await btn.click();
      await page.locator('#warnConfirm').click();
      await mock.expectCalled('RunFleetUpdate', { times: 1, pred: () => true });
      await mock.emit('box:update:progress', { host: OLD_HOST, pct: 40, bytesPerSec: 250000 });
      await expect(act).toHaveText(en('ui2.speakers.list.updateRunning'));
      await expect(btn).toHaveAttribute('aria-disabled', 'true');
      await expect(due).toHaveText(en('ui2.updateAll.due.many', { n: 2 }));
      await expectOneSize(btn);
      expect(await sizeOf(due)).toBe(await sizeOf(act));
      expect(await sizeOf(act)).toBe(before[0].size);
    });
  });
}

test.describe('classic layout', () => {
  test.use(twoBehind(false));

  test('the update card and Speaker Settings buttons are in one size', async ({ app }) => {
    const { page } = app;
    const suc = page.locator('#speakerUpdateCard #sucUpdate');
    await expect(suc).toBeVisible();
    await expectOneSize(suc);
    await page.locator('.tab-btn[data-view="settings"]').click();
    const all = page.locator('#settingsUpdateAllBtn');
    await expect(all).toBeVisible();
    await expectOneSize(all);
  });
});
