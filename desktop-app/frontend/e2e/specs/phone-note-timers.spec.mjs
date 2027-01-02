// Short notes on the phone page's Play tab: a second note gets its own full
// time, a Recently played row gets its song title back after any number of
// taps, and the result of moving a key from its editor is on the screen.
//
//   E2E_PORT=4481 npx playwright test specs/phone-note-timers.spec.mjs

import { test, expect } from '../fixtures.mjs';

test('Recently played: the song title comes back after two quick taps on the thumb', async ({ phone: { page } }) => {
  const row = page.locator('#recentList .station').filter({ hasText: 'Jazz24' });
  const line = row.locator('small').first();
  const thumb = row.locator('button.ss-thumb');
  const title = await line.textContent();
  await page.clock.install();
  await thumb.click();
  await expect(line).toHaveText(/^Saved/);
  await page.clock.runFor(2000);
  await thumb.click();
  await expect(line).toHaveText(/^Removed/);
  // The first note's time is over, the second one's is not.
  await page.clock.runFor(2500);
  await expect(line).toHaveText(/^Removed/);
  await expect(line).toHaveClass(/\bok\b/);
  await page.clock.runFor(2000);
  await expect(line).toHaveText(title);
  await expect(line).not.toHaveClass(/\bok\b/);
});

test('Now playing: the same note said again gets its full time', async ({ phone: { page } }) => {
  await page.clock.install();
  const say = () => page.evaluate(() => window.nowNote({ text: 'Saved', ok: true }));
  const note = page.locator('#ssNowNote');
  await say();
  await page.clock.runFor(4000);
  await say();
  await page.clock.runFor(3000);
  await expect(note).toHaveText('Saved');
  await page.clock.runFor(3500);
  await expect(note).toHaveText('');
});

const KEYS = [{ slot: 1, name: 'Rock', type: 'radio', stream_url: 'http://example.com/rock' }, { slot: 2, name: 'Jazz', type: 'radio', stream_url: 'http://example.com/jazz' }];

// The free part of the window, between the header and the tab bar.
const place = (page) => page.evaluate(() => {
  const r = (s) => document.querySelector(s).getBoundingClientRect();
  return { top: r('#holdNote').top - r('header').bottom, bottom: r('.tabbar').top - r('#holdNote').bottom, y: Math.round(window.scrollY) };
});

// The name field of the editor has the focus; 250 ms after it lost it, the page
// goes back to where it was before the keyboard. pause picks the key after that.
async function moveKey(page, to, pause = 0) {
  await page.route('**/api/box/preset-*', (r) => r.fulfill({ json: { ...KEYS[0], slot: to } }));
  await page.locator('#presets .preset[data-slot="1"] .ren').click();
  await page.locator('#presets .renmove').click();
  if (pause) await page.waitForTimeout(pause);
  await page.locator(`#presets .mvgrid button[data-to="${to}"]`).click();
  await expect(page.locator('#holdNote')).toBeVisible();
}

for (const phoneRow2 of [false, true]) {
  test.describe(`a short phone${phoneRow2 ? ' with the second key row' : ''}`, () => {
    test.use({ viewport: { width: 360, height: 568 }, phoneRow2, phoneOverrides: { '/api/presets': { body: KEYS } } });
    for (const [to, what, pause, size] of [
      [2, 'swap', 0, ''],
      [2, 'swap picked without hurry', 500, ''],
      [5, 'move', 500, ''],
      [2, 'swap in the largest text', 0, 'a11y-scale-xl'],
      [5, 'move in the largest text', 500, 'a11y-scale-xl'],
    ]) {
      test(`the result of a ${what} is on the screen`, async ({ phone: { page } }) => {
        if (size) await page.evaluate((c) => { document.documentElement.classList.add(c); window.dispatchEvent(new Event('resize')); }, size);
        await moveKey(page, to, pause);
        await page.waitForTimeout(500); // the keys are read again after it
        const at = await place(page);
        expect(at.top).toBeGreaterThanOrEqual(0);
        expect(at.bottom).toBeGreaterThanOrEqual(0);
        if (process.env.NOTE_SHOT) await page.screenshot({ path: `${process.env.NOTE_SHOT}/note-${phoneRow2}-${to}-${pause}${size}.png` });
      });
    }
  });
}

test.describe('a tall window', () => {
  test.use({ viewport: { width: 390, height: 1400 }, phoneOverrides: { '/api/presets': { body: KEYS } } });
  test('a result that is on the screen already does not move the page', async ({ phone: { page } }) => {
    await page.evaluate(() => window.scrollTo(0, 40));
    await moveKey(page, 2);
    await page.waitForTimeout(400);
    const at = await place(page);
    expect(at.bottom).toBeGreaterThanOrEqual(0);
    expect(at.y).toBe(40);
  });
});
