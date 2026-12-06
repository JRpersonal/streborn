// UI 2.0, calmer spots (Jens, 2026-12-06):
//  - the sidebar's "Update" chips stand in one column under the names, short
//    names and long ones alike (they used to share the line of a short name
//    and drop under a long one, so they jumped around the list);
//  - "More controls" in the player bar is a small icon button with its words
//    as name and tooltip, not a wide text button;
//  - a short name stays on one line ("Wohnzimmer" broke before its last "r"
//    beside a lot of empty sidebar): the row's pick gives the name the
//    padding it does not need.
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
        const geo = await texts.evaluateAll((els) => els.map((el) => {
          const line = parseFloat(getComputedStyle(el).lineHeight) || 20;
          const name = el.closest('.ui2-spk-name');
          const playing = name.querySelector('.ui2-spk-playing');
          const sym = name.querySelector('.ui2-spk-wifi');
          // The name's own width on one line, and the room the row leaves it.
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
