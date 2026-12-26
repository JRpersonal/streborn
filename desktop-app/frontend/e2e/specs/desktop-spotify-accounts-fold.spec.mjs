// desktop-spotify-accounts-fold (idea #2585): with many speakers the Spotify
// accounts list folds every speaker except the selected one and the ones whose
// login needs something done; a home with a few speakers sees every row in
// full. A row opened by hand stays open when the list is asked again.
//
//   E2E_PORT=4398 npx playwright test specs/desktop-spotify-accounts-fold.spec.mjs

import { test, expect } from '../fixtures.mjs';
import { en } from '../helpers/i18n.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';

const LR = ROSTER.livingRoom;
const BR = ROSTER.bedroom;
const HALL = ROSTER.hall;
const answer = (account) => ({ value: { account, canRecall: true, product: 'premium' } });
const scenario = (boxes) => ({
  boxes,
  bindings: {
    SpotifyNowPlaying: {
      ...answer('anna'),
      byHost: { [HALL.host]: { value: { account: 'ben', canRecall: true, product: 'premium', accountRefused: true, accountRefusedName: 'Ben' } } },
    },
  },
});

const row = (page, host) => page.locator(`#sp2Accounts .sp2-acct[data-host="${host}"]`);
const fold = (page, host) => row(page, host).locator('.sp2-acct-fold');
const forget = (page, host) => row(page, host).getByRole('button', { name: en('ui2.spotify.acct.forget') });

async function openSpotify(page) {
  await page.locator('#ui2Tabs .ui2-nav-item[data-view="spotify"]').click();
  await expect(page.locator('#sp2Accounts .sp2-acct').first()).toBeVisible();
}

test.describe('five speakers', () => {
  test.use({ ui2: true, scenario: scenario(['livingRoom', 'bedroom', 'office', 'dining', 'hall']) });

  test('only the selected speaker and the one with a problem stand open', async ({ app }) => {
    const { page } = app;
    await openSpotify(page);
    await expect(fold(page, LR.host)).toHaveAttribute('open', '');
    await expect(forget(page, LR.host)).toBeVisible();
    await expect(fold(page, HALL.host)).toHaveAttribute('open', '');
    await expect(fold(page, BR.host)).not.toHaveAttribute('open', '');
    // Folded, the row still says who and whether it is logged in.
    await expect(row(page, BR.host).locator('summary')).toContainText(BR.friendlyName);
    await expect(row(page, BR.host).locator('summary')).toContainText(en('ui2.spotify.acct.pillIn'));
    await expect(forget(page, BR.host)).toBeHidden();
    if (process.env.SHOOT_DIR) await page.locator('#sp2Accounts').screenshot({ path: `${process.env.SHOOT_DIR}/accounts-fold.png` });

    // Opened with the keyboard, it stays open and keeps the focus on a repaint.
    const sum = row(page, BR.host).locator('summary');
    await sum.focus();
    await page.keyboard.press('Enter');
    await expect(forget(page, BR.host)).toBeVisible();
    await page.locator('#sp2AcctRefresh').click();
    await expect(page.locator('#sp2AcctRefresh')).toHaveText(en('ui2.spotify.acct.refresh'));
    await expect(fold(page, BR.host)).toHaveAttribute('open', '');
  });
});

test.describe('two speakers', () => {
  test.use({ ui2: true, scenario: scenario(['livingRoom', 'bedroom']) });

  test('nothing folds', async ({ app }) => {
    const { page } = app;
    await openSpotify(page);
    await expect(page.locator('#sp2Accounts .sp2-acct-fold')).toHaveCount(0);
    await expect(forget(page, BR.host)).toBeVisible();
  });
});
