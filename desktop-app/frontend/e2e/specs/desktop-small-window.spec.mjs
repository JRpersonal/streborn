// UI 2.0 on a small laptop screen with a large text size (mail, 2026-12-27):
// whole speakers and keys are on screen, the setup wizard's buttons are always
// in sight, the stick stays out of the way, and a hovered speaker keeps its
// name readable in the high-contrast theme.
import { test, expect } from '../fixtures.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';
import { settled } from '../helpers/press.mjs';

const KITCHEN = ROSTER.kitchen;
const nav = (page, view) => page.locator(`#ui2Tabs .ui2-nav-item[data-view="${view}"]`);

// whole counts the elements that are fully inside every scroll box around them.
const whole = (page, selector) => page.evaluate((sel) => [...document.querySelectorAll(sel)].filter((el) => {
  const r = el.getBoundingClientRect();
  if (r.height < 1) return false;
  let top = 0;
  let bottom = window.innerHeight;
  for (let a = el.parentElement; a; a = a.parentElement) {
    if (!/auto|scroll|hidden|clip/.test(getComputedStyle(a).overflowY)) continue;
    const q = a.getBoundingClientRect();
    top = Math.max(top, q.top);
    bottom = Math.min(bottom, q.bottom);
  }
  return r.top >= top - 1 && r.bottom <= bottom + 1;
}).length, selector);

test.describe('UI 2.0, 1000 by 536, Extra large text', () => {
  test.use({
    ui2: true, theme: 'contrast', scale: '3', viewport: { width: 1000, height: 536 },
    scenario: { boxes: ['livingRoom', 'bedroom', 'kitchen'], installFlow: true },
  });

  test('the speakers and at least one row of keys are whole on screen, and support stays in sight', async ({ app }) => {
    const { page } = app;
    await expect(page.locator('#view-box .preset').first()).toBeVisible();
    await expect.poll(() => whole(page, '#ui2Sidebar .ui2-spk-row')).toBeGreaterThanOrEqual(2);
    await expect.poll(() => whole(page, '#view-box .preset')).toBeGreaterThanOrEqual(3);
    for (const b of await page.locator('#ui2Support [data-donate]').all()) await expect(b).toBeInViewport({ ratio: 0.95 });
  });

  test('the setup buttons are in sight on every step, and no stick is offered', async ({ app }) => {
    const { page } = app;
    const foot = (act) => page.locator(`#w2Foot .w2-act[data-act="${act}"]`);
    await nav(page, 'speakers').click();
    await page.locator('#ui2SpkSubnav .spa-sub[data-route="add"]').click();
    await expect(foot('next')).toBeInViewport({ ratio: 0.95 });
    await page.locator(`#w2FindList input.w2-radio[value="${KITCHEN.host}"]`).check();
    await settled(page);
    await foot('next').click();
    await expect(foot('install')).not.toHaveAttribute('aria-disabled', 'true');
    await expect(foot('install')).toBeInViewport({ ratio: 0.95 });
    await expect(foot('stick')).toHaveCount(0);
    await settled(page);
    await foot('install').click();
    await expect(foot('back')).toBeInViewport({ ratio: 0.95 });
    await expect(page.locator('#w2PanelInstall #setupStickDetails')).toBeHidden();
  });
});

test.describe('classic layout, high contrast', () => {
  test.use({ ui2: false, theme: 'contrast', scenario: { boxes: ['livingRoom', 'bedroom'] } });

  test('a hovered speaker keeps its name readable', async ({ app }) => {
    const { page } = app;
    const btn = page.locator('.box-btn:not(.active, .stock)').first();
    await btn.hover();
    await expect.poll(() => btn.evaluate((el) => getComputedStyle(el).backgroundColor)).toBe('rgb(51, 51, 51)');
  });
});
