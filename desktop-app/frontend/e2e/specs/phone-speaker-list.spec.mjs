// phone-speaker-list: the speaker list rolls out of the speaker's name at the
// top and back into it, in both layouts, and the page below moves with it. A
// second tap on the way turns it around, a phone set to less motion gets no
// movement, and nothing jumps when the movement ends.
//
//   E2E_PORT=4239 npx playwright test specs/phone-speaker-list.spec.mjs --project=phone
//   E2E_SHOTS=<dir> also saves pictures of the movement.

import { test, expect } from '../fixtures.mjs';

const SHOTS = process.env.E2E_SHOTS || '';

async function boot(page, ui2, scale) {
  await page.addInitScript(([s, on]) => {
    try { if (on) localStorage.setItem('str.ui2Preview', '1'); if (s) localStorage.setItem('a11yScale', s); } catch (e) { /* none */ }
  }, [scale, ui2]);
  await page.reload();
  await expect(page.locator('#presets .preset.has-art')).toHaveCount(6);
  await expect(page.locator('#dev')).toHaveClass(/haspeers/);
}

// at stops the running movement at a point of its 280 ms and measures.
const at = (page, ms) => page.evaluate((t) => {
  const list = document.getElementById('u2List');
  const a = list.getAnimations()[0];
  if (a) { a.pause(); a.currentTime = t; }
  return { moving: !!a, height: list.getBoundingClientRect().height, below: document.getElementById('statusCard').getBoundingClientRect().top };
}, ms);
const go = (page) => page.evaluate(() => document.getElementById('u2List').getAnimations().forEach((a) => a.finish()));
const tap = (page) => page.evaluate(() => document.getElementById('dev').click());

for (const ui2 of [true, false]) for (const scale of ['', '3']) {
  test.describe(`${ui2 ? 'UI 2.0' : 'current layout'}, text size ${scale || 'normal'}`, () => {
    test.use({ contextOptions: { reducedMotion: 'no-preference' } });

    test('the list rolls out and back, and the page below moves with it', async ({ phone }) => {
      const { page } = phone;
      await boot(page, ui2, scale);
      await page.emulateMedia({ reducedMotion: 'no-preference' });
      await page.evaluate(() => window.scrollTo(0, 0));
      const shut = await at(page, 0);
      await tap(page);
      const steps = [];
      for (const t of [0, 40, 100, 200, 279.9]) {
        steps.push(await at(page, t));
        if (SHOTS) await page.screenshot({ path: `${SHOTS}/list${ui2 ? '' : '-classic'}${scale}-${Math.round(t)}.png` });
      }
      expect(steps.every((s) => s.moving)).toBe(true);
      for (let i = 1; i < steps.length; i++) {
        expect(steps[i].height).toBeGreaterThan(steps[i - 1].height);
        expect(steps[i].below).toBeGreaterThan(steps[i - 1].below);
      }
      expect(Math.abs(steps[0].below - shut.below)).toBeLessThanOrEqual(2);
      await go(page);
      const open = await at(page, 0);
      expect(open.moving).toBe(false);
      expect(Math.abs(open.below - steps.at(-1).below)).toBeLessThanOrEqual(2);
      await expect(page.locator('#u2List')).toBeVisible();

      await tap(page);
      await expect(page.locator('#dev')).toHaveAttribute('aria-expanded', 'false');
      const half = await at(page, 60);
      expect(half.moving).toBe(true);
      expect(half.height).toBeLessThan(open.height);
      expect(half.height).toBeGreaterThan(0);
      // Back during the way out finds nothing left to undo.
      expect(await page.evaluate(() => window.strBack())).toBe(false);
      // A tap on the way turns it around where it is.
      await tap(page);
      const turned = await at(page, 0);
      expect(Math.abs(turned.height - half.height)).toBeLessThanOrEqual(2);
      await go(page);
      await expect(page.locator('#u2List')).toBeVisible();
      await tap(page);
      const last = await at(page, 279.9);
      await go(page);
      await expect(page.locator('#u2List')).toBeHidden();
      expect(Math.abs((await at(page, 0)).below - shut.below)).toBeLessThanOrEqual(1);
      expect(Math.abs(last.below - shut.below)).toBeLessThanOrEqual(2);
    });
  });
}

for (const ui2 of [true, false]) test(`a phone set to less motion gets the list at once, ${ui2 ? 'UI 2.0' : 'current layout'}`, async ({ phone }) => {
  const { page } = phone;
  await boot(page, ui2);
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await tap(page);
  expect((await at(page, 0)).moving).toBe(false);
  await expect(page.locator('#u2List')).toBeVisible();
  await tap(page);
  await expect(page.locator('#u2List')).toBeHidden();
});

// On Jens' phone the first speaker stood under the header line: the page
// scrolled the card to the very top, where the header covers it.
for (const from of ['Play', 'Speakers']) test(`current layout: from ${from}, scrolled, the first speaker is in the clear`, async ({ phone }) => {
  const { page } = phone;
  await boot(page, false);
  await page.emulateMedia({ reducedMotion: 'no-preference' });
  await page.locator('#tab' + from).click();
  await page.evaluate(() => window.scrollTo(0, 400));
  await tap(page);
  await go(page);
  // The smooth scroll to the top may still run when the list has opened.
  await expect.poll(() => page.evaluate(() => window.scrollY)).toBe(0);
  const [first, header] = await page.evaluate(() => ['#lblPeers', 'header'].map((q) => document.querySelector(q).getBoundingClientRect()).map((b) => ({ top: b.top, bottom: b.bottom })));
  expect(first.top).toBeGreaterThanOrEqual(header.bottom);
  await expect(page.locator('#panel' + from)).toBeVisible();
});

test('current layout: closed, the list is back on the Speakers tab', async ({ phone }) => {
  const { page } = phone;
  await boot(page, false);
  await tap(page);
  await go(page);
  expect(await page.evaluate(() => window.strBack())).toBe(true);
  await go(page);
  await expect(page.locator('#panelSpeakers #peersCard')).toHaveCount(1);
  await expect(page.locator('#panelPlay')).toBeVisible();
});
