// "Standby" once, not twice (#2896): the pill under the speaker's name in the
// UI 2.0 sidebar says it, so the player at the bottom does not show the same
// word again, alone. Screen readers still get it from the player's live
// region. While the row shows another pill (an update runs) the player says
// it, and the classic layout keeps its line.
//
//   E2E_PORT=4181 npx playwright test specs/desktop-ui2-standby-once.spec.mjs

import { test, expect } from '../fixtures.mjs';
import { onHost } from '../helpers/mockclient.mjs';
import { NEXT_STATUS } from '../helpers/statuspoll.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';

const LR = ROSTER.livingRoom;
const OLD = ROSTER.oldAgent;
// E2E_SHOTS=<dir> also saves screenshots of the whole window there.
const SHOTS = process.env.E2E_SHOTS || '';
const shot = async (page, name) => { if (SHOTS) await page.screenshot({ path: `${SHOTS}/${name}.png` }); };

const rowPill = (page) => page.locator('#ui2SpkLists .ui2-spk-row.is-current .u-pill');
const line = (page) => page.locator('#statusMain [data-state="standby"]');
const setPlaying = (page, host, ps) => page.evaluate(([h, p]) => { window.__strMock.state.playing[h] = p; }, [host, ps]);
// What of the line is painted: the word, and the bar's edge.
const painted = (page) => page.evaluate(() => {
  const clip = getComputedStyle(document.querySelector('#statusMain > *')).clipPath;
  const edge = getComputedStyle(document.getElementById('statusBar')).borderLeftColor;
  return { word: clip === 'none', edge: !/, 0\)$/.test(edge) };
});
const barBox = (page) => page.locator('#statusBar').boundingBox();
const playerBox = (page) => page.locator('#ui2Player').boundingBox();

// The smallest window the app allows, one below it (a large text size leaves
// as few CSS pixels), the default and a full screen.
const SIZES = [
  { name: 'narrow', width: 1000, height: 536 },
  { name: 'zoomed', width: 740, height: 600 },
  { name: 'medium', width: 1240, height: 740 },
  { name: 'wide', width: 1920, height: 1080 },
];

for (const { name, width, height } of SIZES) {
  for (const theme of name === 'medium' ? ['dark', 'light'] : ['dark']) {
    test.describe(`UI 2.0 standby, ${name} window, ${theme}`, () => {
      test.use({ ui2: true, theme, viewport: { width, height }, scenario: { playing: { livingRoom: 'STANDBY' } } });

      test('1. the row says Standby, the player does not repeat it and keeps its size', async ({ app }) => {
        const { page } = app;
        await expect(rowPill(page)).toHaveText('Standby');
        await expect(rowPill(page)).toBeInViewport({ ratio: 1 });
        await expect(line(page)).toHaveCount(1);
        expect(await painted(page)).toEqual({ word: false, edge: false });
        // Still there for a screen reader, in the player's live region.
        await expect(page.locator('#statusMain')).toHaveAttribute('aria-live', 'polite');
        await expect(page.locator('#statusMain')).toMatchAriaSnapshot('- status: Standby');
        await shot(page, `${name}-${theme}-standby`);

        // The bar and the player are where they are with the word in sight.
        const bar = await barBox(page);
        const player = await playerBox(page);
        await line(page).evaluate((el) => el.removeAttribute('data-state'));
        expect(await painted(page)).toEqual({ word: true, edge: true });
        expect(await barBox(page)).toEqual(bar);
        expect(await playerBox(page)).toEqual(player);
      });
    });

    test.describe(`UI 2.0 playing, ${name} window, ${theme}`, () => {
      test.use({ ui2: true, theme, viewport: { width, height } });

      test('2. a playing speaker keeps its line and its edge', async ({ app }) => {
        const { page } = app;
        await expect(page.locator('#statusMain .now')).toBeVisible();
        expect(await painted(page)).toEqual({ word: true, edge: true });
        await shot(page, `${name}-${theme}-playing`);
      });
    });
  }
}

test.describe('UI 2.0: the speaker goes to standby', () => {
  test.use({ ui2: true });

  test('3. the live region gets the word, the player does not show it', async ({ app }) => {
    const { page } = app;
    await expect(page.locator('#statusMain .now')).toBeVisible();
    const player = await playerBox(page);
    await setPlaying(page, LR.host, 'STANDBY');
    await expect(line(page)).toHaveText('Standby', NEXT_STATUS);
    await expect(rowPill(page)).toHaveText('Standby');
    expect(await painted(page)).toEqual({ word: false, edge: false });
    expect(await playerBox(page)).toEqual(player);
  });
});

test.describe('UI 2.0: the row shows another pill than Standby', () => {
  test.use({
    ui2: true,
    scenario: {
      boxes: ['livingRoom', 'bedroom', 'office'],
      current: 'oldAgent',
      playing: { oldAgent: 'STANDBY' },
      banners: { speakerUpdate: true },
      routes: { '/api/stick/status': { status: 200, body: { mounted: false } } },
      bindings: { RunSpeakerUpdate: { never: true } },
    },
  });

  test('4. the player says Standby, because nothing else does', async ({ app, mock }) => {
    const { page } = app;
    await expect(rowPill(page)).toHaveText('Standby');
    expect(await painted(page)).toEqual({ word: false, edge: false });
    await page.locator('#speakerUpdateCard #sucUpdate').click();
    await mock.expectCalled('RunSpeakerUpdate', { times: 1, pred: onHost(OLD.host) });
    await expect(rowPill(page)).toHaveText('Update running');
    await expect(line(page)).toHaveText('Standby');
    expect(await painted(page)).toEqual({ word: true, edge: true });
    await shot(page, 'medium-dark-standby-updating');
  });
});

test.describe('the classic layout in standby', () => {
  test.use({ scenario: { playing: { livingRoom: 'STANDBY' } } });

  test('5. keeps its line', async ({ app }) => {
    const { page } = app;
    await expect(line(page)).toHaveText('Standby');
    expect(await painted(page)).toEqual({ word: true, edge: true });
    await shot(page, 'classic-standby');
  });
});
