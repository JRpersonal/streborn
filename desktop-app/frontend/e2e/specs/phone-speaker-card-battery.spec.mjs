// phone-speaker-card-battery: the speaker card of a Portable. Its battery
// shows while it runs low without the power supply. It stands on a line of its
// own on a phone, so the name, the status word and the icons keep their room at
// every width and text size, in both layouts.
//
//   E2E_PORT=4239 npx playwright test specs/phone-speaker-card-battery.spec.mjs --project=phone
//   E2E_SHOTS=<dir> saves a picture of the whole page of every case.

import { test, expect } from '../fixtures.mjs';
import { PHONE } from '../../testkit/demo-data.mjs';

const STANDBY = '<?xml version="1.0" encoding="UTF-8"?><nowPlaying deviceID="A1B2C3D4E5F6" source="STANDBY">'
  + '<ContentItem source="STANDBY" isPresetable="false"/></nowPlaying>';
const LONG = 'Wohnzimmer Obergeschoss SoundTouch 30 Stereo';
const WIDTHS = [320, 341, 360, 390, 412, 441, 461, 480, 599, 660, 760, 820];

// An engine without inset, as in phone-old-webview.
function oldEngine() {
  const supports = CSS.supports.bind(CSS);
  CSS.supports = (p, v) => !/^(inset|accent-color)$/.test(p) && supports(p, v);
}

async function open(phone, { ui2, scale = 1, playing = true, battery = '15,battery', theme = 'light', name = '', old = false }) {
  const { page, handler } = phone;
  handler.options.wifi = { self: { signal: 'EXCELLENT_SIGNAL', link: 'wifi' }, peers: {} };
  handler.options.battery = battery;
  handler.options.overrides = { '/api/status': { contentType: 'application/xml', body: playing ? PHONE.STATUS_PLAYING : STANDBY } };
  if (name) handler.options.overrides['/api/box/settings'] = { body: { ...PHONE.SETTINGS, info: { ...PHONE.SETTINGS.info, name } } };
  await page.addInitScript(([on, s, th]) => {
    try { localStorage.setItem('str.ui2Preview', on ? '1' : '0'); localStorage.setItem('a11yScale', String(s)); localStorage.setItem('a11yTheme', th); } catch (e) { /* none */ }
  }, [ui2, scale, theme]);
  if (old) await page.addInitScript(oldEngine);
  await page.reload();
  await expect(page.locator('#dev')).toHaveClass(/haspeers.*has-wifi|has-wifi.*haspeers/);
  await expect(page.locator('#battLine')).toHaveText(`Battery ${battery.split(',')[0]}%`);
  if (name) await expect(page.locator('#devName')).toHaveText(name);
  if (playing) await expect(page.locator('#dev')).toHaveClass(/playing/);
  return page;
}

// Every part of the header that is seen, text line by line, and what lies over
// what. The line boxes of two text lines may touch by a pixel.
const look = (page) => page.evaluate(() => {
  const parts = [], lines = {}, text = (id) => { const r = document.createRange(); r.selectNodeContents(document.getElementById(id)); return [...r.getClientRects()].filter((c) => c.width); };
  const q = { mark: '#dev .spk', wifi: '#devWifi .wifi-sym', arrow: '#dev .chev', count: '#devCnt', battery: '#batt', power: '#powerBtn', aa: '#a11yTrigger', logo: 'header img', brand: 'header .brand' };
  for (const [k, s] of Object.entries(q)) { const e = document.querySelector(s), c = e && e.getBoundingClientRect(); if (c && c.width) parts.push([k, c]); }
  for (const [k, id] of [['name', 'devName'], ['status', 'u2Status']]) {
    const rs = text(id); lines[k] = new Set(rs.map((c) => Math.round(c.top))).size; rs.forEach((c) => parts.push([k, c]));
  }
  const over = [];
  parts.forEach(([a, x], i) => parts.slice(i + 1).forEach(([b, y]) => {
    if (a !== b && Math.min(x.right, y.right) - Math.max(x.left, y.left) > 0.5 && Math.min(x.bottom, y.bottom) - Math.max(x.top, y.top) > 1.5) over.push(`${a} over ${b}`);
  }));
  const t = document.getElementById('devName').firstChild, r = document.createRange();
  const broken = [...t.data.matchAll(/\S+/g)].filter((m) => { r.setStart(t, m.index); r.setEnd(t, m.index + m[0].length); return r.getClientRects().length > 1; }).map((m) => m[0]);
  const card = document.getElementById('dev').getBoundingClientRect(), batt = document.getElementById('batt').getBoundingClientRect(), head = document.querySelector('header').getBoundingClientRect();
  return {
    over, lines, broken, sideways: document.documentElement.scrollWidth - window.innerWidth, battery: batt.width > 0,
    inCard: batt.left >= card.left && batt.right <= card.right && batt.top >= card.top && batt.bottom <= card.bottom,
    inHead: batt.left >= head.left && batt.right <= head.right + 0.5 && batt.bottom <= head.bottom,
    percent: document.getElementById('battPct').getBoundingClientRect().width,
  };
});

for (const ui2 of [true, false]) {
  for (const scale of [1, 2, 3]) {
    for (const playing of [true, false]) {
      test(`${ui2 ? 'current' : 'classic'} layout, text size ${scale}, ${playing ? 'playing' : 'standby'}: everything on the card of a Portable fits`, async ({ phone }) => {
        const page = await open(phone, { ui2, scale, playing });
        for (const battery of ['15,battery', '15,charging', '100,mains']) {
          phone.handler.options.battery = battery;
          await page.evaluate(() => window.refreshStatus());
          const low = battery === '15,battery';
          await expect(page.locator('#batt'))[low ? 'toBeVisible' : 'toBeHidden']();
          for (const width of WIDTHS) {
            await page.setViewportSize({ width, height: 844 });
            const at = `${battery} at ${width} px`, s = await look(page);
            expect(s.over, at).toEqual([]);
            expect(s.sideways, at).toBeLessThanOrEqual(0);
            expect(s.battery, at).toBe(low);
            if (low) {
              expect(s.percent, at).toBeGreaterThan(15);
              expect(s.inHead, at).toBe(true);
              if (ui2) expect(s.inCard, at).toBe(width < 760);
            }
            // The widest test font has no room for a whole word everywhere.
            if (process.env.E2E_FONT !== 'wide') {
              if (ui2) expect(s.lines.status, at).toBe(1);
              expect(s.broken, at).toEqual([]);
            }
            if (process.env.E2E_SHOTS && low) await page.screenshot({ path: `${process.env.E2E_SHOTS}/${ui2 ? 'current' : 'classic'}-${scale}-${playing ? 'playing' : 'standby'}-${width}.png` });
          }
        }
      });
    }
  }
}

for (const scale of [2, 3]) {
  test(`classic layout, text size ${scale}: a long name keeps its words whole and no icon touches it`, async ({ phone }) => {
    const page = await open(phone, { ui2: false, scale, name: LONG });
    for (const width of [412, 441, 461, 480, 520, 599]) {
      await page.setViewportSize({ width, height: 844 });
      const s = await look(page);
      expect(s.over, `${width} px`).toEqual([]);
      if (process.env.E2E_FONT !== 'wide') expect(s.broken, `${width} px`).toEqual([]);
    }
  });
}

for (const battery of ['15,battery', '100,mains']) {
  test(`an old web view: the Wi-Fi symbol stays below a long name, ${battery}`, async ({ phone }) => {
    const page = await open(phone, { ui2: true, name: LONG, battery, old: true });
    await expect(page.locator('html')).toHaveClass(/old-css/);
    for (const width of WIDTHS) {
      await page.setViewportSize({ width, height: 844 });
      expect((await look(page)).over, `${width} px`).toEqual([]);
    }
  });
}

test('a tap on the battery opens the speaker list like the rest of the card', async ({ phone }) => {
  const page = await open(phone, { ui2: true });
  const b = await page.locator('#battPct').boundingBox();
  await page.mouse.click(b.x + b.width / 2, b.y + b.height / 2);
  await expect(page.locator('#dev')).toHaveAttribute('aria-expanded', 'true');
});

if (process.env.E2E_SHOTS) {
  for (const [what, o, width] of [['current-dark', { ui2: true, theme: 'dark' }, 360], ['classic-dark', { ui2: false, theme: 'dark' }, 390], ['classic-dark-xl', { ui2: false, theme: 'dark', scale: 3 }, 480], ['old-long', { ui2: true, name: LONG, old: true }, 390]]) {
    test(`picture: ${what}`, async ({ phone }) => {
      const page = await open(phone, o);
      await page.setViewportSize({ width, height: 844 });
      await page.screenshot({ path: `${process.env.E2E_SHOTS}/${what}-${width}.png` });
    });
  }
}
