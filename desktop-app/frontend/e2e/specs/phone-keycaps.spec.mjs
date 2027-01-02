// phone-keycaps: every key of the phone remote is drawn as a small key cap, and
// as two of them for a key pressed twice (discussion #3042). One shape
// everywhere; under the picture of a filled key, in the line of an empty one and
// with the largest text on a narrow phone.
//
//   E2E_PORT=4521 npx playwright test specs/phone-keycaps.spec.mjs
//   E2E_SHOTS=<dir> also saves the page per width, text size, theme and language.

import { test, expect } from '../fixtures.mjs';

const SHOTS = process.env.E2E_SHOTS || '';
const NAMES = ['Classical mornings with live concerts', 'Dinner with friends and family', 'Radio plays and features', 'Bedtime stories for children', '', 'Jazz Lounge'];
const row = (from) => NAMES.map((name, i) => (!name ? null : i === 1
  ? { slot: from + i, name, type: 'spotify', uri: 'spotify:playlist:demo2', account: '' }
  : { slot: from + i, name, type: 'radio', stream_url: `http://demobox.local:8888/stream/${from + i}` })).filter(Boolean);
const KEYS = [...row(1), ...row(7)];

// geometry reads what the shape and its place are, per tile.
const geometry = (page) => page.locator('#presets .preset').evaluateAll((els) => els.map((k) => {
  const r = (e) => { const b = e.getBoundingClientRect(); return { l: b.left, t: b.top, r: b.right, b: b.bottom, w: b.width, h: b.height }; };
  const caps = [...k.querySelectorAll('.kcaps i')], art = k.querySelector('.art');
  return {
    slot: Number(k.dataset.slot), tile: r(k), caps: caps.map(r), digits: caps.map((c) => c.textContent),
    radius: caps.map((c) => parseFloat(getComputedStyle(c).borderRadius)), size: parseFloat(getComputedStyle(caps[0]).width),
    art: art && r(art), name: r(k.querySelector('.name')), label: k.querySelector('.kcaps').getAttribute('aria-label'),
  };
}));
const over = (a, b) => a.l < b.r - 0.5 && b.l < a.r - 0.5 && a.t < b.b - 0.5 && b.t < a.b - 0.5;

for (const [lang, width, scale] of [['en', 390, '1'], ['de', 390, '1'], ['ar', 390, '1'], ['pl', 390, '1'], ['de', 320, '1'], ['ar', 320, '1'], ['de', 320, '3'], ['ar', 320, '3'], ['pl', 320, '3'], ['en', 800, '3']]) {
  test.describe(`${lang}, ${width}px, text size ${scale}`, () => {
    test.use({ viewport: { width, height: 844 }, phoneRow2: true, phoneLayout: 'unset', phoneOverrides: { '/api/presets': { body: KEYS } } });
    for (const theme of ['light', 'dark']) {
      test(`caps of one shape, clear of picture, name and edge, ${theme}`, async ({ phone }) => {
        const { page } = phone;
        // 'unset' stores no language either, so it is chosen here.
        await page.addInitScript((l) => localStorage.setItem('str.remote.lang', l), lang);
        await page.reload();
        await expect(page.locator('html')).toHaveAttribute('lang', lang);
        await page.evaluate(([s, t]) => { localStorage.setItem('a11yScale', s); window.a11yApply(); document.documentElement.classList.toggle('a11y-light', t === 'light'); }, [scale, theme]);
        const heights = [];
        for (const r of [1, 2]) {
          await page.locator(`#presetRowSw button[data-row="${r}"]`).click();
          await expect(page.locator(`#presets .preset[data-slot="${r * 6}"]`)).toBeVisible();
          const keys = await geometry(page);
          heights.push(keys.map((k) => Math.round(k.tile.h)));
          for (const k of keys) {
            const n = k.slot > 6 ? k.slot - 6 : k.slot, at = `slot ${k.slot}`;
            expect(k.digits, at).toEqual(Array(r).fill(String(n)));
            expect(k.label, at).toContain(String(n));
            for (const c of k.caps) {
              expect(Math.abs(c.w - c.h), at).toBeLessThan(0.1);
              expect(c.b, at).toBeLessThanOrEqual(k.tile.b - 3);
              expect(over(c, k.name), `${at}: cap over the name`).toBe(false);
              if (k.art) expect(over(c, k.art), `${at}: cap over the picture`).toBe(false);
            }
            expect(k.radius[0] / k.size, at).toBeCloseTo(0.2, 1);
            if (r === 2) expect(k.caps[1].l - k.caps[0].r, `${at}: left to right, a hair apart`).toBeGreaterThan(0.5);
            const under = k.art && !(scale === '3' && width <= 400);
            if (under) expect(Math.abs((k.caps[0].l + k.caps[r - 1].r) / 2 - (k.art.l + k.art.r) / 2), `${at}: under the middle of the picture`).toBeLessThan(0.6);
          }
          if (SHOTS) {
            await page.evaluate(() => window.scrollTo(0, document.getElementById('presetHead').getBoundingClientRect().top + window.scrollY - document.querySelector('header').getBoundingClientRect().height - 6));
            await page.screenshot({ path: `${SHOTS}/${lang}-${width}-${scale}-${theme}-${r}.png` });
          }
        }
        // Two caps make no key taller than one.
        expect(heights[1]).toEqual(heights[0]);
        expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
      });
    }
  });
}

test.describe('on every surface', () => {
  test.use({ phoneRow2: true });
  for (const theme of ['a11y-light', 'a11y-dark', 'a11y-contrast']) {
    test(`the edge of a cap is at least 3:1, ${theme}`, async ({ phone }) => {
      const { page } = phone;
      await expect(page.locator('#presets .preset.has-art')).toHaveCount(6);
      await page.evaluate((t) => { document.documentElement.classList.remove('a11y-light', 'a11y-contrast'); document.documentElement.classList.add(t); }, theme);
      await page.locator('#presetRowSw button[data-row="2"]').click();
      await page.locator('#presets .preset').first().evaluate((k) => k.classList.add('active'));
      const low = await page.evaluate(() => {
        const ctx = Object.assign(document.createElement('canvas'), { width: 1, height: 1 }).getContext('2d', { willReadFrequently: true });
        // paint lays the colours over each other and reads what is seen.
        const paint = (...cs) => { ctx.clearRect(0, 0, 1, 1); for (const c of cs) { ctx.fillStyle = c; ctx.fillRect(0, 0, 1, 1); } return [...ctx.getImageData(0, 0, 1, 1).data].slice(0, 3); };
        const lum = (c) => c.map((v) => v / 255).map((v) => (v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4)).reduce((s, v, i) => s + v * [0.2126, 0.7152, 0.0722][i], 0);
        return [...document.querySelectorAll('#presets .kcaps i')].map((i) => {
          const bg = getComputedStyle(i.closest('.preset')).backgroundColor;
          const [a, b] = [lum(paint(bg, getComputedStyle(i).borderTopColor)), lum(paint(bg))].sort((x, y) => y - x);
          return (a + 0.05) / (b + 0.05);
        }).filter((c) => c < 3);
      });
      expect(low).toEqual([]);
    });
  }

  test('the editor, its choice of keys, the alarm and the picker of Find draw them too', async ({ phone }) => {
    const { page } = phone;
    await expect(page.locator('#presets .preset.has-art')).toHaveCount(6);
    await page.locator('#presets .preset[data-slot="2"] .ren').click();
    await expect(page.locator('.preset.renaming .num .kcaps i')).toHaveText(['2']);
    await page.locator('.renmove').first().click();
    await expect(page.locator('.mvgrid button[data-to="12"] .kcaps i')).toHaveText(['6', '6']);
    await expect(page.locator('.mvgrid button[data-to="12"]')).toHaveAccessibleName(/^Key 6, press twice: /);
    if (SHOTS) await page.locator('.preset.renaming').screenshot({ path: `${SHOTS}/move.png` });
    await page.locator('.preset.renaming [data-back]').click();
    await page.locator('#alarmList [data-alarm-edit="0"]').click();
    await expect(page.locator('#alarmSlots button').first().locator('.kcaps i')).toHaveText(['1']);
    await page.locator('#alarmRowSw button[data-row="2"]').click();
    await expect(page.locator('#alarmSlots button').last()).toHaveAccessibleName(/^Key 6, press twice/);
    if (SHOTS) await page.locator('#alarmSlots').locator('..').screenshot({ path: `${SHOTS}/alarm.png` });
    await page.locator('#tabBrowse').click();
    await page.locator('#q').fill('rock');
    await page.locator('#btnSearch').click();
    await page.locator('#results .station').first().getByRole('button', { name: /^Save to key/ }).click();
    await expect(page.getByRole('button', { name: /^Key 1: / })).toBeVisible();
    await page.locator('#pickRowSw button[data-row="2"]').click();
    await expect(page.getByRole('button', { name: /^Key 1, press twice: / })).toBeVisible();
    if (SHOTS) await page.locator('#results').screenshot({ path: `${SHOTS}/find.png` });
  });

  test('the tip shows the two caps and comes back once for who closed the old one', async ({ phone }) => {
    const { page } = phone;
    await page.evaluate(() => localStorage.setItem('str.remote.row2TipClosed.11', '1'));
    await page.locator('#presetRowSw button[data-row="2"]').click();
    await expect(page.locator('#row2Hint .kcaps i')).toHaveText(['1', '1']);
    await page.locator('#btnRow2Tip').click();
    await page.locator('#presetRowSw button[data-row="1"]').click();
    await page.locator('#presetRowSw button[data-row="2"]').click();
    await expect(page.locator('#row2Hint')).toBeHidden();
  });
});

// A browser of 2018 to 2020 knows neither inset nor color-mix() nor :has().
test('an old browser draws the caps under the picture as well', async ({ phone }) => {
  const { page } = phone;
  await page.addInitScript(() => {
    const supports = CSS.supports.bind(CSS);
    CSS.supports = (p, v) => !/^(inset|accent-color)$/.test(p) && supports(p, v);
    // Every rule with a word that engine does not know is gone.
    addEventListener('DOMContentLoaded', () => {
      for (const s of document.styleSheets) for (let i = s.cssRules.length - 1; i >= 0; i--) if (/:has\(/.test(s.cssRules[i].selectorText || '')) s.deleteRule(i);
    });
  });
  await page.reload();
  await expect(page.locator('#presets .preset.has-art')).toHaveCount(6);
  await expect(page.locator('html')).toHaveClass(/old-css/);
  for (const k of await geometry(page)) {
    expect(k.caps[0].t).toBeGreaterThanOrEqual(k.art.b);
    expect(k.caps[0].b).toBeLessThan(k.tile.b);
    expect(over(k.caps[0], k.name)).toBe(false);
  }
  if (SHOTS) await page.screenshot({ path: `${SHOTS}/old-browser.png` });
});
