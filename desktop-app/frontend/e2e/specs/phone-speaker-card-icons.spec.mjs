// phone-speaker-card-icons: the two icons on the speaker card (discussion
// #2796). The speaker with sound waves means "plays right now" as in the
// desktop app: green while it plays, gone in standby, paused and offline,
// never the accent red. The arrow is drawn, centred and large enough to read
// as an arrow.

import { test, expect } from '../fixtures.mjs';
import { PHONE } from '../../testkit/demo-data.mjs';
import { playingMarkSVG } from '../../src/speakericon.js';

const STANDBY = '<?xml version="1.0" encoding="UTF-8"?><nowPlaying deviceID="A1B2C3D4E5F6" source="STANDBY">'
  + '<ContentItem source="STANDBY" isPresetable="false"/></nowPlaying>';
const PAUSED = PHONE.STATUS_PLAYING.replace('PLAY_STATE', 'PAUSE_STATE');

async function boot(phone, { ui2, theme, width, status = PHONE.STATUS_PLAYING }) {
  const { page, handler } = phone;
  await page.setViewportSize({ width, height: 844 });
  handler.options.wifi = { self: { signal: 'EXCELLENT_SIGNAL', link: 'wifi' } };
  handler.options.overrides = { '/api/status': { contentType: 'application/xml', body: status } };
  await page.addInitScript(([on, th]) => {
    try { localStorage.setItem('str.ui2Preview', on ? '1' : '0'); localStorage.setItem('a11yTheme', th); } catch (e) { /* none */ }
  }, [ui2, theme]);
  await page.reload();
  await expect(page.locator('#presets .preset.has-art')).toHaveCount(6);
  await expect(page.locator('#dev')).toHaveClass(/haspeers/);
  await expect(page.locator('#dev')).toHaveClass(/has-wifi/);
  return page;
}

async function answer(phone, body) {
  phone.handler.options.overrides = { ...phone.handler.options.overrides, '/api/status': body ? { contentType: 'application/xml', body } : { abort: true } };
  await phone.page.evaluate(async () => { await window.refreshStatus(); await window.refreshStatus(); });
}

for (const ui2 of [true, false]) {
  for (const theme of ['light', 'dark']) {
    const look = `${ui2 ? 'current' : 'classic'} layout, ${theme}`;

    test(`${look}: the speaker icon shows only while it plays, in green`, async ({ phone }) => {
      const page = await boot(phone, { ui2, theme, width: 600, status: STANDBY });
      const mark = page.locator('#dev .spk');
      await expect(mark).toBeHidden();
      const nameAt = (await page.locator('#devName').boundingBox()).x;
      await answer(phone, PHONE.STATUS_PLAYING);
      await expect(mark).toBeVisible();
      const c = await page.evaluate(() => {
        const probe = (v) => { const e = document.createElement('i'); e.style.color = `var(${v})`; document.body.append(e); const r = getComputedStyle(e).color; e.remove(); return r; };
        return { mark: getComputedStyle(document.querySelector('#dev .spk')).color, green: probe('--kbgreen'), accent: probe('--accent') };
      });
      expect(c.mark).toBe(c.green);
      expect(c.mark).not.toBe(c.accent);
      // The name stays where it is when the music starts.
      if (ui2) expect((await page.locator('#devName').boundingBox()).x).toBe(nameAt);
      for (const body of [PAUSED, STANDBY, PHONE.STATUS_PLAYING, null]) {
        await answer(phone, body);
        await expect(mark)[body === PHONE.STATUS_PLAYING ? 'toBeVisible' : 'toBeHidden']();
      }
    });

    for (const width of [320, 390, 1000]) {
      test(`${look}, ${width} px: the arrow is centred, readable and easy to hit`, async ({ phone }) => {
        const page = await boot(phone, { ui2, theme, width });
        const card = await page.locator('#dev').boundingBox();
        const chev = page.locator('#dev .chev');
        const at = await chev.boundingBox();
        expect(at.width).toBeGreaterThanOrEqual(width === 320 ? 16 : 20);
        expect(Math.abs(at.y + at.height / 2 - (card.y + card.height / 2))).toBeLessThan(1);
        expect(at.x + at.width).toBeLessThanOrEqual(card.x + card.width);
        expect(card.height).toBeGreaterThanOrEqual(44);
        // At least as strong as the text beside it.
        expect(await chev.evaluate((e) => getComputedStyle(e).stroke === getComputedStyle(document.getElementById('devName')).color)).toBe(true);
        // The name keeps its words whole, and the card does not grow for it.
        expect(card.height).toBeLessThan(64);
        expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)).toBeLessThanOrEqual(0);
        // A tap on the arrow itself opens the list.
        await page.mouse.click(at.x + at.width / 2, at.y + at.height / 2);
        await expect(page.locator('#dev')).toHaveAttribute('aria-expanded', 'true');
        await expect(page.locator('#u2List')).toBeVisible();
      });
    }
  }
}

test('the phone page and the desktop app draw the same playing mark', async ({ phone }) => {
  const shapes = (html) => [...html.matchAll(/(?:points|d)="([^"]+)"/g)].map((m) => m[1]);
  expect(shapes(await phone.page.locator('#dev .spk').innerHTML())).toEqual(shapes(playingMarkSVG()));
  // Nothing of it is cut off at the edge of its box.
  const box = await phone.page.evaluate((svg) => {
    const d = document.createElement('div'); d.innerHTML = svg; document.body.append(d);
    const b = d.firstChild.getBBox(); d.remove();
    return { x: b.x, r: b.x + b.width };
  }, playingMarkSVG());
  expect(box.x).toBeGreaterThanOrEqual(1);
  expect(box.r).toBeLessThanOrEqual(23);
});
