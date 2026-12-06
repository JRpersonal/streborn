// The Music services tabs (views/mstabs.js): a row of tabs under the title,
// one per service (Spotify, Deezer, Pandora & iHeartRadio, SiriusXM), each
// with the service's name and a word or two on where it stands; only the
// chosen service's section shows. Many never saw Deezer and the others
// because Spotify filled the screen above them (Jens, 2026-12-06).
//
// The view opens on the tab the owner chose this session, else on the first
// service the speaker uses, else the first that needs a look, else Spotify.
// A link that leads to one service opens its tab. The ARIA tabs pattern:
// arrow keys, Home and End move and choose, one Tab stop in the row. Both
// layouts; the tabs wrap at the smallest window instead of being cut off.
//
//   E2E_PORT=4190 npx playwright test specs/desktop-music-services-tabs.spec.mjs
//   E2E_SHOTS=<dir> also saves the tabs in both layouts, dark and light.

import { test, expect } from '../fixtures.mjs';
import { settle } from '../helpers/clock.mjs';
import { bundle, en } from '../helpers/i18n.mjs';
import { ROSTER, statusXml } from '../../testkit/demo-data.mjs';

const SHOTS = process.env.E2E_SHOTS || '';
const LR = ROSTER.livingRoom;
const ACCOUNT = 'user@example.com';
// The agent name "str-<ip>" the backend fills in on most speakers; the
// speaker's own name is LR.friendlyName.
const AGENT_NAME = 'str-192.0.2.21';
const KEYS = ['spotify', 'deezer', 'us', 'siriusxm'];
const DE = { region: { country: 'DE' }, standIn: { us: false, optIn: false } };
const STALE_US = {
  region: { country: 'US' },
  standIn: { us: true, services: [{ type: 'PANDORA', mode: 'us', carriedOver: ACCOUNT }] },
  boxSources: { PANDORA: { hasAccount: 'true', status: 'ERROR' } },
};

// net is a home where the selected speaker carries the agent name, with
// what it answers for Spotify, Deezer and Pandora & iHeartRadio.
const net = ({ spotify = ACCOUNT, deezer = { state: 'not-connected' }, us = DE } = {}) => ({
  boxPatches: { livingRoom: { name: AGENT_NAME } },
  bindings: {
    SpotifyNowPlaying: { value: { account: spotify, canRecall: !!spotify, product: spotify ? 'premium' : '' } },
    DeezerStatus: { value: deezer },
    USServicesStatus: { value: us },
  },
});

const tabOf = (page, key) => page.locator(`#msTab-${key}`);
const panelOf = (page, key) => page.locator(`#msPanel-${key}`);

async function openView(page, ui2) {
  if (ui2) await page.locator('#ui2Tabs .ui2-nav-item[data-view="spotify"]').click();
  else await page.locator('.tab-btn[data-view="spotify"]').click();
  await expect(page.locator('#msTabs')).toBeVisible();
}

// expectShown: the one tab selected, the only one in the Tab order, and only
// its panel on screen.
async function expectShown(page, key) {
  for (const k of KEYS) {
    const on = k === key;
    await expect(tabOf(page, k)).toHaveAttribute('aria-selected', String(on));
    await expect(tabOf(page, k)).toHaveAttribute('tabindex', on ? '0' : '-1');
    if (on) await expect(panelOf(page, k)).toBeVisible();
    else await expect(panelOf(page, k)).toBeHidden();
  }
}

for (const ui2 of [false, true]) {
  const layout = ui2 ? 'UI 2.0' : 'classic';
  const lay = ui2 ? 'ui2' : 'classic';

  test.describe(`Music services tabs, ${layout}: a speaker that uses Spotify`, () => {
    test.use({ ui2, scenario: net() });

    test('1. one tab per service with its status, Spotify open', async ({ app }) => {
      const { page } = app;
      await openView(page, ui2);
      const list = page.getByRole('tablist', { name: en('musicServices.title') });
      await expect(list).toBeVisible();
      await expect(list.getByRole('tab')).toHaveCount(4);
      await expect(tabOf(page, 'spotify').locator('.ms-tab-name')).toHaveText('Spotify');
      await expect(tabOf(page, 'deezer').locator('.ms-tab-name')).toHaveText(`Deezer ${en('deezer.beta')}`);
      await expect(tabOf(page, 'us').locator('.ms-tab-name')).toHaveText('Pandora & iHeartRadio');
      await expect(tabOf(page, 'siriusxm').locator('.ms-tab-name')).toHaveText('SiriusXM');
      // The status each section already read, on its tab.
      await expect(tabOf(page, 'spotify').locator('.ms-tab-state')).toHaveText(en('ui2.spotify.acct.pillIn'));
      await expect(tabOf(page, 'deezer').locator('.ms-tab-state')).toHaveText(en('deezer.pill.notConnected'));
      await expect(tabOf(page, 'us').locator('.ms-tab-state')).toHaveText(en('musicServices.tab.usOnly'));
      await expect(tabOf(page, 'siriusxm').locator('.ms-tab-state')).toHaveText(en('musicServices.siriusxm.state'));
      await expect(tabOf(page, 'spotify')).toHaveAccessibleName(`Spotify ${en('ui2.spotify.acct.pillIn')}`);
      // Each tab names its panel, each panel is labelled by its tab.
      for (const k of KEYS) {
        await expect(tabOf(page, k)).toHaveAttribute('aria-controls', `msPanel-${k}`);
        await expect(panelOf(page, k)).toHaveAttribute('role', 'tabpanel');
        await expect(panelOf(page, k)).toHaveAttribute('aria-labelledby', `msTab-${k}`);
      }
      await expectShown(page, 'spotify');
      // The tabs sit right under the title, in one row at the default window.
      const tops = await page.locator('#msTabs .ms-tab').evaluateAll((els) => els.map((e) => Math.round(e.getBoundingClientRect().top)));
      expect(new Set(tops).size).toBe(1);

      // A click shows the service, and a second tab hides it again.
      await tabOf(page, 'deezer').click();
      await expectShown(page, 'deezer');
      await tabOf(page, 'siriusxm').click();
      await expectShown(page, 'siriusxm');
      await expect(page.locator('#siriusxmServerURL')).toBeVisible();
    });

    test('2. arrow keys, Home and End move and choose; Tab goes on into the panel', async ({ app }) => {
      const { page } = app;
      await openView(page, ui2);
      await expect(tabOf(page, 'spotify').locator('.ms-tab-state')).toHaveText(en('ui2.spotify.acct.pillIn'));
      await tabOf(page, 'spotify').focus();
      const step = async (key, to) => {
        await page.keyboard.press(key);
        await expect(tabOf(page, to)).toBeFocused();
        await expectShown(page, to);
      };
      await step('ArrowRight', 'deezer');
      await step('ArrowRight', 'us');
      await step('End', 'siriusxm');
      await step('ArrowRight', 'spotify');
      await step('ArrowLeft', 'siriusxm');
      await step('Home', 'spotify');
      // A visible focus ring on the tab reached with the keyboard.
      expect(await tabOf(page, 'spotify').evaluate((el) => getComputedStyle(el).outlineStyle)).not.toBe('none');
      // One Tab stop in the row: Tab leaves it for the open panel.
      await page.keyboard.press('Tab');
      await expect(panelOf(page, 'spotify')).toBeFocused();
      await page.keyboard.press('Shift+Tab');
      await expect(tabOf(page, 'spotify')).toBeFocused();
    });

    test('3. the chosen tab is kept while the app runs, and Deezer names the speaker', async ({ app }) => {
      const { page } = app;
      await openView(page, ui2);
      await expectShown(page, 'spotify');
      await tabOf(page, 'deezer').click();
      await expectShown(page, 'deezer');
      // The card names the speaker as the sidebar does, never "str-<ip>".
      const body = page.locator('#deezerCardBody');
      await expect(body).toContainText(en('deezer.speaker', { name: LR.friendlyName }));
      await expect(body).not.toContainText(AGENT_NAME);
      await expect(page.locator('#deezerState')).toContainText(LR.friendlyName);
      // Away and back: still on Deezer.
      if (ui2) await page.locator('#ui2Tabs .ui2-nav-item[data-view="box"]').click();
      else await page.locator('.tab-btn[data-view="box"]').click();
      await expect(page.locator('#searchQ')).toBeVisible();
      await openView(page, ui2);
      await expectShown(page, 'deezer');
      await expect(page.locator('#view-spotify')).not.toContainText(AGENT_NAME);
    });
  });

  test.describe(`Music services tabs, ${layout}: a speaker that uses Deezer, not Spotify`, () => {
    test.use({ ui2, scenario: net({ spotify: '', deezer: { state: 'connected', account: ACCOUNT } }) });

    test('4. opens on Deezer, which names the speaker', async ({ app }) => {
      const { page } = app;
      await openView(page, ui2);
      await expectShown(page, 'deezer');
      await expect(tabOf(page, 'deezer').locator('.ms-tab-state')).toHaveText(en('deezer.pill.connected'));
      await expect(tabOf(page, 'spotify').locator('.ms-tab-state')).toHaveText(en('ui2.spotify.acct.pillNone'));
      await expect(page.locator('#deezerCardBody')).toContainText(en('deezer.speaker', { name: LR.friendlyName }));
      await expect(page.locator('#deezerState')).toHaveText(en('musicServices.speakerState', {
        name: LR.friendlyName, state: en('musicServices.connectedAs', { account: ACCOUNT }),
      }));
      await expect(page.locator('#view-spotify')).not.toContainText(AGENT_NAME);
    });
  });

  test.describe(`Music services tabs, ${layout}: nothing in use, Pandora needs a new sign-in`, () => {
    test.use({ ui2, scenario: net({ spotify: '', us: STALE_US }) });

    test('5. opens on the service that needs a look', async ({ app }) => {
      const { page } = app;
      await openView(page, ui2);
      await expectShown(page, 'us');
      const state = tabOf(page, 'us').locator('.ms-tab-state');
      await expect(state).toHaveText(en('musicServices.tab.signInAgain'));
      await expect(state).toHaveAttribute('data-tone', 'warn');
    });
  });

  test.describe(`Music services tabs, ${layout}: the smallest window, in German`, () => {
    test.use({ ui2, appLocale: 'de', viewport: { width: 1000, height: 600 }, scenario: net({ us: STALE_US }) });

    test('6. the tabs wrap instead of being cut off, no sideways scroll', async ({ app }) => {
      const { page } = app;
      await openView(page, ui2);
      await expect(tabOf(page, 'us').locator('.ms-tab-state')).toHaveText(bundle('de')['musicServices.tab.signInAgain']);
      const over = await page.evaluate(() => {
        const list = document.getElementById('msTabs');
        const r = list.getBoundingClientRect();
        const cut = [...list.querySelectorAll('.ms-tab, .ms-tab *')].filter((el) => {
          const b = el.getBoundingClientRect();
          return b.right > r.right + 1 || b.left < r.left - 1 || el.scrollWidth > el.clientWidth + 1;
        });
        return { doc: document.documentElement.scrollWidth - document.documentElement.clientWidth, cut: cut.length, list: list.scrollWidth - list.clientWidth };
      });
      expect(over.doc).toBeLessThanOrEqual(0);
      expect(over.list).toBeLessThanOrEqual(0);
      expect(over.cut).toBe(0);
    });
  });

  if (SHOTS) {
    for (const theme of ['dark', 'light']) {
      test.describe(`Music services tabs, ${layout}, ${theme}: screenshots`, () => {
        test.use({ ui2, theme, viewport: { width: 1240, height: 740 }, scenario: net({ deezer: { state: 'connected', account: ACCOUNT } }) });

        test('7. the tabs, on Spotify and on Deezer', async ({ app }) => {
          const { page } = app;
          await openView(page, ui2);
          await expect(tabOf(page, 'deezer').locator('.ms-tab-state')).toHaveText(en('deezer.pill.connected'));
          await expectShown(page, 'spotify');
          await page.screenshot({ path: `${SHOTS}/music-services-tabs-${lay}-${theme}-spotify.png`, animations: 'disabled' });
          await tabOf(page, 'deezer').click();
          await expect(page.locator('#deezerCardBody')).toContainText(LR.friendlyName);
          await page.screenshot({ path: `${SHOTS}/music-services-tabs-${lay}-${theme}-deezer.png`, animations: 'disabled' });
        });
      });
    }
  }
}

test.describe('Music services tabs, UI 2.0: Show in Music services', () => {
  test.use({
    ui2: true,
    fakeClock: true,
    scenario: { ...net(), bindings: { ...net().bindings, Status: { value: statusXml({ source: 'SPOTIFY', itemName: 'Demo Mix', location: '/playback/container/c3BvdGlmeTpwbGF5bGlzdDpkZW1v' }) } } },
  });

  test('8. the player\'s button opens the Spotify tab, whatever tab was chosen before', async ({ app }) => {
    const { page } = app;
    await settle(page, 2_000);
    await openView(page, true);
    await tabOf(page, 'siriusxm').click();
    await expectShown(page, 'siriusxm');
    await page.locator('#ui2Tabs .ui2-nav-item[data-view="box"]').click();
    const btn = page.locator('#ui2Player #ui2GoSource');
    await expect(btn).toHaveText(en('nav.spotify'));
    await btn.click();
    await expect(page.locator('#view-spotify')).toBeVisible();
    await expectShown(page, 'spotify');
  });
});
