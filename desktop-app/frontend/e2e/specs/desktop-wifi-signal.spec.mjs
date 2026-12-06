// The speaker lists show each speaker's Wi-Fi signal as a small symbol with
// one to three arcs (wifisignal.js): filled arcs are the signal, outlined ones
// the rest; EXCELLENT and GOOD three green arcs, MARGINAL two amber ones
// ("fair"), POOR one red arc ("weak", the only class called weak); a speaker
// on a network cable shows a plug; a speaker without a reading (or offline)
// shows nothing.
//
// The fleet: all four signal classes, a cable, a stereo pair whose halves differ
// (its row shows the weaker one), an offline speaker that still has an old
// reading (shows nothing), a Bose original without a reading, and a
// SoundTouch 30 reached on :17008: a coprocessor speaker, whose /networkInfo
// shows its Wi-Fi chip as a cable, with the class the app read from the
// firmware's /netStats (desktop-app/wifisignal.go). It shows arcs, not a plug.
//
//   E2E_PORT=4187 npx playwright test specs/desktop-wifi-signal.spec.mjs --project=desktop

import { test, expect } from '../fixtures.mjs';
import { runFor, settle } from '../helpers/clock.mjs';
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
  [ROSTER.livingRoom, '3', 3, en('wifi.excellent'), en('wifi.excellent')],
  [ROSTER.bedroom, '3', 3, en('wifi.good'), en('wifi.good')],
  [ROSTER.dining, '2', 2, en('wifi.fair'), en('wifi.fair')],
  [ROSTER.hall, 'wired', 0, en('wifi.wired'), en('wifi.wired')],
  [ROSTER.oldAgent, '3', 3, en('wifi.good'), en('wifi.good')],
  // The pair's row is its master's; it shows the weaker half and says so.
  [ROSTER.terraceLeft, '1', 1, en('wifi.weak'), `${en('wifi.weak')}\n${en('wifi.pairWeakest')}`],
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
const tokenColor = (page, token, host = '#ui2SpkLists') => page.evaluate(([tok, sel]) => {
  const d = document.createElement('span');
  d.style.color = `var(${tok})`;
  document.querySelector(sel).appendChild(d);
  const c = getComputedStyle(d).color;
  d.remove();
  return c;
}, [token, host]);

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

  // Only POOR is red (Jens, 2026-12-06): MARGINAL is about -67 to -75 dBm,
  // fine for streaming, so it is amber and not the weak red.
  test('3. excellent and good are green, fair amber, weak red, a cable stays quiet', async ({ app }) => {
    const { page } = app;
    await listShown(page);
    const muted = await tokenColor(page, '--u-muted');
    const ok = await tokenColor(page, '--u-ok');
    const warn = await tokenColor(page, '--u-warn');
    const danger = await tokenColor(page, '--u-danger');
    const color = (b) => pick(page, b).locator('.ui2-spk-wifi').evaluate((e) => getComputedStyle(e).color);
    expect(await color(ROSTER.livingRoom)).toBe(ok);
    expect(await color(ROSTER.bedroom)).toBe(ok);
    expect(await color(ROSTER.oldAgent)).toBe(ok);
    expect(await color(ROSTER.hall)).toBe(muted);
    expect(await color(ROSTER.dining)).toBe(warn);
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
        const color = (b) => pick(page, b).locator('.ui2-spk-wifi').evaluate((e) => getComputedStyle(e).color);
        await expect(pick(page, ROSTER.bedroom).locator('.ui2-spk-wifi path[data-empty]')).toHaveCount(0);
        expect(await color(ROSTER.bedroom)).toBe(await tokenColor(page, '--u-ok'));
        await expect(pick(page, ROSTER.dining).locator('.ui2-spk-wifi path[data-empty]')).toHaveCount(1);
        expect(await color(ROSTER.dining)).toBe(await tokenColor(page, '--u-warn'));
        await expect(pick(page, ROSTER.terraceLeft).locator('.ui2-spk-wifi path[data-empty]')).toHaveCount(2);
        expect(await color(ROSTER.terraceLeft)).toBe(await tokenColor(page, '--u-danger'));
        await shot(page, page.locator('#ui2SpkLists'), `ui2-sidebar-wifi-signal-${theme}`);
      });
    });
  }
});

// The tooltip shows every time (Jens, 2026-12-06: "kommt manchmal überhaupt
// nicht oder nur sehr random"). Two causes: the repaint signature carried the
// words of a closed join review, which name what the speakers play, so every
// new song redrew the list; and every redraw replaced every row, so the
// symbol under the pointer was a new node and the browser dropped its
// tooltip. Bedroom plays music of its own beside the speaker you control, so
// its "+" carries such a review.
test.describe('tooltip across the polls', () => {
  test.use({
    ui2: true,
    fakeClock: true,
    scenario: {
      boxes: ['livingRoom', 'bedroom', 'dining', 'hall'],
      current: 'livingRoom',
      playing: { livingRoom: 'PLAY_STATE', bedroom: 'PLAY_STATE', dining: 'STANDBY' },
      boxPatches: { livingRoom: wifi('EXCELLENT_SIGNAL'), bedroom: wifi('GOOD_SIGNAL'), dining: wifi('MARGINAL_SIGNAL') },
    },
  });

  const sym = (page, b) => pick(page, b).locator('.ui2-spk-wifi');
  // A property, not an attribute: a patch puts the markup's attributes back.
  const mark = (loc) => loc.evaluate((el) => { el.e2eKept = true; });
  const kept = (loc) => loc.evaluate((el) => el.e2eKept === true);
  const song = (page, host, name) => page.evaluate(([h, n]) => {
    const it = window.__strMock.state.item;
    it[h] = { ...(it[h] || {}), name: n, location: 'http://radio.example/stream' };
  }, [host, name]);

  test('6. the symbol stays the same node while the music changes, and its own title is the one under the pointer', async ({ app }) => {
    const { page } = app;
    await listShown(page);
    await expect(sym(page, ROSTER.bedroom)).toHaveAttribute('title', en('wifi.good'));
    await expect(pick(page, ROSTER.bedroom).locator('.ui2-spk-playing')).toHaveCount(1);
    // The first song makes Bedroom's "+" a review (data-review): shown.
    await song(page, ROSTER.livingRoom.host, 'Song 0');
    await runFor(page, 6_000);
    await expect(pick(page, ROSTER.bedroom).locator('xpath=..').locator('.ui2-spk-act[data-review="1"]')).toHaveCount(1);
    await mark(sym(page, ROSTER.bedroom));
    await mark(sym(page, ROSTER.dining));
    // New songs on the speaker you control: nothing the list shows changes,
    // so nothing in it is touched at all.
    await page.evaluate(() => {
      window.e2eListChanges = 0;
      new MutationObserver((m) => { window.e2eListChanges += m.length; })
        .observe(document.querySelector('#ui2SpkLists'), { childList: true, subtree: true, attributes: true, characterData: true });
    });
    for (let i = 1; i <= 4; i++) {
      await song(page, ROSTER.livingRoom.host, `Song ${i}`);
      await runFor(page, 6_000);
      expect(await kept(sym(page, ROSTER.bedroom)), `after song ${i}`).toBe(true);
    }
    expect(await page.evaluate(() => window.e2eListChanges), 'the list was redrawn for a new song').toBe(0);
    // Something the list does show changes on another row (Dining room starts
    // playing): that row is patched, the others keep their nodes.
    await page.evaluate((h) => { window.__strMock.state.playing[h] = 'PLAY_STATE'; }, ROSTER.dining.host);
    await runFor(page, 12_000);
    await expect(pick(page, ROSTER.dining).locator('.ui2-spk-playing')).toHaveCount(1);
    expect(await kept(sym(page, ROSTER.bedroom))).toBe(true);
    expect(await kept(sym(page, ROSTER.dining))).toBe(true);

    // The pointer on the symbol's centre is on the symbol and nothing else
    // with a title of its own: the browser shows the symbol's words.
    const box = await sym(page, ROSTER.bedroom).boundingBox();
    const x = box.x + box.width / 2;
    const y = box.y + box.height / 2;
    await page.mouse.move(x, y);
    const hit = await page.evaluate(([px, py]) => {
      const el = document.elementFromPoint(px, py);
      const titled = el && el.closest('[title]');
      return { isSym: !!titled && titled.classList.contains('ui2-spk-wifi'), title: titled ? titled.getAttribute('title') : '' };
    }, [x, y]);
    expect(hit).toEqual({ isSym: true, title: en('wifi.good') });
    await runFor(page, 6_000);
    expect(await kept(sym(page, ROSTER.bedroom))).toBe(true);
  });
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
    await expect(tile(ROSTER.terraceRight).locator('.box-wifi')).toHaveAttribute('aria-label', en('wifi.weak'));
    // The same colours as the sidebar: green, yellow for fair, red for weak.
    const color = (b) => tile(b).locator('.box-wifi').evaluate((e) => getComputedStyle(e).color);
    const green = await tokenColor(page, '--signal-green', '#boxSelect');
    expect(await color(ROSTER.livingRoom)).toBe(green);
    expect(await color(ROSTER.bedroom)).toBe(green);
    expect(await color(ROSTER.dining)).toBe(await tokenColor(page, '--signal-yellow', '#boxSelect'));
    expect(await color(ROSTER.terraceRight)).toBe(await tokenColor(page, '--signal-red', '#boxSelect'));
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
