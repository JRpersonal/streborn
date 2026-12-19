// phone-agent-update: the phone remote notices that the speaker's ST Reborn
// was updated while the page stayed open (#2478). A tester verified a v1.20.2
// fix only after reloading the browser by hand: the open page kept running
// the old page's script. Now the 5 s poll of /api/agent/version spots the new
// agent and puts a reload bar into the header; the page reloads by itself only
// on the way back to it, and never while a field has the keyboard.
//
//   E2E_SHOTS=<dir> also saves a screenshot of the bar.

import { test, expect } from '../fixtures.mjs';
import { PHONE } from '../../testkit/demo-data.mjs';

const NEWER = { ...PHONE.VERSION, version: 'v1.0.20', build: '2026-10-24' };

async function bootDone(page) {
  await expect(page.locator('#presets .preset').first()).toBeVisible();
}

function pageLoads(handler) {
  return handler.calls.filter((c) => new URL(c.url).pathname === '/').length;
}

function versionReads(handler) {
  return handler.calls.filter((c) => new URL(c.url).pathname === '/api/agent/version').length;
}

// The browser hides the page and shows it again, the way a phone does when
// the user switches to another app and back.
async function leaveAndReturn(page) {
  await page.evaluate(() => {
    const set = (v) => Object.defineProperty(document, 'visibilityState', { value: v, configurable: true });
    set('hidden'); document.dispatchEvent(new Event('visibilitychange'));
    set('visible'); document.dispatchEvent(new Event('visibilitychange'));
  });
}

test('an update while the page is in use puts up the bar, and a tap loads the new page', async ({ phone }) => {
  const { page, handler } = phone;
  await bootDone(page);
  const bar = page.locator('#agentUpdated');
  await expect(bar).toBeHidden();
  const loads = pageLoads(handler);

  handler.options.overrides = { '/api/agent/version': { body: NEWER } };
  await expect(bar).toBeVisible({ timeout: 12000 });
  const text = await page.evaluate(() => window.T.agentUpdated);
  await expect(page.locator('#agentUpdatedBtn')).toHaveText(text);
  // In use, it waits for the tap.
  expect(pageLoads(handler)).toBe(loads);
  if (process.env.E2E_SHOTS) await page.locator('header').screenshot({ path: `${process.env.E2E_SHOTS}/phone-agent-updated-bar.png` });

  await page.locator('#agentUpdatedBtn').click();
  await expect.poll(() => pageLoads(handler)).toBe(loads + 1);
  await bootDone(page);
  // The reloaded page talked to the new agent from the start: after its
  // load reads and a poll of the version, still no bar.
  const reads = versionReads(handler);
  await expect.poll(() => versionReads(handler), { timeout: 12000 }).toBeGreaterThan(reads);
  await expect(page.locator('#agentUpdated')).toBeHidden();
});

test('back on the page after an update, it reloads by itself', async ({ phone }) => {
  const { page, handler } = phone;
  await bootDone(page);
  const loads = pageLoads(handler);
  handler.options.overrides = { '/api/agent/version': { body: NEWER } };
  await leaveAndReturn(page);
  await expect.poll(() => pageLoads(handler), { timeout: 12000 }).toBe(loads + 1);
  await bootDone(page);
});

test('back on the page with the keyboard up, it leaves the reload to the bar', async ({ phone }) => {
  const { page, handler } = phone;
  await bootDone(page);
  const loads = pageLoads(handler);
  // Any text field will do: give the page one and put the cursor in it.
  await page.evaluate(() => {
    const f = document.createElement('input');
    f.type = 'search'; f.id = 'e2eField';
    document.querySelector('main').prepend(f);
    f.focus();
  });
  handler.options.overrides = { '/api/agent/version': { body: NEWER } };
  await leaveAndReturn(page);
  await expect(page.locator('#agentUpdated')).toBeVisible({ timeout: 12000 });
  expect(pageLoads(handler)).toBe(loads);
});
