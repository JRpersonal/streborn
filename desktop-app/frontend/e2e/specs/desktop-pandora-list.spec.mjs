// The Pandora station list in Radio (discussion #1587): every row said
// "Pandora" under its name although the whole list is Pandora's, and play, add
// and favourite stood on top of one another, which made each row three buttons
// high. A row is one line now, with the buttons side by side on the right.
//
//   E2E_PORT=4189 npx playwright test specs/desktop-pandora-list.spec.mjs --project=desktop

import { test, expect } from '../fixtures.mjs';
import { onHost } from '../helpers/mockclient.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';

const LONG = 'A Station With A Really Long Name That Never Seems To End And Goes On For Quite Some Time And Then Some More Radio';
const stations = ['Shuffle', 'Jazz Radio', LONG].map((name, i) => ({ name, location: String(100 + i), type: 'stationurl', art: '', presetable: true }));

for (const ui2 of [true, false]) {
  test.describe(`Pandora list, ${ui2 ? 'UI 2.0' : 'classic'}`, () => {
    test.use({ ui2, scenario: { bindings: {
      USServicesStatus: { value: { standIn: { us: true }, boxSources: { PANDORA: { status: 'READY', hasAccount: true } } } },
      PandoraStations: { value: { stations } },
      PlayPandoraStation: { value: null },
    } } });

    test('a row is the name and its buttons side by side, without the word "Pandora"', async ({ app, mock }) => {
      const { page } = app;
      await page.locator('#pandoraModeBtn').click();
      const rows = page.locator('#searchResults .result-row');
      await expect(rows).toHaveCount(3);
      await expect(page.locator('#searchResults')).not.toContainText('Pandora');
      for (const width of [1000, 1240, 1700]) {
        await page.setViewportSize({ width, height: 740 });
        for (let i = 0; i < 3; i++) {
          const row = await rows.nth(i).boundingBox();
          const name = await rows.nth(i).locator('.result-text').boundingBox();
          const btns = await Promise.all(['.pandora-play', '.pandora-pick', '.pandora-fav'].map((c) => rows.nth(i).locator(c).boundingBox()));
          const msg = JSON.stringify({ width, row, name, btns });
          expect(btns[0].x, `the buttons lie on the name: ${msg}`).toBeGreaterThanOrEqual(name.x + name.width - 0.5);
          for (const [a, b] of [[btns[0], btns[1]], [btns[1], btns[2]]]) {
            expect(b.x, `the buttons are not side by side: ${msg}`).toBeGreaterThanOrEqual(a.x + a.width);
            expect(Math.abs(b.y + b.height / 2 - a.y - a.height / 2), `the buttons are not on one line: ${msg}`).toBeLessThanOrEqual(1);
          }
          expect(btns[2].x + btns[2].width, `a button leaves the row: ${msg}`).toBeLessThanOrEqual(row.x + row.width + 0.5);
          expect(row.height, `the row is more than one line high: ${msg}`).toBeLessThanOrEqual(64);
        }
      }
      await rows.nth(1).locator('.pandora-play').click();
      await mock.expectCalled('PlayPandoraStation', { pred: onHost(ROSTER.livingRoom.host) });
    });
  });
}
