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

async function boot(phone, { ui2, theme, width, status = PHONE.STATUS_PLAYING, wifi = true, name = '' }) {
  const { page, handler } = phone;
  await page.setViewportSize({ width, height: 844 });
  handler.options.wifi = { self: wifi ? { signal: 'EXCELLENT_SIGNAL', link: 'wifi' } : {}, peers: {} };
  handler.options.overrides = { '/api/status': { contentType: 'application/xml', body: status } };
  if (name) handler.options.overrides['/api/box/settings'] = { body: { ...PHONE.SETTINGS, info: { ...PHONE.SETTINGS.info, name } } };
  await page.addInitScript(([on, th]) => {
    try { localStorage.setItem('str.ui2Preview', on ? '1' : '0'); localStorage.setItem('a11yTheme', th); } catch (e) { /* none */ }
  }, [ui2, theme]);
  await page.reload();
  await expect(page.locator('#presets .preset.has-art')).toHaveCount(6);
  await expect(page.locator('#dev')).toHaveClass(/haspeers/);
  if (wifi) await expect(page.locator('#dev')).toHaveClass(/has-wifi/);
  else await expect(page.locator('#dev')).not.toHaveClass(/has-wifi/);
  if (name) await expect(page.locator('#devName')).toHaveText(name);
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
        expect(at.width).toBeGreaterThanOrEqual(width === 320 || (!ui2 && width <= 480) ? 16 : 20);
        expect(Math.abs(at.y + at.height / 2 - (card.y + card.height / 2))).toBeLessThan(1);
        expect(at.x + at.width).toBeLessThanOrEqual(card.x + card.width);
        expect(card.height).toBeGreaterThanOrEqual(44);
        // At least as strong as the text beside it.
        expect(await chev.evaluate((e) => getComputedStyle(e).stroke === getComputedStyle(document.getElementById('devName')).color)).toBe(true);
        // The name keeps its words whole, and the card does not grow for it.
        if (process.env.E2E_FONT !== 'wide') expect(card.height).toBeLessThan(64);
        expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)).toBeLessThanOrEqual(0);
        // A tap on the arrow itself opens the list.
        await page.mouse.click(at.x + at.width / 2, at.y + at.height / 2);
        await expect(page.locator('#dev')).toHaveAttribute('aria-expanded', 'true');
        await expect(page.locator('#u2List')).toBeVisible();
      });
    }
  }
}

// A long name takes all the room there is; the icons after it keep theirs.
const LONG = 'Wohnzimmer Obergeschoss SoundTouch 30 Stereo';
for (const ui2 of [true, false]) {
  for (const [width, wifi] of [[480, true], [461, true], [441, true], [390, true], [390, false], [360, false], [320, false]]) {
    test(`${ui2 ? 'current' : 'classic'} layout, ${width} px ${wifi ? 'with' : 'without'} Wi-Fi: a long name pushes no icon onto another`, async ({ phone }) => {
      const page = await boot(phone, { ui2, theme: 'light', width, wifi, name: LONG });
      if (process.env.E2E_SHOTS) await page.screenshot({ path: `${process.env.E2E_SHOTS}/long-${ui2 ? 'current' : 'classic'}-${width}-${wifi ? 'wifi' : 'nowifi'}.png` });
      const boxes = await page.evaluate(() => ['#dev .spk', '#devWifi .wifi-sym', '#dev .chev', '#devCnt'].map((q) => {
        const e = document.querySelector(q), b = e && e.getBoundingClientRect();
        return b && b.width ? { q, l: b.left, r: b.right, t: b.top, b: b.bottom } : null;
      }).filter(Boolean));
      const shown = boxes.map((b) => b.q);
      expect(shown).toContain('#dev .chev');
      // The classic pill leaves the mark out beside the Wi-Fi symbol up to 460 px,
      // the current layout on a 320 px phone.
      if (ui2 ? width > 340 : !wifi || width > 460) expect(shown).toContain('#dev .spk');
      if (wifi) expect(shown).toContain('#devWifi .wifi-sym');
      for (const a of boxes) {
        for (const b of boxes) {
          if (a === b) continue;
          expect(a.l < b.r && b.l < a.r && a.t < b.b && b.t < a.b, `${a.q} over ${b.q}`).toBe(false);
        }
      }
      expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)).toBeLessThanOrEqual(0);
      // The icons leave a word of ordinary length whole, except on a 320px phone
      // and in the widest test font, where there is no room for it.
      if (width > 340 && process.env.E2E_FONT !== 'wide') {
        const broken = await page.evaluate(() => {
          const t = document.getElementById('devName').firstChild, r = document.createRange();
          return [...t.data.matchAll(/\S+/g)].filter((m) => { r.setStart(t, m.index); r.setEnd(t, m.index + m[0].length); return r.getClientRects().length > 1; }).map((m) => m[0]);
        });
        expect(broken).not.toContain('Wohnzimmer');
      }
    });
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
