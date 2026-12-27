// phone-wifi-signal: the Wi-Fi symbol on the phone page (discussion #2826), by
// the name of the speaker the page controls and by every other one in the
// list, in both layouts: all levels, the cable, unknown and an older agent.
//
//   E2E_SHOTS=<dir> also saves pictures of the open list.

import { test, expect } from '../fixtures.mjs';

const SHOTS = process.env.E2E_SHOTS || '';
const WEAK = 'Wi-Fi signal: weak';
const wifi = (signal) => ({ signal, link: 'wifi' });

async function boot(phone, ui2, answer, { theme = '', overrides = {}, scale = '' } = {}) {
  const { page } = phone;
  phone.handler.options.wifi = answer;
  phone.handler.options.overrides = overrides;
  await page.addInitScript(([on, th, sc]) => {
    try {
      localStorage.setItem('str.ui2Preview', on ? '1' : '0');
      if (th) localStorage.setItem('a11yTheme', th);
      if (sc) localStorage.setItem('a11yScale', sc);
    } catch (e) { /* none */ }
  }, [ui2, theme, scale]);
  await page.reload();
  await expect(page.locator('#presets .preset.has-art')).toHaveCount(6);
  await expect(page.locator('#dev')).toHaveClass(/haspeers/);
  expect(await page.evaluate(() => document.documentElement.classList.contains('ui2'))).toBe(ui2);
  return page;
}
const row = (page, name) => page.locator('#peers a.peer', { hasText: name });

for (const ui2 of [true, false]) {
  test.describe(ui2 ? 'UI 2.0' : 'classic look', () => {
    test('each speaker shows its own signal', async ({ phone }) => {
      const page = await boot(phone, ui2, {
        self: wifi('POOR_SIGNAL'),
        peers: { '192.0.2.51': wifi('EXCELLENT_SIGNAL'), '192.0.2.52': wifi('MARGINAL_SIGNAL'), '192.0.2.53': { link: 'wired' } },
      }, { theme: ui2 ? 'light' : 'dark' });

      // The speaker in the header: the symbol, and its words for a screen reader.
      await expect(page.locator('#dev .wifi-sym')).toHaveAttribute('data-wifi', '1');
      await expect(page.locator('#dev')).toHaveAccessibleDescription(WEAK);
      await expect(page.locator('#dev .wifi-sym')).toHaveAttribute('title', WEAK);
      await expect(page.locator('#devName')).not.toContainText('Wi-Fi');

      await page.locator('#dev').click();
      for (const [name, level, words] of [['Kitchen', '3', 'Wi-Fi signal: excellent'], ['Bedroom', '2', 'Wi-Fi signal: fair'], ['Office', 'wired', 'Connected via network cable']]) {
        const sym = row(page, name).locator('.wifi-sym');
        await expect(sym).toBeVisible();
        await expect(sym).toHaveAttribute('data-wifi', level);
        await expect(sym).toHaveAttribute('title', words);
        await expect(row(page, name)).toHaveAccessibleName(`${name} ${words}`);
        // Only a weak speaker needs words under its name.
        await expect(row(page, name).locator('.wifi-weak')).toHaveCount(0);
      }
      // The level is a shape, not only a colour.
      await expect(row(page, 'Bedroom').locator('path[data-empty]')).toHaveCount(1);
      // The weak speaker this page controls says so in words in the open list.
      if (ui2) await expect(page.locator('.u2-self .wifi-weak')).toHaveText(WEAK);
      else await expect(page.locator('#wifiOwnWeak')).toHaveText(`${await page.locator('#devName').textContent()} · ${WEAK}`);
      if (SHOTS) await page.screenshot({ path: `${SHOTS}/phone-wifi-${ui2 ? 'ui2-light' : 'classic-dark'}.png` });
      expect(phone.errors).toEqual([]);
    });

    test('a weak speaker says so in words, and this one on its card', async ({ phone }) => {
      const page = await boot(phone, ui2, { self: wifi('GOOD_SIGNAL'), peers: { '192.0.2.52': wifi('POOR_SIGNAL') } });
      await page.locator('#dev').click();
      await expect(row(page, 'Bedroom').locator('.wifi-weak')).toBeVisible();
      await expect(row(page, 'Bedroom')).toHaveAccessibleName(`Bedroom ${WEAK}`);
      // Not known: no symbol, and the row is as it was.
      await expect(row(page, 'Kitchen').locator('.wifi-sym')).toHaveCount(0);
      await expect(row(page, 'Kitchen')).toHaveText('Kitchen');
      const heights = await page.locator('#peers a.peer').evaluateAll((els) => els.map((e) => e.getBoundingClientRect().height));
      expect(Math.min(...heights)).toBeGreaterThanOrEqual(44);

      await page.locator(ui2 ? '#tabSpeakers' : '#tabMore').click();
      await expect(page.locator('#wifiLine')).toBeVisible();
      await expect(page.locator('#wifiLine')).toHaveText('Wi-Fi signal: good');
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
    });

    for (const scale of ['', '3']) {
      test(`the symbol does not wrap the names, text size ${scale || 'normal'}`, async ({ phone }) => {
        const heightOf = () => phone.page.evaluate(() => [document.getElementById('devName'), ...document.querySelectorAll('#peers .pname')].map((e) => e.getBoundingClientRect().height));
        await boot(phone, ui2, { self: {}, peers: {} }, { scale });
        await phone.page.locator('#dev').click();
        const without = await heightOf();
        const page = await boot(phone, ui2, undefined, { scale });
        await page.locator('#dev').click();
        await expect(page.locator('#dev .wifi-sym')).toBeVisible();
        expect(await heightOf()).toEqual(without);
      });
    }

    for (const [what, override] of [['404', { status: 404, body: 'not found' }], ['its own page', { body: '<html></html>', contentType: 'text/html' }]]) {
      test(`an older agent that answers ${what} leaves the page as it was`, async ({ phone }) => {
        const page = await boot(phone, ui2, undefined, { overrides: { '/api/wifi': override } });
        await page.locator('#dev').click();
        await expect(row(page, 'Kitchen')).toBeVisible();
        await expect(page.locator('.wifi-sym')).toHaveCount(0);
        await expect(page.locator('#dev')).not.toHaveAttribute('aria-describedby', /.*/);
        await expect(page.locator('#wifiLine')).toBeHidden();
      });
    }
  });
}
