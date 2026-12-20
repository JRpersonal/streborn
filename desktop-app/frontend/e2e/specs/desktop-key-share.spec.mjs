// desktop-key-share: every key with something on it has a Share button. It
// opens one overview of all speakers and their keys; the user picks target
// keys on several speakers (one per speaker, or a whole column), sees what
// the share does on each, and only Share writes, one speaker after another.
// Speakers that cannot take a key (the source itself, offline, Bose
// originals) are shown with the reason and cannot be picked.
//
//   E2E_PORT=4191 npx playwright test specs/desktop-key-share.spec.mjs --project=desktop

import { test, expect } from '../fixtures.mjs';
import { en } from '../helpers/i18n.mjs';
import { PRESETS, ROSTER } from '../../testkit/demo-data.mjs';

const SHOTS = process.env.E2E_SHOTS || '';
const LR = ROSTER.livingRoom;
const BR = ROSTER.bedroom;
const HALL = ROSTER.hall;
const DINING = ROSTER.dining;
const JAZZ = PRESETS[3]; // Living Room's key 4

// Bedroom: another station on key 1. Hall keeps the keys pressed twice.
// Dining room already holds Jazz24 on its key 2.
const SCENARIO = {
  boxes: ['livingRoom', 'bedroom', 'hall', 'dining', 'office', 'kitchen'],
  boxPatches: { hall: { presetRows: '2' } },
  presets: {
    bedroom: [{ slot: 1, name: 'Old Station', stream_url: 'http://example.com/old', type: 'radio' }],
    hall: [{ slot: 2, name: 'Radio X', stream_url: 'http://example.com/x', type: 'radio' }],
    dining: [{ ...JAZZ, slot: 2 }],
  },
  bindings: { ShareKey: { delayMs: 80 } },
};

const tile = (page, slot) => page.locator(`#presets .preset[data-slot="${slot}"]`);
const modal = (page) => page.locator('#keyShareModal');
const cell = (page, host, slot) => modal(page).locator(`.keyshare-cell[data-host="${host}"][data-slot="${slot}"]`);
const col = (page, slot) => modal(page).locator(`.keyshare-col[data-col="${slot}"]`);

for (const ui2 of [true, false]) {
  test.describe(ui2 ? 'UI 2.0' : 'current layout', () => {
    test.use({ ui2, scenario: SCENARIO });

    test('1. a key shares to chosen keys of several speakers, after a review', async ({ app, mock }) => {
      const { page } = app;
      const share = tile(page, 4).locator('.share');
      await expect(share).toBeVisible();
      await expect(share).toHaveAttribute('aria-label', /4/);
      if (SHOTS && ui2) await tile(page, 4).screenshot({ path: `${SHOTS}/key-share-button.png` });
      await share.click();
      await expect(modal(page)).toBeVisible();
      await expect(page.locator('#keyShareTitle')).toHaveText(en('keyShare.title', { key: en('preset.key', { n: 4 }), name: JAZZ.name }));
      await expect(page.locator('#keyShareStatus')).toHaveText(en('keyShare.noneChosen'));

      // Rows: the source first, then the list; the ones that cannot take a key say why.
      const rows = modal(page).locator('tbody tr');
      await expect(rows).toHaveCount(6);
      await expect(rows.nth(0)).toContainText(LR.friendlyName);
      await expect(rows.nth(0)).toContainText(en('keyShare.rowSource'));
      await expect(modal(page).locator(`tr[data-host="${ROSTER.office.host}"]`)).toContainText(en('keyShare.rowOffline'));
      await expect(modal(page).locator(`tr[data-host="${ROSTER.kitchen.host}"]`)).toContainText(en('keyShare.rowStock'));
      await expect(cell(page, LR.host, 4)).toHaveClass(/is-source/);
      await expect(cell(page, LR.host, 4)).toBeDisabled();
      await expect(cell(page, ROSTER.office.host, 1)).toHaveCount(0);
      // Twelve keys only where the speaker keeps them.
      await expect(cell(page, HALL.host, 8)).toBeEnabled();
      await expect(cell(page, BR.host, 8)).toHaveCount(0);

      // A column picks that key everywhere it can, and lets go again.
      await col(page, 6).click();
      for (const h of [BR.host, HALL.host, DINING.host]) await expect(cell(page, h, 6)).toHaveAttribute('aria-pressed', 'true');
      await expect(page.locator('#keyShareStatus')).toHaveText(en('keyShare.chosen', { count: 3 }));
      await col(page, 6).click();
      await expect(page.locator('#keyShareStatus')).toHaveText(en('keyShare.noneChosen'));

      // One key per speaker: a second pick in a row moves the choice.
      await cell(page, BR.host, 3).click();
      await cell(page, BR.host, 1).click();
      await expect(cell(page, BR.host, 3)).toHaveAttribute('aria-pressed', 'false');
      await expect(cell(page, BR.host, 1)).toHaveAttribute('aria-pressed', 'true');
      await cell(page, HALL.host, 8).click();
      await cell(page, DINING.host, 5).click();
      await expect(page.locator('#keyShareStatus')).toHaveText(en('keyShare.chosen', { count: 3 }));
      if (SHOTS && ui2) {
        await page.evaluate(() => { document.getElementById('keyShareBody').scrollLeft = 0; });
        await page.locator('#keyShareModal .modal-content').screenshot({ path: `${SHOTS}/key-share-overview.png` });
      }

      // The review: nothing written yet.
      await page.locator('#keyShareNext').click();
      const review = modal(page).locator('.keyshare-review');
      await expect(review).toHaveCount(3);
      await expect(review.nth(0)).toContainText(en('ui2.keyReview.replace', { key: en('preset.key', { n: 1 }), name: JAZZ.name, old: 'Old Station' }));
      // The overview's order: the speaker list sorts by name.
      await expect(review.nth(1)).toContainText(en('ui2.keyReview.onOtherKey', { key: en('preset.key', { n: 5 }), name: JAZZ.name, n: 2 }));
      await expect(review.nth(2)).toContainText(en('ui2.keyReview.copy', { key: en('preset.row2.key', { num: 8, n: 2 }), name: JAZZ.name }));
      expect(await mock.count('ShareKey')).toBe(0);
      expect((await mock.last('PreviewKeyShare')).args).toEqual([LR.host, LR.port, 4, [
        { host: BR.host, port: BR.port, slot: 1 },
        { host: DINING.host, port: DINING.port, slot: 5 },
        { host: HALL.host, port: HALL.port, slot: 8 },
      ]]);

      // Back keeps the choice.
      await page.locator('#keyShareBack').click();
      await expect(cell(page, HALL.host, 8)).toHaveAttribute('aria-pressed', 'true');
      await page.locator('#keyShareNext').click();
      await expect(review).toHaveCount(3);

      // Share: one speaker after another, then a line per speaker.
      await page.locator('#keyShareGo').click();
      const results = modal(page).locator('.keyshare-results li');
      await expect(results).toHaveCount(3);
      await expect(results.nth(0)).toHaveText(en('presets.keyCopyCopied', { target: BR.friendlyName, keys: en('preset.key', { n: 1 }) }));
      await expect(results.nth(1)).toHaveText(en('presets.keyCopyOnOtherKey', { target: DINING.friendlyName, key: en('preset.key', { n: 5 }), name: JAZZ.name, n: 2 }));
      await expect(results.nth(2)).toHaveText(en('presets.keyCopyCopied', { target: HALL.friendlyName, keys: en('preset.row2.key', { num: 8, n: 2 }) }));
      expect(await mock.count('ShareKey')).toBe(3);
      expect(await mock.maxOpen('ShareKey')).toBe(1);
      const st = (await mock.state()).presets;
      expect(st[BR.host].find((p) => p.slot === 1).name).toBe(JAZZ.name);
      expect(st[HALL.host].find((p) => p.slot === 8).name).toBe(JAZZ.name);
      expect(st[DINING.host].map((p) => p.slot)).toEqual([2]);
      await expect(page.locator('#keyShareClose')).toHaveText(en('common.close'));
      if (SHOTS && ui2) await page.locator('#keyShareModal .modal-content').screenshot({ path: `${SHOTS}/key-share-result.png` });
      await page.locator('#keyShareClose').click();
      await expect(modal(page)).toBeHidden();
    });

    test('2. Cancel and Escape write nothing', async ({ app, mock }) => {
      const { page } = app;
      await tile(page, 2).locator('.share').click();
      await cell(page, BR.host, 4).click();
      await page.keyboard.press('Escape');
      await expect(modal(page)).toBeHidden();
      await tile(page, 2).locator('.share').click();
      await expect(cell(page, BR.host, 4)).toHaveAttribute('aria-pressed', 'false');
      await page.locator('#keyShareClose').click();
      expect(await mock.count('ShareKey')).toBe(0);
    });
  });
}

test.describe('a single STR speaker', () => {
  test.use({ ui2: true, scenario: { boxes: ['livingRoom', 'kitchen'] } });

  test('3. has no Share button, there is nobody to share with', async ({ app }) => {
    const { page } = app;
    await expect(tile(page, 1).locator('.name')).toBeVisible();
    await expect(page.locator('#presets .share')).toHaveCount(0);
  });
});
