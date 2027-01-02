// phone-arabic: with Arabic the whole phone page runs from the right to the
// left, and back with any other language. Player buttons, the track's time
// line and the keys 1 to 6 keep their place.
//
//   E2E_PORT=4247 npx playwright test specs/phone-arabic.spec.mjs --project=phone

import { test, expect } from '../fixtures.mjs';

const TABS = ['Play', 'Browse', 'Speakers', 'More'];
const box = (page, sel) => page.locator(sel).first().boundingBox();
const end = (b) => b.x + b.width;
const pick = (page, lang) => page.evaluate((l) => {
  const s = document.getElementById('langPick');
  s.value = l;
  s.dispatchEvent(new Event('change'));
}, lang);
const playsFile = { '/api/position': { body: { ok: true, positionSec: 60, durationSec: 240, seekable: true } } };

// The new layout is a stored choice here: the fixture stores the language only
// together with one.
async function open(page, layout = 'new', scale = '') {
  await page.evaluate(([l, s]) => {
    localStorage.setItem('str.ui2Preview', l === 'new' ? '1' : '0');
    if (s) localStorage.setItem('a11yScale', s);
  }, [layout, scale]);
  await page.reload();
  await expect(page.locator('#presets .preset.has-art')).toHaveCount(6);
}

for (const layout of ['new', 'classic']) {
  test.describe(`${layout} layout`, () => {
    test.use({ phoneLang: 'en', phoneGrouped: true, phoneRow2: true });

    test('the page turns around for Arabic and back', async ({ phone }) => {
      const { page } = phone;
      const html = page.locator('html');
      await open(page, layout);
      await expect(html).toHaveAttribute('dir', 'ltr');
      const order = async () => {
        const [play, more, aa, logo] = [await box(page, '#tabPlay'), await box(page, '#tabMore'), await box(page, '#a11yTrigger'), await box(page, 'header img')];
        return { tabs: Math.sign(more.x - play.x), header: Math.sign(aa.x - logo.x) };
      };
      const keys = () => page.locator('#presets .preset').evaluateAll((l) => l.map((k) => { const r = k.getBoundingClientRect(); return [Math.round(r.left), k.dataset.slot]; }));
      const before = { order: await order(), keys: await keys() };
      expect(before.order).toEqual({ tabs: 1, header: 1 });

      await pick(page, 'ar');
      await expect(html).toHaveAttribute('dir', 'rtl');
      await expect(html).toHaveAttribute('lang', 'ar');
      expect(await order()).toEqual({ tabs: -1, header: -1 });
      // The keys lie as on the speaker, and so do the player's buttons.
      expect(await keys()).toEqual(before.keys);
      expect((await box(page, '#btnPrev')).x).toBeLessThan((await box(page, '#btnNext')).x);
      // On a key the picture starts at the right, the three dots end at the left.
      const key = await box(page, '#presets .preset'), art = await box(page, '#presets .preset .art'), dots = await box(page, '#presets .preset .ren');
      expect(end(key) - end(art)).toBeLessThan(20);
      expect(dots.x - key.x).toBeLessThan(3);
      // Quieter stands where the slider starts.
      expect((await box(page, '#volDown')).x).toBeGreaterThan(end(await box(page, '#vol')));

      await pick(page, 'de');
      await expect(html).toHaveAttribute('dir', 'ltr');
      expect(await order()).toEqual(before.order);
      expect(await keys()).toEqual(before.keys);
    });

    test.describe('Arabic at 360 px', () => {
      test.use({ phoneLang: 'ar' });
      for (const scale of ['1', '3']) {
        test(`nothing sticks out sideways, text size ${scale}`, async ({ phone }) => {
          const { page } = phone;
          await page.setViewportSize({ width: 360, height: 780 });
          await open(page, layout, scale);
          await expect(page.locator('html')).toHaveAttribute('dir', 'rtl');
          // scrollWidth alone misses what hangs out at the left of a page that
          // runs from the right, so each control is measured as well.
          const out = () => page.evaluate(() => {
            const wide = document.documentElement.scrollWidth - document.documentElement.clientWidth;
            const bad = [...document.querySelectorAll('button, input, select, a, .card')].filter((e) => {
              const r = e.getBoundingClientRect();
              return r.width > 1 && (r.left < -0.5 || r.right > document.documentElement.clientWidth + 0.5);
            }).map((e) => e.id || e.className);
            return { wide, bad };
          });
          for (const tab of TABS) {
            const button = page.locator(`#tab${tab}`);
            if (!await button.isVisible()) continue;
            await button.click();
            await expect(page.locator(`#panel${tab}`)).toBeVisible();
            expect(await out(), tab).toEqual({ wide: 0, bad: [] });
          }
          await page.locator('#tabPlay').click();
          await page.locator('#a11yTrigger').click();
          await expect(page.locator('#a11yMenu')).toBeVisible();
          expect(await out(), 'display menu').toEqual({ wide: 0, bad: [] });
          await page.locator('#a11yTrigger').click();
          await page.locator('#btnKeyActs').click();
          await expect(page.locator('#keyActsMenu')).toBeVisible();
          expect(await out(), 'key menu').toEqual({ wide: 0, bad: [] });
        });
      }
    });
  });
}

for (const lang of ['ar', 'en']) test.describe(`sliders, ${lang}`, () => {
  test.use({ phoneLang: lang, phoneOverrides: playsFile });

  test('volume follows the slider, the time line runs from left to right', async ({ phone, browserName }) => {
    const { page, handler } = phone;
    await open(page);
    const vol = page.locator('#vol');
    const v = await vol.boundingBox();
    const at = (share) => page.mouse.click(v.x + v.width * (lang === 'ar' ? 1 - share : share), v.y + v.height / 2);
    await at(0.2);
    await expect.poll(async () => Number(await vol.inputValue())).toBeLessThan(30);
    await at(0.6);
    await expect.poll(async () => Number(await vol.inputValue())).toBeGreaterThan(50);
    await vol.focus();
    const was = Number(await vol.inputValue());
    // Chromium turns the arrow keys around with the slider, WebKit does not.
    await page.keyboard.press(lang === 'ar' && browserName !== 'webkit' ? 'ArrowLeft' : 'ArrowRight');
    await expect.poll(async () => Number(await vol.inputValue())).toBe(was + 1);

    const bar = page.locator('#trackBar');
    await expect(bar).toHaveClass(/seek/);
    expect((await box(page, '#trackEl')).x).toBeLessThan((await box(page, '#trackTot')).x);
    const b = await bar.boundingBox(), fill = await box(page, '#trackFill');
    expect(Math.abs(fill.x - b.x)).toBeLessThan(1.5);
    await page.mouse.move(b.x + b.width * 0.3, b.y + b.height / 2);
    await page.mouse.down();
    await page.mouse.move(b.x + b.width * 0.75, b.y + b.height / 2, { steps: 4 });
    await expect.poll(async () => { const f = await box(page, '#trackFill'); return Math.round(100 * f.width / b.width); }).toBe(75);
    await page.mouse.up();
    await expect.poll(() => handler.calls.filter((c) => c.url.endsWith('/api/seek')).map((c) => JSON.parse(c.body).positionSec)).toEqual([180]);
  });
});

test.describe('names in an Arabic page', () => {
  test.use({ phoneLang: 'ar', phonePlaying: { name: 'Who is it?', loc: 'http://example.com/who', key: '' } });
  test('a Latin name keeps its question mark at its end, and a negative number its sign in front', async ({ phone }) => {
    const { page } = phone;
    await open(page);
    const name = page.locator('#status .now');
    await expect(name).toHaveText('Who is it?');
    const leftOf = (sel, a, b) => page.evaluate(([s, i, j]) => {
      const n = document.createTreeWalker(document.querySelector(s), NodeFilter.SHOW_TEXT).nextNode();
      const x = (k) => { const r = document.createRange(); r.setStart(n, k); r.setEnd(n, k + 1); return r.getBoundingClientRect().left; };
      return x(i) < x(j);
    }, [sel, a, b]);
    expect(await leftOf('#status .now', 0, 9)).toBe(true);
    // It still starts at the right, beside the picture.
    const line = await name.evaluate((e) => { const r = document.createRange(); r.selectNodeContents(e); return e.getBoundingClientRect().right - r.getBoundingClientRect().right; });
    expect(line).toBeLessThan(2);
    await page.locator('#tabSpeakers').click();
    await expect(page.locator('#bassval')).toHaveText(/^-\d/);
    expect(await leftOf('#bassval', 0, 1)).toBe(true);
  });
});

test.describe('stereo pair in an Arabic page', () => {
  test.use({ phoneLang: 'ar' });
  test('the left speaker is picked on the left', async ({ phone }) => {
    const { page, handler } = phone;
    handler.options.stereo = { log: [], peers: {}, self: {
      supported: true, canPair: true, ip: '192.0.2.50', deviceID: 'AABBCCDDEE01',
      candidates: [{ name: 'Kitchen', ip: '192.0.2.51', url: 'http://192.0.2.51:8888/', deviceID: 'AABBCCDDEE02' }],
    } };
    await open(page);
    await page.locator('#tabSpeakers').click();
    await page.locator('#stereoCard .btn').click();
    const sides = page.locator('#stereoCard [aria-labelledby="stpSide"] .btn');
    const left = await sides.filter({ hasText: await page.evaluate(() => window.T.stpL) }).boundingBox();
    const right = await sides.filter({ hasText: await page.evaluate(() => window.T.stpR) }).boundingBox();
    expect(left.x).toBeLessThan(right.x);
  });
});
