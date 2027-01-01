// phone-old-webview: the phone remote on a browser engine of 2018 to 2020
// (#2848). No old browser runs here: the page is told that inset and
// accent-color are unknown, and every flex gap is switched off, which is what
// such an engine shows. The space, the dots of a key and the speaker card then
// have to come from the rules the page writes for it.

import { test, expect } from '../fixtures.mjs';

function oldEngine() {
  const supports = CSS.supports.bind(CSS);
  CSS.supports = (p, v) => !/^(inset|accent-color)$/.test(p) && supports(p, v);
  const width = Object.getOwnPropertyDescriptor(HTMLElement.prototype, 'offsetWidth');
  Object.defineProperty(HTMLElement.prototype, 'offsetWidth', { configurable: true, get() { return this.style.gap === '1px' ? 0 : width.get.call(this); } });
}

async function openOld(page) {
  await page.addInitScript(() => { try { localStorage.setItem('str.ui2Preview', '1'); } catch (e) { /* none */ } });
  await page.addInitScript(oldEngine);
  await page.reload();
  await expect(page.locator('#presets .preset.has-art')).toHaveCount(6);
  await page.evaluate(() => {
    const off = document.createElement('style');
    off.textContent = '[data-nogap]{row-gap:0!important;column-gap:0!important}';
    document.head.appendChild(off);
    document.querySelectorAll('body *').forEach((e) => { if (/flex/.test(getComputedStyle(e).display)) e.setAttribute('data-nogap', ''); });
  });
}

const box = (page, sel) => page.locator(sel).first().boundingBox();

test('an engine without a flex gap and inset still gets a tidy page', async ({ phone }) => {
  const { page } = phone;
  await openOld(page);
  await expect(page.locator('html')).toHaveClass(/old-forms.*old-css.*no-flex-gap/);

  // A key: space between picture and words, the dots in the corner.
  const key = await box(page, '#presets .preset'), art = await box(page, '#presets .preset .art');
  const txt = await box(page, '#presets .preset .txt'), dots = await box(page, '#presets .preset .ren');
  expect(txt.x - (art.x + art.width)).toBeCloseTo(10, 0);
  expect(key.x + key.width - (dots.x + dots.width)).toBeLessThan(3);
  expect(dots.y - key.y).toBeLessThan(3);

  // The speaker card: the name over the playing mark, the arrow beside them.
  const logo = await box(page, 'header img'), card = await box(page, '#dev'), name = await box(page, '#devName');
  const spk = await box(page, '#dev .spk'), chev = await box(page, '#dev .chev'), power = await box(page, '#powerBtn');
  expect(card.x - (logo.x + logo.width)).toBeCloseTo(10, 0);
  expect(power.x - (card.x + card.width)).toBeCloseTo(10, 0);
  expect(spk.x).toBeCloseTo(name.x, 0);
  expect(spk.y).toBeGreaterThanOrEqual(name.y + name.height - 1);
  expect(chev.x).toBeGreaterThan(name.x);
  expect(Math.abs(chev.y + chev.height / 2 - (card.y + card.height / 2))).toBeLessThan(1.5);
  expect(card.height).toBeLessThan(60);

  // The volume card: one row, nothing touches.
  const parts = [];
  for (const s of ['#volMute', '.volbar .volstep:not(#volMute)', '#vol', '.volbar .val']) parts.push(await box(page, s));
  expect(parts[1].x - (parts[0].x + parts[0].width)).toBeGreaterThan(3);
  expect(parts[2].x - (parts[1].x + parts[1].width)).toBeGreaterThan(3);
  expect(Math.abs(parts[3].y + parts[3].height / 2 - (parts[0].y + parts[0].height / 2))).toBeLessThan(4);

  // Nothing sticks out sideways, on any tab.
  for (const tab of ['Play', 'Browse', 'Speakers', 'More']) {
    await page.locator(`#tab${tab}`).click();
    expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth), tab).toBeLessThanOrEqual(0);
  }
});

test('a current browser gets none of it', async ({ phone }) => {
  await expect(phone.page.locator('html')).not.toHaveClass(/old-|no-flex-gap/);
  expect(await phone.page.locator('head style').count()).toBe(1);
});
