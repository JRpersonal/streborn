// phone-keyboard-room (#1587): the on-screen keyboard must not cover what is
// typed on the phone remote, nor the buttons that belong to it. No test browser
// has an on-screen keyboard, so both kinds are played:
//   visual   Safari: only the visual viewport gets shorter, the page keeps its
//            height and the tab bar stays behind the keyboard.
//   layout   the ST Reborn phone app and Android: the web view itself gets
//            shorter, in steps while the keyboard slides in.
// What iOS scrolls by itself is played by a late scroll (nativeScroll).
//
//   E2E_PORT=4199 E2E_WEBKIT=1 npx playwright test specs/phone-keyboard-room.spec.mjs

import { test as base, expect } from '../fixtures.mjs';

const KEYBOARD = 336;            // an iPhone's, with its suggestion bar
const KEYBOARD_SIDEWAYS = 200;
const PORTRAIT = { width: 390, height: 664 };   // an iPhone less app bar and insets
const SIDEWAYS = { width: 740, height: 320 };

const test = base.extend({
  kind: ['layout', { option: true }],
  page: async ({ page, kind }, use) => {
    if (kind === 'visual') {
      await page.addInitScript(() => {
        const vv = new EventTarget();
        let kb = 0;
        Object.defineProperties(vv, {
          height: { get: () => window.innerHeight - kb },
          width: { get: () => window.innerWidth },
          offsetTop: { value: 0 }, scale: { value: 1 },
        });
        Object.defineProperty(window, 'visualViewport', { value: vv, configurable: true });
        window.__keyboard = (px) => { kb = px; vv.dispatchEvent(new Event('resize')); };
      });
    }
    await use(page);
  },
});

async function keyboard(page, kind, px, size = PORTRAIT) {
  if (kind === 'visual') { await page.evaluate((n) => window.__keyboard(n), px); return; }
  const now = page.viewportSize().height;
  for (const part of [0.4, 0.8, 1]) {
    await page.setViewportSize({ width: size.width, height: Math.round(now + (size.height - px - now) * part) });
  }
}
const nativeScroll = (page, dy) => page.evaluate((n) => window.scrollBy(0, n), dy);

// covered lists the elements that are not wholly between the header (or the
// upper edge) and the keyboard, or that something else lies on top of.
async function covered(page, selectors, keyboardPx, kind) {
  return page.evaluate(({ sels, kb }) => {
    const end = window.innerHeight - kb;
    return sels.filter((s) => {
      const el = document.querySelector(s);
      if (!el) return true;
      const r = el.getBoundingClientRect();
      if (r.top < -1 || r.bottom > end + 1) return true;
      const at = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
      return !(at && (el === at || el.contains(at) || at.contains(el)));
    });
  }, { sels: selectors, kb: kind === 'visual' ? keyboardPx : 0 });
}
const EDITOR = ['.renaming .renin', '.renaming .renrow button:first-child', '.renaming .renrow button:last-child'];
const CLEAR = '.renaming .renclr';
const y = (page) => page.evaluate(() => Math.round(window.scrollY));
const tidy = (page) => page.evaluate(() => {
  const c = document.documentElement.classList;
  return !c.contains('kb-open') && !c.contains('kb-room') && !c.contains('kb-tight');
});

const PRESETS = Array.from({ length: 12 }, (_, i) => ({
  slot: i + 1, name: `Station ${i + 1}`, type: 'radio', stream_url: `http://example.com/${i + 1}`,
}));
test.use({ viewport: PORTRAIT, phoneRow2: true, phoneOverrides: { '/api/presets': { body: PRESETS } } });

for (const kind of ['visual', 'layout']) {
  test.describe(`keyboard: ${kind}`, () => {
    test.use({ kind });

    for (const [row, slot] of [[1, 1], [1, 5], [1, 6], [2, 11], [2, 12]]) {
      test(`renaming key ${slot}: field, Save, Cancel and Clear key stay in view, and the page returns`, async ({ phone }) => {
        const { page } = phone;
        await expect(page.locator('#presets .preset')).toHaveCount(6);
        if (row === 2) await page.locator('#presetRowSw button[data-row="2"]').click();
        const more = page.locator(`#presets .preset[data-slot="${slot}"] .ren`);
        // To the middle: a button that is "in view" may lie under the tab bar,
        // and the click would scroll the page after before was read.
        await more.evaluate((el) => el.scrollIntoView({ block: 'center' }));
        const before = await y(page);
        await more.click();
        await expect(page.locator('.renaming .renin')).toBeFocused();
        await keyboard(page, kind, KEYBOARD);
        await expect.poll(() => covered(page, [...EDITOR, CLEAR], KEYBOARD, kind)).toEqual([]);
        // iOS scrolls on its own and finishes late: the page has the last word.
        await nativeScroll(page, -180);
        await expect.poll(() => covered(page, [...EDITOR, CLEAR], KEYBOARD, kind)).toEqual([]);
        if (process.env.SHOOT_DIR) await page.screenshot({ path: `${process.env.SHOOT_DIR}/${kind}-key-${slot}.png` });
        await page.locator('.renaming .renrow button:last-child').click();
        await expect(page.locator('.renaming')).toHaveCount(0);
        await keyboard(page, kind, 0);
        await expect.poll(() => tidy(page)).toBe(true);
        await expect.poll(async () => Math.abs(await y(page) - before)).toBeLessThanOrEqual(2);
      });
    }

    for (const scale of ['a11y-scale-l', 'a11y-scale-xl']) {
      test(`the last key at text size ${scale}`, async ({ phone }) => {
        const { page } = phone;
        await page.evaluate((c) => document.documentElement.classList.add(c), scale);
        await page.locator('#presets .preset[data-slot="6"] .ren').click();
        await keyboard(page, kind, KEYBOARD);
        await expect.poll(() => covered(page, EDITOR, KEYBOARD, kind)).toEqual([]);
        if (process.env.SHOOT_DIR) await page.screenshot({ path: `${process.env.SHOOT_DIR}/${kind}-${scale}.png` });
      });
    }

    test('turning the phone with the keyboard up, and back', async ({ phone }) => {
      const { page } = phone;
      await page.locator('#presets .preset[data-slot="6"] .ren').click();
      await keyboard(page, kind, KEYBOARD);
      await expect.poll(() => covered(page, EDITOR, KEYBOARD, kind)).toEqual([]);
      const turn = async (size, kb) => {
        await page.setViewportSize(kind === 'visual' ? size : { width: size.width, height: size.height - kb });
        if (kind === 'visual') await page.evaluate((n) => window.__keyboard(n), kb);
      };
      await turn(SIDEWAYS, KEYBOARD_SIDEWAYS);
      await expect.poll(() => covered(page, EDITOR, KEYBOARD_SIDEWAYS, kind)).toEqual([]);
      if (process.env.SHOOT_DIR) await page.screenshot({ path: `${process.env.SHOOT_DIR}/${kind}-sideways.png` });
      await turn(PORTRAIT, KEYBOARD);
      await expect.poll(() => covered(page, EDITOR, KEYBOARD, kind)).toEqual([]);
      await page.locator('.renaming .renrow button:last-child').click();
      await keyboard(page, kind, 0);
      await expect.poll(() => tidy(page)).toBe(true);
    });

    test('Android Back puts the keyboard away with the cursor still in the field', async ({ phone }) => {
      const { page } = phone;
      await page.locator('#presets .preset[data-slot="6"] .ren').click();
      await keyboard(page, kind, KEYBOARD);
      await expect.poll(() => covered(page, EDITOR, KEYBOARD, kind)).toEqual([]);
      await keyboard(page, kind, 0);
      await expect.poll(() => tidy(page)).toBe(true);
      await expect(page.locator('.renaming .renin')).toBeFocused();
      // The tab bar is back, and it does not lie on the editor either.
      await expect(page.locator('.tabbar')).toBeVisible();
      await expect.poll(() => covered(page, [...EDITOR, CLEAR], 0, kind)).toEqual([]);
    });

    test('a page the finger scrolled stays where the finger left it', async ({ phone }) => {
      const { page } = phone;
      await page.clock.install();
      await page.locator('#presets .preset[data-slot="1"] .ren').click();
      await keyboard(page, kind, KEYBOARD);
      await expect.poll(() => covered(page, EDITOR, KEYBOARD, kind)).toEqual([]);
      await page.clock.runFor(1200);
      await page.evaluate(() => { document.dispatchEvent(new Event('wheel')); window.scrollBy(0, 150); });
      const left = await y(page);
      await page.clock.runFor(1500);
      expect(await y(page)).toBe(left);
      // Typing brings the field back.
      await page.keyboard.type('x');
      await expect.poll(() => covered(page, EDITOR, KEYBOARD, kind)).toEqual([]);
    });

    test('the search field', async ({ phone }) => {
      const { page } = phone;
      await page.locator('#tabBrowse').click();
      const q = page.locator('#q');
      // As low on the screen as it gets.
      await page.evaluate(() => { document.querySelector('#panelBrowse').style.paddingTop = '420px'; });
      await q.click();
      await keyboard(page, kind, KEYBOARD);
      await expect.poll(() => covered(page, ['#q', '#btnSearch'], KEYBOARD, kind)).toEqual([]);
      await q.blur();
      await keyboard(page, kind, 0);
      await expect.poll(() => tidy(page)).toBe(true);
      expect(await y(page)).toBe(0);
    });

    test('the name of a stereo pair, with Cancel and Create', async ({ phone }) => {
      const { page } = phone;
      // The form's own markup, without the two speakers it needs.
      await page.locator('#tabSpeakers').click();
      await page.evaluate(() => {
        const card = document.getElementById('stereoCard');
        card.style.display = '';
        window.renderStereo = () => {};
        document.getElementById('stereoBody').innerHTML = window.stereoFormHTML();
      });
      await page.locator('#stpName').click();
      await keyboard(page, kind, KEYBOARD);
      await expect.poll(() => covered(page, ['#stpName', '#stereoBody .stpgrid:last-child'], KEYBOARD, kind)).toEqual([]);
    });
  });
}

test('without a keyboard the tab bar stays', async ({ phone }) => {
  const { page } = phone;
  await page.clock.install();
  await page.locator('#tabBrowse').click();
  await page.locator('#q').click();
  await page.clock.runFor(1500);
  await expect(page.locator('.tabbar')).toBeVisible();
});
