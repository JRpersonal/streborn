// The speaker lists show each speaker's Wi-Fi signal as a small symbol with
// one to three arcs (wifisignal.js): filled arcs are the signal, outlined ones
// the rest, a weak signal also in the warning colour; a speaker on a network
// cable shows a plug; a speaker without a reading (or offline) shows nothing.
//
// The fleet: three signal levels, a cable, a stereo pair whose halves differ
// (its row shows the weaker one), an offline speaker that still has an old
// reading (shows nothing), a Bose original without a reading, and a
// SoundTouch 30 reached on :17008: a coprocessor speaker, whose /networkInfo
// shows its Wi-Fi chip as a cable, with the class the app read from the
// firmware's /netStats (desktop-app/wifisignal.go). It shows arcs, not a plug.
//
//   E2E_PORT=4187 npx playwright test specs/desktop-wifi-signal.spec.mjs --project=desktop

import { test, expect } from '../fixtures.mjs';
import { settle } from '../helpers/clock.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';
import { en } from '../helpers/i18n.mjs';

const LONG = 'Bedroom upstairs next to the big wardrobe';
const PAIR = {
  stereo: {
    id: 'pair-terrace', masterDeviceID: ROSTER.terraceLeft.deviceID, name: 'Terrace',
    members: [
      { deviceID: ROSTER.terraceLeft.deviceID, ip: ROSTER.terraceLeft.host, role: 'LEFT' },
      { deviceID: ROSTER.terraceRight.deviceID, ip: ROSTER.terraceRight.host, role: 'RIGHT' },
    ],
  },
};
const wifi = (wifiSignal) => ({ wifiSignal, wifiLink: 'wifi' });
const SCENARIO = {
  boxes: ['livingRoom', 'bedroom', 'dining', 'hall', 'terraceLeft', 'terraceRight', 'office', 'kitchen', 'oldAgent'],
  current: 'livingRoom',
  playing: { livingRoom: 'PLAY_STATE', bedroom: 'STANDBY' },
  zones: { terraceLeft: PAIR, terraceRight: PAIR },
  boxPatches: {
    livingRoom: wifi('EXCELLENT_SIGNAL'),
    bedroom: { ...wifi('GOOD_SIGNAL'), name: LONG, friendlyName: LONG },
    dining: wifi('MARGINAL_SIGNAL'),
    hall: { wifiLink: 'wired' },
    terraceLeft: wifi('EXCELLENT_SIGNAL'),
    terraceRight: wifi('POOR_SIGNAL'),
    // Offline: its last reading is not what it has now.
    office: wifi('EXCELLENT_SIGNAL'),
    // A coprocessor SoundTouch 30 on :17008, current agent: Wi-Fi from /netStats.
    oldAgent: { ...wifi('GOOD_SIGNAL'), model: 'SoundTouch 30', port: 17008, version: 'v1.0.19', build: '2026-10-23' },
  },
};

// What each row is expected to show: data-wifi, filled arcs, words.
const EXPECT = [
  [ROSTER.livingRoom, '3', 3, en('wifi.strong'), `${en('wifi.strong')}\n${en('wifi.reports', { word: en('signal.excellent') })}`],
  [ROSTER.bedroom, '2', 2, en('wifi.medium'), `${en('wifi.medium')}\n${en('wifi.reports', { word: en('signal.good') })}`],
  [ROSTER.dining, '1', 1, en('wifi.weak'), `${en('wifi.weak')}\n${en('wifi.reports', { word: en('signal.marginal') })}`],
  [ROSTER.hall, 'wired', 0, en('wifi.wired'), en('wifi.wired')],
  [ROSTER.oldAgent, '2', 2, en('wifi.medium'), `${en('wifi.medium')}\n${en('wifi.reports', { word: en('signal.good') })}`],
  // The pair's row is its master's; it shows the weaker half and says so.
  [ROSTER.terraceLeft, '1', 1, en('wifi.weak'), `${en('wifi.weak')}\n${en('wifi.reports', { word: en('signal.poor') })}\n${en('wifi.pairWeakest')}`],
];
const NONE = [ROSTER.office, ROSTER.kitchen];

const pick = (page, b) => page.locator(`#ui2SpkLists .ui2-spk-pick[data-host="${b.host}"]`);

async function listShown(page) {
  await settle(page, 10_000);
  await expect(pick(page, ROSTER.livingRoom).locator('.ui2-spk-wifi')).toHaveCount(1);
}

async function shot(page, loc, name) {
  if (!process.env.E2E_SHOTS) return;
  await page.mouse.move(0, 0);
  await loc.screenshot({ path: `${process.env.E2E_SHOTS}/${name}.png` });
}

// The colour a CSS custom property resolves to, as getComputedStyle reports.
const tokenColor = (page, token) => page.evaluate((tok) => {
  const d = document.createElement('span');
  d.style.color = `var(${tok})`;
  document.querySelector('#ui2SpkLists').appendChild(d);
  const c = getComputedStyle(d).color;
  d.remove();
  return c;
}, token);

test.describe('UI 2.0 sidebar', () => {
  test.use({ ui2: true, fakeClock: true, scenario: SCENARIO });

  test('1. every row shows its level as filled and outlined arcs, with words for hover and screen readers', async ({ app }) => {
    const { page } = app;
    await listShown(page);
    for (const [b, data, filled, words, title] of EXPECT) {
      const p = pick(page, b);
      const sym = p.locator('.ui2-spk-name .ui2-spk-wifi');
      await expect(sym, b.friendlyName).toHaveAttribute('data-wifi', data);
      await expect(sym).toHaveAttribute('aria-hidden', 'true');
      await expect(sym).toHaveAttribute('title', title);
      if (data !== 'wired') {
        await expect(sym.locator('svg path:not([data-empty])')).toHaveCount(filled);
        await expect(sym.locator('svg path[data-empty]')).toHaveCount(3 - filled);
      }
      // The words are the pick's description, not part of its name.
      await expect(p).toHaveAccessibleDescription(words);
      expect(await p.getAttribute('aria-label')).not.toContain('Wi-Fi');
    }
    for (const b of NONE) {
      await expect(pick(page, b).locator('.wifi-sym'), b.friendlyName).toHaveCount(0);
      await expect(pick(page, b)).not.toHaveAttribute('aria-describedby', /.+/);
    }
    // The name stays the row's text.
    await expect(pick(page, ROSTER.hall).locator('.ui2-spk-name')).toHaveText(ROSTER.hall.friendlyName);
  });

  test('2. the symbols stand in one column at the right end of the first name line', async ({ app }) => {
    const { page } = app;
    await listShown(page);
    const geo = await page.locator('#ui2SpkLists .ui2-spk-row:not(.is-member) .ui2-spk-pick').evaluateAll((els) => els.map((el) => {
      const sym = el.querySelector('.ui2-spk-wifi');
      const text = el.querySelector('.ui2-spk-text');
      if (!sym || !text) return null;
      const s = sym.getBoundingClientRect();
      const tx = text.getBoundingClientRect();
      const p = el.getBoundingClientRect();
      const line = parseFloat(getComputedStyle(text).lineHeight) || 20;
      return {
        name: text.textContent, right: Math.round(s.right), pickRight: Math.round(p.right), symTop: s.top, symBottom: s.bottom,
        textTop: tx.top, textRight: tx.right, symLeft: s.left, lines: Math.round(tx.height / line), line,
      };
    }).filter(Boolean));
    const msg = JSON.stringify(geo);
    expect(geo.length, msg).toBeGreaterThanOrEqual(4);
    expect(new Set(geo.map((g) => g.right)).size, `the symbols are not one column: ${msg}`).toBe(1);
    for (const g of geo) {
      expect(g.pickRight - g.right, `${g.name}: the symbol is not at the row's right end: ${msg}`).toBeLessThanOrEqual(16);
      expect(g.symLeft, `${g.name}: the symbol overlaps the name: ${msg}`).toBeGreaterThanOrEqual(g.textRight - 1);
      // Beside the first line of the name, also when the name wraps.
      expect(g.symTop, `${g.name}: the symbol is not on the first line: ${msg}`).toBeGreaterThanOrEqual(g.textTop - 2);
      expect(g.symBottom, `${g.name}: the symbol is not on the first line: ${msg}`).toBeLessThanOrEqual(g.textTop + g.line + 2);
    }
    // The long name wraps onto a second line rather than pushing the symbol.
    const long = geo.find((g) => g.name === LONG);
    expect(long && long.lines, msg).toBe(2);
  });

  test('3. strong is green, medium amber, weak red, a cable stays quiet', async ({ app }) => {
    const { page } = app;
    await listShown(page);
    const muted = await tokenColor(page, '--u-muted');
    const ok = await tokenColor(page, '--u-ok');
    const warn = await tokenColor(page, '--u-warn');
    const danger = await tokenColor(page, '--u-danger');
    const color = (b) => pick(page, b).locator('.ui2-spk-wifi').evaluate((e) => getComputedStyle(e).color);
    expect(await color(ROSTER.livingRoom)).toBe(ok);
    expect(await color(ROSTER.bedroom)).toBe(warn);
    expect(await color(ROSTER.hall)).toBe(muted);
    expect(await color(ROSTER.dining)).toBe(danger);
    expect(await color(ROSTER.terraceLeft)).toBe(danger);
    await shot(page, page.locator('#ui2SpkLists'), 'ui2-sidebar-wifi-signal-dark');
  });

  for (const theme of ['light', 'contrast']) {
    test.describe(`${theme} theme`, () => {
      test.use({ theme });

      test(`4. ${theme}: the arcs keep their shape and colours`, async ({ app }) => {
        const { page } = app;
        await listShown(page);
        if (theme === 'contrast') await expect(page.locator('html')).toHaveClass(/\ba11y-contrast\b/);
        const danger = await tokenColor(page, '--u-danger');
        await expect(pick(page, ROSTER.dining).locator('.ui2-spk-wifi path[data-empty]')).toHaveCount(2);
        expect(await pick(page, ROSTER.dining).locator('.ui2-spk-wifi').evaluate((e) => getComputedStyle(e).color)).toBe(danger);
        await shot(page, page.locator('#ui2SpkLists'), `ui2-sidebar-wifi-signal-${theme}`);
      });
    });
  }
});

test.describe('classic layout', () => {
  test.use({ ui2: false, scenario: SCENARIO });

  test('5. each tile shows the symbol after its version, named by its words', async ({ app }) => {
    const { page } = app;
    const tile = (b) => page.locator(`#boxSelect .box-btn[data-host="${b.host}"]`);
    await expect(tile(ROSTER.livingRoom).locator('.box-wifi')).toHaveCount(1);
    for (const [b, data, , words] of EXPECT) {
      // The pair's halves are two tiles; each shows its own reading.
      if (b === ROSTER.terraceLeft) continue;
      const sym = tile(b).locator('.box-foot .box-wifi');
      await expect(sym, b.friendlyName).toHaveAttribute('data-wifi', data);
      await expect(sym).toHaveAttribute('role', 'img');
      await expect(sym).toHaveAttribute('aria-label', words);
    }
    await expect(tile(ROSTER.terraceLeft).locator('.box-wifi')).toHaveAttribute('data-wifi', '3');
    await expect(tile(ROSTER.terraceRight).locator('.box-wifi')).toHaveAttribute('data-wifi', '1');
    for (const b of NONE) await expect(tile(b).locator('.box-wifi'), b.friendlyName).toHaveCount(0);
    // The speaker's shape keeps the tile's bottom-right corner.
    const t = await tile(ROSTER.bedroom).boundingBox();
    const i = await tile(ROSTER.bedroom).locator('.spk-icons').boundingBox();
    const w = await tile(ROSTER.bedroom).locator('.box-wifi').boundingBox();
    const msg = JSON.stringify({ t, i, w });
    expect(t.x + t.width - (i.x + i.width), `the shape left the right edge: ${msg}`).toBeLessThanOrEqual(12);
    expect(w.x + w.width, `the symbol runs into the shape: ${msg}`).toBeLessThanOrEqual(i.x);
    await shot(page, page.locator('#boxSelect'), 'classic-wifi-signal-tiles');
  });
});
