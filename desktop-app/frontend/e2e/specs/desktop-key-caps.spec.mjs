// desktop-key-caps (#3042): a key is shown as a small flat key cap with its
// number, as on the speaker's display, and a key pressed twice as two of them
// close together. One shape everywhere: the tiles, the player's line, the tip
// about the second row, "Save to key" and the speaker's Keys page.
//
// Measured in every theme and in the largest text: the caps are square and of
// one shape, the pair reads as one mark, the edge stands out at 3:1 or more,
// nothing cuts a cap, and no tile or row is taller for them.
//
//   E2E_SHOTS=<dir> also saves the whole window of the Music tab and the Keys
//   page in several languages, themes and sizes.

import { test, expect } from '../fixtures.mjs';
import { mergeScenario, speakersScenario } from '../../testkit/scenario.mjs';
import { ROSTER, cover } from '../../testkit/demo-data.mjs';
import { bundle } from '../helpers/i18n.mjs';
import { runFor, settle } from '../helpers/clock.mjs';

const SHOTS = process.env.E2E_SHOTS || '';
const LR = ROSTER.livingRoom;
const ANNA = 'demo00account00id000001';
const radio = (slot, name, letter, color) => ({ slot, name, type: 'radio', stream_url: `http://${LR.host}:8888/stream/${slot}`, art: cover(letter, color), bitrate: 128 });
const KEYS = [
  radio(1, 'Regionalradio Nordwest', 'R', '#c4302b'), radio(2, 'Best Of Rock.FM', 'B', '#1b2636'), radio(3, 'Nachrichten rund um die Uhr', 'N', '#2a6f97'),
  { slot: 4, name: 'Jazz in the evening', type: 'spotify', stream_url: '', uri: 'spotify:playlist:37i9dQZF1DXdemo000001', account: ANNA, art: cover('J', '#7b2cbf') },
  radio(5, 'Radio Paradise', 'P', '#e07a00'), radio(6, 'FIP', 'F', '#d62246'),
  radio(7, 'Klassik am Morgen, Konzertmitschnitte', 'K', '#0b6e4f'),
  { slot: 8, name: 'Dinner with friends and family', type: 'spotify', stream_url: '', uri: 'spotify:playlist:37i9dQZF1DXdemo000002', account: ANNA, art: cover('D', '#3d348b') },
  radio(9, 'Kulturwelle', 'H', '#5f0f40'), radio(10, 'Kinderradio', 'G', '#0a7a7c'), radio(12, 'Jazz Lounge', 'L', '#8a4b08'),
];
const INFO = { account: 'demo00account00id000002', canRecall: true, product: 'premium', blockedAccounts: [{ account: ANNA, kind: 'loginRejected' }] };
const SCENARIO = mergeScenario(speakersScenario(), {
  playing: { livingRoom: 'PLAY_STATE' }, zones: { livingRoom: null }, presets: { livingRoom: KEYS }, bindings: { SpotifyNowPlaying: { value: INFO } },
});

// readCaps measures every key mark in sight under sel, in the page's own pixels.
const readCaps = (page, sel) => page.evaluate((s) => {
  const rgb = (layers) => {
    const x = document.createElement('canvas').getContext('2d', { willReadFrequently: true });
    for (const c of layers) { x.fillStyle = c; x.fillRect(0, 0, 1, 1); }
    return [...x.getImageData(0, 0, 1, 1).data].slice(0, 3);
  };
  const lum = (c) => c.map((v) => { const n = v / 255; return n <= 0.03928 ? n / 12.92 : ((n + 0.055) / 1.055) ** 2.4; })
    .reduce((sum, v, i) => sum + v * [0.2126, 0.7152, 0.0722][i], 0);
  const ratio = (a, b) => { const [hi, lo] = [lum(a), lum(b)].sort((p, q) => q - p); return (hi + 0.05) / (lo + 0.05); };
  const under = (el) => {
    const layers = [];
    for (let e = el; e; e = e.parentElement) layers.unshift(getComputedStyle(e).backgroundColor);
    return ['#fff', ...layers];
  };
  const clippedBy = (el) => {
    const r = el.getBoundingClientRect();
    for (let e = el.parentElement; e && e !== document.body; e = e.parentElement) {
      const st = getComputedStyle(e);
      if (st.overflowX === 'visible' && st.overflowY === 'visible') continue;
      const b = e.getBoundingClientRect();
      // A page that scrolls is no cut.
      if (/auto|scroll/.test(st.overflowY)) break;
      if (r.top < b.top - 0.5 || r.bottom > b.bottom + 0.5 || r.left < b.left - 0.5 || r.right > b.right + 0.5) return e.className || e.id;
    }
    return '';
  };
  const zoom = parseFloat(getComputedStyle(document.body).zoom) || 1;
  return [...document.querySelectorAll(`${s} .kcaps`)].filter((k) => k.getClientRects().length).map((k) => {
    const caps = [...k.children];
    const box = caps.map((c) => c.getBoundingClientRect());
    const st = getComputedStyle(caps[0]);
    const font = parseFloat(st.fontSize);
    const bg = under(caps[0]);
    return {
      text: caps.map((c) => c.textContent).join(''),
      twice: caps.length === 2,
      dir: getComputedStyle(k).direction,
      font,
      w: box.map((b) => b.width / zoom / font),
      h: box.map((b) => b.height / zoom / font),
      radius: parseFloat(st.borderTopLeftRadius) / font,
      line: parseFloat(st.borderTopWidth),
      weight: st.fontWeight,
      gap: caps.length === 2 ? (box[1].left - box[0].right) / zoom : null,
      sameLine: box.every((b) => Math.abs(b.top - box[0].top) < 0.5),
      edge: ratio(rgb([...bg, st.borderTopColor]), rgb(bg)),
      digit: ratio(rgb([...bg, st.color]), rgb(bg)),
      cut: caps.map(clippedBy).find(Boolean) || '',
    };
  });
}, sel);

function expectCaps(marks, where) {
  expect(marks.length, where).toBeGreaterThan(0);
  for (const m of marks) {
    const at = `${where}: ${JSON.stringify(m)}`;
    expect(m.text, at).toMatch(m.twice ? /^([1-6])\1$/ : /^[1-6]$/);
    for (const v of [...m.w, ...m.h]) expect(Math.abs(v - 1.36), at).toBeLessThan(0.08);
    expect(m.radius, at).toBeCloseTo(0.27, 1);
    expect(m.weight, at).toBe('600');
    expect(m.sameLine, at).toBe(true);
    if (m.twice) {
      expect(m.gap, at).toBeGreaterThan(0);
      expect(m.gap, at).toBeLessThanOrEqual(2);
    }
    expect(m.edge, at).toBeGreaterThanOrEqual(3);
    expect(m.digit, at).toBeGreaterThanOrEqual(4.5);
    expect(m.cut, at).toBe('');
    expect(m.dir, at).toBe('ltr');
  }
}

// The heights of the boxes at sel, with the caps and with the words they stand
// for ("Key 3", "Key 33") in their place.
const heights = (page, sel, words) => page.evaluate(([s, w]) => {
  const of = () => [...document.querySelectorAll(s)].map((e) => Math.round(e.getBoundingClientRect().height * 10) / 10);
  const caps = of();
  const all = [...document.querySelectorAll(`${s} .kcaps`)];
  const back = all.map((k) => {
    const plain = document.createElement('span');
    plain.textContent = w.replace('{{n}}', k.textContent);
    k.replaceWith(plain);
    return () => plain.replaceWith(k);
  });
  const text = of();
  back.forEach((f) => f());
  return { caps, text };
}, [sel, words]);

async function expectNotTaller(page, sel, where, locale = 'en') {
  const h = await heights(page, sel, bundle(locale)['preset.key']);
  expect(h.caps.length, where).toBeGreaterThan(0);
  h.caps.forEach((v, i) => expect(v, `${where}: ${JSON.stringify(h)}`).toBeLessThanOrEqual(h.text[i] + 0.6));
}

const tab = (page, n) => page.locator(`#presetRowTab${n}`);

async function playTwice(page) {
  await page.evaluate(([host, key]) => {
    window.__strMock.state.item[host] = { source: 'LOCAL_INTERNET_RADIO', location: key.stream_url, name: key.name, art: '' };
  }, [LR.host, KEYS[6]]);
}

async function openKeysPage(page) {
  await page.locator('#ui2Tabs .ui2-nav-item[data-view="speakers"]').click();
  await page.locator('#ui2SpkAll').click();
  await page.locator(`#view-speakers .spl-open[data-host="${LR.host}"]`).click();
  await page.locator('#ui2SpkTab-keys').click();
  await expect(page.locator('#ui2KeyEditor .kae-key[data-slot="8"]')).toBeVisible();
}

const CASES = [
  { theme: 'light', appLocale: 'en', scale: '1' },
  { theme: 'dark', appLocale: 'de', scale: '1' },
  { theme: 'contrast', appLocale: 'pl', scale: '1' },
  { theme: 'dark', appLocale: 'ar', scale: '1' },
  { theme: 'light', appLocale: 'de', scale: '3' },
];

for (const c of CASES) {
  test.describe(`${c.appLocale}, ${c.theme}, text size ${c.scale}`, () => {
    test.use({ ui2: true, fakeClock: true, ...c, viewport: { width: 1000, height: 536 }, scenario: SCENARIO });

    test('every key mark is the same small cap, two for a key pressed twice', async ({ app }) => {
      test.setTimeout(90_000);
      const { page } = app;
      const b = bundle(c.appLocale);
      await settle(page, 9_000);
      await playTwice(page);
      await runFor(page, 16_000);
      await expect(page.locator('#ui2Player .now-key')).toHaveAttribute('title', b['preset.row2.nowKeyTitle'].replace('{{n}}', '1'));
      const all = [];
      const check = async (sel, where) => {
        const marks = await readCaps(page, sel);
        expectCaps(marks, where);
        all.push(...marks);
        return marks;
      };
      const player = await check('#ui2Player', 'the player');
      expect(player.map((m) => m.text)).toEqual(['11']);

      const once = await check('#presets', 'tiles, pressed once');
      expect(once.map((m) => m.text)).toEqual(['1', '2', '3', '4', '5', '6']);
      await expectNotTaller(page, '#presets .preset', 'tiles, pressed once', c.appLocale);
      await expect(page.locator('#presets .preset .num .visually-hidden').first()).toHaveText(b['preset.key'].replace('{{n}}', '1'));

      await tab(page, 2).click();
      const twice = await check('#presets', 'tiles, pressed twice');
      expect(twice.map((m) => m.text)).toEqual(['11', '22', '33', '44', '55', '66']);
      await expectNotTaller(page, '#presets .preset', 'tiles, pressed twice', c.appLocale);
      await expect(page.locator('#presets .preset .num .visually-hidden').first()).toHaveText(b['preset.row2.keyPress'].replace('{{n}}', '1'));
      await check('.preset-row2-intro', 'the tip about the second row');

      await openKeysPage(page);
      const editor = await check('#ui2KeyEditor', 'the Keys page');
      expect(editor.filter((m) => m.twice).length).toBeGreaterThanOrEqual(6);
      await expectNotTaller(page, '#ui2KeyEditor .kae-key', 'the Keys page', c.appLocale);

      // One shape: single and double caps share corner, line and proportions.
      for (const k of ['line', 'weight']) expect([...new Set(all.map((m) => m[k]))], k).toHaveLength(1);
    });
  });
}

test.describe('"Save to key"', () => {
  test.use({ ui2: false, scenario: { presets: { livingRoom: KEYS } } });

  test('shows the same caps on both rows', async ({ app }) => {
    const { page } = app;
    await page.locator('#topBtn').click();
    await page.locator('#searchResults .result-row .pick').first().click();
    await expect(page.locator('#pickGrid .pick-slot').first()).toBeVisible();
    expectCaps(await readCaps(page, '#pickGrid'), 'pressed once');
    await expectNotTaller(page, '#pickGrid .pick-slot', 'pressed once');
    await page.locator('#pickRowTab2').click();
    const twice = await readCaps(page, '#pickModal');
    expectCaps(twice, 'pressed twice');
    expect(twice.filter((m) => m.twice).length).toBeGreaterThanOrEqual(6);
    await expectNotTaller(page, '#pickGrid .pick-slot', 'pressed twice');
  });
});

test.describe('the whole window, for a look', () => {
  test.skip(!SHOTS, 'only with E2E_SHOTS');
  const LOOKS = ['en', 'de', 'ar', 'pl'].flatMap((appLocale) => [
    { appLocale, theme: 'light', scale: '1', size: [1240, 740] },
    { appLocale, theme: 'dark', scale: '1', size: [1000, 536] },
    { appLocale, theme: 'contrast', scale: '1', size: [1240, 740] },
    { appLocale, theme: 'dark', scale: '3', size: [1240, 740] },
    { appLocale, theme: 'light', scale: '3', size: [1000, 536] },
  ]);
  for (const { size: [width, height], ...l } of LOOKS) {
    test.describe(`${l.appLocale} ${l.theme} ${l.scale} ${width}`, () => {
      test.use({ ui2: true, ...l, viewport: { width, height }, scenario: SCENARIO });
      test('shots', async ({ app }) => {
        test.setTimeout(120_000);
        const { page } = app;
        const save = async (name) => {
          await page.mouse.move(2, 2);
          await expect.poll(() => page.evaluate(() => document.getAnimations().filter((a) => a.playState === 'running' && a.effect.getTiming().iterations !== Infinity).length)).toBe(0);
          await page.screenshot({ path: `${SHOTS}/${l.appLocale}-${l.theme}-${l.scale}-${width}-${name}.png`, animations: 'disabled' });
        };
        await playTwice(page);
        await expect(page.locator('#ui2Player .now-key .kcaps > span')).toHaveCount(2, { timeout: 20_000 });
        await save('music-once');
        await tab(page, 2).click();
        await save('music-twice');
        await openKeysPage(page);
        await page.locator('#ui2KeyEditor .kae-key[data-slot="9"]').click();
        await page.locator('#ui2KeyEditor .kae-row-label').first().evaluate((e) => {
          const main = document.getElementById('ui2Main');
          main.scrollTop += e.getBoundingClientRect().top - main.getBoundingClientRect().top - 20;
        });
        await save('keys');
      });
    });
  }
});
