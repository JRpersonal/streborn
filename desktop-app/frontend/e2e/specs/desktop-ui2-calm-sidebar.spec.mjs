// UI 2.0, calmer spots (Jens, 2026-12-06):
//  - the sidebar's "Update" chips stand in one column under the names, short
//    names and long ones alike (they used to share the line of a short name
//    and drop under a long one, so they jumped around the list);
//  - "More controls" in the player bar is a small icon button with its words
//    as name and tooltip, not a wide text button;
//  - a short name stays on one line ("Wohnzimmer" broke before its last "r"
//    beside a lot of empty sidebar): the row's pick gives the name the
//    padding it does not need;
//  - a row's Play/Pause lies over the speaker's drawing instead of taking a
//    column beside the name: a speaker playing on its own beside the group
//    shows Play/Pause and "+", which left "Badezimmer" 70 px.
//
//   E2E_PORT=4193 npx playwright test specs/desktop-ui2-calm-sidebar.spec.mjs --project=desktop

import { test, expect } from '../fixtures.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';
import { en } from '../helpers/i18n.mjs';

const box = (n, id, name, model) => ({
  name, friendlyName: name, host: `192.0.2.${n}`, port: 8888, deviceID: id, model,
  version: 'v1.0.19', build: '2026-10-23', serialNumber: '', kind: 'STR', portVerified: true,
});
const LIVING = { ...ROSTER.livingRoom, version: 'v1.0.19' };
const BOXES = [
  LIVING,
  box(61, 'A1A1A1A1A1A1', 'Bathroom', 'SoundTouch 10'),
  box(62, 'B2B2B2B2B2B2', 'Office Portable', 'SoundTouch Portable'),
  box(63, 'C3C3C3C3C3C3', 'Guest', 'SoundTouch 10'),
  box(64, 'D4D4D4D4D4D4', 'Kitchen', 'SoundTouch 10'),
  box(65, 'E5E5E5E5E5E5', 'Living room upstairs', 'SoundTouch 30'),
];

test.use({ ui2: true, scenario: { boxes: BOXES, current: LIVING, appInfo: { version: 'v1.0.20' } } });

test('every "Update" chip stands under its name, all in one column', async ({ app }) => {
  const { page } = app;
  const rows = page.locator('#ui2SpkLists .ui2-spk-row:not(.is-member) .ui2-spk-pick');
  await expect(rows.first().locator('[data-chip="update"]')).toBeVisible();
  const geo = await rows.evaluateAll((els) => els.map((el) => {
    const chip = el.querySelector('[data-chip="update"]');
    const name = el.querySelector('.ui2-spk-text');
    if (!chip || !name) return null;
    const c = chip.getBoundingClientRect();
    const n = name.getBoundingClientRect();
    return { name: name.textContent, chipX: Math.round(c.x), nameX: Math.round(n.x), below: c.top >= n.bottom - 1 };
  }).filter(Boolean));
  expect(geo.length).toBeGreaterThanOrEqual(4);
  const msg = JSON.stringify(geo);
  expect(new Set(geo.map((g) => g.chipX)).size, `the chips do not share one column: ${msg}`).toBe(1);
  for (const g of geo) {
    expect(g.below, `"Update" is beside ${g.name}, not under it: ${msg}`).toBe(true);
    expect(Math.abs(g.chipX - g.nameX), `"Update" does not start where ${g.name} starts: ${msg}`).toBeLessThanOrEqual(2);
  }
  if (process.env.E2E_SHOTS) await page.locator('#ui2SpkLists').screenshot({ path: `${process.env.E2E_SHOTS}/ui2-sidebar-update-column.png` });
});

test('"More controls" is a small icon button that keeps its words as name and tooltip', async ({ app }) => {
  const { page } = app;
  const btn = page.locator('#ui2MoreBtn');
  await expect(btn).toBeVisible();
  await expect(btn).toHaveAccessibleName(en('ui2.player.more'));
  await expect(btn).toHaveAttribute('title', en('ui2.player.more'));
  await expect(btn).toHaveText('');
  const b = await btn.boundingBox();
  expect(b.width, `the button is wide: ${JSON.stringify(b)}`).toBeLessThanOrEqual(48);
  expect(b.width).toBeGreaterThanOrEqual(40);
  await btn.click();
  await expect(page.locator('#ui2MorePop')).toBeVisible();
  if (process.env.E2E_SHOTS) {
    await page.locator('#ui2MorePop .u-pop-close').click();
    await page.locator('#ui2Player').screenshot({ path: `${process.env.E2E_SHOTS}/ui2-player-more-icon.png` });
  }
});

// A fleet with German names: the speaker you control plays (its row has the
// playing mark, the Wi-Fi symbol and the Play/Pause that shows on hover),
// the others are idle with their "+". A name wraps only when it is wider
// than the room beside the marks, a long one onto two lines before it is cut
// (#2280), at the app's default window and at the smallest one. Fonts differ
// per system (CI's Linux font is wider than Windows'), so the rule is
// checked against each name's own width; on Windows, where the report came
// from, the four short names must stay on one line.
const wifi = (wifiSignal, name) => ({ wifiSignal, wifiLink: 'wifi', name, friendlyName: name });
const LONG_DE = 'Wohnzimmer oben neben dem großen Bücherregal';
const GERMAN = {
  boxes: ['livingRoom', 'bedroom', 'dining', 'hall', 'garden'],
  current: 'livingRoom',
  playing: { livingRoom: 'PLAY_STATE', bedroom: 'STANDBY' },
  boxPatches: {
    livingRoom: wifi('EXCELLENT_SIGNAL', 'Wohnzimmer'),
    bedroom: wifi('GOOD_SIGNAL', 'Schlafzimmer'),
    dining: { ...wifi('EXCELLENT_SIGNAL', 'BüroPortable'), model: 'SoundTouch Portable' },
    hall: wifi('MARGINAL_SIGNAL', 'Badezimmer'),
    garden: wifi('GOOD_SIGNAL', LONG_DE),
  },
};
const SHORT_DE = ['Wohnzimmer', 'Schlafzimmer', 'BüroPortable', 'Badezimmer'];

// nameGeo measures every name in the list: how many lines it takes, its own
// width on one line, and the room the row leaves it beside the marks.
const nameGeo = (texts) => texts.evaluateAll((els) => els.map((el) => {
  const line = parseFloat(getComputedStyle(el).lineHeight) || 20;
  const name = el.closest('.ui2-spk-name');
  const playing = name.querySelector('.ui2-spk-playing');
  const sym = name.querySelector('.ui2-spk-wifi');
  const probe = el.cloneNode(true);
  probe.style.cssText = 'position:absolute;display:inline;white-space:nowrap;visibility:hidden';
  name.appendChild(probe);
  const natural = probe.getBoundingClientRect().width;
  probe.remove();
  const room = name.getBoundingClientRect().right - el.getBoundingClientRect().left
    - (sym ? sym.getBoundingClientRect().width : 0)
    - (playing ? playing.getBoundingClientRect().width + parseFloat(getComputedStyle(playing).marginInlineStart) : 0);
  return { name: el.textContent, lines: Math.round(el.getBoundingClientRect().height / line), natural, room };
}));

for (const [w, h] of [[1240, 740], [1000, 600]]) {
  for (const theme of w === 1240 ? ['dark', 'light'] : ['dark']) {
    test.describe(`German names, ${w} px, ${theme}`, () => {
      test.use({ ui2: true, theme, viewport: { width: w, height: h }, scenario: GERMAN });

      test(`short names stay on one line beside the playing mark and the Wi-Fi symbol (${w} px, ${theme})`, async ({ app }) => {
        const { page } = app;
        const texts = page.locator('#ui2SpkLists .ui2-spk-text');
        await expect(texts).toHaveCount(5);
        await expect(page.locator('#ui2SpkLists .ui2-spk-wifi')).toHaveCount(5);
        await expect(page.locator('#ui2SpkLists .ui2-spk-row.is-current .ui2-spk-playing')).toHaveCount(1);
        await expect(page.locator('#ui2SpkLists .ui2-spk-row.is-current .ui2-spk-tp')).toHaveCount(1);
        const geo = await nameGeo(texts);
        const msg = JSON.stringify(geo);
        for (const name of SHORT_DE) {
          const g = geo.find((x) => x.name === name);
          if (g.natural <= g.room - 0.5) expect(g.lines, `${name} wraps although it fits: ${msg}`).toBe(1);
          if (process.platform === 'win32') expect(g.lines, `${name} wraps: ${msg}`).toBe(1);
        }
        expect(geo.find((x) => x.name === LONG_DE).lines, msg).toBe(2);
        if (process.env.E2E_SHOTS && w === 1240) {
          await page.mouse.move(0, 0);
          await page.locator('#ui2SpkLists').screenshot({ path: `${process.env.E2E_SHOTS}/ui2-sidebar-german-names-${theme}.png` });
        }
      });
    });
  }
}

// Every German speaker plays on its own while you control another one: each
// row carries the Play/Pause that shows on hover and a "+" (join what you
// control). Badezimmer also has an "Update" chip on a line of its own, and
// the speaker you control has a long name that wraps. The Play/Pause lies
// over the drawing, its glyph on the drawing's line (one-line row, wrapped
// name, state line), so the name keeps the room it has without it, and the
// four short names stay on one line with both in sight.
const SOLO = {
  boxes: ['livingRoom', 'bedroom', 'dining', 'hall', 'garden'],
  current: 'garden',
  playing: { livingRoom: 'PLAY_STATE', bedroom: 'PLAY_STATE', dining: 'PLAY_STATE', hall: 'PLAY_STATE', garden: 'PLAY_STATE' },
  boxPatches: {
    ...GERMAN.boxPatches,
    hall: { ...wifi('MARGINAL_SIGNAL', 'Badezimmer'), version: 'v1.0.10', build: '2026-09-30' },
    garden: { ...wifi('GOOD_SIGNAL', LONG_DE), speakerFaults: '' },
  },
};

for (const [w, h] of [[1240, 740], [1000, 600]]) {
  for (const theme of w === 1240 ? ['dark', 'light'] : ['dark']) {
    test.describe(`German names playing on their own, ${w} px, ${theme}`, () => {
      test.use({ ui2: true, theme, viewport: { width: w, height: h }, scenario: SOLO });

      test(`Play/Pause lies over the drawing and the short names stay on one line beside "+" (${w} px, ${theme})`, async ({ app }) => {
        const { page } = app;
        const rowOf = (name) => page.locator('#ui2SpkLists .ui2-spk-row').filter({ has: page.locator(`.ui2-spk-name[data-name="${name}"]`) });
        for (const name of SHORT_DE) {
          await expect(rowOf(name).locator('.ui2-spk-act[data-act="add"]')).toHaveCount(1, { timeout: 15_000 });
          await expect(rowOf(name).locator('.ui2-spk-tp')).toHaveCount(1);
        }
        await expect(rowOf('Badezimmer').locator('[data-chip="update"]')).toHaveCount(1);
        await expect(rowOf('Badezimmer')).toHaveClass(/\bhas-state\b/);
        const texts = page.locator('#ui2SpkLists .ui2-spk-text');
        await page.mouse.move(0, 0);
        const rest = await nameGeo(texts);
        expect(rest.find((x) => x.name === LONG_DE).lines, JSON.stringify(rest)).toBe(2);
        await expect(rowOf(LONG_DE).locator('.ui2-spk-tp')).toHaveCount(1);
        await expect(rowOf(LONG_DE)).not.toHaveClass(/\bhas-state\b/);
        for (const name of [...SHORT_DE, LONG_DE]) {
          // With the Play/Pause in sight, pointed at, nothing moves.
          await rowOf(name).hover();
          const look = await rowOf(name).evaluate((li) => {
            const b = (el) => el.getBoundingClientRect();
            const tp = li.querySelector('.ui2-spk-tp');
            const icons = li.querySelector('.spk-icons');
            const glyph = b(tp.querySelector('.ui2-spk-tp-glyph'));
            return {
              tp: b(tp).toJSON(),
              icons: b(icons).toJSON(),
              text: b(li.querySelector('.ui2-spk-text')).toJSON(),
              glyphY: glyph.top + glyph.height / 2,
              opacity: getComputedStyle(tp).opacity,
              iconsShown: getComputedStyle(icons).visibility,
            };
          });
          const m = `${name}: ${JSON.stringify(look)}`;
          expect(look.opacity, m).toBe('1');
          expect(look.iconsShown, m).toBe('hidden');
          expect(look.tp.left, m).toBeLessThanOrEqual(look.icons.left);
          expect(look.tp.right, m).toBeGreaterThanOrEqual(look.icons.right);
          expect(look.tp.right, m).toBeLessThanOrEqual(look.text.left + 0.5);
          expect(look.tp.width, m).toBeGreaterThanOrEqual(40);
          expect(look.tp.height, m).toBeGreaterThanOrEqual(40);
          // The glyph on the drawing's line, a state line under the name or not.
          expect(Math.abs(look.glyphY - (look.icons.top + look.icons.height / 2)), m).toBeLessThanOrEqual(2);
        }
        const geo = await nameGeo(texts);
        const msg = JSON.stringify({ rest, geo });
        expect(geo, msg).toEqual(rest);
        for (const name of SHORT_DE) {
          const g = geo.find((x) => x.name === name);
          if (g.natural <= g.room - 0.5) expect(g.lines, `${name} wraps although it fits: ${msg}`).toBe(1);
          if (process.platform === 'win32') expect(g.lines, `${name} wraps: ${msg}`).toBe(1);
        }
        if (process.env.E2E_SHOTS && w === 1240) {
          await rowOf('Schlafzimmer').hover();
          await page.locator('#ui2SpkLists').screenshot({ path: `${process.env.E2E_SHOTS}/ui2-sidebar-play-over-drawing-${theme}.png` });
        }
      });
    });
  }
}
