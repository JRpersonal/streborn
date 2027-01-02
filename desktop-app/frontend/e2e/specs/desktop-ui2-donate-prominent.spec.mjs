// The donate buttons in UI 2.0 (Jens, 2026-12-19: "in UI 2.0 the donate
// buttons got lost again"). Support STR is a card of its own at the foot of
// the sidebar, outside the scroll box around the speakers, with the three
// buttons. Later the same day its warm ground, thick frame and glow were found
// far too loud: it stays where it is and always visible, in a calm look
// (shell2.css .ui2-support). On 2026-12-20 (#1077) the card went white in
// every theme: the buttons were easier to use inside a white box. The look is
// the vitest's business (shell2/help/help.test.js); this spec guards what
// matters to a user, including that the card reads in both themes.
//
// The regression this guards: the card sat inside #ui2SideBody, so a short
// window or a large text size moved it below the fold. Here every button must
// be WHOLE on screen and on top (nothing drawn over it) without scrolling or
// opening anything, with its whole label, on every main view, in both themes,
// at every text size, in the default and the smallest window. The classic
// layout keeps its rail.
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

// clipped: a button whose icon or words come closer than 4px to its outer
// edge, where the pill's round end and frame cut into them (the heart over
// the "S" of "Sponsor" in the short card's three equal columns). Measured in
// screen pixels on purpose: clientWidth leaves out the text-size zoom.
async function clipped(page) {
  return page.locator('#ui2Support [data-donate]').evaluateAll((els) => els.filter((el) => {
    const r = el.getBoundingClientRect();
    return [...el.children].some((c) => {
      const b = c.getBoundingClientRect();
      return b.width > 0 && Math.min(b.left - r.left, r.right - b.right) < 4;
    });
  }).map((el) => el.dataset.donate));
}

// contrast: the words, the PayPal wordmark's "Pay" and the icons of each
// button against the button's own ground (the providers' colours since
// 2026-12-20; "Pal" is PayPal's light blue on its gold, a logotype, which
// WCAG 1.4.3 exempts), read back through a canvas so
// color-mix() resolves to plain sRGB.
async function contrast(page) {
  return page.locator('#ui2Support [data-donate]').evaluateAll((els) => {
    const cx = Object.assign(document.createElement('canvas'), { width: 1, height: 1 }).getContext('2d', { willReadFrequently: true });
    const rgb = (c) => { cx.clearRect(0, 0, 1, 1); cx.fillStyle = '#000'; cx.fillStyle = c; cx.fillRect(0, 0, 1, 1); return [...cx.getImageData(0, 0, 1, 1).data].slice(0, 3); };
    const lum = (c) => { const f = (v) => { const x = v / 255; return x <= 0.03928 ? x / 12.92 : ((x + 0.055) / 1.055) ** 2.4; }; return 0.2126 * f(c[0]) + 0.7152 * f(c[1]) + 0.0722 * f(c[2]); };
    const ratio = (a, b) => { const x = lum(a); const y = lum(b); return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05); };
    return els.map((el) => {
      const bg = rgb(getComputedStyle(el).backgroundColor);
      const parts = [...el.querySelectorAll('.donate-btn-label, .pay, .donate-btn-icon')].filter((n) => n.getClientRects().length > 0);
      return Math.min(...parts.map((n) => ratio(rgb(getComputedStyle(n).color), bg)));
    });
  });
}

// cardLook: the card's ground, the contrast of its words against it, and of
// each button's frame against it (WCAG 1.4.11 asks 3:1 for a control's edge).
async function cardLook(page) {
  return page.locator('#ui2Support').evaluate((card) => {
    const cx = Object.assign(document.createElement('canvas'), { width: 1, height: 1 }).getContext('2d', { willReadFrequently: true });
    const rgb = (c) => { cx.clearRect(0, 0, 1, 1); cx.fillStyle = '#000'; cx.fillStyle = c; cx.fillRect(0, 0, 1, 1); return [...cx.getImageData(0, 0, 1, 1).data].slice(0, 3); };
    const lum = (c) => { const f = (v) => { const x = v / 255; return x <= 0.03928 ? x / 12.92 : ((x + 0.055) / 1.055) ** 2.4; }; return 0.2126 * f(c[0]) + 0.7152 * f(c[1]) + 0.0722 * f(c[2]); };
    const ratio = (a, b) => { const x = lum(a); const y = lum(b); return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05); };
    const bg = rgb(getComputedStyle(card).backgroundColor);
    const text = card.querySelector('.ui2-support-text');
    return {
      bg: bg.join(','),
      words: ratio(rgb(getComputedStyle(text).color), bg),
      edges: [...card.querySelectorAll('[data-donate]')].map((el) => ratio(rgb(getComputedStyle(el).borderTopColor), bg)),
    };
  });
}

async function expectReachable(page, what, theme) {
  const card = page.locator('#ui2Sidebar #ui2Support');
  await expect(card, what).toBeVisible();
  await expect(card.locator('.ui2-support-head'), what).toContainText(en('footer.donateSlogan'));
  // Not in the box that scrolls, and nothing scrolled to see it.
  expect(await page.locator('#ui2SideBody #ui2Support').count(), what).toBe(0);
  const btns = card.locator('[data-donate]');
  await expect(btns, what).toHaveCount(3);
  for (const b of await btns.all()) await expect(b, what).toBeInViewport({ ratio: 1 });
  expect(await onTop(page), what).toEqual([true, true, true]);
  expect(await clipped(page), what).toEqual([]);
  // In their providers' own colours and still readable: WCAG AA on each button.
  for (const r of await contrast(page)) expect(r, what).toBeGreaterThanOrEqual(4.5);
  // White in the light theme, the theme's own surface in the dark one (white
  // and then a light grey glared there), its words readable, every pill's
  // edge visible.
  const look = await cardLook(page);
  expect(look.bg, what).toBe(theme === 'dark' ? '29,31,36' : '255,255,255');
  expect(look.words, what).toBeGreaterThanOrEqual(4.5);
  for (const e of look.edges) expect(e, what).toBeGreaterThanOrEqual(3);
  // Still a comfortable target: at least 36px high.
  const sizes = await btns.evaluateAll((els) => els.map((el) => el.offsetHeight));
  for (const h of sizes) expect(h, what).toBeGreaterThanOrEqual(36);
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
            await expectReachable(page, `${view}`, theme);
          }
          if (SHOTS && scale === '1' && viewport.width === 1240) {
            await page.locator('#ui2Tabs .ui2-nav-item[data-view="box"]').click();
            await page.screenshot({ path: `${SHOTS}/ui2-donate-${theme}.png` });
            await page.locator('#ui2Sidebar').screenshot({ path: `${SHOTS}/ui2-donate-card-${theme}.png` });
          }
        });
      });
    }
  }
}

test.describe('UI 2.0 donate buttons, the default window', () => {
  // Three speakers: with more of them the list needs the room (below).
  test.use({ ui2: true, fakeClock: true, scenario: { boxes: SPEAKERS3.boxes.slice(0, 3), playing: SPEAKERS3.playing } });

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

// Jens, 2026-12-27, on his notebook: the list of speakers scrolled while the
// three buttons still stood one under the other.
test.describe('UI 2.0 donate buttons, more speakers than fit', () => {
  test.use({ ui2: true, viewport: { width: 1240, height: 740 }, scenario: NET });

  test('move side by side before the list scrolls, and back in a taller window', async ({ app }) => {
    const { page } = app;
    await page.addStyleTag({ content: KILL_ANIM });
    const rows = () => page.locator('#ui2Support [data-donate]').evaluateAll((els) => new Set(els.map((el) => Math.round(el.getBoundingClientRect().top))).size);
    await expect.poll(rows).toBe(1);
    await expectReachable(page, 'side by side', 'dark');
    const small = await page.locator('#ui2Support').evaluate((el) => el.offsetHeight);
    await page.setViewportSize({ width: 1240, height: 1300 });
    await expect.poll(rows).toBe(3);
    expect(await page.locator('.ui2-spk-scroll').evaluate((el) => el.scrollHeight - el.clientHeight)).toBeLessThanOrEqual(1);
    expect(await page.locator('#ui2Support').evaluate((el) => el.offsetHeight)).toBeGreaterThan(small + 60);
    await page.setViewportSize({ width: 1240, height: 740 });
    await expect.poll(rows).toBe(1);
  });
});

// The mini QR code inside the PayPal button (src/donateqr.js): whole on the
// button, big enough for a phone's camera to zoom in on, and never the reason a
// button grows. Buttons side by side leave it out.
async function expectOnButton(page, root) {
  const code = page.locator(`${root} [data-donate="paypal"] .donate-qr`);
  await expect(code).toBeVisible();
  await expect(code).toBeInViewport({ ratio: 1 });
  const m = await page.locator(root).evaluate((el) => {
    const box = (sel) => el.querySelector(sel).getBoundingClientRect();
    const [qr, btn, word] = [box('.donate-qr'), box('[data-donate="paypal"]'), box('.donate-paypal-wordmark')];
    const code = el.querySelector('.donate-qr');
    code.style.display = 'none';
    const without = box('[data-donate="paypal"]').height;
    code.style.display = '';
    return {
      size: Math.min(qr.width, qr.height),
      inset: Math.min(qr.left - btn.left, btn.right - qr.right, qr.top - btn.top, btn.bottom - qr.bottom),
      gap: qr.left - word.right,
      grown: btn.height - without,
    };
  });
  expect(m.size).toBeGreaterThanOrEqual(29.5);
  expect(m.inset).toBeGreaterThanOrEqual(1.5);
  expect(m.gap).toBeGreaterThanOrEqual(3);
  expect(m.grown).toBeLessThan(0.5);
}

test.describe('PayPal QR code, UI 2.0', () => {
  test.use({ ui2: true, viewport: { width: 1240, height: 900 }, scenario: { boxes: SPEAKERS3.boxes.slice(0, 2), playing: SPEAKERS3.playing } });

  test('sits on the button in the sidebar and on Help and info', async ({ app }) => {
    const { page } = app;
    await page.addStyleTag({ content: KILL_ANIM });
    await expectOnButton(page, '#ui2Support');
    await expectReachable(page, 'with the code', 'dark');
    if (SHOTS) await page.locator('#ui2Sidebar').screenshot({ path: `${SHOTS}/qr-sidebar.png` });
    await page.setViewportSize({ width: 1000, height: 536 });
    await expect(page.locator('#ui2Support .donate-qr')).toBeHidden();
    await page.locator('#ui2Tabs .ui2-nav-item[data-view="help"]').click();
    await page.locator('#view-help .donate-qr').scrollIntoViewIfNeeded();
    await expectOnButton(page, '#view-help .hlp-donate');
    if (SHOTS) await page.screenshot({ path: `${SHOTS}/qr-help.png` });
    // A Windows contrast theme: the code still has its yellow ground.
    await page.emulateMedia({ forcedColors: 'active', colorScheme: 'dark' });
    await expect(page.locator('#view-help [data-donate="paypal"]')).toHaveCSS('background-color', 'rgb(255, 196, 57)');
  });
});

test.describe('PayPal QR code, more speakers than fit', () => {
  test.use({ ui2: true, viewport: { width: 1240, height: 740 }, scenario: NET });

  test('leaves the buttons side by side without it', async ({ app }) => {
    const { page } = app;
    await expect(page.locator('#ui2Support.is-compact')).toBeVisible();
    await expect(page.locator('#ui2Support .donate-qr')).toBeHidden();
  });
});

test.describe('PayPal QR code, classic layout', () => {
  test.use({ ui2: false, viewport: { width: 1240, height: 900 } });

  test('sits on the button in the full rail and in the footer dialog', async ({ app }) => {
    const { page } = app;
    await page.addStyleTag({ content: KILL_ANIM });
    await expectOnButton(page, '#donateSide');
    if (SHOTS) await page.locator('#donateSide').screenshot({ path: `${SHOTS}/qr-rail.png` });
    await page.setViewportSize({ width: 900, height: 600 });
    await expect(page.locator('#donateSide .donate-qr')).toBeHidden();
    await page.locator('#footerDonate').click();
    await expectOnButton(page, '#donateModal');
    if (SHOTS) await page.screenshot({ path: `${SHOTS}/qr-dialog.png` });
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
