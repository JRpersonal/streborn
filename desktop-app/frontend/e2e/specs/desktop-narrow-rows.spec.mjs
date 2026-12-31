// Rows with several buttons in a narrow window with the largest text: the
// buttons go below the name, nothing leaves the window and the name stays
// readable. In the default window everything stays on one line.
//
//   E2E_PORT=4190 npx playwright test specs/desktop-narrow-rows.spec.mjs
//   E2E_SHOTS=<dir> adds pictures of the whole window.

import { test, expect } from '../fixtures.mjs';
import { settle } from '../helpers/clock.mjs';
import { fitsX } from '../helpers/layout.mjs';
import { DEMO } from '../../testkit/demo-data.mjs';

const SHOTS = process.env.E2E_SHOTS;
const shot = async (page, name) => { if (SHOTS) await page.screenshot({ path: `${SHOTS}/${name}.png`, animations: 'disabled' }); };
const RING = [['rock', 'Best Of Rock.FM'], ['long', 'Norddeutscher Rundfunk Klassik']].map(([key, name], i) => ({
  ts: `2026-10-23T1${7 - i}:40:00Z`, source: 'radio', cardKey: key, cardName: name, cardArt: '', cardURL: `http://example.com/${key}`, track: '',
}));

// The right and left edge of every match, against the window's.
const outside = (loc) => loc.evaluateAll((els) => els.map((e) => ({ id: e.id || e.className, r: e.getBoundingClientRect() }))
  .filter(({ r }) => r.width && (r.left < -0.5 || r.right > window.innerWidth + 0.5)).map(({ id }) => id));

for (const appLocale of ['de', 'ar']) {
  for (const ui2 of [false, true]) {
    for (const narrow of [true, false]) {
      const name = `${ui2 ? 'ui2' : 'classic'}-${appLocale}-${narrow ? 'narrow' : 'default'}`;
      test.describe(name, () => {
        test.use({
          ui2, appLocale, fakeClock: true, scale: narrow ? '3' : '1', viewport: narrow ? { width: 640, height: 740 } : { width: 1240, height: 740 },
          scenario: { bindings: { RecentPlayed: { value: RING }, ListMediaServers: { value: DEMO.mediaServers.map((s) => ({ ...s, manual: true })) } } },
        });

        test('Recently played', async ({ app }) => {
          const { page } = app;
          await settle(page, 10_000);
          await page.locator('[data-view="recent"]:visible').first().click();
          const cards = page.locator('#recentList .recent-card');
          await expect(cards).toHaveCount(2);
          expect(await outside(cards.locator('.rc-name, button'))).toEqual([]);
          for (const card of await cards.all()) {
            const text = await card.locator('.rc-meta').boundingBox();
            const btns = await card.locator('.rc-actions').boundingBox();
            const box = await card.boundingBox();
            for (const b of await card.locator('button').all()) {
              const r = await b.boundingBox();
              expect(r.x).toBeGreaterThanOrEqual(box.x);
              expect(r.x + r.width, 'a button leaves the card').toBeLessThanOrEqual(box.x + box.width);
            }
            expect(text.width).toBeGreaterThanOrEqual(150);
            if (narrow) expect(btns.y).toBeGreaterThanOrEqual(text.y + text.height - 1);
            else expect(Math.abs(btns.y + btns.height / 2 - text.y - text.height / 2)).toBeLessThanOrEqual(3);
          }
          expect(await outside(page.locator('#view-recent button'))).toEqual([]);
          await fitsX(page.locator('.rc-scope-btn'));
          await shot(page, `recent-head-${name}`);
          await cards.first().scrollIntoViewIfNeeded();
          await shot(page, `recent-${name}`);
        });

        if (!ui2) {
          test('the server row of the Library', async ({ app }) => {
            const { page } = app;
            await settle(page, 10_000);
            await page.locator('.tab-btn[data-view="library"]').click();
            const row = page.locator('.library-server-row');
            await expect(row.locator('#libManualRemoveBtn')).toBeVisible();
            await expect(row.locator('#libOnSpeakersBtn')).toBeVisible();
            expect(await outside(row.locator('> *'))).toEqual([]);
            expect((await row.locator('#libServerSelect').boundingBox()).width).toBeGreaterThanOrEqual(150);
            const mids = await row.locator('> *').evaluateAll((els) => els.map((e) => { const r = e.getBoundingClientRect(); return r.top + r.height / 2; }));
            if (!narrow) expect(Math.max(...mids) - Math.min(...mids)).toBeLessThanOrEqual(3);
            await shot(page, `library-${name}`);
          });
        }
      });
    }
  }
}
