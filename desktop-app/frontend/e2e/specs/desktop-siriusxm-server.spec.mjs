// A SiriusXM server in the home network (views/streamsource.js, the contract in
// docs/STREAM-SOURCE.md): its address is set up in Music services, in the
// SiriusXM section, and the radio search shows a fold that browses its
// stations only once an address is saved. The fold is named after the service
// ("SiriusXM (server in your network)"), not "Stream source". Saving or
// removing the address shows or hides the fold at once, without a restart.
// Both layouts.
//
//   E2E_PORT=4187 npx playwright test specs/desktop-siriusxm-server.spec.mjs
//   E2E_SHOTS=<dir> also saves the SiriusXM section and the radio fold there.

import { test, expect } from '../fixtures.mjs';
import { en } from '../helpers/i18n.mjs';
import { ROSTER } from '../../testkit/demo-data.mjs';

const SHOTS = process.env.E2E_SHOTS || '';
const KEY = 'str.streamSourceBaseURL';
const URL1 = 'http://192.0.2.10:8765';
const URL_OFF = 'http://192.0.2.11:8765';
const STATIONS = [
  { id: 'siriusxmhits1', name: 'SiriusXM Hits 1' },
  { id: 'thepulse', name: 'The Pulse' },
  { id: 'coffeehouse', name: 'The Coffee House' },
];
const TITLE = en('streamSource.browseTitle', { service: 'SiriusXM' });
const LR = ROSTER.livingRoom;

const stored = (page) => page.evaluate((k) => localStorage.getItem(k), KEY);

for (const ui2 of [false, true]) {
  const layout = ui2 ? 'ui2' : 'classic';
  const open = (page, view) => (ui2
    ? page.locator(`#ui2Tabs .ui2-nav-item[data-view="${view}"]`).click()
    : page.locator(`.tab-btn[data-view="${view}"]`).click());
  const radioReady = async (page) => {
    await open(page, 'box');
    await expect(page.locator('#searchQ')).toBeVisible();
  };
  const servicesReady = async (page) => {
    await open(page, 'spotify');
    await page.locator('#msTab-siriusxm').click();
    await expect(page.locator('#msSiriusxm')).toBeVisible();
  };

  test.describe(`SiriusXM server, ${ui2 ? 'UI 2.0' : 'classic'} layout`, () => {
    test.use({ ui2, viewport: { width: 1240, height: 900 } });

    test('1. no address: the radio search has no SiriusXM fold, Music services offers the field', async ({ app, mock }) => {
      const { page } = app;
      await radioReady(page);
      await expect(page.locator('#streamSourceDetails')).toBeHidden();
      await expect(page.locator('.search')).not.toContainText('Stream source');

      await servicesReady(page);
      await expect(page.locator('#msSiriusxmState')).toHaveText(en('musicServices.siriusxm.state'));
      await expect(page.locator('#msSiriusxm > .ms-note')).toContainText(en('musicServices.siriusxm.why'));
      await expect(page.locator('#siriusxmVoteLink')).toBeVisible();
      await expect(page.locator('#siriusxmServer .sp-card-title')).toHaveText(en('musicServices.siriusxm.serverTitle'));
      await expect(page.locator('#siriusxmServerURL')).toHaveValue('');
      await expect(page.locator('label[for="siriusxmServerURL"]')).toHaveText(en('streamSource.serverLabel'));
      await expect(page.locator('#siriusxmServerSave')).toHaveText(en('musicServices.siriusxm.save'));
      await expect(page.locator('#siriusxmServerRemove')).toBeHidden();
      expect(await mock.count('StreamSourceStations')).toBe(0);
    });

    test('2. set up in Music services: checked first, then the fold appears, named after SiriusXM', async ({ app, mock }) => {
      const { page } = app;
      await servicesReady(page);
      const input = page.locator('#siriusxmServerURL');
      const msg = page.locator('#siriusxmServerMsg');

      // A station name in the address field: told in the app's words, the
      // server is not asked, nothing saved.
      await input.fill('Christmas');
      await page.locator('#siriusxmServerSave').click();
      await expect(msg).toHaveText(en('streamSource.badURL'));
      expect(await mock.count('StreamSourceStations')).toBe(0);
      expect(await stored(page)).toBeNull();

      // A server that does not answer: not saved.
      await mock.set('StreamSourceStations', { error: 'read stream stations: dial tcp: connection refused' });
      await input.fill(URL_OFF);
      await input.press('Enter');
      await expect(msg).toHaveText(en('streamSource.failed', { url: URL_OFF }));
      expect(await stored(page)).toBeNull();
      await expect(page.locator('#msSiriusxmState')).toHaveText(en('musicServices.siriusxm.state'));

      // The server answers: saved, said so, the heading follows.
      await mock.set('StreamSourceStations', { value: STATIONS });
      await input.fill(URL1);
      await page.locator('#siriusxmServerSave').click();
      await expect(msg).toHaveText(en('musicServices.siriusxm.saved'));
      expect(await stored(page)).toBe(URL1);
      expect((await mock.last('StreamSourceStations')).args[0]).toBe(URL1);
      await expect(page.locator('#msSiriusxmState')).toHaveText(en('musicServices.siriusxm.stateServer'));
      await expect(page.locator('#siriusxmServerRemove')).toBeVisible();
      // A server of their own plays it, so "it stopped, vote for it" steps back.
      await expect(page.locator('#siriusxmWhy')).toBeHidden();
      if (SHOTS) await page.locator('#msSiriusxm').screenshot({ path: `${SHOTS}/siriusxm-server-setup-${layout}.png`, animations: 'disabled' });

      // The radio search now has the fold, without a restart.
      await radioReady(page);
      const fold = page.locator('#streamSourceDetails');
      await expect(fold).toBeVisible();
      await expect(fold.locator(':scope > summary')).toHaveText(TITLE);
      expect(TITLE).toBe('SiriusXM (server in your network)');
      await fold.locator(':scope > summary').click();
      const names = fold.locator('.stream-source-name');
      await expect(names).toHaveText(STATIONS.map((s) => s.name));
      // Browsing only: the address is set up elsewhere.
      await expect(fold.locator('input')).toHaveCount(0);
      await expect(fold.locator('.stream-source-url')).toHaveText(URL1);
      await expect(fold.locator('.stream-source-target b')).toHaveText(LR.friendlyName);
      if (SHOTS) await fold.screenshot({ path: `${SHOTS}/siriusxm-radio-panel-${layout}.png`, animations: 'disabled' });

      // Play stays as it was: the server's stream address goes to the speaker.
      await mock.set('StreamSourcePlayback', { value: { streamURL: `${URL1}/api/stations/thepulse/stream`, title: '' } });
      await fold.locator('.stream-source-play').nth(1).click();
      await mock.expectCalled('StreamSourcePlayback', { pred: (c) => c.args[0] === URL1 && c.args[1] === 'thepulse' });
      await mock.expectCalled('PlayURL', { pred: (c) => c.args[0] === LR.host && /\/api\/stations\/thepulse\/stream$/.test(c.args[2]) });
    });
  });

  test.describe(`SiriusXM server, ${ui2 ? 'UI 2.0' : 'classic'} layout, an address saved by an earlier version`, () => {
    // Same key as before the move to Music services: nobody sets it up again.
    test.use({ ui2, viewport: { width: 1240, height: 900 }, preInit: `try { localStorage.setItem(${JSON.stringify(KEY)}, ${JSON.stringify(URL1)}); } catch (e) {}` });

    test('3. a saved address: the fold is there from the start; removing it hides the fold at once', async ({ app, mock }) => {
      const { page } = app;
      await mock.set('StreamSourceStations', { value: STATIONS });
      await radioReady(page);
      const fold = page.locator('#streamSourceDetails');
      await expect(fold).toBeVisible();
      await expect(fold.locator(':scope > summary')).toHaveText(TITLE);
      await fold.locator(':scope > summary').click();
      await expect(fold.locator('.stream-source-name')).toHaveCount(STATIONS.length);

      // The fold's link leads to the field in Music services.
      await fold.locator('#streamSourceChange').click();
      // On the SiriusXM tab of Music services.
      await expect(page.locator('#msTab-siriusxm')).toHaveAttribute('aria-selected', 'true');
      await expect(page.locator('#msSiriusxm')).toBeVisible();
      await expect(page.locator('#siriusxmServerURL')).toBeFocused();
      await expect(page.locator('#siriusxmServerURL')).toHaveValue(URL1);
      await expect(page.locator('#msSiriusxmState')).toHaveText(en('musicServices.siriusxm.stateServer'));
      await expect(page.locator('#siriusxmWhy')).toBeHidden();

      await page.locator('#siriusxmServerRemove').click();
      await expect(page.locator('#siriusxmServerMsg')).toHaveText(en('musicServices.siriusxm.removed'));
      await expect(page.locator('#siriusxmServerURL')).toHaveValue('');
      await expect(page.locator('#siriusxmServerRemove')).toBeHidden();
      await expect(page.locator('#msSiriusxmState')).toHaveText(en('musicServices.siriusxm.state'));
      await expect(page.locator('#siriusxmWhy')).toBeVisible();
      expect(await stored(page)).toBeNull();

      await radioReady(page);
      await expect(page.locator('#streamSourceDetails')).toBeHidden();
    });
  });
}

