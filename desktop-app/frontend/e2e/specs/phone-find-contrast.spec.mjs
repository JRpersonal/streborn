// phone-find-contrast: the phone remote's Find tab meets WCAG 2.1 AA
// (discussion #2476) in every theme, measured on the colours the browser
// actually paints: the search field's placeholder at 4.5:1 on the field, and
// the edge of every framed control (the field, the buttons, the pickers) at
// 3:1 on the card around it.
//
//   E2E_PORT=4194 npx playwright test specs/phone-find-contrast.spec.mjs

import { test, expect } from '../fixtures.mjs';

// The WCAG relative luminance and contrast ratio of two rgb() colours.
const lum = (rgb) => {
  const [r, g, b] = rgb.match(/[\d.]+/g).slice(0, 3).map(Number).map((v) => {
    const c = v / 255;
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
};
const ratio = (a, b) => {
  const [x, y] = [lum(a), lum(b)].sort((p, q) => q - p);
  return (x + 0.05) / (y + 0.05);
};

for (const theme of ['dark', 'light', 'contrast']) {
  test(`the Find tab meets AA contrast in the ${theme} theme`, async ({ phone }) => {
    const { page } = phone;
    await expect(page.locator('#presets .preset')).toHaveCount(6);
    await page.evaluate((t) => { localStorage.setItem('a11yTheme', t); window.a11yApply(); }, theme);
    await page.locator('#tabBrowse').click();
    await expect(page.locator('#favResults .fav-row').first()).toBeVisible();
    await page.locator('#q').fill('rock');
    await page.locator('#btnSearch').click();
    await expect(page.locator('#results .station').first()).toBeVisible();
    await page.locator('#q').fill('');
    await page.locator('#btnSearch').focus();

    const m = await page.evaluate(() => {
      const cs = (el, p) => getComputedStyle(el, p || null);
      const q = document.getElementById('q');
      const card = cs(q.closest('.card')).backgroundColor;
      const ph = cs(q, '::placeholder');
      const controls = [q, ...document.querySelectorAll('#panelBrowse button.btn, #panelBrowse select')]
        .filter((el) => el.offsetParent && !el.classList.contains('fav-grip') && el.getAttribute('aria-pressed') !== 'true')
        .map((el) => ({ what: el.id || el.className, edge: cs(el).borderTopColor, width: cs(el).borderTopWidth }));
      return { card, field: cs(q).backgroundColor, ph: ph.color, phOpacity: Number(ph.opacity), controls };
    });
    expect(m.phOpacity).toBe(1);
    expect(ratio(m.ph, m.field), `placeholder ${m.ph} on ${m.field}`).toBeGreaterThanOrEqual(4.5);
    expect(m.controls.length).toBeGreaterThan(5);
    for (const c of m.controls) {
      expect(c.width).toBe('1px');
      expect(ratio(c.edge, m.card), `${c.what}: edge ${c.edge} on the card ${m.card}`).toBeGreaterThanOrEqual(3);
    }
    // #1587: the same edge on the other tabs, not only on Find. Buttons drawn
    // in the accent (pressed, armed, join, delete) keep their own edge.
    for (const tab of ['Play', 'More']) {
      await page.locator(`#tab${tab}`).click();
      const edges = await page.evaluate((id) => [...document.querySelectorAll(`#panel${id} button.btn, #panel${id} select`)]
        .filter((el) => el.offsetParent && el.getAttribute('aria-pressed') !== 'true' && !el.matches('.active, .armed, .fav-grip, .joinbtn, .danger, .xfgo'))
        .map((el) => ({ what: el.id || el.className, edge: getComputedStyle(el).borderTopColor })), tab);
      expect(edges.length, `${tab} has framed controls`).toBeGreaterThan(2);
      for (const c of edges) {
        expect(ratio(c.edge, m.card), `${tab} ${c.what}: edge ${c.edge} on the card ${m.card}`).toBeGreaterThanOrEqual(3);
      }
    }
  });
}
