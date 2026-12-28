// phone-ui2-switch: the phone remote's layout switch, a Layout row in the
// "Aa" menu stored under localStorage str.ui2Preview. UI 2.0 is the default
// (docs/UI-2.0.md); a tap on Classic reloads into it (and back), and a
// phone that cannot keep the choice gets the default and never sees the row.
// The phone fixture seeds classic for the other specs; these say which layout
// they start from.

import { test, expect } from '../fixtures.mjs';

async function bootDone(page) {
  await expect(page.locator('#presets .preset.has-art')).toHaveCount(6);
}

async function openMenu(page) {
  await page.locator('#a11yTrigger').click();
  await expect(page.locator('#a11yMenu')).toBeVisible();
}

test.describe('with nothing stored', () => {
  test.use({ phoneLayout: 'unset' });

  test('opens in the new layout and the Layout row shows New pressed', async ({ phone }) => {
    const { page } = phone;
    await bootDone(page);
    await expect(page.locator('html')).toHaveClass(/(^|\s)ui2(\s|$)/);
    expect(await page.evaluate(() => localStorage.getItem('str.ui2Preview'))).toBeNull();
    await openMenu(page);
    await expect(page.locator('#a11yLayoutGroup')).toBeVisible();
    await expect(page.locator('#a11yLayoutLabel')).toHaveText('Layout');
    await expect(page.locator('#a11yMenu button[data-layout="ui2"]')).toHaveText('New');
    await expect(page.locator('#a11yMenu button[data-layout="ui2"]')).toHaveAttribute('aria-pressed', 'true');
    await expect(page.locator('#a11yMenu button[data-layout="classic"]')).toHaveText('Classic');
    await expect(page.locator('#a11yMenu button[data-layout="classic"]')).toHaveAttribute('aria-pressed', 'false');
    expect(phone.errors).toEqual([]);
  });

  test('a tap on Classic reloads into it, and New goes back', async ({ phone }) => {
    const { page } = phone;
    await bootDone(page);
    await openMenu(page);
    await Promise.all([
      page.waitForEvent('load'),
      page.locator('#a11yMenu button[data-layout="classic"]').click(),
    ]);
    await expect(page.locator('html')).not.toHaveClass(/(^|\s)ui2(\s|$)/);
    expect(await page.evaluate(() => localStorage.getItem('str.ui2Preview'))).toBe('0');
    await bootDone(page);
    await openMenu(page);
    await expect(page.locator('#a11yMenu button[data-layout="classic"]')).toHaveAttribute('aria-pressed', 'true');
    await Promise.all([
      page.waitForEvent('load'),
      page.locator('#a11yMenu button[data-layout="ui2"]').click(),
    ]);
    await expect(page.locator('html')).toHaveClass(/(^|\s)ui2(\s|$)/);
    expect(await page.evaluate(() => localStorage.getItem('str.ui2Preview'))).toBe('1');
    expect(phone.errors).toEqual([]);
  });

  test('tapping the layout already on only closes the menu', async ({ phone }) => {
    const { page } = phone;
    await bootDone(page);
    await openMenu(page);
    // A reload would take this marker with it; the handler closes and returns.
    await page.evaluate(() => { window.__stillHere = true; });
    await page.locator('#a11yMenu button[data-layout="ui2"]').click();
    await expect(page.locator('#a11yMenu')).toBeHidden();
    expect(await page.evaluate(() => window.__stillHere)).toBe(true);
    expect(await page.evaluate(() => localStorage.getItem('str.ui2Preview'))).toBeNull();
  });

  test('without storage the page works on the new layout and hides the row', async ({ phone }) => {
    const { page } = phone;
    await bootDone(page);
    await page.addInitScript(() => {
      Object.defineProperty(window, 'localStorage', {
        configurable: true,
        get() { throw new DOMException('The operation is insecure.', 'SecurityError'); },
      });
    });
    await page.reload();
    await bootDone(page);
    await expect(page.locator('html')).toHaveClass(/(^|\s)ui2(\s|$)/);
    await openMenu(page);
    await expect(page.locator('#a11yLayoutGroup')).toBeHidden();
    // The other two rows still work.
    await page.locator('#a11yMenu button[data-theme="light"]').click();
    await expect(page.locator('html')).toHaveClass(/a11y-light/);
    expect(phone.errors).toEqual([]);
  });
});

test('a page opened from a classic speaker list as #classic keeps classic and drops the hash', async ({ phone }) => {
  const { page } = phone;
  await bootDone(page);
  await page.evaluate(() => localStorage.removeItem('str.ui2Preview'));
  await page.goto(page.url().split('#')[0] + '#classic');
  await page.reload();
  await expect(page.locator('html')).not.toHaveClass(/(^|\s)ui2(\s|$)/);
  expect(new URL(page.url()).hash).toBe('');
  expect(await page.evaluate(() => localStorage.getItem('str.ui2Preview'))).toBe('0');
  expect(phone.errors).toEqual([]);
});

test.describe('in German', () => {
  // The page's own language choice decides, for the Aa menu too.
  test.use({ locale: 'de-DE', phoneLang: 'de' });

  test('the Layout row carries the desktop wording', async ({ phone }) => {
    const { page } = phone;
    await bootDone(page);
    await openMenu(page);
    await expect(page.locator('#a11yLayoutLabel')).toHaveText('Layout');
    await expect(page.locator('#a11yMenu button[data-layout="classic"]')).toHaveText('Klassisch');
    await expect(page.locator('#a11yMenu button[data-layout="ui2"]')).toHaveText('Neu');
  });
});

test('storage that reads but refuses writes hides the row too, so a tap can never do nothing', async ({ phone }) => {
  const { page } = phone;
  await bootDone(page);
  await page.addInitScript(() => {
    Storage.prototype.setItem = function () { throw new DOMException('Quota exceeded', 'QuotaExceededError'); };
  });
  await page.reload();
  await bootDone(page);
  await expect(page.locator('html')).not.toHaveClass(/(^|\s)ui2(\s|$)/);
  await openMenu(page);
  await expect(page.locator('#a11yLayoutGroup')).toBeHidden();
  expect(phone.errors).toEqual([]);
});

test('a page opened from a new-layout list as #ui2 keeps it and drops the hash', async ({ phone }) => {
  const { page } = phone;
  await bootDone(page);
  await page.goto(page.url().split('#')[0] + '#ui2');
  await page.reload();
  await expect(page.locator('html')).toHaveClass(/(^|\s)ui2(\s|$)/);
  expect(new URL(page.url()).hash).toBe('');
  expect(await page.evaluate(() => localStorage.getItem('str.ui2Preview'))).toBe('1');
  expect(phone.errors).toEqual([]);
});

// The way back has to be reachable at every text size. At Large the header's
// larger-size rules reordered the preview's speaker card behind Power and Aa,
// so both buttons sat at the left edge and the menu, which opens leftwards
// from Aa, ran off the screen: Current could not be tapped (Galaxy A54).
for (const width of [360, 412]) {
  for (const [scale, size] of [[1, 'Normal'], [2, 'Large'], [3, 'Extra large']]) {
    test.describe(`${width} px wide at ${size}`, () => {
      test.use({ viewport: { width, height: 900 } });

      test('the Aa menu stays on screen and Current goes back from the preview', async ({ phone }) => {
        const { page } = phone;
        await bootDone(page);
        await page.evaluate((s) => {
          localStorage.setItem('str.ui2Preview', '1');
          localStorage.setItem('a11yScale', String(s));
        }, scale);
        await page.reload();
        await expect(page.locator('html')).toHaveClass(/(^|\s)ui2(\s|$)/);
        await bootDone(page);
        await openMenu(page);
        const box = await page.evaluate(() => {
          const r = (sel) => document.querySelector(sel).getBoundingClientRect();
          const menu = r('#a11yMenu'); const trig = r('#a11yTrigger'); const card = r('header .devwrap');
          return { left: menu.left, right: menu.right, vw: innerWidth, trigLeft: trig.left, cardRight: card.right };
        });
        expect(box.left).toBeGreaterThanOrEqual(0);
        expect(box.right).toBeLessThanOrEqual(box.vw);
        // The speaker card comes first, the buttons after it at the right.
        expect(box.cardRight).toBeLessThanOrEqual(box.trigLeft);
        const current = page.locator('#a11yMenu button[data-layout="classic"]');
        await expect(current).toBeInViewport({ ratio: 1 });
        await Promise.all([page.waitForEvent('load'), current.click()]);
        await expect(page.locator('html')).not.toHaveClass(/(^|\s)ui2(\s|$)/);
        expect(await page.evaluate(() => localStorage.getItem('str.ui2Preview'))).toBe('0');
        expect(phone.errors).toEqual([]);
      });
    });
  }
}

// The one-time note that the look changed (ui2LookDue in the head script).
test.describe('the note about the new look', () => {
  test.use({ phoneLayout: 'unset' });
  const SHOTS = process.env.E2E_SHOTS;
  const note = (page) => page.locator('#lookNote');
  // What an earlier version left on the phone after one status answer.
  const usedBefore = async (page) => {
    await page.evaluate(() => { localStorage.clear(); localStorage.setItem('str.keyNotesSeen', '{}'); });
    await page.reload();
    await bootDone(page);
  };

  test('a newcomer never sees it, not on the second visit either', async ({ phone }) => {
    const { page } = phone;
    await bootDone(page);
    await expect(note(page)).toBeHidden();
    // The page leaves its own trace now, and that must not count later.
    await expect.poll(() => page.evaluate(() => localStorage.getItem('str.keyNotesSeen'))).not.toBeNull();
    if (SHOTS) await page.screenshot({ path: `${SHOTS}/phone-first-start.png` });
    await page.reload();
    await bootDone(page);
    await expect(note(page)).toBeHidden();
  });

  test('somebody who used the page before sees it until Keep', async ({ phone }) => {
    const { page } = phone;
    await usedBefore(page);
    // On screen, not only on the page: a reload would scroll past it.
    await expect(note(page)).toBeInViewport({ ratio: 1 });
    expect(await page.evaluate(() => window.scrollY)).toBe(0);
    await expect(page.locator('#lookText')).toContainText('Layout');
    await expect(page.locator('#appBetaNote')).toBeHidden();
    if (SHOTS) await page.screenshot({ path: `${SHOTS}/phone-note.png` });
    await page.reload();
    await bootDone(page);
    await expect(note(page)).toBeVisible();
    await page.locator('#lookKeep').click();
    await expect(note(page)).toBeHidden();
    expect(await page.evaluate(() => localStorage.getItem('str.ui2Preview'))).toBe('1');
    await page.reload();
    await bootDone(page);
    await expect(note(page)).toBeHidden();
  });

  test('its other button goes back to the classic layout', async ({ phone }) => {
    const { page } = phone;
    await usedBefore(page);
    await Promise.all([page.waitForEvent('load'), page.locator('#lookClassic').click()]);
    await expect(page.locator('html')).not.toHaveClass(/(^|\s)ui2(\s|$)/);
    expect(await page.evaluate(() => localStorage.getItem('str.ui2Preview'))).toBe('0');
    await bootDone(page);
    await expect(note(page)).toBeHidden();
  });

  test('does not come up again on a speaker opened from the list', async ({ phone }) => {
    const { page } = phone;
    await bootDone(page);
    await page.evaluate(() => { localStorage.clear(); localStorage.setItem('str.keyNotesSeen', '{}'); });
    await page.goto(page.url().split('#')[0] + '#ui2');
    await page.reload();
    await bootDone(page);
    await expect(page.locator('html')).toHaveClass(/(^|\s)ui2(\s|$)/);
    await expect(note(page)).toBeHidden();
  });

  test.describe('in German at 360 px and Extra large', () => {
    test.use({ locale: 'de-DE', viewport: { width: 360, height: 900 } });

    test('stays inside the screen', async ({ phone }) => {
      const { page } = phone;
      await page.evaluate(() => { localStorage.clear(); localStorage.setItem('a11yScale', '3'); });
      await page.reload();
      await bootDone(page);
      await expect(note(page)).toBeVisible();
      await expect(page.locator('#lookKeep')).toHaveText('Neues Aussehen behalten');
      const over = await note(page).evaluate((el) => el.scrollWidth - el.clientWidth);
      expect(over).toBeLessThanOrEqual(1);
      if (SHOTS) await page.screenshot({ path: `${SHOTS}/phone-note-de-xl.png` });
    });
  });
});
