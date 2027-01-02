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

// The mark before the status word leaves no space behind where it is not shown:
// in standby, on a 320 px phone and at the largest text size.
const STANDBY = '<?xml version="1.0" encoding="UTF-8"?><nowPlaying deviceID="A1B2C3D4E5F6" source="STANDBY">'
  + '<ContentItem source="STANDBY" isPresetable="false"/></nowPlaying>';
for (const [what, width, scale, standby] of [['standby', 390, '', true], ['playing, 320 px', 320, '', false], ['playing, largest text', 390, '3', false], ['playing, largest text, 320 px', 320, '3', false]]) {
  test(`an engine without a flex gap starts the status word under the name: ${what}`, async ({ phone }) => {
    const { page, handler } = phone;
    await page.setViewportSize({ width, height: 844 });
    handler.options.wifi = { self: { signal: 'EXCELLENT_SIGNAL', link: 'wifi' } };
    if (standby) handler.options.overrides = { '/api/status': { contentType: 'application/xml', body: STANDBY } };
    if (scale) await page.addInitScript((v) => { try { localStorage.setItem('a11yScale', v); } catch (e) { /* none */ } }, scale);
    await openOld(page);
    await expect(page.locator('#dev')).toHaveClass(/has-wifi/);
    await expect(page.locator('#u2Status')).toHaveText(standby ? 'Standby' : 'Playing');
    if (scale) await expect(page.locator('html')).toHaveClass(/a11y-scale-xl/);
    await expect(page.locator('#dev .spk')).toBeHidden();
    if (process.env.E2E_SHOTS) await page.screenshot({ path: `${process.env.E2E_SHOTS}/old-${what.replace(/\W+/g, '-')}.png` });
    const at = await page.evaluate(() => {
      const r = document.createRange(); r.selectNodeContents(document.getElementById('u2Status'));
      const n = document.createRange(); n.selectNodeContents(document.getElementById('devName'));
      const nameEnd = n.getBoundingClientRect().right;
      const w = document.querySelector('#devWifi .wifi-sym').getBoundingClientRect(), t = r.getBoundingClientRect();
      return { lines: r.getClientRects().length, word: t.left, end: t.right, name: document.getElementById('devName').getBoundingClientRect().left, wifi: w.left, nameEnd, arrow: document.querySelector('#dev .chev').getBoundingClientRect().left };
    });
    if (process.env.E2E_FONT !== 'wide') expect(at.lines).toBe(1);
    expect(at.word).toBeCloseTo(at.name, 0);
    expect(at.end).toBeLessThanOrEqual(at.wifi);
    expect(at.nameEnd).toBeLessThanOrEqual(at.arrow);
  });
}

test('a current browser gets none of it', async ({ phone }) => {
  await expect(phone.page.locator('html')).not.toHaveClass(/old-|no-flex-gap/);
  expect(await phone.page.locator('head style').count()).toBe(1);
});

// Chromium before 69 has no margin-inline-start either. What the page writes
// for it has to end in the same margins, paddings and borders as the sheet
// itself: the imitation drops every rule such an engine cannot read, so a copy
// that is missing shows as well as one that wins over a later rule.
function noLineSides() {
  const supports = CSS.supports.bind(CSS);
  CSS.supports = (p, v) => !/^margin-inline-start$/.test(p) && supports(p, v);
  document.addEventListener('DOMContentLoaded', () => {
    const sheet = [...document.querySelectorAll('style')].find((s) => s.textContent.includes('html.old-css.ui2'));
    const cut = sheet.textContent.replace(/(^|[;{\s])(margin|padding|border)-inline(-start|-end)?(-color)?\s*:[^;}]*/g, '$1');
    if (cut === sheet.textContent) throw new Error('nothing to drop');
    sheet.textContent = cut;
  });
}

for (const lang of ['de', 'ar']) for (const layout of ['1', '0']) {
  test.describe(`an engine without the sides of a line, ${lang}, ${layout === '1' ? 'new' : 'classic'} layout`, () => {
    test.use({ phoneLang: lang, phoneGrouped: true, phoneOverrides: {
      '/api/agent/self-update': { body: { state: 'idle', current: 'v1.28.0', latest: 'v1.28.1', available: true } },
      '/api/mobile-beta': { body: { state: 'open', ios: 'https://example.com/ios', android: 'https://example.com/android' } },
    } });
    test('has the same margins, paddings and borders', async ({ phone }) => {
      const { page } = phone;
      await page.addInitScript((v) => { try { localStorage.setItem('str.ui2Preview', v); localStorage.setItem('str.ui2LookSeen', '1'); } catch (e) { /* none */ } }, layout);
      // Three other speakers; the new layout lists this one as well.
      const rows = layout === '1' ? 4 : 3;
      const measure = async () => {
        await page.reload();
        await expect(page.locator('#presets .preset.has-art')).toHaveCount(6);
        // The Wi-Fi symbols come with a later answer and change the speaker card.
        await expect(page.locator('#dev')).toHaveClass(/has-wifi/);
        await expect(page.locator('[data-wifi-of]')).toHaveCount(rows);
        await expect(page.locator('[data-wifi-of] .wifi-sym')).toHaveCount(rows);
        return page.evaluate(() => {
          // A key's reason for not playing, red and amber: the amber one is the
          // only rule that sets the colour of a side by itself.
          const key = document.querySelector('#presets .preset');
          ['other', 'login'].forEach((kind) => {
            const why = document.createElement('div');
            why.id = `why-${kind}`; why.className = 'kbwhy'; why.dataset.kind = kind;
            key.appendChild(why);
          });
          // Every part counts, also one that is hidden now.
          const off = document.createElement('style');
          off.textContent = '#updNote, #appBetaNote { display:flex!important }';
          document.head.appendChild(off);
          const out = {};
          const sides = ['Left', 'Right'];
          [...document.querySelectorAll('body *:not(script)')].forEach((e) => {
            const c = getComputedStyle(e), own = [];
            sides.forEach((s) => own.push(c[`margin${s}`], c[`padding${s}`], c[`border${s}Width`], c[`border${s}Color`]));
            const name = e.id ? `#${e.id}` : `${e.parentElement.id || e.parentElement.className}>${e.tagName}.${e.className}`;
            (out[name] ||= new Set()).add(own.join(' '));
          });
          return Object.fromEntries(Object.entries(out).map(([k, v]) => [k, [...v].sort()]));
        });
      };
      await page.addInitScript(oldEngine);
      const known = await measure();
      await page.addInitScript(noLineSides);
      const unknown = await measure();
      expect(Object.keys(known).length).toBeGreaterThan(200);
      expect(known['#why-login']).not.toEqual(known['#why-other']);
      const differ = Object.keys(known).filter((k) => unknown[k] && unknown[k].join() !== known[k].join()).map((k) => `${k}: ${known[k]} -> ${unknown[k]}`);
      expect(differ).toEqual([]);
    });
  });
}
