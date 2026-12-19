// The donate buttons in UI 2.0 (Jens, 2026-12-19: "in UI 2.0 the donate
// buttons got lost again; make them very prominent, even if they disturb the
// design; UI 1.0 had it perfect"). Support STR is the classic donate rail
// again: a framed card at the foot of the sidebar, outside the scroll box
// around the speakers, with the three branded buttons.
//
// The regression this guards: the card sat inside #ui2SideBody, so a short
// window or a large text size moved it below the fold, and its three small
// buttons in a muted strip went unseen. Here every button must be WHOLE on
// screen and on top (nothing drawn over it) without scrolling or opening
// anything, on every main view, in both themes, at every text size, in the
// default and the smallest window. The classic layout keeps its rail.
//
//   E2E_PORT=4197 npx playwright test specs/desktop-ui2-donate-prominent.spec.mjs --project=desktop
//   E2E_SHOTS=<dir> also saves the default window in both themes.

import { test, expect } from '../fixtures.mjs';
import { settle } from '../helpers/clock.mjs';
import { KILL_ANIM } from '../helpers/a11y.mjs';
import { en } from '../helpers/i18n.mjs';
import { SPEAKERS3 } from '../../testkit/demo-data.mjs';

const SHOTS = process.env.E2E_SHOTS || '';
const URLS = {
  gh: 'https://github.com/sponsors/JRpersonal',
  paypal: 'https://paypal.me/JR31337',
  kofi: 'https://ko-fi.com/streborn',
};
// The views of the tab row; Speakers opens on the settings of the speaker you
// control.
const VIEWS = ['box', 'library', 'recent', 'spotify', 'speakers', 'wishes', 'help'];
const NET = { boxes: SPEAKERS3.boxes, playing: SPEAKERS3.playing, zones: SPEAKERS3.zones };

async function prepare(page) {
  await settle(page, 9_000);
  await page.addStyleTag({ content: KILL_ANIM });
}

// onTop: the middle of every sidebar donate button hits that button, so no
// banner, popover or player is drawn over it.
async function onTop(page) {
  return page.locator('#ui2Support [data-donate]').evaluateAll((els) => els.map((el) => {
    const r = el.getBoundingClientRect();
    const hit = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
    return !!hit && el.contains(hit);
  }));
}

async function expectProminent(page, what) {
  const card = page.locator('#ui2Sidebar #ui2Support');
  await expect(card, what).toBeVisible();
  await expect(card.locator('.ui2-support-head'), what).toContainText(en('footer.donateSlogan'));
  // Not in the box that scrolls, and nothing scrolled to see it.
  expect(await page.locator('#ui2SideBody #ui2Support').count(), what).toBe(0);
  const btns = card.locator('[data-donate]');
  await expect(btns, what).toHaveCount(3);
  for (const b of await btns.all()) await expect(b, what).toBeInViewport({ ratio: 1 });
  expect(await onTop(page), what).toEqual([true, true, true]);
  // Big enough to be seen: at least a 36px target, the framed card.
  const sizes = await btns.evaluateAll((els) => els.map((el) => el.offsetHeight));
  for (const h of sizes) expect(h, what).toBeGreaterThanOrEqual(36);
  // (The computed width is divided by the text-size zoom, so only "framed".)
  const frame = await card.evaluate((el) => { const c = getComputedStyle(el); return [c.borderTopStyle, parseFloat(c.borderTopWidth)]; });
  expect(frame[0], what).toBe('solid');
  expect(frame[1], what).toBeGreaterThan(1);
}

for (const theme of ['dark', 'light']) {
  for (const scale of ['1', '2', '3']) {
    for (const viewport of [{ width: 1240, height: 740 }, { width: 1000, height: 536 }]) {
      test.describe(`UI 2.0 donate buttons, ${theme}, text size ${scale}, ${viewport.width} x ${viewport.height}`, () => {
        test.use({ ui2: true, theme, scale, fakeClock: true, viewport, scenario: NET });

        test('stay whole on screen on every view', async ({ app }) => {
          const { page } = app;
          await prepare(page);
          for (const view of VIEWS) {
            await page.locator(`#ui2Tabs .ui2-nav-item[data-view="${view}"]`).click();
            await expect(page.locator(`#ui2MainInner > #view-${view === 'speakers' ? 'settings' : view}`)).toBeVisible();
            await expectProminent(page, `${view}`);
          }
          if (SHOTS && scale === '1' && viewport.width === 1240) {
            await page.locator('#ui2Tabs .ui2-nav-item[data-view="box"]').click();
            await page.screenshot({ path: `${SHOTS}/ui2-donate-${theme}.png` });
          }
        });
      });
    }
  }
}

test.describe('UI 2.0 donate buttons, the default window', () => {
  test.use({ ui2: true, fakeClock: true, scenario: NET });

  test('stand one under the other as in the classic rail and open their pages', async ({ app, mock }) => {
    const { page } = app;
    await prepare(page);
    const boxes = await page.locator('#ui2Support [data-donate]').evaluateAll((els) => els.map((el) => {
      const r = el.getBoundingClientRect();
      return { x: Math.round(r.left), y: Math.round(r.top), w: Math.round(r.width) };
    }));
    // One column: the same left edge, each below the last, the card's width.
    expect(new Set(boxes.map((b) => b.x)).size).toBe(1);
    expect(boxes[1].y).toBeGreaterThan(boxes[0].y);
    expect(boxes[2].y).toBeGreaterThan(boxes[1].y);
    for (const b of boxes) expect(b.w).toBeGreaterThanOrEqual(180);
    for (const [key, url] of Object.entries(URLS)) {
      await page.locator(`#ui2Support [data-donate="${key}"]`).click();
      const opened = (await mock.calls('runtime.BrowserOpenURL')).map((c) => c.args[0]);
      expect(opened).toContain(url);
    }
    // No dialog opened by itself: the buttons are there, nobody is asked.
    await expect(page.locator('#donateModal')).toBeHidden();
  });
});

test.describe('classic layout donate rail', () => {
  test.use({ ui2: false, fakeClock: true });

  test('keeps its three buttons on screen beside the column', async ({ app }) => {
    const { page } = app;
    await prepare(page);
    const rail = page.locator('#donateSide');
    await expect(rail).toBeVisible();
    await expect(rail.locator('[data-donate]')).toHaveCount(3);
    for (const b of await rail.locator('[data-donate]').all()) await expect(b).toBeInViewport({ ratio: 1 });
  });
});
